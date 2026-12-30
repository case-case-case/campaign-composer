package campaign_test

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"campaigncomposer/internal/audience"
	"campaigncomposer/internal/campaign"
	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/content"
	"campaigncomposer/internal/segment"
)

func TestReviewDraft(t *testing.T) {
	f := setup(t,
		person{name: "Ayşe", accepts: both},
		person{name: "Muhammed Abdurrahman", accepts: []channel.Channel{channel.SMS}},
		person{name: "", accepts: []channel.Channel{channel.Email}},
		person{name: "Refik"},
		person{name: "Zeynep", accepts: both},
	)
	c := f.ready(inCity("İstanbul"), texts, both...)
	r := f.review(c)
	if want := (audience.Counts{Matching: 5, SMS: 3, Email: 3}); r.Counts != want {
		t.Errorf("counts: got %+v, want %+v", r.Counts, want)
	}
	equal(t, "description", r.Description, []string{"Şehir: İstanbul"})
	equal(t, "problems", codes(r.Problems), []string{})
	equal(t, "confirmations", keys(r.Confirmations), []string{})

	// Each sample has exactly the texts that this person will get.
	want := []campaign.Sample{
		{FirstName: "Ayşe", City: "İstanbul", SMSBody: "Merhaba Ayşe, %30 indirim seni bekliyor.",
			EmailSubject: "Ayşe, %30 indirim", EmailBody: "Merhaba Ayşe,\nİstanbul için %30 indirim başladı."},
		{FirstName: "Muhammed Abdurrahman", City: "İstanbul",
			SMSBody: "Merhaba Muhammed Abdurrahman, %30 indirim seni bekliyor."},
		{City: "İstanbul", EmailSubject: "Değerli Müşterimiz, %30 indirim",
			EmailBody: "Merhaba Değerli Müşterimiz,\nİstanbul için %30 indirim başladı."},
	}
	if !slices.Equal(r.Samples, want) {
		t.Errorf("samples: got %+v, want %+v", r.Samples, want)
	}

	// A disabled channel has no text in the samples, no problems and no SMS
	// parts, whatever its text is.
	c, err := f.Update(f.ctx, c.ID, c.Revision, campaign.Edit{
		Channels: &[]channel.Channel{channel.Email}, SMSBody: ptr("Merhaba {{isim}}")})
	if err != nil {
		t.Fatal(err)
	}
	r = f.review(c)
	equal(t, "problems without SMS", codes(r.Problems), []string{})
	if r.Samples[0].SMSBody != "" || r.Samples[0].EmailSubject == "" || r.Samples[0].EmailBody == "" || r.SMSParts != 0 {
		t.Errorf("without SMS: %+v", r)
	}
	if r.Counts.SMS != 3 {
		t.Errorf("SMS count is %d; it should still say how many could be reached", r.Counts.SMS)
	}
}

// The limits hold for the longest person that each text is really sent to.
func TestReviewUsesLongestPerson(t *testing.T) {
	f := setup(t,
		person{name: "Ece", accepts: both},
		person{name: "Abdurrahman", accepts: []channel.Channel{channel.SMS}},
		person{name: "Selahattin Alparslan", accepts: []channel.Channel{channel.Email}},
		person{name: "Muhammed Abdurrahman Can"}, // accepts nothing
	)
	d := content.Draft{
		SMSBody:      "{{first_name}} " + strings.Repeat("a", 156),
		EmailSubject: "{{first_name}} " + strings.Repeat("a", 60),
		EmailBody:    "{{first_name}} " + strings.Repeat("a", 4990),
	}
	r := f.review(f.ready(inCity("İstanbul"), d, both...))
	equal(t, "problems", codes(r.Problems), []string{"sms_body too_long", "email_subject too_long", "email_body too_long"})
	for i, want := range []struct {
		name   string
		length int
	}{{"Abdurrahman", 168}, {"Selahattin Alparslan", 81}, {"Selahattin Alparslan", 5011}} {
		if p := r.Problems[i]; p.Length != want.length || !strings.Contains(p.Message, "“"+want.name+"”") {
			t.Errorf("problem %d is %+v, want %+v", i, p, want)
		}
	}

	// With "ş" one part holds 70 characters. "Abdurrahman" adds 11, the variable
	// itself has 14.
	for ownText, want := range map[int]int{59: 1, 60: 2} {
		d.SMSBody = "{{first_name}}" + strings.Repeat("ş", ownText)
		if r = f.review(f.ready(inCity("İstanbul"), d, both...)); r.SMSParts != want {
			t.Errorf("SMS parts with %d characters and a name: got %d, want %d", ownText, r.SMSParts, want)
		}
	}
}

