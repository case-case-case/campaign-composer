package eval

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/db"
	"campaigncomposer/internal/seed"
	"campaigncomposer/internal/segment"
)

const (
	day = 24 * time.Hour

	// seedDays is how far back the events of the seed go.
	seedDays = 90
)

// Now is the time of every eval, for the customers and for the rules, so that
// two results can be compared.
var Now = time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

// prepare fills an empty database with the customers of an eval. It refuses any
// other database: the app's own has other customers, and real campaigns.
func prepare(ctx context.Context, url string, file File) (*pgxpool.Pool, error) {
	pool, err := db.Open(ctx, url)
	if err != nil {
		return nil, err
	}
	if err := fill(ctx, pool, url, file); err != nil {
		pool.Close()
		return nil, fmt.Errorf("prepare the eval's database: %w", err)
	}
	return pool, nil
}

func fill(ctx context.Context, pool *pgxpool.Pool, url string, file File) error {
	var used bool
	if err := pool.QueryRow(ctx, `SELECT to_regclass('users') IS NOT NULL`).Scan(&used); err != nil {
		return err
	}
	if used {
		return errors.New("it isn't empty, and an eval needs one of its own")
	}
	if err := db.Migrate(ctx, url); err != nil {
		return err
	}
	if err := seed.Run(ctx, pool, Now); err != nil {
		return err
	}
	return addOldBuyers(ctx, pool, longWindows(file))
}

// longWindows lists the periods in the expected rules that reach to the end of
// the seed's events or further. Among the seeded people alone, 90 days and 365
// days select the same ones, and an answer with the wrong one would look right.
func longWindows(file File) []int {
	var list []int
	for _, c := range file.Cases {
		for _, rule := range c.rules {
			for _, condition := range rule.Conditions {
				if days := window(condition); days >= seedDays && !slices.Contains(list, days) {
					list = append(list, days)
				}
			}
		}
	}
	slices.Sort(list)
	return list
}

// window is the period of a condition in days, or 0 if it has none.
func window(condition segment.Condition) int {
	switch c := condition.(type) {
	case segment.Event:
		return c.WithinDays
	case segment.AbandonedCart:
		return c.WithinDays
	case segment.PurchaseCount:
		return c.WithinDays
	case segment.TotalSpent:
		return c.WithinDays
	case segment.SignedUp:
		return c.Days
	}
	return 0
}

// addedEmail tells the people whom an eval adds from those of the seed.
func addedEmail(number string) string { return "eval" + number + "@example.com" }

// addOldBuyers adds people to every city who did something one hour inside or
// outside of a window: one cheap purchase, a cart add, or five expensive
// purchases. The last ones have also just bought something, so that "at least 1
// and at most 2" depends on both of its windows.
func addOldBuyers(ctx context.Context, pool *pgxpool.Pool, windows []int) error {
	kinds := []struct {
		event  string
		amount string
		times  int
		recent int // cheap purchases an hour ago
	}{{"purchase", "149.90", 1, 0}, {"cart_add", "149.90", 1, 0}, {"purchase", "32999.00", 5, 1}}

	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		n := 0
		for _, days := range windows {
			for _, offset := range []time.Duration{time.Hour, -time.Hour} {
				for _, city := range segment.Cities {
					for _, k := range kinds {
						n++
						_, err := tx.Exec(ctx, `WITH person AS (
								INSERT INTO users (first_name, last_name, email, phone, city, signed_up_at)
								VALUES ('Deniz', 'Kaya', $1, $2, $3, $4) RETURNING id),
							agreed AS (
								INSERT INTO consents (user_id, channel, granted) SELECT id, unnest($5::text[]), true FROM person)
							INSERT INTO events (user_id, type, product_name, amount_try, occurred_at)
								SELECT id, $6, 'Eval', $7::numeric, $8::timestamptz FROM person, generate_series(1, $9::int)
								UNION ALL
								SELECT id, 'purchase', 'Eval', 149.90, $10 FROM person, generate_series(1, $11::int)`,
							addedEmail(strconv.Itoa(n)), fmt.Sprintf("+90000%07d", 9_000_000+n), city, Now.Add(-400*day),
							channel.All, k.event, k.amount, Now.Add(-time.Duration(days)*day+offset), k.times,
							Now.Add(-time.Hour), k.recent)
						if err != nil {
							return fmt.Errorf("add people: %w", err)
						}
					}
				}
			}
		}
		return nil
	})
}
