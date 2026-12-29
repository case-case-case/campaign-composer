// Package seed fills an empty database with fake users and their activity.
package seed

import (
	"context"
	"fmt"
	"math/big"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/segment"
)

const (
	userCount = 5000
	day       = 24 * time.Hour
	history   = 90 * day // how far back events go
	istanbul  = "İstanbul"
)

// edgeWindows are the day counts that briefs commonly ask about.
var edgeWindows = []int{7, 14, 30, 60}

var firstNames = []string{
	"Ahmet", "Mehmet", "Mustafa", "Ali", "Hüseyin", "Hasan", "İbrahim", "Ömer",
	"Yusuf", "Murat", "Emre", "Burak", "Can", "Oğuz", "Çağlar", "Barış",
	"Ayşe", "Fatma", "Emine", "Hatice", "Zeynep", "Elif", "Merve", "Büşra",
	"Esra", "Özlem", "Gül", "Şeyma", "İrem", "Ece", "Deniz", "Selin",
}

// longFirstNames test the length limits of personalised messages.
var longFirstNames = []string{
	"Muhammed Abdurrahman", "Fatma Zehra Gülbahar Nur", "Mehmet Selahattin Alparslan",
}

var lastNames = []string{
	"Yılmaz", "Kaya", "Demir", "Şahin", "Çelik", "Yıldız", "Yıldırım", "Öztürk",
	"Aydın", "Özdemir", "Arslan", "Doğan", "Kılıç", "Aslan", "Çetin", "Kara",
	"Koç", "Kurt", "Özkan", "Şimşek", "Polat", "Korkmaz", "Güneş", "Aktaş",
}

var otherCities = slices.DeleteFunc(slices.Clone(segment.Cities),
	func(c string) bool { return c == istanbul })

// Prices are in kuruş, so that amounts stay exact.
var products = []struct {
	name  string
	price int64
}{
	{"Phone case", 14990}, {"Coffee beans", 32950}, {"T-shirt", 39900},
	{"Book set", 54900}, {"Backpack", 89900}, {"Running shoes", 249900},
	{"Headphones", 329900}, {"Coffee machine", 749900}, {"Smartphone", 1899900},
	{"Laptop", 3299900},
}

type user struct {
	firstName, lastName, email, phone, city string

	signedUpAt time.Time
	consents   []consent
	events     []event
}

type consent struct {
	channel channel.Channel
	granted bool
}

type event struct {
	kind, product string
	kurus         int64
	at            time.Time
}

