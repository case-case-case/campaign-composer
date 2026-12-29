package content_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/content"
)

var (
	smsOnly   = []channel.Channel{channel.SMS}
	emailOnly = []channel.Channel{channel.Email}
)

// valid is a draft with nothing wrong in it, for tests that change one field.
func valid() content.Draft {
	return content.Draft{SMSBody: "Merhaba", EmailSubject: "Konu", EmailBody: "Metin"}
}

// codes lists the problems as "field code".
func codes(problems []content.Problem) []string {
	var got []string
	for _, p := range problems {
		got = append(got, p.Field+" "+p.Code)
	}
	return got
}

func TestRender(t *testing.T) {
	tests := []struct {
		name, text string
		values     content.Values
		want       string
	}{
		{"both", "{{first_name}} - {{city}}", content.Values{FirstName: "Ali", City: "İzmir"}, "Ali - İzmir"},
		{"repeated", "{{city}}{{city}}", content.Values{City: "Van"}, "VanVan"},
		{"empty name", "Merhaba {{first_name}}", content.Values{}, "Merhaba Değerli Müşterimiz"},
		{"blank name", "Merhaba {{first_name}}", content.Values{FirstName: " \t\u00a0"}, "Merhaba Değerli Müşterimiz"},
		{"name that is a variable", "Merhaba {{first_name}}", content.Values{FirstName: "{{city}}", City: "Van"}, "Merhaba {{city}}"},
		{"line breaks in a value", "Merhaba {{first_name}}, {{city}}!",
			content.Values{FirstName: "\r\nAli\n\nCan\u2028", City: " Van\x00\x07Merkez "}, "Merhaba Ali Can, Van Merkez!"},
		{"text is kept as it is", " a\n\n{{isim}}  ", content.Values{}, " a\n\n{{isim}}  "},
	}
	for _, tt := range tests {
		if got := content.Render(tt.text, tt.values); got != tt.want {
			t.Errorf("%s: Render(%q) = %q, want %q", tt.name, tt.text, got, tt.want)
		}
	}
}

func TestNormalize(t *testing.T) {
	if got, want := content.Normalize(" \n s\u0327a \t"), "şa"; got != want {
		t.Errorf("Normalize = %q, want %q", got, want)
	}
}

func TestLength(t *testing.T) {
	const name = "Abdurrahman"
	values := content.Values{FirstName: name}
	for _, f := range []struct {
		field    string
		limit    int
		channels []channel.Channel
		set      func(*content.Draft, string)
	}{
		{"sms_body", content.MaxSMSBody, smsOnly, func(d *content.Draft, s string) { d.SMSBody = s }},
		{"email_subject", content.MaxEmailSubject, emailOnly, func(d *content.Draft, s string) { d.EmailSubject = s }},
		{"email_body", content.MaxEmailBody, emailOnly, func(d *content.Draft, s string) { d.EmailBody = s }},
	} {
		longest := map[string]content.Values{f.field: values}
		d := valid()
		// ğ is two bytes, so counting bytes would fail here.
		f.set(&d, "{{first_name}}"+strings.Repeat("ğ", f.limit-len(name)))
		if got := content.Validate(d, f.channels, longest); len(got) != 0 {
			t.Errorf("%s at the limit: %v", f.field, got)
		}
		f.set(&d, "{{first_name}}"+strings.Repeat("ğ", f.limit-len(name)+1))
		got := content.Validate(d, f.channels, longest)
		if len(got) != 1 || got[0].Field != f.field || got[0].Code != "too_long" ||
			got[0].Length != f.limit+1 || got[0].Limit != f.limit {
			t.Errorf("%s over the limit: %+v", f.field, got)
		}
	}
	if content.MaxSMSBody != 160 || content.MaxEmailSubject != 80 || content.MaxEmailBody != 5000 || content.MaxBrief != 2000 {
		t.Error("a limit differs from the design")
	}
}

