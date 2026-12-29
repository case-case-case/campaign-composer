package llm

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/content"
	"campaigncomposer/internal/segment"
)

const (
	pieceBytes = 12
	pieceDelay = 30 * time.Millisecond

	// defaultDays is the window when the brief gives none. The marketer sees it
	// in the description of the audience.
	defaultDays = 30
)

// Mock stands in for the model when there is no API key. It looks for a few
// words in the brief, always answers the same, and puts what it recognises but
// can't express into "unsupported". Its text promises nothing that isn't in the
// brief. Delay is the time between two pieces of streamed text.
type Mock struct {
	Delay time.Duration
}

// NewMock returns a Mock that streams its text in small steps, as a real model does.
func NewMock() Client { return &Mock{Delay: pieceDelay} }

func (*Mock) Name() string { return "mock" }

// Patterns are matched against folded words with one space between them, so they
// only need lower case and no Turkish letters.
var (
	campaign = regexp.MustCompile(`indirim|kampanya|firsat|gonder|mesaj|\bsms\b|e-?posta|\be?-?mail|` +
		`musteri|kullanici|hatirlat|duyur|davet|sepet|satin al|alisveris|siparis`)

	// A city can have a suffix after an apostrophe, or one of these without it.
	city = `\b(` + segment.Fold(strings.Join(segment.Cities, "|")) + `)(?:'[a-z]*|` +
		`[dt][ae](?:n|ki(?:ler(?:[ei]|in)?)?)?|y?[aeiu]|n?[iu]n|l[iu](?:l[ae]r(?:[aei]|in)?)?)?(?: |$)`
	cities    = regexp.MustCompile(city)
	exclusion = regexp.MustCompile(city + `(?:(?:ve |ile |veya )?` + city + `)*(?:haric|disinda)[a-z]*`)

	period    = regexp.MustCompile(`\bson [^ ]+ (?:gun|hafta|ay|yil)(?:luk|lik|de|da|den|dan|dir|dur|u|un|in|i)?\b`)
	days      = regexp.MustCompile(`^son (\d{1,3}) gun`)
	cart      = regexp.MustCompile(`\bsepet`)
	abandoned = regexp.MustCompile(`\bsepet[a-z]*(?:(?: [^ ]+){0,2} (?:terk|birak|unut)|(?: [^ ]+){0,4} alma(?:yan|mis|di|dan))`)
	notAdded  = regexp.MustCompile(`\bekleme(?:yen|mis|di)`)
	bought    = regexp.MustCompile(`\b(?:satin al|satin alma yap|alisveris yap|siparis ver)(?:an|en|mis|di)`)
	notBought = regexp.MustCompile(`\b(?:satin al|satin alma yap|alisveris yap|siparis ver)m[ae](?:y[ae]n|mis|di|d[ae]n)`)

	only  = regexp.MustCompile(`\b(?:sadece|yalniz|yalnizca) (?:bir )?(?:(sms)\b|e-?posta|e?-?mail)`)
	sms   = regexp.MustCompile(`\bsms`)
	email = regexp.MustCompile(`\be-?posta|\be?-?mail`)

	percentage = regexp.MustCompile(`(?:%|\byuzde )(\d{1,3})('[a-z]{1,3} (?:varan|kadar))?(?:'[a-z]*)?(?: |$)`)

	// What people ask for and no condition can express.
	inexpressible = []*regexp.Regexp{
		regexp.MustCompile(`\b(?:kadin|erkek|genc|ogrenci|emekli|evli|bekar)[a-z]*`),
		regexp.MustCompile(`\d[^ ]* yas[a-z]*`),
		regexp.MustCompile(`\ben (?:az|fazla|cok) \d[^ ]* [^ ]+`),
		regexp.MustCompile(`(?:\d[^ ]* (?:[^ ]+ ){0,2})?\bharca(?:yan|mis|di|mayan|mamis)[a-z]*`),
		regexp.MustCompile(`\b(?:kaydol|kayit ol|uye ol)(?:an|mus|mayan|mamis)[a-z]*|\byeni (?:uye|musteri)[a-z]*`),
		regexp.MustCompile(`\b(?:ac|tikla|oku)(?:an|yan|mayan|mamis)[a-z]*`),
	}
	// People in a place that isn't in our list.
	place = regexp.MustCompile(`[^ ]+'[dt][ae](?:ki[a-z]*| (?:yasayan|oturan)[a-z]*)`)
)

func (*Mock) ProposeSegment(ctx context.Context, r SegmentRequest) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	answer := struct {
		IsCampaign  bool              `json:"is_campaign"`
		Conditions  []condition       `json:"conditions"`
		Unsupported []string          `json:"unsupported"`
		Channels    []channel.Channel `json:"channels"`
	}{Conditions: []condition{}, Unsupported: []string{}, Channels: []channel.Channel{}}

	if b := read(r.Brief); campaign.MatchString(b.folded) {
		answer.IsCampaign = true
		window, unread := b.window()
		answer.Conditions = append(append(answer.Conditions, b.cities()...), b.activity(window)...)
		answer.Unsupported = b.unsupported(unread)
		answer.Channels = b.channels()
	}
	return json.Marshal(answer)
}

