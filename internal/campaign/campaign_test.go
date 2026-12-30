package campaign_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"campaigncomposer/internal/campaign"
	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/content"
	"campaigncomposer/internal/segment"
	"campaigncomposer/internal/testdb"
)

var now = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

const (
	brief = "İstanbul'daki müşterilere %30 indirim hatırlatması gönder. Ayrıntılar: shop.example.com/indirim"

	// bystanders live in Konya and accept nothing. They keep a small audience
	// under half of all users.
	bystanders = 20
)

var (
	both = []channel.Channel{channel.SMS, channel.Email}

	texts = content.Draft{
		SMSBody:      "Merhaba {{first_name}}, %30 indirim seni bekliyor.",
		EmailSubject: "{{first_name}}, %30 indirim",
		EmailBody:    "Merhaba {{first_name}},\n{{city}} için %30 indirim başladı.",
	}
)

func inCity(city string) segment.Rule {
	return segment.Rule{Conditions: []segment.Condition{segment.City{Op: "in", Values: []string{city}}}}
}

func ptr[T any](v T) *T { return &v }

type fixture struct {
	*campaign.Service
	t     *testing.T
	ctx   context.Context
	clock *clock
}

// clock starts at now and moves on by a minute each time it is read, so that
// code which reads it twice gets two different answers.
type clock struct {
	mu    sync.Mutex
	reads int
}

func (c *clock) read() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reads++
	return now.Add(time.Duration(c.reads-1) * time.Minute)
}

// next is what the clock will say when it is read again.
func (c *clock) next() time.Time {
	return now.Add(time.Duration(c.reads) * time.Minute)
}

// person is a user in İstanbul, unless city says otherwise.
type person struct {
	name, city string
	accepts    []channel.Channel
}

