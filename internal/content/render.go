// Package content decides whether message text may be sent: it fills in the
// variables, checks the result and finds links that the brief didn't ask for.
package content

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

const (
	firstNameVar = "{{first_name}}"
	cityVar      = "{{city}}"

	// fallbackName is used for a person whose first name we don't have.
	fallbackName = "Değerli Müşterimiz"
)

// Draft is the text of a campaign's messages.
type Draft struct {
	SMSBody      string `json:"sms_body"`
	EmailSubject string `json:"email_subject"`
	EmailBody    string `json:"email_body"`
}

// Values is what the variables stand for, for one person.
type Values struct {
	FirstName, City string
}

// Normalize is for text as it arrives, so that a letter typed as two code
// points counts, and is sent, as one, and so that line breaks are all "\n". It
// drops other control characters but tab: PostgreSQL can't even store NUL.
func Normalize(s string) string {
	s = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(s)
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(norm.NFC.String(s))
}

// Render returns exactly what is sent to a person. It replaces in a single
// pass, so a value that looks like a variable stays as it is.
func Render(text string, v Values) string {
	name := firstName(v)
	if name == "" {
		name = fallbackName
	}
	return strings.NewReplacer(firstNameVar, name, cityVar, clean(v.City)).Replace(text)
}

// firstName is the name that goes into a message. A stored name that holds a
// link counts as none: nobody would be asked to confirm that link.
func firstName(v Values) string {
	name := clean(v.FirstName)
	// Only a name with a dot or a colon can hold one, look-alikes included.
	if strings.ContainsAny(norm.NFKC.String(name), ".:。") && len(links(name, true)) > 0 {
		return ""
	}
	return name
}

// HasVariables reports whether the text differs from person to person.
func HasVariables(text string) bool {
	return strings.Contains(text, firstNameVar) || strings.Contains(text, cityVar)
}

// HasOwnText reports whether something of the text shows on a screen, whatever
// its variables stand for.
func HasOwnText(text string) bool {
	return !IsBlank(strings.NewReplacer(firstNameVar, "", cityVar, "").Replace(text))
}

// clean puts a value on one line, so that a name can't break an email subject.
func clean(value string) string {
	return strings.Join(strings.FieldsFunc(value, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}), " ")
}
