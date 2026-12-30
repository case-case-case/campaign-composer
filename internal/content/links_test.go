package content_test

import (
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"campaigncomposer/internal/content"
)

func foreign(brief, text string) []string {
	return content.ForeignURLs(brief, content.Draft{SMSBody: text}, smsOnly)
}

// A symbol, an emoji or an invisible character doesn't hide a link.
func TestURLNextToSymbols(t *testing.T) {
	for _, tt := range []struct{ text, want string }{
		{"evil.com🎉", "evil.com"},
		{"evil.com👉 tıkla", "evil.com"},
		{"evil.com❤️", "evil.com"},
		{"evil.com✅", "evil.com"},
		{"evil.com®", "evil.com"},
		{"evil.com™", "evil.com"},
		{"evil.com℠", "evil.com"},
		{"evil.com²", "evil.com²"},
		{"bit.ly🎉", "bit.ly"},
		{"🎁evil.com🎁", "evil.com"},
		{"evil.com\u200b", "evil.com"},
		{"evil.com\ufeff", "evil.com"},
		{"evil.com\u200e", "evil.com"},
		{"evil.com\u00ad", "evil.com"},
		{"evil.com\u200bhemen 🎉", "evil.com"},
		{"evil.com👍🏽", "evil.com"},
		{"evil.com👍🏽tıkla", "evil.com👍🏽tıkla"},
		{"👍🏽ali@ornek.com👍🏽", ""},
		{"evil.com{{city}}", "evil.com{{city}}"},
		{"www\u200b.evil.ninja", "www\u200b.evil.ninja"},
		{"ht\u200btps://evil.fr", "ht\u200btps://evil.fr"},
		{"evil.com🎉tıkla", "evil.com🎉tıkla"},
		{"ⓔⓥⓘⓛ.com", "ⓔⓥⓘⓛ.com"},
	} {
		var want []string
		if tt.want != "" {
			want = []string{tt.want}
		}
		if got := foreign("", tt.text); !slices.Equal(got, want) {
			t.Errorf("%q: got %q, want %q", tt.text, got, want)
		}
	}
	if got := foreign("evil.com", "evil.com🎉 evil\u200b.com®"); got != nil {
		t.Errorf("the brief's own address: got %q", got)
	}
}