func (m *Mock) WriteMessages(ctx context.Context, r MessagesRequest, onText func(field, text string)) ([]byte, error) {
	data, err := json.Marshal(draft(r))
	if err != nil {
		return nil, err
	}
	stream := NewFieldStream(onText)
	for piece := range slices.Chunk(data, pieceBytes) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		stream.Write(piece)
		select {
		case <-ctx.Done():
		case <-time.After(m.Delay):
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return data, nil
}

// draft writes the text for the channels that are on.
func draft(r MessagesRequest) content.Draft {
	subject, lead, closing := "sana bir haberimiz var", "Sana bir haberimiz var.", "Göz atmayı unutma!"
	if slices.ContainsFunc(r.Audience, func(line string) bool { return strings.Contains(line, "sepete ürün ekledi ve") }) {
		subject, lead = "sepetin seni bekliyor", "Sepetindeki ürünler seni bekliyor."
	}
	if offer := read(r.Brief).offer(); offer != "" {
		subject, closing = offer+" seni bekliyor", offer+" fırsatını kaçırma!"
	}
	var d content.Draft
	if slices.Contains(r.Channels, channel.SMS) {
		d.SMSBody = "Merhaba {{first_name}}! " + lead + " " + closing
	}
	if slices.Contains(r.Channels, channel.Email) {
		d.EmailSubject = "{{first_name}}, " + subject
		d.EmailBody = "Merhaba {{first_name}},\n\n" + lead + "\n" + closing + "\n\nSevgiler"
	}
	return d
}

type condition map[string]any

// words is a brief, as written and in the form the patterns match.
type words struct {
	written []string
	folded  string // the same words, with one space between them
}

func read(brief string) words {
	var w words
	var folded []string
	for _, word := range strings.Fields(brief) {
		word = strings.Trim(word, ".,:;!?…()[]\"“”'‘’")
		plain := strings.ReplaceAll(segment.Fold(word), "’", "'")
		// A city in a link says nothing about the audience.
		if plain == "" || strings.Contains(word, "/") && strings.Contains(word, ".") {
			continue
		}
		w.written = append(w.written, word)
		folded = append(folded, plain)
	}
	w.folded = strings.Join(folded, " ")
	return w
}

// find returns the matches of a pattern as they are written in the brief.
func (w words) find(pattern *regexp.Regexp) []string {
	var found []string
	for _, at := range pattern.FindAllStringIndex(w.folded, -1) {
		first := strings.Count(w.folded[:at[0]], " ")
		last := strings.Count(strings.TrimRight(w.folded[:at[1]], " "), " ")
		found = append(found, strings.Join(w.written[first:last+1], " "))
	}
	return found
}

func (w words) cities() []condition {
	excluded := exclusion.FindString(w.folded)
	var list []condition
	add := func(op, text string) {
		var names []string
		for _, match := range cities.FindAllStringSubmatch(text, -1) {
			i := slices.IndexFunc(segment.Cities, func(c string) bool { return segment.Fold(c) == match[1] })
			if !slices.Contains(names, segment.Cities[i]) {
				names = append(names, segment.Cities[i])
			}
		}
		if len(names) > 0 {
			list = append(list, condition{"kind": "city", "op": op, "values": names})
		}
	}
	add("in", strings.Replace(w.folded, excluded, "", 1))
	add("not_in", excluded)
	return list
}

// window returns the first day count that a rule can hold, and all other
// periods that the brief mentions.
func (w words) window() (window int, unread []string) {
	for i, found := range period.FindAllString(w.folded, -1) {
		if match := days.FindStringSubmatch(found); match != nil && window == 0 {
			if n, _ := strconv.Atoi(match[1]); n >= 1 && n <= 365 {
				window = n
				continue
			}
		}
		unread = append(unread, w.find(period)[i])
	}
	if window == 0 {
		window = defaultDays
	}
	return window, unread
}

func (w words) activity(window int) []condition {
	event := func(name string, did bool) condition {
		return condition{"kind": "event", "event": name, "did": did, "within_days": window}
	}
	has := func(pattern *regexp.Regexp) bool { return pattern.MatchString(w.folded) }
	if !has(notAdded) && (has(abandoned) || has(cart) && has(notBought)) {
		return []condition{{"kind": "abandoned_cart", "within_days": window}}
	}
	var list []condition
	if has(cart) {
		list = append(list, event("cart_add", !has(notAdded)))
	}
	if has(notBought) {
		list = append(list, event("purchase", false))
	} else if has(bought) {
		list = append(list, event("purchase", true))
	}
	return list
}

func (w words) unsupported(periods []string) []string {
	parts := []string{}
	add := func(part string) {
		if runes := []rune(part); len(runes) > MaxUnsupportedLength {
			part = string(runes[:MaxUnsupportedLength])
		}
		if len(parts) < MaxUnsupported && !slices.Contains(parts, part) {
			parts = append(parts, part)
		}
	}
	for _, part := range periods {
		add(part)
	}
	for _, pattern := range inexpressible {
		for _, part := range w.find(pattern) {
			add(part)
		}
	}
	for _, part := range w.find(place) {
		if !cities.MatchString(read(part).folded) {
			add(part)
		}
	}
	return parts
}

// channels returns the ones the brief names, or all if it names none.
func (w words) channels() []channel.Channel {
	named := [2]bool{sms.MatchString(w.folded), email.MatchString(w.folded)}
	if match := only.FindStringSubmatch(w.folded); match != nil {
		named = [2]bool{match[1] != "", match[1] == ""}
	}
	switch named {
	case [2]bool{true, false}:
		return []channel.Channel{channel.SMS}
	case [2]bool{false, true}:
		return []channel.Channel{channel.Email}
	}
	return channel.All
}

// offer is the discount as the brief gives it, or empty if there is none or it
// isn't clear which one.
func (w words) offer() string {
	found := percentage.FindAllStringSubmatch(w.folded, -1)
	if len(found) != 1 || !strings.Contains(w.folded, "indirim") {
		return ""
	}
	number, limit := found[0][1], found[0][2]
	if n, _ := strconv.Atoi(number); n < 1 || n > 100 || limit == "" && strings.Contains(w.folded, " varan ") {
		return ""
	}
	return "%" + number + limit + " indirim"
}
