package campaign_test

import (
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

	sample := func(name, shown string) campaign.Sample {
		return campaign.Sample{FirstName: name, City: "İstanbul",
			SMSBody:      "Merhaba " + shown + ", %30 indirim seni bekliyor.",
			EmailSubject: shown + ", %30 indirim",
			EmailBody:    "Merhaba " + shown + ",\nİstanbul için %30 indirim başladı."}
	}
	want := []campaign.Sample{sample("Ayşe", "Ayşe"), sample("Muhammed Abdurrahman", "Muhammed Abdurrahman"),
		sample("", "Değerli Müşterimiz")}
	if len(r.Samples) != 3 || r.Samples[0] != want[0] || r.Samples[1] != want[1] || r.Samples[2] != want[2] {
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
	if _, err := f.Approve(f.ctx, c.ID, c.Revision, []string{"targets_everyone"}); err != nil {
		t.Fatal(err)
	}
	c, err := f.Get(f.ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if c.Status != "approved" || c.ApprovedAt == nil || !c.ApprovedAt.Equal(now) {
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
