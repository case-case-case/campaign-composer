package audience_test

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"campaigncomposer/internal/audience"
	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/seed"
	"campaigncomposer/internal/segment"
	"campaigncomposer/internal/testdb"
)

var now = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

const day = 24 * time.Hour

// event is something a user did, this long before now.
type event struct {
	kind   string
	ago    time.Duration
	amount string
}

func cart(ago time.Duration) event                 { return event{"cart_add", ago, "10"} }
func purchase(ago time.Duration, try string) event { return event{"purchase", ago, try} }

type user struct {
	name     string
	city     string // İstanbul when empty
	signedUp time.Duration
	events   []event
	consents map[channel.Channel]bool
}

// database holds the users and remembers the name behind each ID.
type database struct {
	*pgxpool.Pool
	names map[int64]string
	ids   map[string]int64
}

func newDatabase(t *testing.T, users ...user) database {
	t.Helper()
	d := database{testdb.New(t), map[int64]string{}, map[string]int64{}}
	exec := func(sql string, args ...any) {
		if _, err := d.Exec(context.Background(), sql, args...); err != nil {
			t.Fatalf("set up users: %v", err)
		}
	}
	for _, u := range users {
		if u.city == "" {
			u.city = "İstanbul"
		}
		var id int64
		err := d.QueryRow(context.Background(), `
			INSERT INTO users (first_name, email, phone, city, signed_up_at)
			VALUES ($1, $1 || '@example.test', 'phone-' || $1, $2, $3) RETURNING id`,
			u.name, u.city, now.Add(-u.signedUp)).Scan(&id)
		if err != nil {
			t.Fatalf("add user: %v", err)
		}
		d.names[id], d.ids[u.name] = u.name, id
		for _, e := range u.events {
			exec(`INSERT INTO events (user_id, type, product_name, amount_try, occurred_at)
				VALUES ($1, $2, 'thing', $3::text::numeric, $4)`, id, e.kind, e.amount, now.Add(-e.ago))
		}
		for ch, granted := range u.consents {
			exec(`INSERT INTO consents (user_id, channel, granted) VALUES ($1, $2, $3)`, id, ch, granted)
		}
	}
	return d
}

func rule(conditions ...segment.Condition) segment.Rule {
	return segment.Rule{Conditions: conditions}
}

type ruleTest struct {
	name string
	rule segment.Rule
	want []string
}