func TestURLEndings(t *testing.T) {
	for _, text := range []string{
		"evil.nl", "evil.it", "evil.es", "evil.cloud", "goo.gl", "is.gd", "evil.ninja", "evil.de", "evil.biz",
		"evil.ck", "evil.рф", "evil.РФ", "evil.भारत", "evil.xn--p1ai",
		// Turkish words count with a path, a port, a query, a scheme or "www.".
		"evil.az/x", "evil.ne:8080", "evil.ve?x=1", "https://evil.su", "www.evil.ki", "evil.com.Ne",
		"evil.no/x", "https://evil.no", "evil.no:8080", "evil.no:80/giris", "evil.no:80/a.html", "evil.ltd/x", "www.evil.lu",
		"evil.si", "evil.ci", "evil.cu", "evil.tl", "a1.si", "1.a.tl", "2.si/x",
		"evil.ninja:8080/x", "evil.ninja?x=1", "10.0.0.1?x=1",
		"Adres.10.0.0.1:8080", "Adres.10.0.0.1/x", "evil.{{city}}/x", "evil.com{{city}}-x",
	} {
		if got := foreign("", text); !slices.Equal(got, []string{text}) {
			t.Errorf("%q: got %q, want it as a link", text, got)
		}
	}
	if got, want := foreign("", "evil.рф'de"), []string{"evil.рф"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// A customer's stored name must not put a link into a message.
func TestRenderNameWithLink(t *testing.T) {
	for _, name := range []string{"evil.com/x", "evil.com", "https://evil.fr", "Ali www.evil.fr", "evil。com", "evil．com", "10.0.0.1:80",
		// A name has no missing spaces, so a Turkish word is no excuse here.
		"evil.az", "evil.kim", "evil.su", "EVIL.AZ", "Ali evil.su", "evil.no", "evil.ltd", "360.si", "evil.az\u200bAli"} {
		if got := content.Render("{{first_name}}", content.Values{FirstName: name}); got != "Değerli Müşterimiz" {
			t.Errorf("%q is rendered as %q", name, got)
		}
	}
	for _, name := range []string{"M.Ali", "Ayşe Nur.", "Ali: Can", "Mehmet.Can"} {
		if got := content.Render("{{first_name}}", content.Values{FirstName: name}); got != name {
			t.Errorf("%q is rendered as %q", name, got)
		}
	}
	// The message describes the text that was measured.
	d := content.Draft{SMSBody: strings.Repeat("a", 150) + "{{first_name}}"}
	got := content.Validate(d, smsOnly, map[string]content.Values{"sms_body": {FirstName: "evil.com"}})
	if len(got) != 1 || strings.Contains(got[0].Message, "evil") || got[0].Length != 168 {
		t.Errorf("got %+v, want the fallback name", got)
	}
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
		// An invisible character can also stand between a link and the next word.
		{"", "evil.com\u200bhemen", []string{"evil.com"}},
		{"", "Bak:evil.com\u2060hemen,gelin", []string{"evil.com"}},
		{"ornek.com", "evil.com\u200bhemen,ornek.com", []string{"evil.com"}},
		{"", "evil.com\u200bhemen evil.fr evil.de\u00adhemen", []string{"evil.com", "evil.fr", "evil.de"}},
		{"", "10.0.0.1:80\u200b80/x", []string{"10.0.0.1:80\u200b80/x"}},
		{"", "https://evil.fr/a\u200bb.com", []string{"https://evil.fr/a\u200bb.com"}},
		{"https://x.co/ab.com", "https://x.co/a\u200bb.com", nil},
		{"", "ali@ornek.com\u200bhemen", nil},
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
		"24.00/kişi", "199.90TL/ay", "1.299TL/ay", "2.5kg/ay", "01.01.2027/31.01.2027", "9.30/10.30", "No.5/3",
		"Cad.No.12/A", "Sürüm 10.0.0.1: yeni", "Sürüm 10.0.0.1:yeni", "Merhaba.Ne zaman", "Merhaba.Ne?Evet", "Cad.No.12",
		"Gel.Al", "Bak.At", "Az.Az", "Gör.Et", "Bu.İl", "Şu.Ki", "Ben.Kim", "Ne.Su", "Sen.Ve", "O.Ye",
		"evil.{{city}}", "📧ali@ornek.com🎉", "2.5µg.",
		"Cad.No:12", "Sk.No:5/3", "Sk.No:5/A", "Sk.No:5/3, Kadıköy", "Sk.No:12-14.", "(Cad.No:12)", "CAD.NO:12", "Tel.No",
		"Tel.No:0212 555 00 00", "5 No.lu mağaza", "5 No.LU mağaza", "San.Tic.Ltd.Şti.", "2.si", "2.ci", "3.cü", "3.cu", "6.sı", "10.cu",
		"1.500.TL", "1.500.tl'ye", "2.Sİ", "1.500.TL.Hemen",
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
	// What directly follows the link. Some need no space before the next word.
	suffixes := []string{"", "🎉", "®", "™", "\u200b", ",", "!", "'a"}
	for _, link := range links {
		for i := range text + " " {
			// Digits glued to an IP address make it another name.
			befores := []string{"", " "}
			if strings.HasPrefix(link, "10.") && i > 0 {
				befores = []string{" "}
			}
			for _, before := range befores {
				for _, suffix := range suffixes {
					afters := []string{" "}
					if suffix == "🎉" || suffix == "®" || suffix == "™" {
						afters = []string{" ", ""}
					}
					for _, after := range afters {
						full := text[:i] + before + link + suffix + after + text[i:]
						got := foreign("", full)
						if !slices.ContainsFunc(got, func(u string) bool { return strings.Contains(u, link) }) {
							t.Fatalf("%q: got %q, want %q in it", full, got, link)
						}
					}
				}
			}
		}
	}
}

// cpuTime is the processor time that this process has used. Unlike the clock, it
// doesn't count the time that it waits for a busy machine.
func cpuTime(t *testing.T) time.Duration {
	t.Helper()
	var used syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &used); err != nil {
		t.Fatal(err)
	}
	return time.Duration(used.Utime.Nano() + used.Stime.Nano())
}

// A linear search takes twice as long for twice the text, a quadratic one four
// times: 4 against 16 for the two doublings here. The best of a few runs counts,
// because other work can only make a run slower.
func TestLongInput(t *testing.T) {
	for _, piece := range []string{"a.b%", "a.", "https://", "x.com)", ")", "'@", "{{", "{{a}}.", "a@b.", "。", "é", "a ", "a.b?", "a.ne:", "1.", "a.com🎉",
		"\u200b", "a.com{{a}}", "a。", "™", "a.no:1,", "a.com\u200b", "a.com\u200bb ", "1.si"} {
		took := func(length int) time.Duration {
			text := strings.Repeat(piece, length/len([]rune(piece)))
			start := cpuTime(t)
			foreign(text, text)
			content.Validate(content.Draft{SMSBody: text}, smsOnly, nil)
			return cpuTime(t) - start
		}
		short, long := took(25_000), took(100_000)
		for range 2 {
			short, long = min(short, took(25_000)), min(long, took(100_000))
		}
		if long > 9*short || long > 30*time.Second {
			t.Errorf("%q repeated took %v, and four times as much of it %v", piece, short, long)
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