// The marketer sees how long each text gets, not only that one is too long.
func TestReviewLengths(t *testing.T) {
	f := setup(t,
		person{name: "Ece", accepts: both},
		person{name: "Abdurrahman", accepts: []channel.Channel{channel.SMS}},
		person{name: "Selahattin", accepts: []channel.Channel{channel.Email}},
		person{name: "Muhammed Abdurrahman Can"}, // accepts nothing
	)
	smsOnly := []channel.Channel{channel.SMS}
	c := f.ready(inCity("İstanbul"), content.Draft{}, both...)
	for _, tt := range []struct {
		name     string
		draft    content.Draft
		channels []channel.Channel
		want     map[string]int
	}{
		{"longest person of each channel", content.Draft{SMSBody: "{{first_name}} ş", EmailSubject: "{{first_name}}", EmailBody: "{{city}}, {{first_name}}"}, both,
			map[string]int{"sms_body": 13, "email_subject": 10, "email_body": 20}},
		{"no variables, and no text", content.Draft{SMSBody: "Işık", EmailBody: "Metin"}, both,
			map[string]int{"sms_body": 4, "email_subject": 0, "email_body": 5}},
		{"over the limit", content.Draft{SMSBody: "{{first_name}}" + strings.Repeat("a", 150)}, smsOnly,
			map[string]int{"sms_body": 161}},
		{"channel off", content.Draft{SMSBody: "a", EmailSubject: "b", EmailBody: "c"}, []channel.Channel{channel.Email},
			map[string]int{"email_subject": 1, "email_body": 1}},
	} {
		var err error
		if c, err = f.Update(f.ctx, c.ID, c.Revision, campaign.Edit{Channels: &tt.channels,
			SMSBody: &tt.draft.SMSBody, EmailSubject: &tt.draft.EmailSubject, EmailBody: &tt.draft.EmailBody}); err != nil {
			t.Fatal(err)
		}
		r := f.review(c)
		if !maps.Equal(r.Lengths, tt.want) {
			t.Errorf("%s: got %v, want %v", tt.name, r.Lengths, tt.want)
		}
		for _, p := range r.Problems {
			if p.Code == "too_long" && p.Length != r.Lengths[p.Field] {
				t.Errorf("%s: the problem says %d, the review %d", tt.name, p.Length, r.Lengths[p.Field])
			}
		}
	}

	// Nobody gets the email, so a text with a name has no length that is true.
	f.exec(`DELETE FROM consents WHERE channel = 'email'`)
	c = f.ready(inCity("İstanbul"), content.Draft{SMSBody: "a", EmailSubject: "{{first_name}}", EmailBody: "Metin"}, both...)
	if got, want := f.review(c).Lengths, map[string]int{"sms_body": 1, "email_body": 5}; !maps.Equal(got, want) {
		t.Errorf("channel without people: got %v, want %v", got, want)
	}
}

