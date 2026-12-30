package generate

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/content"
	"campaigncomposer/internal/llm"
	"campaigncomposer/internal/segment"
	"campaigncomposer/internal/strictjson"
)

// What a second attempt gets to see of the first one.
const (
	maxErrors      = 20
	maxErrorLength = 200       // characters
	maxPrevious    = 16 * 1024 // bytes; a complete answer is shorter
)

// channelOf are the message fields.
var channelOf = map[string]channel.Channel{
	"sms_body": channel.SMS, "email_subject": channel.Email, "email_body": channel.Email,
}

// Segment is a segment answer without problems. If it isn't a campaign, the rest
// is empty.
type Segment struct {
	IsCampaign  bool
	Rule        segment.Rule
	Unsupported []string
	Channels    []channel.Channel
}

// ReadSegment reads a segment answer, for a campaign or an eval. It only returns
// an answer that has no problems, and never takes a missing or doubtful rule for
// one without conditions, which would be everyone.
func ReadSegment(out []byte) (Segment, []string) {
	object, problems := readObject(out, "is_campaign", "conditions", "unsupported", "channels")
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }

	if raw, ok := object["is_campaign"]; ok {
		switch string(raw) {
		case "false":
			return Segment{}, nil
		case "true":
		default:
			add("is_campaign: must be true or false")
		}
	}

	a := Segment{IsCampaign: true}
	if raw, ok := object["conditions"]; ok {
		var err error
		if a.Rule, err = segment.ParseRule(slices.Concat([]byte(`{"conditions":`), raw, []byte(`}`))); err != nil {
			problems = append(problems, strings.Split(err.Error(), "\n")...)
		}
	}

	parts, errs := stringList(object, "unsupported")
	problems = append(problems, errs...)
	for _, part := range parts {
		if part = content.Normalize(part); content.IsBlank(part) {
			continue
		}
		if n := utf8.RuneCountInString(part); n > llm.MaxUnsupportedLength {
			add("unsupported: at most %d characters are allowed in one part, got %d", llm.MaxUnsupportedLength, n)
		}
		a.Unsupported = append(a.Unsupported, part)
	}
	// Dropping some would hide them from the marketer.
	if n := len(a.Unsupported); n > llm.MaxUnsupported {
		add("unsupported: at most %d parts are allowed, got %d", llm.MaxUnsupported, n)
	}

	names, errs := stringList(object, "channels")
	problems = append(problems, errs...)
	for _, name := range names {
		ch := channel.Channel(name)
		switch {
		case !slices.Contains(channel.All, ch):
			add("channels: %s is not a channel", strictjson.Quote(name))
		case slices.Contains(a.Channels, ch):
			add("channels: %s appears more than once", strictjson.Quote(name))
		}
		a.Channels = append(a.Channels, ch)
	}
	if len(a.Channels) == 0 {
		a.Channels = channel.All
	}
	if len(problems) > 0 {
		return Segment{}, problems
	}
	return a, nil
}

// ReadDraft reads a messages answer, for a campaign or an eval. Text for a
// channel that is off is dropped.
func ReadDraft(out []byte, channels []channel.Channel) (content.Draft, []string) {
	object, problems := readObject(out, "sms_body", "email_subject", "email_body")
	text := func(name string) string {
		raw, ok := object[name]
		if !ok {
			return ""
		}
		var text string
		if json.Unmarshal(raw, &text) != nil {
			problems = append(problems, name+": must be a string")
		}
		if !slices.Contains(channels, channelOf[name]) {
			return ""
		}
		return content.Normalize(text)
	}
	d := content.Draft{SMSBody: text("sms_body"), EmailSubject: text("email_subject"), EmailBody: text("email_body")}
	if len(problems) > 0 {
		return content.Draft{}, problems
	}
	return d, nil
}

// readObject reads an object that must have exactly these names. The object it
// returns has no null in it.
func readObject(out []byte, names ...string) (strictjson.Object, []string) {
	object, errs := strictjson.ReadObject(out)
	var problems []string
	for _, err := range errs {
		problems = append(problems, err.Error())
	}
	if object == nil {
		return nil, problems
	}
	for _, name := range object.Names() {
		if !slices.Contains(names, name) {
			problems = append(problems, "unknown field "+strictjson.Quote(name))
		}
	}
	for _, name := range names {
		if raw, ok := object[name]; !ok || string(raw) == "null" {
			problems = append(problems, name+": is required")
			delete(object, name)
		}
	}
	return object, problems
}

func stringList(object strictjson.Object, name string) (list, problems []string) {
	raw, ok := object[name]
	if !ok {
		return nil, nil
	}
	// Pointers, because null would be read as an empty string.
	var items []*string
	if json.Unmarshal(raw, &items) != nil || slices.Contains(items, nil) {
		return nil, []string{name + ": must be a list of strings"}
	}
	for _, item := range items {
		list = append(list, *item)
	}
	return list, nil
}

// check validates a draft as the review will, and returns what the model has to
// correct.
func (j *job) check(ctx context.Context, d content.Draft) ([]string, error) {
	c := j.campaign
	c.Draft = d
	found, err := j.Campaigns.TextProblems(ctx, c)
	if err != nil {
		return nil, err
	}
	text := map[string]string{"sms_body": d.SMSBody, "email_subject": d.EmailSubject, "email_body": d.EmailBody}
	var problems []string
	for _, p := range found {
		if problem := explain(p, text[p.Field]); !slices.Contains(problems, problem) {
			problems = append(problems, problem)
		}
	}
	for _, url := range content.ForeignURLs(c.Brief, d, c.Channels) {
		problems = append(problems, "the brief doesn't have the link "+strictjson.Quote(url)+": use only links from the brief")
	}
	return problems, nil
}

// explain says in English what is wrong with a text. It leaves out p.Message,
// which can name a customer.
func explain(p content.Problem, text string) string {
	switch p.Code {
	case "empty":
		if !content.IsBlank(text) {
			return p.Field + ": is empty for customers without a value for the variable"
		}
		return p.Field + ": must not be empty"
	case "too_long":
		return fmt.Sprintf("%s: is up to %d characters long once the variables are filled in, the limit is %d",
			p.Field, p.Length, p.Limit)
	case "line_break":
		return p.Field + ": must be a single line"
	case "unknown_variable":
		return p.Field + ": has an unknown variable, only {{first_name}} and {{city}} exist"
	case "broken_variable":
		return p.Field + ": has braces that aren't a complete {{first_name}} or {{city}}"
	}
	return p.Field + ": " + p.Code
}

// feedback prepares the first answer and its problems for a second attempt.
func feedback(out []byte, problems []string) (previous string, errs []string) {
	previous = strings.ToValidUTF8(string(out[:min(len(out), maxPrevious)]), "")
	for _, problem := range problems[:min(len(problems), maxErrors)] {
		if runes := []rune(problem); len(runes) > maxErrorLength {
			problem = string(runes[:maxErrorLength])
		}
		errs = append(errs, problem)
	}
	return previous, errs
}