func TestTooLongMessage(t *testing.T) {
	long := strings.Repeat("a", 160)
	tests := []struct {
		name, text string
		values     content.Values
		want       string
	}{
		{"first name", long[:146] + "{{first_name}}", content.Values{FirstName: "Abdurrahman\nCan Abdurrahman"},
			"“Abdurrahman Can Abdurrahman” adı için 173 karakter oluyor, en fazla 160 olabilir."},
		{"no first name", long[:150] + "{{first_name}}", content.Values{},
			"Adı kayıtlı olmayan kişiler için 168 karakter oluyor, en fazla 160 olabilir."},
		{"no variables", long + "a", content.Values{FirstName: "Ali"}, "161 karakter, en fazla 160 olabilir."},
	}
	for _, tt := range tests {
		got := content.Validate(content.Draft{SMSBody: tt.text}, smsOnly, map[string]content.Values{"sms_body": tt.values})
		if len(got) != 1 || got[0].Message != tt.want {
			t.Errorf("%s: got %+v, want message %q", tt.name, got, tt.want)
		}
	}
}

func TestProblemJSON(t *testing.T) {
	got, err := json.Marshal([]content.Problem{
		{Field: "sms_body", Code: "too_long", Message: "m", Length: 161, Limit: 160},
		{Field: "sms_body", Code: "empty", Message: "m"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"field":"sms_body","code":"too_long","message":"m","length":161,"limit":160},` +
		`{"field":"sms_body","code":"empty","message":"m"}]`
	if string(got) != want {
		t.Errorf("JSON = %s, want %s", got, want)
	}
}

func TestVariables(t *testing.T) {
	unknown, broken := "sms_body unknown_variable", "sms_body broken_variable"
	tests := []struct {
		text string
		want []string
	}{
		{"{{first_name}} {{city}}", nil},
		{"a { b } c }{", nil},
		{"{{{first_name}}}", nil}, // one brace on each side of a variable
		{"{{{city}}{", nil},       // the two single braces stay apart
		{"{{isim}}", []string{unknown}},
		{"{{First_Name}}", []string{unknown}},
		{"{{şehir-2}}", []string{unknown}},
		{"{{isim}} {{isim}} {{ad}}", []string{unknown, unknown}},
		{"{{ first_name }}", []string{broken}},
		{"{{first_name}", []string{broken}},
		{"first_name}}", []string{broken}},
		{"{{}}", []string{broken}},
		{"{{ a }} {{ b }}", []string{broken}},
		{"{{isim}} {{", []string{unknown, broken}},
	}
	for _, tt := range tests {
		got := codes(content.Validate(content.Draft{SMSBody: tt.text}, smsOnly, nil))
		if !slices.Equal(got, tt.want) {
			t.Errorf("%q: got %v, want %v", tt.text, got, tt.want)
		}
	}

	message := func(text string) string {
		got := content.Validate(content.Draft{SMSBody: text}, smsOnly, nil)
		if len(got) != 1 {
			t.Fatalf("%q: got %v", text, got)
		}
		return got[0].Message
	}
	if m := message("{{First_Name}}"); !strings.Contains(m, "“{{First_Name}}”") {
		t.Errorf("message does not quote the variable: %q", m)
	}
	m := message("{{" + strings.Repeat("ş", 100) + "}}")
	if !strings.Contains(m, "{{şşş") || !strings.Contains(m, "…") || strings.Contains(m, strings.Repeat("ş", 40)) {
		t.Errorf("long variable is not shortened: %q", m)
	}
}

func TestDisabledChannel(t *testing.T) {
	if got := content.Validate(content.Draft{SMSBody: "Merhaba", EmailBody: "{{"}, smsOnly, nil); len(got) != 0 {
		t.Errorf("SMS only: %v", got)
	}
	if got := content.Validate(content.Draft{EmailSubject: "Konu", EmailBody: "Metin"}, emailOnly, nil); len(got) != 0 {
		t.Errorf("email only: %v", got)
	}
}

func TestEveryProblemInOrder(t *testing.T) {
	d := content.Draft{
		SMSBody:      " \n\t",
		EmailSubject: "{{isim}}\n}}" + strings.Repeat("a", 80),
	}
	// The order of the channels doesn't change the order of the problems.
	got := content.Validate(d, []channel.Channel{channel.Email, channel.SMS}, nil)
	want := []string{
		"sms_body empty",
		"email_subject too_long", "email_subject line_break",
		"email_subject unknown_variable", "email_subject broken_variable",
		"email_body empty",
	}
	if !slices.Equal(codes(got), want) {
		t.Errorf("got %v, want %v", codes(got), want)
	}
	for _, p := range got {
		if p.Message == "" {
			t.Errorf("%s %s has no message", p.Field, p.Code)
		}
	}
}

// A field that nobody was found for is checked with the fallback name.
func TestMissingLongest(t *testing.T) {
	d := content.Draft{SMSBody: strings.Repeat("a", 150) + "{{first_name}}"}
	got := content.Validate(d, smsOnly, nil)
	if len(got) != 1 || got[0].Length != 168 {
		t.Errorf("got %+v, want too_long with 168", got)
	}
}

func TestSubjectLineBreak(t *testing.T) {
	for _, br := range []string{"\n", "\r", "\u2028", "\u2029"} {
		d := content.Draft{EmailSubject: "a" + br + "b", EmailBody: "a" + br + "b"}
		got := codes(content.Validate(d, emailOnly, nil))
		if want := []string{"email_subject line_break"}; !slices.Equal(got, want) {
			t.Errorf("%q: got %v, want %v", br, got, want)
		}
	}
}

func TestSMSParts(t *testing.T) {
	r := strings.Repeat
	tests := []struct {
		name, text string
		parts      int
		unicode    bool
	}{
		{"nothing", "", 0, false},
		{"160 basic", r("a", 160), 1, false},
		{"161 basic", r("a", 161), 2, false},
		{"306 basic", r("a", 306), 2, false},
		{"307 basic", r("a", 307), 3, false},
		{"70 other", r("ş", 70), 1, true},
		{"71 other", r("ş", 71), 2, true},
		{"134 other", r("ş", 134), 2, true},
		{"135 other", r("ş", 135), 3, true},
		{"80 two-unit", r("€", 80), 1, false},
		{"81 two-unit", r("€", 81), 2, false},
		// 306 units would fit two parts if a character could be split.
		{"two-unit on a basic boundary", r("a", 152) + "€" + r("a", 152), 3, false},
		{"two-unit before a basic boundary", r("a", 151) + "€" + r("a", 153), 2, false},
		{"emoji on a unicode boundary", r("ş", 66) + "😀" + r("ş", 66), 3, true},
		{"emoji before a unicode boundary", r("ş", 65) + "😀" + r("ş", 67), 2, true},
		{"35 emoji", r("😀", 35), 1, true},
		{"36 emoji", r("😀", 36), 2, true},
	}
	for _, tt := range tests {
		parts, unicode := content.SMSParts(tt.text)
		if parts != tt.parts || unicode != tt.unicode {
			t.Errorf("%s: got %d %v, want %d %v", tt.name, parts, unicode, tt.parts, tt.unicode)
		}
	}
}

func TestSMSAlphabet(t *testing.T) {
	const basic = "@£$¥èéùìòÇ\nØø\rÅåΔ_ΦΓΛΩΠΨΣΘΞÆæßÉ !\"#¤%&'()*+,-./0123456789:;<=>?" +
		"¡ABCDEFGHIJKLMNOPQRSTUVWXYZÄÖÑÜ§¿abcdefghijklmnopqrstuvwxyzäöñüà"
	const twoUnits = "^{}\\[~]|€\f"
	for _, c := range basic + twoUnits {
		if _, unicode := content.SMSParts(string(c)); unicode {
			t.Errorf("%q should be in GSM-7", c)
		}
	}
	for _, c := range "çğĞşŞıİâî’“”…`\t" {
		if _, unicode := content.SMSParts(string(c)); !unicode {
			t.Errorf("%q should not be in GSM-7", c)
		}
	}
	for _, c := range basic {
		if parts, _ := content.SMSParts(strings.Repeat(string(c), 160)); parts != 1 {
			t.Errorf("%q should take one unit", c)
		}
	}
	for _, c := range twoUnits {
		if parts, _ := content.SMSParts(strings.Repeat(string(c), 81)); parts != 2 {
			t.Errorf("%q should take two units", c)
		}
	}
}