// Run adds the fake data in one transaction, or does nothing if there are users
// already. The same now always gives the same data.
func Run(ctx context.Context, pool *pgxpool.Pool, now time.Time) error {
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		var seeded bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM users)`).Scan(&seeded); err != nil {
			return err
		}
		if seeded {
			return nil
		}
		// PostgreSQL keeps microseconds, so finer parts of now are dropped here.
		return write(ctx, tx, generate(now.UTC().Truncate(time.Microsecond)))
	})
	if err != nil {
		return fmt.Errorf("seed database: %w", err)
	}
	return nil
}

func generate(now time.Time) []user {
	rng := rand.New(rand.NewPCG(20261229, 5000))

	users := make([]user, userCount)
	for i := range users {
		u := &users[i]
		u.firstName = firstName(rng)
		u.lastName = pick(rng, lastNames)
		// example.com and +90 000 can never reach a real person.
		u.email = fmt.Sprintf("user%d@example.com", i+1)
		u.phone = fmt.Sprintf("+90000%07d", i+1)
		u.city = city(rng)
		u.signedUpAt = now.Add(-between(rng, day, 730*day))
		u.consents = consents(rng)
		u.events = activity(rng, now, u.signedUpAt)
	}
	addWindowEdges(users, now)
	return users
}

func firstName(rng *rand.Rand) string {
	switch r := rng.Float64(); {
	case r < 0.03:
		return ""
	case r < 0.04:
		return pick(rng, longFirstNames)
	default:
		return pick(rng, firstNames)
	}
}

// city puts about 30% of users in İstanbul and spreads the rest evenly.
func city(rng *rand.Rand) string {
	if rng.Float64() < 0.3 {
		return istanbul
	}
	return pick(rng, otherCities)
}

// consents says yes to SMS for about 70% of users and to email for about 80%.
// A refusal is stored either as a row or as no row, because both occur.
func consents(rng *rand.Rand) []consent {
	rates := map[channel.Channel]float64{channel.SMS: 0.7, channel.Email: 0.8}

	var list []consent
	for _, c := range channel.All {
		granted := rng.Float64() < rates[c]
		if granted || rng.Float64() < 0.5 {
			list = append(list, consent{channel: c, granted: granted})
		}
	}
	return list
}

// activity makes cart adds, some followed by a purchase, and a few purchases
// without one. A quarter of users have none.
func activity(rng *rand.Rand, now, signedUpAt time.Time) []event {
	if rng.Float64() < 0.25 {
		return nil
	}
	from := now.Add(-history)
	if signedUpAt.After(from) {
		from = signedUpAt
	}
	anyTime := func() time.Time { return from.Add(between(rng, 0, now.Sub(from))) }

	var events []event
	add := func(kind string, product int, at time.Time) {
		p := products[product]
		events = append(events, event{kind: kind, product: p.name, kurus: p.price, at: at})
	}

	for range 1 + rng.IntN(5) {
		product, at := rng.IntN(len(products)), anyTime()
		add("cart_add", product, at)
		bought := at.Add(between(rng, time.Minute, 3*day))
		if rng.Float64() < 0.5 && !bought.After(now) {
			add("purchase", product, bought)
		}
	}
	for range rng.IntN(3) {
		add("purchase", rng.IntN(len(products)), anyTime())
	}
	return events
}

// addWindowEdges gives the first users a single cart add each, one hour inside or
// outside a common window, so that a rule with a wrong boundary selects the
// wrong people. They are in İstanbul and accept both channels.
func addWindowEdges(users []user, now time.Time) {
	i := 0
	for _, days := range edgeWindows {
		for _, offset := range []time.Duration{time.Hour, -time.Hour} {
			u := &users[i]
			u.city = istanbul
			u.signedUpAt = now.Add(-365 * day)
			u.consents = []consent{{channel.SMS, true}, {channel.Email, true}}
			u.events = []event{{
				kind:    "cart_add",
				product: products[0].name,
				kurus:   products[0].price,
				at:      now.Add(-time.Duration(days)*day + offset),
			}}
			i++
		}
	}
}

func write(ctx context.Context, tx pgx.Tx, users []user) error {
	_, err := tx.CopyFrom(ctx, pgx.Identifier{"users"},
		[]string{"first_name", "last_name", "email", "phone", "city", "signed_up_at"},
		pgx.CopyFromSlice(len(users), func(i int) ([]any, error) {
			u := users[i]
			return []any{u.firstName, u.lastName, u.email, u.phone, u.city, u.signedUpAt}, nil
		}))
	if err != nil {
		return fmt.Errorf("copy users: %w", err)
	}

	// IDs need not start at 1, so read the real ones back.
	ids, err := userIDs(ctx, tx)
	if err != nil {
		return fmt.Errorf("read user IDs: %w", err)
	}

	var consentRows, eventRows [][]any
	for _, u := range users {
		id := ids[u.email]
		for _, c := range u.consents {
			consentRows = append(consentRows, []any{id, string(c.channel), c.granted, u.signedUpAt})
		}
		for _, e := range u.events {
			amount := pgtype.Numeric{Int: big.NewInt(e.kurus), Exp: -2, Valid: true}
			eventRows = append(eventRows, []any{id, e.kind, e.product, amount, e.at})
		}
	}

	_, err = tx.CopyFrom(ctx, pgx.Identifier{"consents"},
		[]string{"user_id", "channel", "granted", "updated_at"}, pgx.CopyFromRows(consentRows))
	if err != nil {
		return fmt.Errorf("copy consents: %w", err)
	}
	_, err = tx.CopyFrom(ctx, pgx.Identifier{"events"},
		[]string{"user_id", "type", "product_name", "amount_try", "occurred_at"}, pgx.CopyFromRows(eventRows))
	if err != nil {
		return fmt.Errorf("copy events: %w", err)
	}
	return nil
}

func userIDs(ctx context.Context, tx pgx.Tx) (map[string]int64, error) {
	rows, err := tx.Query(ctx, `SELECT email, id FROM users`)
	if err != nil {
		return nil, err
	}
	ids := make(map[string]int64, userCount)
	var email string
	var id int64
	_, err = pgx.ForEachRow(rows, []any{&email, &id}, func() error {
		ids[email] = id
		return nil
	})
	return ids, err
}

func pick(rng *rand.Rand, list []string) string {
	return list[rng.IntN(len(list))]
}

// between returns a duration from low up to, but not including, high.
func between(rng *rand.Rand, low, high time.Duration) time.Duration {
	return low + time.Duration(rng.Int64N(int64(high-low)))
}