func (d database) check(t *testing.T, tests []ruleTest) {
	t.Helper()
	for _, tt := range tests {
		ids, err := audience.IDs(context.Background(), d, tt.rule, now)
		if err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		var got []string
		for id := range maps.Keys(ids) {
			got = append(got, d.names[id])
		}
		slices.Sort(got)
		slices.Sort(tt.want)
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s: matched %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestWindowEdges(t *testing.T) {
	var users []user
	for name, ago := range map[string]time.Duration{
		"now": 0, "edge": 30 * day, "older": 30*day + time.Second, "future": -time.Second,
	} {
		users = append(users,
			user{name: "buy-" + name, signedUp: ago, events: []event{purchase(ago, "500")}},
			// Signed up long ago, so only the buyers answer the sign-up rules.
			user{name: "cart-" + name, signedUp: 100 * day, events: []event{cart(ago)}})
	}
	inWindow := []string{"buy-now", "buy-edge"}
	others := []string{"buy-older", "buy-future", "cart-now", "cart-edge", "cart-older", "cart-future"}

	newDatabase(t, users...).check(t, []ruleTest{
		{"did purchase", rule(segment.Event{Event: "purchase", Did: true, WithinDays: 30}), inWindow},
		{"did not purchase", rule(segment.Event{Event: "purchase", Did: false, WithinDays: 30}), others},
		{"did add to cart", rule(segment.Event{Event: "cart_add", Did: true, WithinDays: 30}),
			[]string{"cart-now", "cart-edge"}},
		{"abandoned cart", rule(segment.AbandonedCart{WithinDays: 30}), []string{"cart-now", "cart-edge"}},
		{"purchase count", rule(segment.PurchaseCount{Op: "gte", Value: 1, WithinDays: 30}), inWindow},
		{"total spent", rule(segment.TotalSpent{Op: "gte", AmountTRY: 500, WithinDays: 30}), inWindow},
		{"signed up within", rule(segment.SignedUp{Op: "within", Days: 30}), inWindow},
		{"signed up before", rule(segment.SignedUp{Op: "before", Days: 30}),
			[]string{"buy-older", "cart-now", "cart-edge", "cart-older", "cart-future"}},
	})
}

func TestAbandonedCart(t *testing.T) {
	with := func(name string, events ...event) user { return user{name: name, events: events} }
	d := newDatabase(t,
		with("cart only", cart(5*day)),
		with("bought after", cart(5*day), purchase(3*day, "10")),
		with("bought before", purchase(20*day, "10"), cart(5*day)),
		with("new cart since", cart(10*day), purchase(8*day, "10"), cart(2*day)),
		with("cart too old", cart(31*day)),
		with("bought at once", cart(5*day), purchase(5*day, "10")),
		with("bought in the future", cart(5*day), purchase(-day, "10")),
		with("no events"),
	)
	d.check(t, []ruleTest{{"abandoned cart", rule(segment.AbandonedCart{WithinDays: 30}),
		[]string{"cart only", "bought before", "new cart since", "bought in the future"}}})
}

// The two ways to read "didn't buy", on the seeded customers. DECISIONS.md, entry 5,
// has the numbers. The seed gives the same people whatever its now is, as long as
// the rule has the same one.
func TestTwoReadingsOfDidNotBuy(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	if err := seed.Run(ctx, pool, now); err != nil {
		t.Fatal(err)
	}
	istanbul := inCity("İstanbul").Conditions[0]
	for _, tt := range []struct {
		name string
		rule segment.Rule
		want audience.Counts
	}{
		{"nothing since the latest cart add", rule(istanbul, segment.AbandonedCart{WithinDays: 30}),
			audience.Counts{Matching: 351, SMS: 233, Email: 287}},
		{"nothing in the whole window", rule(istanbul,
			segment.Event{Event: "cart_add", Did: true, WithinDays: 30},
			segment.Event{Event: "purchase", Did: false, WithinDays: 30}),
			audience.Counts{Matching: 206, SMS: 138, Email: 169}},
	} {
		if got, err := audience.Count(ctx, pool, tt.rule, now); err != nil || got != tt.want {
			t.Errorf("%s: %+v, %v, want %+v", tt.name, got, err, tt.want)
		}
	}
}

func TestCountsAndAmounts(t *testing.T) {
	d := newDatabase(t,
		user{name: "none", events: []event{{"cart_add", day, "1000"}, purchase(31*day, "1000")}},
		user{name: "under", events: []event{purchase(day, "499.99")}},
		user{name: "exact", events: []event{purchase(day, "500.00")}},
		user{name: "split", events: []event{purchase(day, "250"), purchase(2*day, "250")}},
		user{name: "over", events: []event{purchase(day, "500.01")}},
	)
	count := func(op string, value int) segment.Rule {
		return rule(segment.PurchaseCount{Op: op, Value: value, WithinDays: 30})
	}
	spent := func(op string, try int) segment.Rule {
		return rule(segment.TotalSpent{Op: op, AmountTRY: try, WithinDays: 30})
	}
	d.check(t, []ruleTest{
		{"at most 0 purchases", count("lte", 0), []string{"none"}},
		{"at most 1 purchase", count("lte", 1), []string{"none", "under", "exact", "over"}},
		{"at least 2 purchases", count("gte", 2), []string{"split"}},
		{"at least 500", spent("gte", 500), []string{"exact", "split", "over"}},
		{"at most 500", spent("lte", 500), []string{"none", "under", "exact", "split"}},
		{"at most 0", spent("lte", 0), []string{"none"}},
	})
}

func TestCitiesAndCombinedConditions(t *testing.T) {
	d := newDatabase(t,
		user{name: "istanbul buyer", events: []event{purchase(day, "10")}},
		user{name: "istanbul"},
		user{name: "ankara buyer", city: "Ankara", events: []event{purchase(day, "10")}},
		user{name: "izmir", city: "İzmir"},
	)
	in := segment.City{Op: "in", Values: []string{"İstanbul", "İzmir"}}
	bought := segment.Event{Event: "purchase", Did: true, WithinDays: 30}
	d.check(t, []ruleTest{
		{"everyone", rule(), []string{"istanbul buyer", "istanbul", "ankara buyer", "izmir"}},
		{"in", rule(in), []string{"istanbul buyer", "istanbul", "izmir"}},
		{"not in", rule(segment.City{Op: "not_in", Values: in.Values}), []string{"ankara buyer"}},
		{"both conditions", rule(in, bought), []string{"istanbul buyer"}},
	})
}

// consenting has one user for each way consent can be recorded, in two cities.
// More of them agreed to SMS than to email, so that the two counts can't be
// swapped unnoticed. The first user is rewritten last, so that the table's own
// order isn't the order of the IDs.
func consenting(t *testing.T) database {
	t.Helper()
	d := newDatabase(t,
		user{name: "sms", consents: map[channel.Channel]bool{channel.SMS: true, channel.Email: false}},
		user{name: "no row"},
		user{name: "refused", city: "Ankara", consents: map[channel.Channel]bool{channel.SMS: false, channel.Email: false}},
		user{name: "email", city: "Ankara", consents: map[channel.Channel]bool{channel.Email: true}},
		user{name: "both", consents: map[channel.Channel]bool{channel.SMS: true, channel.Email: true}},
		user{name: "texter", city: "Ankara", consents: map[channel.Channel]bool{channel.SMS: true}},
	)
	if _, err := d.Exec(context.Background(), `UPDATE users SET city = city WHERE first_name = 'sms'`); err != nil {
		t.Fatalf("reorder users: %v", err)
	}
	return d
}

// inCity is a rule that keeps some of the consenting users and excludes others.
func inCity(city string) segment.Rule {
	return rule(segment.City{Op: "in", Values: []string{city}})
}

func (d database) person(name, city, recipient string) audience.Person {
	return audience.Person{UserID: d.ids[name], FirstName: name, City: city, Recipient: recipient}
}

func TestConsent(t *testing.T) {
	d := consenting(t)
	ctx := context.Background()

	for _, tt := range []struct {
		rule       segment.Rule
		counts     audience.Counts
		sms, email []audience.Person
	}{
		{
			rule:   rule(),
			counts: audience.Counts{Matching: 6, SMS: 3, Email: 2},
			sms: []audience.Person{d.person("sms", "İstanbul", "phone-sms"),
				d.person("both", "İstanbul", "phone-both"), d.person("texter", "Ankara", "phone-texter")},
			email: []audience.Person{d.person("email", "Ankara", "email@example.test"),
				d.person("both", "İstanbul", "both@example.test")},
		},
		{
			rule:   inCity("İstanbul"),
			counts: audience.Counts{Matching: 3, SMS: 2, Email: 1},
			sms: []audience.Person{d.person("sms", "İstanbul", "phone-sms"),
				d.person("both", "İstanbul", "phone-both")},
			email: []audience.Person{d.person("both", "İstanbul", "both@example.test")},
		},
		{rule: inCity("İzmir")},
	} {
		cities := tt.rule.Describe()
		counts, err := audience.Count(ctx, d, tt.rule, now)
		if err != nil || counts != tt.counts {
			t.Errorf("%s: Count = %+v, %v, want %+v", cities, counts, err, tt.counts)
		}
		for ch, want := range map[channel.Channel][]audience.Person{channel.SMS: tt.sms, channel.Email: tt.email} {
			got, err := audience.People(ctx, d, tt.rule, now, ch)
			if err != nil || !slices.Equal(got, want) {
				t.Errorf("%s: People(%s) = %+v, %v, want %+v", cities, ch, got, err, want)
			}
		}
	}

	ids, err := audience.IDs(ctx, d, rule(), now)
	if err != nil || len(ids) != 6 {
		t.Errorf("IDs = %v, %v, want all 6 whatever their consent", ids, err)
	}
}

func TestPeopleRejectsUnknownChannel(t *testing.T) {
	// Without a database, a query would panic.
	people, err := audience.People(context.Background(), nil, rule(), now, "push")
	if err == nil || people != nil {
		t.Errorf("People = %v, %v, want an error", people, err)
	}
}

// A list that is cut short must not look like the whole audience.
func TestPeopleReportsDatabaseErrors(t *testing.T) {
	d := consenting(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	people, err := audience.People(ctx, d, rule(), now, channel.SMS)
	if people != nil || err == nil || !strings.HasPrefix(err.Error(), "select people: ") {
		t.Errorf("People = %v, %v, want no people and an error", people, err)
	}
}

func TestInvalidRulesAreRefused(t *testing.T) {
	ctx := context.Background()
	for name, condition := range map[string]segment.Condition{
		"not in no city":           segment.City{Op: "not_in", Values: []string{}},
		"did not, negative window": segment.Event{Event: "purchase", Did: false, WithinDays: -1},
		"at least 0 purchases":     segment.PurchaseCount{Op: "gte", Value: 0, WithinDays: 30},
		"days overflow a Duration": segment.SignedUp{Op: "before", Days: 200_000},
		"unknown op":               segment.City{Op: "eq", Values: []string{"İzmir"}},
	} {
		t.Run(name, func(t *testing.T) {
			// Without a database, a query would panic.
			invalid := rule(condition)
			refused := func(function, action string, nothing bool, err error) {
				t.Helper()
				if !nothing || err == nil || err.Error() != action+": "+invalid.Validate().Error() {
					t.Errorf("%s: error %v, want the validation error and no result", function, err)
				}
			}
			counts, err := audience.Count(ctx, nil, invalid, now)
			refused("Count", "count audience", counts == audience.Counts{}, err)
			people, err := audience.People(ctx, nil, invalid, now, channel.SMS)
			refused("People", "select people", people == nil, err)
			ids, err := audience.IDs(ctx, nil, invalid, now)
			refused("IDs", "select user IDs", ids == nil, err)
		})
	}
}
