package content_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"campaigncomposer/internal/content"
)

func foreign(brief, text string) []string {
	return content.ForeignURLs(brief, content.Draft{SMSBody: text}, smsOnly)
}

// Links that the text around them, or the way they are written, could hide.
func TestHiddenURLs(t *testing.T) {
	tests := []struct {
		brief, text string
		want        []string
	}{
		// Text touches the link on the left.
		{"", "Kaçırmayın.https://evil.fr", []string{"https://evil.fr"}},
		{"", "1.https://evil.fr 2.https://evil.ru", []string{"https://evil.fr", "https://evil.ru"}},
		{"", "a@https://evil.fr", []string{"https://evil.fr"}},
		{"", "Kaçırmayın.www.evil.fr", []string{"www.evil.fr"}},
		{"", "evil.com.https://x.co", []string{"evil.com.https://x.co"}},
		// The brief's address is only the user part.
		{"https://x.co", "https://x.co'@evil.fr", []string{"https://x.co'@evil.fr"}},
		{"https://x.co", "https://x.co'a@evil.com/giris", []string{"https://x.co'a@evil.com/giris"}},
		{"https://x.co", `https://x.co"@evil.fr`, []string{`https://x.co"@evil.fr`}},
		{"https://x.co", "https://x.co“@evil.fr", []string{"https://x.co“@evil.fr"}},
		{"https://x.co", "x.co'@evil.fr", []string{"x.co'@evil.fr"}},
		// What follows a bare domain.
		{"", "evil.com- hemen gelin", []string{"evil.com"}},
		{"", "evil.com-hemen", []string{"evil.com-hemen"}},
		{"", "evil.com_ hemen", []string{"evil.com"}},
		{"", "Adres evil.com.Hemen gelin", []string{"evil.com.Hemen"}},
		{"ornek.com", "ornek.com.evil.fr", []string{"ornek.com.evil.fr"}},
		// The email shape.
		{"", "evil.com@magaza", []string{"evil.com@magaza"}},
		{"", "www.evil.com@magaza", []string{"www.evil.com@magaza"}},
		{"", "a@evil.com/giris", []string{"evil.com/giris"}},
		{"", "ali@ornek.com'a yazın, 'veli@ornek.com' (info@ornek.com) [a@b.com].", nil},
		{"x.co", "→x.co €x.co", nil},
		// Endings that aren't only letters, and the longer list.
		{"", "evil.xn--p1ai/x evil.भारत/x", []string{"evil.xn--p1ai/x", "evil.भारत/x"}},
		{"", "evil.xn--p1ai", []string{"evil.xn--p1ai"}},
		{"", "evil.click kampanya.top evil.club evil.live evil.ru evil.tv evil.ist shop.istanbul",
			[]string{"evil.click", "kampanya.top", "evil.club", "evil.live", "evil.ru", "evil.tv", "evil.ist", "shop.istanbul"}},
		// Look-alikes, returned as written.
		{"", "evil。com evil．com/x ｅｖｉｌ.ｃｏｍ/y evil｡net", []string{"evil。com", "evil．com/x", "ｅｖｉｌ.ｃｏｍ/y", "evil｡net"}},
		{"evil.com", "ｅｖｉｌ.ｃｏｍ", nil},
		{"", "evil\u200b.com", []string{"evil\u200b.com"}},
		// Ports, quotes and brackets.
		{"ornek.com/x", "ornek.com:8080/x", []string{"ornek.com:8080/x"}},
		{"x.co/a", "x.co/a‘dan", nil},
		{"x.co/a", "[x.co/a] {x.co/a} <x.co/a>", nil},
		// Variables and IP addresses.
		{"", "{{city}}.com https://{{city}}.evil.com", []string{"{{city}}.com", "https://{{city}}.evil.com"}},
		{"{{city}}.com", "{{city}}.com", []string{"{{city}}.com"}},
		{"x.co/{{city}}", "x.co/{{city}}", nil},
		{"", "10.0.0.1/x 10.0.0.2:8080", []string{"10.0.0.1/x", "10.0.0.2:8080"}},
	}
	for _, tt := range tests {
		if got := foreign(tt.brief, tt.text); !slices.Equal(got, tt.want) {
			t.Errorf("%q: got %q, want %q", tt.text, got, tt.want)
		}
	}
}