// The review says before the approval that a text leaves nothing for somebody.
func TestReviewFindsTextsBlankForSome(t *testing.T) {
	f := setup(t, person{name: "Ayşe", accepts: both}, person{name: "\u200b", accepts: both})
	noCity := f.add(person{name: "Efe", accepts: []channel.Channel{channel.Email}})
	f.exec(`UPDATE users SET city = '' WHERE id = $1`, noCity)
	for _, tt := range []struct {
		draft content.Draft
		want  []string
	}{
		// Only Efe has no city, and gets no SMS.
		{content.Draft{SMSBody: "{{city}}", EmailSubject: "{{city}}", EmailBody: " {{city}}\n{{city}}"},
			[]string{"email_subject empty", "email_body empty"}},
		// A name can be there and still show nothing.
		{content.Draft{SMSBody: "{{first_name}}", EmailSubject: "Konu", EmailBody: "Metin"}, []string{"sms_body empty"}},
		// Blank for everyone is one problem, not two.
		{content.Draft{SMSBody: "", EmailSubject: "Konu", EmailBody: "\u200b"}, []string{"sms_body empty", "email_body empty"}},
		// With another problem, both count.
		{content.Draft{SMSBody: "a", EmailSubject: "{{city}}\n{{city}}", EmailBody: "Metin"},
			[]string{"email_subject line_break", "email_subject empty"}},
		{content.Draft{SMSBody: "{{city}}.", EmailSubject: "{{city}}.", EmailBody: "{{city}}."}, []string{}},
	} {
		c := f.ready(segment.Rule{}, tt.draft, both...)
		equal(t, tt.draft.SMSBody, codes(f.review(c).Problems), tt.want)
	}
}

