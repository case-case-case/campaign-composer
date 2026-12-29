package seed_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"campaigncomposer/internal/seed"
	"campaigncomposer/internal/testdb"
)

var now = time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

func seeded(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := testdb.New(t)
	run(t, pool, now)
	return pool
}

func run(t *testing.T, pool *pgxpool.Pool, at time.Time) {
	t.Helper()
	if err := seed.Run(context.Background(), pool, at); err != nil {
		t.Fatalf("seed: %v", err)
	}
}

func count(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	return n
}

// snapshot returns every seeded row as text. Users are identified by email, not by ID.
func snapshot(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	rows, err := pool.Query(context.Background(), `
		SELECT concat_ws('|', 'user', email, first_name, last_name, phone, city, signed_up_at)
		FROM users
		UNION ALL
		SELECT concat_ws('|', 'consent', u.email, c.channel, c.granted, c.updated_at)
		FROM consents c JOIN users u ON u.id = c.user_id
		UNION ALL
		SELECT concat_ws('|', 'event', u.email, e.type, e.product_name, e.amount_try, e.occurred_at)
		FROM events e JOIN users u ON u.id = e.user_id
		ORDER BY 1`)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	return lines
}

func TestSeed(t *testing.T) {
	pool := seeded(t)

	if n := count(t, pool, `SELECT count(*) FROM users`); n != 5000 {
		t.Errorf("users = %d, want 5000", n)
	}

	groups := map[string]string{
		"no consent": `SELECT count(*) FROM users u WHERE NOT EXISTS
			(SELECT FROM consents c WHERE c.user_id = u.id AND c.granted)`,
		"SMS only": `SELECT count(*) FROM (SELECT user_id FROM consents WHERE granted
			GROUP BY user_id HAVING array_agg(channel) = '{sms}') g`,
		"email only": `SELECT count(*) FROM (SELECT user_id FROM consents WHERE granted
			GROUP BY user_id HAVING array_agg(channel) = '{email}') g`,
		"empty first name": `SELECT count(*) FROM users WHERE first_name = ''`,
	}
	for name, sql := range groups {
		if n := count(t, pool, sql); n < 50 {
			t.Errorf("%s: %d users, want at least 50", name, n)
		}
	}

	if n := count(t, pool, `SELECT max(char_length(first_name)) FROM users`); n < 20 {
		t.Errorf("longest first name has %d characters, want at least 20", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM users
		WHERE email NOT LIKE '%@example.com' OR phone NOT LIKE '+90000%'`); n != 0 {
		t.Errorf("%d users have a real-looking email or phone", n)
	}

	var oldest, newest time.Time
	err := pool.QueryRow(context.Background(),
		`SELECT min(occurred_at), max(occurred_at) FROM events`).Scan(&oldest, &newest)
	if err != nil {
		t.Fatalf("event range: %v", err)
	}
	if oldest.Before(now.Add(-90 * 24 * time.Hour)) {
		t.Errorf("oldest event is %v, more than 90 days before %v", oldest, now)
	}
	if oldest.After(now.Add(-85 * 24 * time.Hour)) {
		t.Errorf("oldest event is %v, want at least 85 days before %v", oldest, now)
	}
	if newest.After(now) {
		t.Errorf("newest event %v is after now", newest)
	}
}

// The demo and later audience rules rely on these proportions.
func TestSeedShape(t *testing.T) {
	pool := seeded(t)

	checks := []struct {
		name      string
		low, high int
		sql       string
		args      []any
	}{
		// 27 to 33% of 5000.
		{"users in İstanbul", 1350, 1650, `SELECT count(*) FROM users WHERE city = 'İstanbul'`, nil},
		// 67 to 73%.
		{"users accepting SMS", 3350, 3650,
			`SELECT count(*) FROM consents WHERE channel = 'sms' AND granted`, nil},
		// 77 to 83%.
		{"users accepting email", 3850, 4150,
			`SELECT count(*) FROM consents WHERE channel = 'email' AND granted`, nil},
		{"İstanbul users with an abandoned cart in 30 days", 100, 600, `
			SELECT count(*) FROM users u
			JOIN (SELECT user_id, max(occurred_at) AS at FROM events
				WHERE type = 'cart_add' GROUP BY user_id) cart ON cart.user_id = u.id
			WHERE u.city = 'İstanbul' AND cart.at >= $1
			AND NOT EXISTS (SELECT FROM events p WHERE p.user_id = u.id
				AND p.type = 'purchase' AND p.occurred_at >= cart.at)`,
			[]any{now.Add(-30 * 24 * time.Hour)}},
	}
	for _, c := range checks {
		if n := count(t, pool, c.sql, c.args...); n < c.low || n > c.high {
			t.Errorf("%s = %d, want %d to %d", c.name, n, c.low, c.high)
		}
	}
}

func TestSeedRunsOnce(t *testing.T) {
	pool := seeded(t)
	before := snapshot(t, pool)

	run(t, pool, now.Add(24*time.Hour))

	if !slices.Equal(before, snapshot(t, pool)) {
		t.Error("a second run changed the data")
	}
}

func TestSeedIsDeterministic(t *testing.T) {
	first, second := snapshot(t, seeded(t)), snapshot(t, seeded(t))
	if !slices.Equal(first, second) {
		t.Error("the same time gave different data in two databases")
	}
}

// A rolled-back insert uses up identity values, so IDs need not start at 1.
func TestSeedWhenIDsDoNotStartAtOne(t *testing.T) {
	pool := testdb.New(t)
	if _, err := pool.Exec(context.Background(),
		`ALTER TABLE users ALTER COLUMN id RESTART WITH 1000000`); err != nil {
		t.Fatalf("move the identity: %v", err)
	}

	run(t, pool, now)

	if !slices.Equal(snapshot(t, pool), snapshot(t, seeded(t))) {
		t.Error("the data depends on where the IDs start")
	}
}

func TestSeedLeavesNothingWhenItFails(t *testing.T) {
	pool := testdb.New(t)
	// Events are written last, so users and consents are already in when this fails.
	if _, err := pool.Exec(context.Background(),
		`ALTER TABLE events ADD CONSTRAINT refuse_all CHECK (false)`); err != nil {
		t.Fatalf("add constraint: %v", err)
	}

	if err := seed.Run(context.Background(), pool, now); err == nil {
		t.Fatal("seed succeeded, want an error")
	}

	if n := count(t, pool, `SELECT (SELECT count(*) FROM users) + (SELECT count(*) FROM consents)`); n != 0 {
		t.Errorf("%d rows left after a failed run", n)
	}
}

func TestSeedHasWindowEdges(t *testing.T) {
	pool := seeded(t)

	// The user must have no other event, so that only the window decides whether they match.
	const sql = `SELECT count(*) FROM events e JOIN users u ON u.id = e.user_id
		WHERE e.type = 'cart_add' AND e.occurred_at = $1
		AND (SELECT count(*) FROM events o WHERE o.user_id = e.user_id) = 1`
	const inIstanbul = ` AND u.city = 'İstanbul'`
	const bothChannels = ` AND (SELECT count(*) FROM consents c
		WHERE c.user_id = u.id AND c.granted) = 2`

	for _, days := range []int{7, 14, 30, 60} {
		edge := now.Add(-time.Duration(days) * 24 * time.Hour)
		sides := map[string]time.Time{"inside": edge.Add(time.Hour), "outside": edge.Add(-time.Hour)}
		for side, at := range sides {
			n := count(t, pool, sql, at)
			if n == 0 {
				t.Errorf("%d days: no cart_add 1 hour %s the window", days, side)
			}
			if count(t, pool, sql+inIstanbul, at) != n {
				t.Errorf("%d days, %s: not in İstanbul", days, side)
			}
			if count(t, pool, sql+bothChannels, at) != n {
				t.Errorf("%d days, %s: does not accept both channels", days, side)
			}
		}
	}
}
