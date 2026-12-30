package campaign_test

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"campaigncomposer/internal/audience"
	"campaigncomposer/internal/campaign"
	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/content"
	"campaigncomposer/internal/seed"
	"campaigncomposer/internal/segment"
)

func TestApproveTwentyTimesAtOnce(t *testing.T) {
	f := setup(t,
		person{name: "Ayşe", accepts: both},
		person{name: "Efe", accepts: []channel.Channel{channel.SMS}},
	)
	c := f.ready(inCity("İstanbul"), texts, both...)

	// All twenty are inside Approve before the first can go on.
	const clicks = 20
	approvals, errs := make([]campaign.Approval, clicks), make([]error, clicks)
	release := f.hold(c.ID)
	var wg sync.WaitGroup
	for i := range clicks {
		wg.Go(func() { approvals[i], errs[i] = f.Approve(f.ctx, c.ID, c.Revision, nil) })
	}
	f.waitForBlocked(clicks)
	release()
	wg.Wait()

	want := campaign.Approval{SMS: 2, Email: 1}
	for i := range clicks {
		if errs[i] != nil || approvals[i] != want {
			t.Errorf("click %d: %+v, %v; want %+v", i, approvals[i], errs[i], want)
		}
	}
	if n := len(f.messages(c.ID)); n != 3 {
		t.Errorf("%d messages, want 3", n)
	}

	// A late click writes nothing, whatever it confirms.
	before := f.row(c.ID)
	for _, confirmed := range [][]string{nil, {"targets_everyone", "nonsense"}} {
		if got, err := f.Approve(f.ctx, c.ID, c.Revision, confirmed); err != nil || got != want {
			t.Errorf("late click with %v: %+v, %v", confirmed, got, err)
		}
	}
	if f.row(c.ID) != before || len(f.messages(c.ID)) != 3 {
		t.Error("a late click changed the campaign")
	}
}