// The longest SMS isn't always the one that takes the most parts: one letter
// outside GSM-7 cuts a part from 160 characters to 70.
func TestSMSPartsOfEveryRecipient(t *testing.T) {
	f := setup(t,
		person{name: "Abdurrahman", accepts: both},                    // 111 characters, 1 part
		person{name: "Işıl", accepts: []channel.Channel{channel.SMS}}, // 104 characters, 2 parts
		person{name: "Ece", accepts: both},                            // 103 characters, 1 part
		person{name: strings.Repeat("ş", 50)},                         // accepts nothing
	)
	d := content.Draft{SMSBody: "{{first_name}}" + strings.Repeat("a", 100), EmailSubject: "Konu", EmailBody: "Metin"}
	c := f.ready(inCity("İstanbul"), d, both...)
	if got := f.review(c).SMSParts; got != 2 {
		t.Errorf("draft: %d parts, want 2", got)
	}
	if _, err := f.Approve(f.ctx, c.ID, c.Revision, nil); err != nil {
		t.Fatal(err)
	}
	c, err := f.Get(f.ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.review(c).SMSParts; got != 2 {
		t.Errorf("approved: %d parts, want 2", got)
	}
}

func TestSamplesAreRecipients(t *testing.T) {
	f := setup(t,
		person{name: "Refik"},
		person{name: "Efe", accepts: []channel.Channel{channel.Email}},
		person{name: "Ali", accepts: []channel.Channel{channel.SMS}},
		person{name: "Ece", accepts: []channel.Channel{channel.SMS}},
		person{name: "Gül", accepts: both},
		person{name: "Can", accepts: both},
	)
	d := content.Draft{SMSBody: "s {{first_name}}", EmailSubject: "k {{first_name}}", EmailBody: "e {{first_name}}"}
	c := f.ready(inCity("İstanbul"), d, both...)
	for _, tt := range []struct {
		channels []channel.Channel
		want     []string // name, SMS, subject and email
	}{
		{both, []string{"Efe||k Efe|e Efe", "Ali|s Ali||", "Ece|s Ece||"}},
		{[]channel.Channel{channel.Email, channel.SMS}, []string{"Efe||k Efe|e Efe", "Ali|s Ali||", "Ece|s Ece||"}},
		{[]channel.Channel{channel.SMS}, []string{"Ali|s Ali||", "Ece|s Ece||", "Gül|s Gül||"}},
		{[]channel.Channel{channel.Email}, []string{"Efe||k Efe|e Efe", "Gül||k Gül|e Gül", "Can||k Can|e Can"}},
	} {
		var err error
		if c, err = f.Update(f.ctx, c.ID, c.Revision, campaign.Edit{Channels: &tt.channels}); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, s := range f.review(c).Samples {
			got = append(got, strings.Join([]string{s.FirstName, s.SMSBody, s.EmailSubject, s.EmailBody}, "|"))
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%v: got %q, want %q", tt.channels, got, tt.want)
		}
	}
}

// Nobody gets the channel, so a problem can't be about a person.
func TestChannelThatReachesNobody(t *testing.T) {
	f := setup(t, person{name: "Ayşe", accepts: []channel.Channel{channel.Email}})
	c := f.ready(inCity("İstanbul"), texts, both...)
	check := func(e campaign.Edit, want ...string) []content.Problem {
		t.Helper()
		var err error
		if c, err = f.Update(f.ctx, c.ID, c.Revision, e); err != nil {
			t.Fatal(err)
		}
		problems := f.review(c).Problems
		if got := codes(problems); !slices.Equal(got, want) {
			t.Errorf("%.40q: got %q, want %q", *e.SMSBody, got, want)
		}
		return problems
	}
	long := strings.Repeat("a", 161)
	check(campaign.Edit{SMSBody: ptr("{{first_name}}" + long[:150])}) // over with the fallback name
	check(campaign.Edit{SMSBody: ptr("{{city}}" + long)})
	check(campaign.Edit{SMSBody: ptr("{{city}}")})
	check(campaign.Edit{SMSBody: ptr(long[:160])})
	if p := check(campaign.Edit{SMSBody: &long}, "sms_body too_long"); p[0].Message != "161 karakter, en fazla 160 olabilir." {
		t.Errorf("message is %q", p[0].Message)
	}
	check(campaign.Edit{SMSBody: ptr("")}, "sms_body empty")
	check(campaign.Edit{SMSBody: ptr("\u200b")}, "sms_body empty")
	check(campaign.Edit{SMSBody: ptr("{{city}} {{isim}} {{")}, "sms_body unknown_variable", "sms_body broken_variable")
	// The channel with people is still checked with them.
	check(campaign.Edit{SMSBody: ptr("{{first_name}}" + long[:150]), EmailSubject: ptr("{{first_name}}" + long[:77])},
		"email_subject too_long")

	// The other way round: nobody accepts email.
	f.exec(`UPDATE consents SET channel = 'sms'`)
	check(campaign.Edit{SMSBody: ptr("Merhaba"), EmailSubject: ptr("{{first_name}}\n" + long[:75]), EmailBody: ptr("{{city}}")},
		"email_subject line_break")
	check(campaign.Edit{SMSBody: ptr("{{first_name}}" + long[:157]), EmailSubject: ptr("Konu")}, "sms_body too_long")
}

// Half of all users is enough for the question, one person less isn't.
func TestHalfOfAllUsers(t *testing.T) {
	f := setup(t)
	for range bystanders - 1 {
		f.add(person{name: "Efe", city: "Ankara"})
	}
	f.add(person{name: "Ayşe", city: "Ankara", accepts: both})
	c := f.ready(inCity("Ankara"), texts, both...)

	r := f.review(c)
	equal(t, "exactly half", keys(r.Confirmations), []string{"targets_everyone"})
	if m := r.Confirmations[0].Message; !strings.Contains(m, "20 kişi") || !strings.Contains(m, "%50") {
		t.Errorf("message is %q", m)
	}
	_, err := f.Approve(f.ctx, c.ID, c.Revision, nil)
	equal(t, "approval", keys(invalid(t, err).MissingConfirmations), []string{"targets_everyone"})
	f.stillDraft(c)

	f.add(person{name: "Can", city: "Konya"})
	equal(t, "under half", keys(f.review(c).Confirmations), []string{})
	if _, err := f.Approve(f.ctx, c.ID, c.Revision, nil); err != nil {
		t.Errorf("approval under half: %v", err)
	}
}

// The page writes numbers the Turkish way too.
func TestManyPeopleAreWrittenWithADot(t *testing.T) {
	f := setup(t)
	f.exec(`INSERT INTO users (first_name, email, phone, city, signed_up_at)
		SELECT 'Efe', 'many' || n || '@example.test', 'many-' || n, 'Ankara', now() FROM generate_series(1, 1214) n`)
	r := f.review(f.ready(inCity("Ankara"), texts, both...))
	if m := r.Confirmations[0].Message; !strings.Contains(m, " 1.214 kişi") {
		t.Errorf("message is %q", m)
	}
}

func TestReviewWithoutUsers(t *testing.T) {
	f := setup(t)
	f.exec(`DELETE FROM users`)
	r := f.review(f.ready(segment.Rule{}, texts, both...))
	equal(t, "problems", codes(r.Problems), []string{"audience nobody_reachable"})
	equal(t, "everyone", keys(r.Confirmations), []string{"targets_everyone"})
	r = f.review(f.ready(inCity("İstanbul"), texts, both...))
	equal(t, "nobody", keys(r.Confirmations), []string{})
}

func TestLinksInConfirmations(t *testing.T) {
	f := setup(t, person{name: "Ayşe", accepts: both})
	d := content.Draft{
		SMSBody:      "{{first_name}}: https://shop.example.com/indirim",
		EmailSubject: "İndirim",
		EmailBody:    "Bakın: evil.example.com/a ve www.other.com",
	}
	c := f.ready(inCity("İstanbul"), d, both...)
	r := f.review(c)
	equal(t, "confirmations", keys(r.Confirmations), []string{"foreign_urls"})
	m := r.Confirmations[0].Message
	if !strings.Contains(m, "evil.example.com/a, www.other.com") || strings.Contains(m, "shop.example.com") {
		t.Errorf("message is %q", m)
	}

	// With email off, only the link of the brief is left, and it needs nothing.
	c, err := f.Update(f.ctx, c.ID, c.Revision, campaign.Edit{Channels: &[]channel.Channel{channel.SMS}})
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "link of the brief", keys(f.review(c).Confirmations), []string{})
	if _, err := f.Approve(f.ctx, c.ID, c.Revision, nil); err != nil {
		t.Errorf("approve: %v", err)
	}
}