func TestForeignURLs(t *testing.T) {
	tests := []struct {
		name, brief, text string
		want              []string
	}{
		{"scheme, www and path", "", "Bak https://x.co/a, www.x.co ya da x.com/indirim.",
			[]string{"https://x.co/a", "www.x.co", "x.com/indirim"}},
		{"ordinary text", "", "%30'a varan indirim 24.00'a kadar vb. ürünlerde. Dr.Ali 1.500,50 TL/adet", nil},
		{"bare domains", "", "ornek.com, ORNEK.COM.TR! bit.ly shop.istanbul",
			[]string{"ornek.com", "ORNEK.COM.TR", "bit.ly"}},
		{"any case", "", "HTTP://X.CO WWW.ornek.fr Https://a.example",
			[]string{"HTTP://X.CO", "WWW.ornek.fr", "Https://a.example"}},
		{"suffix and punctuation", "", "(https://x.co/a'dan) www.y.co’ya \"z.com\"...",
			[]string{"https://x.co/a", "www.y.co", "z.com"}},
		{"parentheses in a path", "", "(x.com/a_(b))", []string{"x.com/a_(b)"}},
		{"query", "", "x.com?a=1", []string{"x.com?a=1"}},
		{"email address", "", "ali.veli@ornek.com, info.co+x@y.org", nil},
		{"address in a query", "", "https://x.co/?e=a@b.com", []string{"https://x.co/?e=a@b.com"}},
		{"user before the host", "https://x.co", "https://x.co@evil.com", []string{"https://x.co@evil.com"}},
		{"in the brief", "Adres: https://x.co/a.", "https://x.co/a http://X.CO/a www.x.co/a/ x.co/a", nil},
		{"one final slash only", "https://x.co", "x.co// x.co/", []string{"x.co//"}},
		{"other host or path", "https://x.co", "https://x.co.evil.com https://x.co/other https://x.co",
			[]string{"https://x.co.evil.com", "https://x.co/other"}},
		{"path is case sensitive", "x.co/Ab?q=1", "x.co/ab?q=1 x.co/Ab?q=2 x.co/Ab?q=1",
			[]string{"x.co/ab?q=1", "x.co/Ab?q=2"}},
		{"once, as first written", "", "www.evil.com https://EVIL.com/ evil.com", []string{"www.evil.com"}},
		{"address in the brief is not a link", "a@x.com", "x.com", []string{"x.com"}},
		{"composed and decomposed", "x.co/ş", "x.co/s\u0327", nil},
		{"dotted capital I is another letter", "site.com", "sİte.com SITE.com", []string{"sİte.com"}},
		{"scheme alone", "", "https:// yazmayın", nil},
	}
	for _, tt := range tests {
		got := content.ForeignURLs(tt.brief, content.Draft{SMSBody: tt.text}, smsOnly)
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestForeignURLsChannels(t *testing.T) {
	d := content.Draft{SMSBody: "a.com", EmailSubject: "b.com", EmailBody: "c.com a.com"}
	for _, tt := range []struct {
		channels []channel.Channel
		want     []string
	}{
		{smsOnly, []string{"a.com"}},
		{emailOnly, []string{"b.com", "c.com", "a.com"}},
		{[]channel.Channel{channel.Email, channel.SMS}, []string{"a.com", "b.com", "c.com"}},
		{nil, nil},
	} {
		if got := content.ForeignURLs("", d, tt.channels); !slices.Equal(got, tt.want) {
			t.Errorf("%v: got %q, want %q", tt.channels, got, tt.want)
		}
	}
}