func TestApproveOldRevision(t *testing.T) {
	f := setup(t, person{name: "Ayşe", accepts: both})
	c := f.ready(inCity("İstanbul"), texts, both...)
	for _, revision := range []int{c.Revision - 1, c.Revision + 1} {
		if _, err := f.Approve(f.ctx, c.ID, revision, nil); !errors.Is(err, campaign.ErrConflict) {
			t.Errorf("revision %d: %v, want ErrConflict", revision, err)
		}
	}
	f.stillDraft(c)

	if _, err := f.Approve(f.ctx, c.ID, c.Revision, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Approve(f.ctx, c.ID, c.Revision-1, nil); !errors.Is(err, campaign.ErrConflict) {
		t.Errorf("old revision of an approved campaign: %v, want ErrConflict", err)
	}
}

func TestApprovedNeverChanges(t *testing.T) {
	f := setup(t, person{name: "Ayşe", accepts: both})
	c := f.ready(inCity("İstanbul"), texts, both...)
	if _, err := f.Approve(f.ctx, c.ID, c.Revision, nil); err != nil {
		t.Fatal(err)
	}
	row, messages := f.row(c.ID), f.messages(c.ID)

	for name, write := range map[string]func(revision int) error{
		"Update": func(r int) error {
			_, err := f.Update(f.ctx, c.ID, r, campaign.Edit{SMSBody: ptr("x")})
			return err
		},
		"Update the brief": func(r int) error {
			_, err := f.Update(f.ctx, c.ID, r, campaign.Edit{Brief: ptr("x")})
			return err
		},
		"SaveSegment": func(r int) error {
			_, err := f.SaveSegment(f.ctx, c.ID, r, segment.Rule{}, nil, both)
			return err
		},
		"SaveMessages": func(r int) error {
			_, err := f.SaveMessages(f.ctx, c.ID, r, content.Draft{SMSBody: "x"})
			return err
		},
	} {
		for _, revision := range []int{c.Revision, c.Revision + 1} {
			if err := write(revision); !errors.Is(err, campaign.ErrConflict) {
				t.Errorf("%s at revision %d: %v, want ErrConflict", name, revision, err)
			}
		}
	}
	if f.row(c.ID) != row || !slices.Equal(f.messages(c.ID), messages) {
		t.Error("the approved campaign changed")
	}
}

func TestApproveChecksAgain(t *testing.T) {
	f := setup(t, person{name: "Ayşe", accepts: both})
	d := texts
	d.SMSBody = "{{first_name}} " + strings.Repeat("a", 155) // 160 for Ayşe
	c := f.ready(inCity("İstanbul"), d, both...)
	equal(t, "preview", codes(f.review(c).Problems), []string{})

	f.add(person{name: "Abdurrahman", accepts: []channel.Channel{channel.SMS}})
	_, err := f.Approve(f.ctx, c.ID, c.Revision, nil)
	e := invalid(t, err)
	equal(t, "problems", codes(e.Problems), []string{"sms_body too_long"})
	if p := e.Problems[0]; p.Length != 167 || p.Limit != 160 || !strings.Contains(p.Message, "Abdurrahman") {
		t.Errorf("problem is %+v", p)
	}
	f.stillDraft(c)
}

func TestConfirmations(t *testing.T) {
	f := setup(t, person{name: "Ayşe", accepts: both})
	d := texts
	d.EmailBody += "\nevil.example.com"
	c := f.ready(segment.Rule{}, d, both...)
	c, err := f.SaveSegment(f.ctx, c.ID, c.Revision, segment.Rule{}, []string{"kadınlar", "son e-postayı açanlar"}, both)
	if err != nil {
		t.Fatal(err)
	}
	if c, err = f.SaveMessages(f.ctx, c.ID, c.Revision, d); err != nil {
		t.Fatal(err)
	}

	all := []string{"targets_everyone", "foreign_urls", "unsupported_parts"}
	r := f.review(c)
	equal(t, "asked for", keys(r.Confirmations), all)
	for i, parts := range [][]string{{"21 kişi", "%100"}, {"evil.example.com"}, {"kadınlar", "son e-postayı açanlar"}} {
		for _, part := range parts {
			if !strings.Contains(r.Confirmations[i].Message, part) {
				t.Errorf("message %q doesn't contain %q", r.Confirmations[i].Message, part)
			}
		}
	}

	// Each one blocks alone, and what an earlier try confirmed isn't remembered.
	for i, key := range all {
		others := slices.Delete(slices.Clone(all), i, i+1)
		_, err := f.Approve(f.ctx, c.ID, c.Revision, append(others, "nonsense"))
		e := invalid(t, err)
		equal(t, "missing", keys(e.MissingConfirmations), []string{key})
		if len(e.Problems) != 0 || e.MissingConfirmations[0] != r.Confirmations[i] {
			t.Errorf("without %s: %+v", key, e)
		}
		f.stillDraft(c)
	}
	_, err = f.Approve(f.ctx, c.ID, c.Revision, nil)
	equal(t, "nothing confirmed", keys(invalid(t, err).MissingConfirmations), all)

	// They hold for the revision they were given for.
	changed, err := f.Update(f.ctx, c.ID, c.Revision, campaign.Edit{SMSBody: ptr("worse.example.com")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Approve(f.ctx, c.ID, c.Revision, all); !errors.Is(err, campaign.ErrConflict) {
		t.Errorf("confirmed for the old revision: %v, want ErrConflict", err)
	}
	f.stillDraft(changed)
	// Once approved, the same revision needs no confirmation again.
	for _, confirmed := range [][]string{all, nil} {
		if got, err := f.Approve(f.ctx, c.ID, changed.Revision, confirmed); err != nil || got != (campaign.Approval{SMS: 1, Email: 1}) {
			t.Errorf("confirmed %v: %+v, %v", confirmed, got, err)
		}
	}
}

func TestNobodyReachable(t *testing.T) {
	f := setup(t,
		person{name: "Ayşe", accepts: []channel.Channel{channel.Email}},
		person{name: "Refik"},
	)
	c := f.ready(inCity("İstanbul"), texts, channel.SMS)
	equal(t, "review", codes(f.review(c).Problems), []string{"audience nobody_reachable"})
	_, err := f.Approve(f.ctx, c.ID, c.Revision, nil)
	equal(t, "approval", codes(invalid(t, err).Problems), []string{"audience nobody_reachable"})
	f.stillDraft(c)

	// One channel with somebody is enough.
	c, err = f.Update(f.ctx, c.ID, c.Revision, campaign.Edit{Channels: &both})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := f.Approve(f.ctx, c.ID, c.Revision, nil); err != nil || got != (campaign.Approval{Email: 1}) {
		t.Errorf("both channels: %+v, %v", got, err)
	}

	// Whatever is stored, a campaign without channels can't be approved.
	c = f.ready(inCity("İstanbul"), texts, both...)
	f.exec(`UPDATE campaigns SET channels = '{}' WHERE id = $1`, c.ID)
	_, err = f.Approve(f.ctx, c.ID, c.Revision, nil)
	equal(t, "no channels", codes(invalid(t, err).Problems), []string{"audience nobody_reachable"})
	f.stillDraft(c)
}

func TestMessagesAreFrozen(t *testing.T) {
	f := setup(t)
	id := f.add(person{name: "Ayşe", accepts: both})
	f.exec(`UPDATE users SET phone = '+900001', email = 'ayse@example.test' WHERE id = $1`, id)
	c := f.ready(inCity("İstanbul"), texts, both...)
	if _, err := f.Approve(f.ctx, c.ID, c.Revision, nil); err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE users SET first_name = 'Fatma', phone = '+900002', email = 'fatma@example.test', city = 'Ankara' WHERE id = $1`, id)

	want := []message{
		{id, "sms", "+900001", "", "Merhaba Ayşe, %30 indirim seni bekliyor.", "pending"},
		{id, "email", "ayse@example.test", "Ayşe, %30 indirim", "Merhaba Ayşe,\nİstanbul için %30 indirim başladı.", "pending"},
	}
	if got := f.messages(c.ID); !slices.Equal(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestConsentAtApproval(t *testing.T) {
	f := setup(t)
	sms := f.add(person{name: "Ayşe", accepts: []channel.Channel{channel.SMS}})
	changed := f.add(person{name: "Efe", accepts: both})
	c := f.ready(inCity("İstanbul"), texts, both...)
	f.review(c)
	// Withdrawn between the review and the approval.
	f.exec(`UPDATE consents SET granted = false WHERE user_id = $1 AND channel = 'sms'`, changed)
	if got, err := f.Approve(f.ctx, c.ID, c.Revision, nil); err != nil || got != (campaign.Approval{SMS: 1, Email: 1}) {
		t.Errorf("got %+v, %v", got, err)
	}
	got := f.messages(c.ID)
	if len(got) != 2 || got[0].UserID != sms || got[0].Channel != "sms" || got[1].UserID != changed || got[1].Channel != "email" {
		t.Errorf("messages: %+v", got)
	}
}

// The edit and the approval start together. Either the approval has the edit in
// it, or the edit is refused.
func TestEditRacesApproval(t *testing.T) {
	f := setup(t, person{name: "Ayşe", accepts: both})
	race := func(start func(edit, approve func())) (editWon bool) {
		t.Helper()
		c := f.ready(inCity("İstanbul"), texts, channel.SMS)
		var edited campaign.Campaign
		var editErr, approveErr error
		start(
			func() { edited, editErr = f.Update(f.ctx, c.ID, c.Revision, campaign.Edit{SMSBody: ptr("yeni metin")}) },
			func() { _, approveErr = f.Approve(f.ctx, c.ID, c.Revision, nil) },
		)
		want := "Merhaba Ayşe, %30 indirim seni bekliyor."
		switch {
		case editErr == nil && errors.Is(approveErr, campaign.ErrConflict):
			f.stillDraft(edited)
			if _, err := f.Approve(f.ctx, c.ID, edited.Revision, nil); err != nil {
				t.Fatal(err)
			}
			editWon, want = true, "yeni metin"
		case approveErr == nil && errors.Is(editErr, campaign.ErrConflict):
		default:
			t.Fatalf("edit: %v, approval: %v; want one success and one ErrConflict", editErr, approveErr)
		}
		if got := f.messages(c.ID); len(got) != 1 || got[0].Body != want {
			t.Fatalf("edit won: %v, messages: %+v", editWon, got)
		}
		return editWon
	}

	for range 200 {
		race(func(edit, approve func()) {
			var wg sync.WaitGroup
			wg.Go(edit)
			wg.Go(approve)
			wg.Wait()
		})
	}

	// Both orders on purpose: the second call is already waiting when the first
	// gets the row.
	for _, editFirst := range []bool{true, false} {
		won := race(func(edit, approve func()) {
			first, second := approve, edit
			if editFirst {
				first, second = edit, approve
			}
			var id string
			if err := f.Pool.QueryRow(f.ctx, `SELECT id::text FROM campaigns WHERE status = 'draft'`).Scan(&id); err != nil {
				t.Fatal(err)
			}
			release := f.hold(id)
			var wg sync.WaitGroup
			wg.Go(first)
			f.waitForBlocked(1)
			wg.Go(second)
			f.waitForBlocked(2)
			release()
			wg.Wait()
		})
		if won != editFirst {
			t.Errorf("edit first: %v, but edit won: %v", editFirst, won)
		}
	}
}

// The last step fails, after the messages were written.
func TestFailedApprovalLeavesNothing(t *testing.T) {
	f := setup(t, person{name: "Ayşe", accepts: both})
	c := f.ready(inCity("İstanbul"), texts, both...)
	f.exec(`CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
		IF (SELECT count(*) FROM messages) <> 2 THEN RAISE 'the messages are not there yet'; END IF;
		RAISE 'refused on purpose'; END $$`)
	f.exec(`CREATE TRIGGER refuse BEFORE UPDATE ON campaigns FOR EACH ROW WHEN (NEW.status = 'approved') EXECUTE FUNCTION refuse()`)
	if _, err := f.Approve(f.ctx, c.ID, c.Revision, nil); err == nil || !strings.Contains(err.Error(), "refused on purpose") {
		t.Fatalf("got %v", err)
	}
	f.stillDraft(c)

	f.exec(`DROP TRIGGER refuse ON campaigns`)
	if got, err := f.Approve(f.ctx, c.ID, c.Revision, nil); err != nil || got != (campaign.Approval{SMS: 1, Email: 1}) {
		t.Errorf("second try: %+v, %v", got, err)
	}
}

// Validation should already have refused such a text. This is the check behind it.
func TestLastGuard(t *testing.T) {
	d := content.Draft{
		SMSBody:      "{{first_name}}" + strings.Repeat("a", 156),
		EmailSubject: "{{first_name}}" + strings.Repeat("a", 76),
		EmailBody:    "{{first_name}}" + strings.Repeat("a", 4996),
	}
	short, long := audience.Person{UserID: 1, FirstName: "Ayşe"}, audience.Person{UserID: 2, FirstName: "Ayşen"}
	for _, ch := range both {
		if rows, err := campaign.Messages(d, ch, []audience.Person{short}); err != nil || len(rows) != 1 {
			t.Errorf("%s at the limit: %v, %v", ch, rows, err)
		}
		_, err := campaign.Messages(d, ch, []audience.Person{short, long})
		if err == nil || strings.Contains(err.Error(), "Ayşe") {
			t.Errorf("%s over the limit: %v", ch, err)
		}
	}
	d.EmailSubject = "{{first_name}}"
	if _, err := campaign.Messages(d, channel.Email, []audience.Person{long}); err == nil {
		t.Error("an email body over the limit was accepted")
	}
	for ch, d := range map[channel.Channel]content.Draft{
		channel.SMS:   {SMSBody: "{{city}}"},
		channel.Email: {EmailSubject: "{{city}}", EmailBody: "Metin"},
	} {
		if _, err := campaign.Messages(d, ch, []audience.Person{short}); err == nil {
			t.Errorf("%s without any text was accepted", ch)
		}
	}
}

// A text that is empty for somebody is refused, although the longest one is fine,
// and the review says the same before.
func TestNoBlankMessages(t *testing.T) {
	f := setup(t, person{name: "Ayşe", accepts: both})
	noCity := f.add(person{name: "Efe", accepts: both})
	for _, city := range []string{"", " \u00a0", "\u200b"} {
		f.exec(`UPDATE users SET city = $2 WHERE id = $1`, noCity, city)
		for _, tt := range []struct {
			draft content.Draft
			want  string
		}{
			{content.Draft{SMSBody: "{{city}}", EmailSubject: "Konu", EmailBody: "Metin"}, "sms_body empty"},
			{content.Draft{SMSBody: "Metin", EmailSubject: " {{city}}\u200b", EmailBody: "Metin"}, "email_subject empty"},
			{content.Draft{SMSBody: "Metin", EmailSubject: "Konu", EmailBody: "{{city}}\n{{city}}"}, "email_body empty"},
		} {
			c := f.ready(segment.Rule{}, tt.draft, both...)
			review := f.review(c)
			_, err := f.Approve(f.ctx, c.ID, c.Revision, []string{"targets_everyone"})
			e := invalid(t, err)
			equal(t, "problems", codes(e.Problems), []string{tt.want})
			if e.Problems[0].Message == "" {
				t.Error("no message for the marketer")
			}
			if !slices.Equal(review.Problems, e.Problems) {
				t.Errorf("the review said %+v, the approval %+v", review.Problems, e.Problems)
			}
			f.stillDraft(c)
		}
	}
	// One visible character is enough.
	c := f.ready(segment.Rule{}, content.Draft{SMSBody: "{{city}}!", EmailSubject: "{{city}}!", EmailBody: "{{city}}!"}, both...)
	if _, err := f.Approve(f.ctx, c.ID, c.Revision, []string{"targets_everyone"}); err != nil {
		t.Error(err)
	}
}

// The audience and the time of the approval belong to the same moment. The cart
// add is in the window at the first reading of the clock, and not at the next.
func TestOneMoment(t *testing.T) {
	f := setup(t)
	id := f.add(person{name: "Ayşe", accepts: both})
	rule := segment.Rule{Conditions: []segment.Condition{segment.AbandonedCart{WithinDays: 30}}}
	c := f.ready(rule, texts, both...)
	edge := func() {
		f.exec(`DELETE FROM events`)
		f.exec(`INSERT INTO events (user_id, type, product_name, amount_try, occurred_at) VALUES ($1, 'cart_add', 'x', 1, $2)`,
			id, f.clock.next().Add(-30*24*time.Hour))
	}

	edge()
	reads := f.clock.reads
	r := f.review(c)
	if f.clock.reads != reads+1 || r.Counts != (audience.Counts{Matching: 1, SMS: 1, Email: 1}) || len(r.Samples) != 1 || len(r.Problems) != 0 {
		t.Errorf("review read the clock %d times: %+v", f.clock.reads-reads, r)
	}

	edge()
	reads, moment := f.clock.reads, f.clock.next()
	got, err := f.Approve(f.ctx, c.ID, c.Revision, nil)
	if err != nil || got != (campaign.Approval{SMS: 1, Email: 1}) || f.clock.reads != reads+1 {
		t.Errorf("approval read the clock %d times: %+v, %v", f.clock.reads-reads, got, err)
	}
	if c, err = f.Get(f.ctx, c.ID); err != nil || c.ApprovedAt == nil || !c.ApprovedAt.Equal(moment) {
		t.Errorf("approved at %v, want %v; %v", c.ApprovedAt, moment, err)
	}
}

// The marketer reads the name, a log must not have it.
func TestErrorHasNoNames(t *testing.T) {
	f := setup(t, person{name: "Abdurrahman", city: "Diyarbakır", accepts: both})
	d := texts
	d.SMSBody = "{{first_name}} {{city}} gizli.example.com " + strings.Repeat("a", 160)
	c := f.ready(inCity("Diyarbakır"), d, both...)
	c, err := f.SaveSegment(f.ctx, c.ID, c.Revision, inCity("Diyarbakır"), []string{"Zeynep Hanım"}, both)
	if err != nil {
		t.Fatal(err)
	}
	if c, err = f.SaveMessages(f.ctx, c.ID, c.Revision, d); err != nil {
		t.Fatal(err)
	}
	_, err = f.Approve(f.ctx, c.ID, c.Revision, nil)
	e := invalid(t, err)
	if !strings.Contains(e.Problems[0].Message, "Abdurrahman") {
		t.Errorf("message %q doesn't name the person", e.Problems[0].Message)
	}
	want := "invalid campaign: sms_body too_long, unconfirmed foreign_urls, unconfirmed unsupported_parts"
	if err.Error() != want {
		t.Errorf("got  %q\nwant %q", err, want)
	}
}

// The sample brief of the design, on the real fake data.
func TestSeededSampleCampaign(t *testing.T) {
	f := setup(t)
	f.exec(`DELETE FROM users`)
	if err := seed.Run(f.ctx, f.Pool, now); err != nil {
		t.Fatal(err)
	}
	rule := inCity("İstanbul")
	rule.Conditions = append(rule.Conditions, segment.AbandonedCart{WithinDays: 30})
	c := f.ready(rule, texts, both...)
	r := f.review(c)
	equal(t, "problems", codes(r.Problems), []string{})
	equal(t, "confirmations", keys(r.Confirmations), []string{})

	approval, err := f.Approve(f.ctx, c.ID, c.Revision, nil)
	if err != nil {
		t.Fatal(err)
	}
	if approval.SMS != r.Counts.SMS || approval.Email != r.Counts.Email || approval.SMS == 0 || approval.Email == 0 {
		t.Errorf("approved %+v, reviewed %+v", approval, r.Counts)
	}

	// Exactly the matching people with consent, each once on each channel.
	if c, err = f.Get(f.ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	matching, err := audience.IDs(f.ctx, f.Pool, rule, *c.ApprovedAt)
	if err != nil {
		t.Fatal(err)
	}
	type target struct {
		user int64
		ch   string
	}
	want := map[target]bool{}
	for id := range matching {
		for _, ch := range both {
			var granted bool
			err := f.Pool.QueryRow(f.ctx, `SELECT EXISTS (SELECT FROM consents WHERE user_id = $1 AND channel = $2 AND granted)`, id, ch).Scan(&granted)
			if err != nil {
				t.Fatal(err)
			}
			if granted {
				want[target{id, string(ch)}] = true
			}
		}
	}
	got := f.messages(c.ID)
	if len(got) != len(want) || len(got) != approval.SMS+approval.Email {
		t.Errorf("%d messages, want %d; approval says %+v", len(got), len(want), approval)
	}
	for _, m := range got {
		if !want[target{m.UserID, m.Channel}] {
			t.Errorf("unexpected or repeated message to user %d by %s", m.UserID, m.Channel)
		}
		delete(want, target{m.UserID, m.Channel})
		if strings.Contains(m.Body+m.Subject, "{{") || m.Recipient == "" {
			t.Errorf("user %d gets %+v", m.UserID, m)
		}
	}
}
