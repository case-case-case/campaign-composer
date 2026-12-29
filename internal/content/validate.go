package content

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"campaigncomposer/internal/channel"
)

// The limits, in Unicode code points.
const (
	MaxSMSBody      = 160
	MaxEmailSubject = 80
	MaxEmailBody    = 5000
	MaxBrief        = 2000
)

// Problem is one reason why text may not be sent. Message is shown to the
// marketer and can name a customer, so it must never reach a log or the LLM;
// Length and Limit say the same without customer data.
type Problem struct {
	Field   string `json:"field"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Length  int    `json:"length,omitempty"`
	Limit   int    `json:"limit,omitempty"`
}

// variable is anything written the way a variable is, known or not.
var variable = regexp.MustCompile(`\{\{[\p{L}\p{M}\p{N}_-]+\}\}`)

// field is one text of a draft and the rules it follows.
type field struct {
	name    string
	channel channel.Channel
	text    string
	limit   int
	oneLine bool
	empty   string // what to say when it is blank
}

// Validate checks the fields of the enabled channels, after personalisation.
// longest holds, by field, the values that make that field longest; a field
// without them is checked with the fallback name.
func Validate(d Draft, channels []channel.Channel, longest map[string]Values) []Problem {
	var problems []Problem
	for _, f := range fields(d, channels) {
		problems = append(problems, f.check(longest[f.name])...)
	}
	return problems
}

// fields lists the fields of the enabled channels, always in the same order.
func fields(d Draft, channels []channel.Channel) []field {
	all := []field{
		{name: "sms_body", channel: channel.SMS, text: d.SMSBody, limit: MaxSMSBody,
			empty: "SMS metni boş. Bir metin yazın ya da SMS kanalını kapatın."},
		{name: "email_subject", channel: channel.Email, text: d.EmailSubject, limit: MaxEmailSubject, oneLine: true,
			empty: "E-posta konusu boş. Bir konu yazın ya da e-posta kanalını kapatın."},
		{name: "email_body", channel: channel.Email, text: d.EmailBody, limit: MaxEmailBody,
			empty: "E-posta metni boş. Bir metin yazın ya da e-posta kanalını kapatın."},
	}
	return slices.DeleteFunc(all, func(f field) bool { return !slices.Contains(channels, f.channel) })
}

func (f field) check(v Values) []Problem {
	var problems []Problem
	add := func(code, message string) {
		problems = append(problems, Problem{Field: f.name, Code: code, Message: message})
	}
	if strings.TrimSpace(f.text) == "" {
		add("empty", f.empty)
		return problems
	}
	if n := utf8.RuneCountInString(Render(f.text, v)); n > f.limit {
		add("too_long", tooLong(f.text, v, n, f.limit))
		problems[0].Length, problems[0].Limit = n, f.limit
	}
	if f.oneLine && strings.ContainsAny(f.text, "\n\r\u2028\u2029") {
		add("line_break", "E-posta konusunda satır sonu olamaz. Konuyu tek satıra yazın.")
	}

	var unknown []string
	// What is left after the variables must have no double braces. A space takes
	// their place, so that the braces around one don't join up.
	rest := variable.ReplaceAllStringFunc(f.text, func(name string) string {
		if name != firstNameVar && name != cityVar && !slices.Contains(unknown, name) {
			unknown = append(unknown, name)
		}
		return " "
	})
	for _, name := range unknown {
		add("unknown_variable", fmt.Sprintf("“%s” diye bir alan yok. Yalnızca %s ve %s kullanın.",
			shorten(name, 30), firstNameVar, cityVar))
	}
	if strings.Contains(rest, "{{") || strings.Contains(rest, "}}") {
		add("broken_variable", fmt.Sprintf("Eksik ya da hatalı yazılmış bir {{ }} var. "+
			"Alanı %s ya da %s biçiminde yazın, ya da parantezleri silin.", firstNameVar, cityVar))
	}
	return problems
}

// tooLong names the case that is too long, so that the marketer can see why a
// short template breaks the limit.
func tooLong(text string, v Values, length, limit int) string {
	switch name := clean(v.FirstName); {
	case !HasVariables(text):
		return fmt.Sprintf("%d karakter, en fazla %d olabilir.", length, limit)
	case name == "":
		return fmt.Sprintf("Adı kayıtlı olmayan kişiler için %d karakter oluyor, en fazla %d olabilir.", length, limit)
	default:
		return fmt.Sprintf("“%s” adı için %d karakter oluyor, en fazla %d olabilir.", name, length, limit)
	}
}

// shorten cuts s to n code points and marks the cut.
func shorten(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