func setup(t *testing.T, people ...person) fixture {
	t.Helper()
	// More connections than the default, so that many calls can wait for one lock.
	config := testdb.New(t).Config()
	config.MaxConns = 30
	pool, err := pgxpool.NewWithConfig(context.Background(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	clock := &clock{}
	f := fixture{&campaign.Service{Pool: pool, Now: clock.read}, t, context.Background(), clock}
	for range bystanders {
		f.add(person{name: "Can", city: "Konya"})
	}
	for _, p := range people {
		f.add(p)
	}
	return f
}

func (f fixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.Pool.Exec(f.ctx, sql, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f fixture) add(p person) (id int64) {
	f.t.Helper()
	if p.city == "" {
		p.city = "İstanbul"
	}
	err := f.Pool.QueryRow(f.ctx, `INSERT INTO users (first_name, email, phone, city, signed_up_at)
		VALUES ($1, 'user' || gen_random_uuid() || '@example.test', 'phone-' || gen_random_uuid(), $2, $3) RETURNING id`,
		p.name, p.city, now.Add(-time.Hour)).Scan(&id)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, ch := range p.accepts {
		f.exec(`INSERT INTO consents (user_id, channel, granted) VALUES ($1, $2, true)`, id, ch)
	}
	return id
}

// ready makes a draft that has an audience and text.
func (f fixture) ready(rule segment.Rule, d content.Draft, channels ...channel.Channel) campaign.Campaign {
	f.t.Helper()
	c, err := f.Create(f.ctx, brief)
	if err == nil {
		c, err = f.SaveSegment(f.ctx, c.ID, c.Revision, rule, nil, channels)
	}
	if err == nil {
		c, err = f.SaveMessages(f.ctx, c.ID, c.Revision, d)
	}
	if err != nil {
		f.t.Fatalf("prepare campaign: %v", err)
	}
	return c
}

func (f fixture) review(c campaign.Campaign) campaign.Review {
	f.t.Helper()
	r, err := f.Review(f.ctx, c)
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

// row is everything stored about a campaign.
func (f fixture) row(id string) (row string) {
	f.t.Helper()
	if err := f.Pool.QueryRow(f.ctx, `SELECT c::text FROM campaigns c WHERE id = $1`, id).Scan(&row); err != nil {
		f.t.Fatal(err)
	}
	return row
}

type message struct {
	UserID                            int64
	Channel, Recipient, Subject, Body string
	State                             string
}

func (f fixture) messages(id string) []message {
	f.t.Helper()
	rows, err := f.Pool.Query(f.ctx, `SELECT user_id, channel, recipient, subject, body, state
		FROM messages WHERE campaign_id = $1 ORDER BY user_id, channel DESC`, id)
	if err != nil {
		f.t.Fatal(err)
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[message])
	if err != nil {
		f.t.Fatal(err)
	}
	return list
}

// stillDraft checks that a refused approval left nothing behind.
func (f fixture) stillDraft(c campaign.Campaign) {
	f.t.Helper()
	got, err := f.Get(f.ctx, c.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	if got.Status != "draft" || got.ApprovedAt != nil || got.Revision != c.Revision {
		f.t.Errorf("campaign is %q, approved at %v, revision %d; want an unchanged draft", got.Status, got.ApprovedAt, got.Revision)
	}
	if n := len(f.messages(c.ID)); n != 0 {
		f.t.Errorf("%d messages were created", n)
	}
}

// hold locks the campaign row, so that calls line up behind it in a known order.
func (f fixture) hold(id string) (release func()) {
	f.t.Helper()
	tx, err := f.Pool.Begin(f.ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := tx.Exec(f.ctx, `SELECT FROM campaigns WHERE id = $1 FOR UPDATE`, id); err != nil {
		f.t.Fatal(err)
	}
	return func() { tx.Rollback(f.ctx) }
}

func (f fixture) waitForBlocked(n int) {
	f.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		var blocked int
		err := f.Pool.QueryRow(f.ctx, `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&blocked)
		if err != nil {
			f.t.Fatal(err)
		}
		if blocked == n {
			return
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("%d calls are waiting for the lock, want %d", blocked, n)
		}
	}
}

func invalid(t *testing.T, err error) *campaign.InvalidError {
	t.Helper()
	var e *campaign.InvalidError
	if !errors.As(err, &e) {
		t.Fatalf("got %v, want an InvalidError", err)
	}
	return e
}

// codes lists problems as "field code".
func codes(problems []content.Problem) []string {
	list := []string{}
	for _, p := range problems {
		list = append(list, p.Field+" "+p.Code)
	}
	return list
}

func keys(confirmations []campaign.Confirmation) []string {
	list := []string{}
	for _, c := range confirmations {
		list = append(list, c.Key)
	}
	return list
}

func equal(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s: got %q, want %q", what, got, want)
	}
}

func TestCreate(t *testing.T) {
	f := setup(t)
	// "ü" as two code points, a Windows line break and a NUL.
	created, err := f.Create(f.ctx, "  Mu\u0308şterilere\r\nyaz\x00  ")
	if err != nil {
		t.Fatal(err)
	}
	c, err := f.Get(f.ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if c.Brief != "Müşterilere\nyaz" || c.Rule != nil || c.Revision != 1 || c.Status != "draft" ||
		!slices.Equal(c.Channels, both) || c.Draft != (content.Draft{}) || !c.CreatedAt.Equal(now) || c.ApprovedAt != nil {
		t.Errorf("got %+v", c)
	}

	for _, id := range []string{"6f1c1b0e-8f43-4f3a-9d0e-111111111111", "", "x", strings.ReplaceAll(c.ID, "-", ""), c.ID + "'"} {
		if _, err := f.Get(f.ctx, id); !errors.Is(err, campaign.ErrNotFound) {
			t.Errorf("Get(%q): %v, want ErrNotFound", id, err)
		}
		if _, err := f.Update(f.ctx, id, 1, campaign.Edit{SMSBody: ptr("x")}); !errors.Is(err, campaign.ErrNotFound) {
			t.Errorf("Update(%q): %v, want ErrNotFound", id, err)
		}
		if _, err := f.Approve(f.ctx, id, 1, nil); !errors.Is(err, campaign.ErrNotFound) {
			t.Errorf("Approve(%q): %v, want ErrNotFound", id, err)
		}
	}
}

func TestList(t *testing.T) {
	f := setup(t)
	if list, err := f.List(f.ctx); err != nil || list == nil || len(list) != 0 {
		t.Errorf("without campaigns: %v, %v; want an empty list that isn't nil", list, err)
	}
	var ids []string
	for range 101 {
		c := f.ready(inCity("İstanbul"), texts, both...)
		ids = append(ids, c.ID)
	}
	list, err := f.List(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	slices.Reverse(ids)
	var got []string
	for _, c := range list {
		got = append(got, c.ID)
		if c.Rule != nil || c.Draft != (content.Draft{}) || c.Brief != brief || c.Revision != 3 {
			t.Fatalf("listed %+v", c)
		}
	}
	equal(t, "newest 100", got, ids[:100])
}

func TestStoredTextLimits(t *testing.T) {
	f := setup(t, person{name: "Ayşe", accepts: both})
	for _, ok := range []string{
		strings.Repeat("ş", 2000),
		" " + strings.Repeat("s\u0327", 2000) + "\n", // 2,000 once normalised
		"{{city}}",
	} {
		if _, err := f.Create(f.ctx, ok); err != nil {
			t.Errorf("brief of %d bytes: %v", len(ok), err)
		}
	}

	c := f.ready(inCity("İstanbul"), texts, both...)
	before := f.row(c.ID)
	long := strings.Repeat("ş", 10_001)
	create := func(brief string) error { _, err := f.Create(f.ctx, brief); return err }
	update := func(e campaign.Edit) error { _, err := f.Update(f.ctx, c.ID, c.Revision, e); return err }
	save := func(d content.Draft) error { _, err := f.SaveMessages(f.ctx, c.ID, c.Revision, d); return err }
	for _, tt := range []struct {
		name string
		err  error
		want []string
	}{
		{"new brief of 2,001", create(strings.Repeat("ş", 2001)), []string{"brief too_long"}},
		{"new blank brief", create(" \n\t\x00"), []string{"brief empty"}},
		{"brief of 2,001", update(campaign.Edit{Brief: ptr(strings.Repeat("ş", 2001))}), []string{"brief too_long"}},
		{"blank brief", update(campaign.Edit{Brief: ptr(" ")}), []string{"brief empty"}},
		{"new invisible brief", create("\u200b \u2060\u3164\u2800"), []string{"brief empty"}},
		{"invisible brief", update(campaign.Edit{Brief: ptr("\ufeff")}), []string{"brief empty"}},
		{"all text", update(campaign.Edit{SMSBody: &long, EmailSubject: &long, EmailBody: &long}),
			[]string{"sms_body too_long", "email_subject too_long", "email_body too_long"}},
		{"generated text", save(content.Draft{SMSBody: "x", EmailSubject: "x", EmailBody: long}), []string{"email_body too_long"}},
	} {
		equal(t, tt.name, codes(invalid(t, tt.err).Problems), tt.want)
	}
	p := invalid(t, update(campaign.Edit{EmailSubject: &long})).Problems[0]
	if p.Length != 10_001 || p.Limit != 10_000 || p.Message != "10001 karakter, en fazla 10000 olabilir." {
		t.Errorf("problem is %+v", p)
	}
	if got := f.row(c.ID); got != before {
		t.Error("a refused text changed the campaign")
	}

	// 10,000 is stored, although it can't be sent.
	c, err := f.Update(f.ctx, c.ID, c.Revision, campaign.Edit{SMSBody: ptr(strings.Repeat("ş", 10_000))})
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "review of a long SMS", codes(f.review(c).Problems), []string{"sms_body too_long"})
}

func TestUpdate(t *testing.T) {
	f := setup(t)
	c := f.ready(inCity("İstanbul"), texts, both...)

	// Only the fields of the edit change, and text is stored normalised.
	next, err := f.Update(f.ctx, c.ID, c.Revision, campaign.Edit{SMSBody: ptr(" I\u0307ndirim\r\nbaşladı ")})
	if err != nil {
		t.Fatal(err)
	}
	want := texts
	want.SMSBody = "İndirim\nbaşladı"
	if next.Draft != want || next.Revision != c.Revision+1 || next.Brief != c.Brief || next.Rule == nil {
		t.Errorf("after an SMS edit: %+v", next)
	}

	// A new audience or another set of channels keeps the text.
	next, err = f.Update(f.ctx, c.ID, next.Revision, campaign.Edit{
		Rule: ptr(inCity("Ankara")), Channels: &[]channel.Channel{channel.Email}})
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "audience", next.Rule.Describe(), []string{"Şehir: Ankara"})
	if next.Draft != want || !slices.Equal(next.Channels, []channel.Channel{channel.Email}) || next.Revision != c.Revision+2 {
		t.Errorf("after an audience edit: %+v", next)
	}
	if stored, err := f.Get(f.ctx, c.ID); err != nil || stored.Draft != next.Draft || stored.Revision != next.Revision {
		t.Errorf("stored %+v, %v; returned %+v", stored, err, next)
	}

	before := f.row(c.ID)
	for _, tt := range []struct {
		edit campaign.Edit
		want string
	}{
		{campaign.Edit{Channels: &[]channel.Channel{}}, "channels no_channels"},
		{campaign.Edit{Channels: &[]channel.Channel{"fax"}}, "channels invalid_channels"},
		{campaign.Edit{Channels: &[]channel.Channel{channel.SMS, channel.SMS}}, "channels invalid_channels"},
		{campaign.Edit{Rule: ptr(inCity("Atlantis"))}, "audience invalid_rule"},
		{campaign.Edit{Rule: &segment.Rule{Conditions: []segment.Condition{nil}}}, "audience invalid_rule"},
		{campaign.Edit{Brief: ptr("Yeni"), SMSBody: ptr("x")}, "brief not_alone"},
		{campaign.Edit{Brief: ptr("Yeni"), Rule: ptr(inCity("Ankara"))}, "brief not_alone"},
		{campaign.Edit{Brief: ptr("Yeni"), Channels: &both}, "brief not_alone"},
	} {
		_, err := f.Update(f.ctx, c.ID, next.Revision, tt.edit)
		equal(t, "refused edit", codes(invalid(t, err).Problems), []string{tt.want})
	}
	_, err = f.SaveSegment(f.ctx, c.ID, next.Revision, inCity("Atlantis"), nil, nil)
	equal(t, "refused segment", codes(invalid(t, err).Problems), []string{"audience invalid_rule", "channels no_channels"})

	for _, revision := range []int{next.Revision - 1, next.Revision + 1} {
		if _, err := f.Update(f.ctx, c.ID, revision, campaign.Edit{SMSBody: ptr("x")}); !errors.Is(err, campaign.ErrConflict) {
			t.Errorf("revision %d: %v, want ErrConflict", revision, err)
		}
	}
	if got := f.row(c.ID); got != before {
		t.Errorf("a refused edit changed the campaign:\n%s\n%s", before, got)
	}
}

func TestChangingBrief(t *testing.T) {
	f := setup(t)
	c := f.ready(inCity("İstanbul"), texts, channel.SMS)
	c, err := f.SaveSegment(f.ctx, c.ID, c.Revision, inCity("İstanbul"), []string{"kadınlar"}, []channel.Channel{channel.SMS})
	if err != nil {
		t.Fatal(err)
	}
	if c, err = f.SaveMessages(f.ctx, c.ID, c.Revision, texts); err != nil {
		t.Fatal(err)
	}
	next, err := f.Update(f.ctx, c.ID, c.Revision, campaign.Edit{Brief: ptr(" Ankara'ya yaz ")})
	if err != nil {
		t.Fatal(err)
	}
	if next.Brief != "Ankara'ya yaz" || next.Rule != nil || next.Unsupported == nil || len(next.Unsupported) != 0 ||
		next.Draft != (content.Draft{}) || next.Revision != c.Revision+1 {
		t.Errorf("got %+v", next)
	}
	if !slices.Equal(next.Channels, c.Channels) {
		t.Errorf("channels became %v", next.Channels)
	}
}

func TestSaveSegmentClearsText(t *testing.T) {
	f := setup(t, person{name: "Ayşe", accepts: both}, person{name: "Efe", city: "Ankara", accepts: both})
	c := f.ready(inCity("İstanbul"), texts, both...)
	c, err := f.SaveSegment(f.ctx, c.ID, c.Revision, inCity("Ankara"), []string{" kadınlar\x00 ", " "}, both)
	if err != nil {
		t.Fatal(err)
	}
	if c.Draft != (content.Draft{}) {
		t.Errorf("text is still %+v", c.Draft)
	}
	equal(t, "unsupported", c.Unsupported, []string{"kadınlar"})
	_, err = f.Approve(f.ctx, c.ID, c.Revision, []string{"unsupported_parts"})
	equal(t, "problems", codes(invalid(t, err).Problems),
		[]string{"sms_body empty", "email_subject empty", "email_body empty"})
	f.stillDraft(c)
}

func TestEditsAtTheSameRevision(t *testing.T) {
	f := setup(t)
	c := f.ready(inCity("İstanbul"), texts, both...)
	for range 20 {
		edits := []campaign.Edit{{SMSBody: ptr("first")}, {EmailSubject: ptr("second")}}
		saved, errs := make([]campaign.Campaign, 2), make([]error, 2)
		release := f.hold(c.ID)
		var wg sync.WaitGroup
		for i := range edits {
			wg.Go(func() { saved[i], errs[i] = f.Update(f.ctx, c.ID, c.Revision, edits[i]) })
		}
		f.waitForBlocked(2)
		release()
		wg.Wait()

		won := slices.Index(errs, nil)
		if won < 0 || !errors.Is(errs[1-won], campaign.ErrConflict) {
			t.Fatalf("got %v, want one success and one ErrConflict", errs)
		}
		got, err := f.Get(f.ctx, c.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Draft != saved[won].Draft || got.Revision != c.Revision+1 {
			t.Fatalf("stored %+v, the winner saved %+v", got, saved[won])
		}
		if c, err = f.SaveMessages(f.ctx, c.ID, got.Revision, texts); err != nil {
			t.Fatal(err)
		}
	}
}

// A revision comes from a request, so it can be a number that no campaign has
// and that the column couldn't hold.
func TestImpossibleRevisions(t *testing.T) {
	f := setup(t, person{name: "Ayşe", accepts: both})
	c := f.ready(inCity("İstanbul"), texts, both...)
	before := f.row(c.ID)
	const unknown = "6f1c1b0e-8f43-4f3a-9d0e-111111111111"
	for _, revision := range []int{math.MaxInt32 + 1, math.MaxInt, math.MinInt32 - 1, math.MinInt, 0, -1} {
		for name, write := range map[string]func(id string) error{
			"Update": func(id string) error {
				_, err := f.Update(f.ctx, id, revision, campaign.Edit{SMSBody: ptr("x")})
				return err
			},
			"SaveSegment": func(id string) error {
				_, err := f.SaveSegment(f.ctx, id, revision, inCity("Ankara"), nil, both)
				return err
			},
			"SaveMessages": func(id string) error {
				_, err := f.SaveMessages(f.ctx, id, revision, content.Draft{})
				return err
			},
			"Approve": func(id string) error { _, err := f.Approve(f.ctx, id, revision, nil); return err },
		} {
			if err := write(c.ID); !errors.Is(err, campaign.ErrConflict) {
				t.Errorf("%s at revision %d: %v, want ErrConflict", name, revision, err)
			}
			if err := write(unknown); !errors.Is(err, campaign.ErrNotFound) {
				t.Errorf("%s of an unknown campaign at revision %d: %v, want ErrNotFound", name, revision, err)
			}
		}
	}
	if f.row(c.ID) != before {
		t.Error("the campaign changed")
	}
}

// A rule that isn't there must never be read as an empty one, which means everyone.
func TestNoAudienceIsNotEveryone(t *testing.T) {
	f := setup(t, person{name: "Ayşe", accepts: both})
	c, err := f.Create(f.ctx, brief)
	if err != nil {
		t.Fatal(err)
	}
	if c, err = f.SaveMessages(f.ctx, c.ID, c.Revision, texts); err != nil {
		t.Fatal(err)
	}
	if c.Rule != nil {
		t.Fatalf("rule is %+v, want nil", c.Rule)
	}
	r := f.review(c)
	equal(t, "problems", codes(r.Problems), []string{"audience no_audience"})
	if r.Counts.Matching+r.Counts.SMS+r.Counts.Email != 0 || len(r.Samples) != 0 {
		t.Errorf("review has people: %+v", r)
	}
	_, err = f.Approve(f.ctx, c.ID, c.Revision, []string{"targets_everyone"})
	equal(t, "approval problems", codes(invalid(t, err).Problems), []string{"audience no_audience"})
	f.stillDraft(c)

	// Whatever else is in the column is an error, not everyone.
	for _, stored := range []string{`null`, `{}`, `[]`, `{"conditions":null}`} {
		f.exec(`UPDATE campaigns SET rule = $2 WHERE id = $1`, c.ID, stored)
		if got, err := f.Get(f.ctx, c.ID); err == nil {
			t.Errorf("stored rule %s was read as %+v", stored, got.Rule)
		}
		if _, err := f.Approve(f.ctx, c.ID, c.Revision, []string{"targets_everyone"}); err == nil {
			t.Errorf("stored rule %s was approved", stored)
		}
	}
}

func TestJSON(t *testing.T) {
	f := setup(t, person{name: "Ayşe", accepts: both})
	c, err := f.Create(f.ctx, "Merhaba")
	if err != nil {
		t.Fatal(err)
	}
	c.CreatedAt = c.CreatedAt.UTC()
	check := func(value any, want string) {
		t.Helper()
		got, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
	emptyDraft := `{"sms_body":"","email_subject":"","email_body":""}`
	check(c, fmt.Sprintf(`{"id":%q,"brief":"Merhaba","rule":null,"unsupported":[],"channels":["sms","email"],"draft":%s,`+
		`"revision":1,"status":"draft","created_at":"2026-12-30T12:00:00Z","approved_at":null}`, c.ID, emptyDraft))
	check(f.review(c), `{"counts":{"matching":0,"sms":0,"email":0},"description":[],"problems":[{"field":"audience",`+
		`"code":"no_audience","message":"Hedef kitle henüz belli değil. Önce hedef kitleyi oluşturun."}],`+
		`"confirmations":[],"samples":[],"sms_parts":0,"lengths":{}}`)

	c = f.ready(inCity("İstanbul"), content.Draft{SMSBody: "Selam", EmailSubject: "Konu", EmailBody: "Metin"}, both...)
	check(c.Rule, `{"conditions":[{"kind":"city","op":"in","values":["İstanbul"]}]}`)
	check(f.review(c), `{"counts":{"matching":1,"sms":1,"email":1},"description":["Şehir: İstanbul"],"problems":[],`+
		`"confirmations":[],"samples":[{"first_name":"Ayşe","city":"İstanbul","sms_body":"Selam","email_subject":"Konu","email_body":"Metin"}],"sms_parts":1,"lengths":{"email_body":5,"email_subject":4,"sms_body":5}}`)
	check(campaign.Confirmation{Key: "k", Message: "m"}, `{"key":"k","message":"m"}`)

	approval, err := f.Approve(f.ctx, c.ID, c.Revision, nil)
	if err != nil {
		t.Fatal(err)
	}
	check(approval, `{"sms":1,"email":1}`)
	if c, err = f.Get(f.ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	check(f.review(c), `{"counts":{"matching":1,"sms":1,"email":1},"description":["Şehir: İstanbul"],"problems":[],`+
		`"confirmations":[],"samples":[],"sms_parts":1,"lengths":{}}`)
}
