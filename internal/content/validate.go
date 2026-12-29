package content

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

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

// maxUnknown is how many unknown variables of one field are reported.
const maxUnknown = 5

// Validate checks the fields of the enabled channels, after personalisation.
// The text must have been through Normalize, and be sent as it is here:
// otherwise the lengths are wrong and control characters get through.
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
	rendered := Render(f.text, v)
	if IsBlank(rendered) {
		add("empty", f.empty)
		return problems
	}
	if n := utf8.RuneCountInString(rendered); n > f.limit {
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
		if name != firstNameVar && name != cityVar && len(unknown) < maxUnknown && !slices.Contains(unknown, name) {
			unknown = append(unknown, name)
		}
		return " "
	})
	// Full-width braces look the same, and a variable with single braces would
	// be sent as written.
	rest = norm.NFKC.String(rest)
	for _, name := range unknown {
		add("unknown_variable", fmt.Sprintf("“%s” diye bir alan yok. Yalnızca %s ve %s kullanın.",
			shorten(name, 30), firstNameVar, cityVar))
	}
	broken := []string{"{{", "}}", firstNameVar[1 : len(firstNameVar)-1], cityVar[1 : len(cityVar)-1]}
	if slices.ContainsFunc(broken, func(s string) bool { return strings.Contains(rest, s) }) {
		add("broken_variable", fmt.Sprintf("Eksik ya da hatalı yazılmış bir {{ }} var. "+
			"Alanı %s ya da %s biçiminde yazın, ya da parantezleri silin.", firstNameVar, cityVar))
	}
	return problems
}

// IsBlank reports whether nothing of the text shows on a screen.
func IsBlank(text string) bool { return !strings.ContainsFunc(text, visible) }

// visible reports whether r shows on a screen.
func visible(r rune) bool {
	// U+2800 is the empty Braille pattern.
	return !unicode.IsSpace(r) && !unicode.IsControl(r) && r != '\u2800' && !invisible(r)
}

// invisible reports whether r takes no place on a screen.
func invisible(r rune) bool {
	return unicode.In(r, unicode.Cf, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector)
}

// tooLong names the case that is too long, so that the marketer can see why a
// short template breaks the limit.
func tooLong(text string, v Values, length, limit int) string {
	subject, unnamed, value := "adı", "Adı", firstName(v)
	switch {
	case !HasVariables(text):
		return fmt.Sprintf("%d karakter, en fazla %d olabilir.", length, limit)
	case !strings.Contains(text, firstNameVar):
		subject, unnamed, value = "şehri", "Şehri", v.City
	}
	who := unnamed + " kayıtlı olmayan kişiler"
	if value = clean(value); value != "" {
		who = "“" + value + "” " + subject
	}
	return fmt.Sprintf("%s için %d karakter oluyor, en fazla %d olabilir.", who, length, limit)
}

// shorten cuts s to n code points and marks the cut.
func shorten(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