func TestOrdinaryText(t *testing.T) {
	for _, text := range []string{
		"24.00", "24.00'a kadar", "%30'a varan", "vb.", "vb./vs.", "Dr.Ali", "1.500,50 TL/adet",
		"10.30-18.00", "7/24", "Sürüm 10.0.0.1", "Saat: 9.30:da", "https:// ve www. yazmayın",
		"Merhaba {{first_name}}.Bugün {{city}}'de indirim!",
	} {
		if got := foreign("", text); got != nil {
			t.Errorf("%q: got %q, want no links", text, got)
		}
	}
}

// A foreign link is reported wherever it is put.
func TestURLAnywhere(t *testing.T) {
	const text = `Merhaba {{first_name}}, %30'a varan “indirim” (24.00'a kadar) vb. 7/24.`
	links := []string{"https://evil.fr", "www.evil.fr", "evil.com", "evil.com/a", "evil.click", "10.0.0.1/x"}
	for _, link := range links {
		for i := range text + " " {
			for _, before := range []string{"", " "} {
				full := text[:i] + before + link + " " + text[i:]
				got := foreign("", full)
				// Digits glued to an IP address make it another name.
				if strings.HasPrefix(link, "10.") && before == "" && i > 0 {
					continue
				}
				if !slices.ContainsFunc(got, func(u string) bool { return strings.Contains(u, link) }) {
					t.Fatalf("%q: got %q, want %q in it", full, got, link)
				}
			}
		}
	}
}

func TestLongInput(t *testing.T) {
	for _, piece := range []string{"a.b%", "a.", "https://", "x.com)", ")", "'@", "{{", "{{a}}.", "a@b.", "。", "é", "a "} {
		text := strings.Repeat(piece, 100_000/len([]rune(piece)))
		start := time.Now()
		foreign(text, text)
		content.Validate(content.Draft{SMSBody: text}, smsOnly, nil)
		// Generous: the tests run with the race detector, and a quadratic search takes minutes.
		if took := time.Since(start); took > 3*time.Second {
			t.Errorf("%q repeated took %v", piece, took)
		}
	}
}

func TestSingleBraces(t *testing.T) {
	for _, text := range []string{"{first_name}", "Selam {city}!", "｛｛first_name｝｝", "｛｛city｝｝", "｛city｝"} {
		got := codes(content.Validate(content.Draft{SMSBody: text}, smsOnly, nil))
		if want := []string{"sms_body broken_variable"}; !slices.Equal(got, want) {
			t.Errorf("%q: got %v, want %v", text, got, want)
		}
	}
}

func TestInvisibleText(t *testing.T) {
	for _, text := range []string{"\u200b", "\ufeff", "\u2060", "\u3164", "\x00", "\u2800 \ufe0f", "{{city}}", " {{city}}\u200b"} {
		got := codes(content.Validate(content.Draft{SMSBody: text}, smsOnly, map[string]content.Values{"sms_body": {City: " "}}))
		if want := []string{"sms_body empty"}; !slices.Equal(got, want) {
			t.Errorf("%q: got %v, want %v", text, got, want)
		}
	}
}

func TestNormalizeControls(t *testing.T) {
	got := content.Normalize("\x00a\r\nb\rc\v\f\u0085\x1bd\te\n")
	if want := "a\nb\ncd\te"; got != want {
		t.Errorf("Normalize = %q, want %q", got, want)
	}
}

func TestUnknownVariablesAreCapped(t *testing.T) {
	got := content.Validate(content.Draft{SMSBody: "{{a}}{{b}}{{c}}{{d}}{{e}}{{f}}{{g}}"}, smsOnly, nil)
	if len(got) != 5 || !strings.Contains(got[4].Message, "{{e}}") {
		t.Errorf("got %+v, want the first five", got)
	}
}

func TestTooLongNamesTheCity(t *testing.T) {
	long := strings.Repeat("a", 155) + "{{city}}"
	for values, want := range map[content.Values]string{
		{FirstName: "Ali", City: "Kahramanmaraş"}: "“Kahramanmaraş” şehri için 168 karakter oluyor, en fazla 160 olabilir.",
	} {
		got := content.Validate(content.Draft{SMSBody: long}, smsOnly, map[string]content.Values{"sms_body": values})
		if len(got) != 1 || got[0].Message != want {
			t.Errorf("got %+v, want message %q", got, want)
		}
	}
	got := content.Validate(content.Draft{SMSBody: long + strings.Repeat("a", 6)}, smsOnly, nil)
	if want := "Şehri kayıtlı olmayan kişiler için 161 karakter oluyor, en fazla 160 olabilir."; len(got) != 1 || got[0].Message != want {
		t.Errorf("got %+v, want message %q", got, want)
	}
}