// Afterwards the review shows what was sent, not what the rule would find today.
func TestReviewApproved(t *testing.T) {
	f := setup(t,
		person{name: "Ayşe", accepts: both},
		person{name: "Abdurrahman", accepts: []channel.Channel{channel.SMS}},
	)
	d := texts
	d.SMSBody = "{{first_name}}" + strings.Repeat("ş", 64)
	c := f.ready(segment.Rule{}, d, both...)
	approvedAt := f.clock.next()
	if _, err := f.Approve(f.ctx, c.ID, c.Revision, []string{"targets_everyone"}); err != nil {
		t.Fatal(err)
	}
	c, err := f.Get(f.ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if c.Status != "approved" || c.ApprovedAt == nil || !c.ApprovedAt.Equal(approvedAt) {
		t.Errorf("campaign is %+v", c)
	}
	f.add(person{name: "Yeni", accepts: both})
	f.exec(`DELETE FROM consents WHERE channel = 'sms'`)

	r := f.review(c)
	if want := (audience.Counts{Matching: 2, SMS: 2, Email: 1}); r.Counts != want {
		t.Errorf("counts: got %+v, want %+v", r.Counts, want)
	}
	equal(t, "description", r.Description, []string{"Tüm kullanıcılar"})
	if len(r.Problems)+len(r.Confirmations)+len(r.Samples) != 0 || r.SMSParts != 2 {
		t.Errorf("review is %+v", r)
	}
}
