package segment

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"campaigncomposer/internal/strictjson"
)

const (
	maxDays      = 365
	maxPurchases = 1000
	maxAmountTRY = 100_000_000
)

// readers builds each kind of condition from its JSON fields. A kind that isn't
// listed here is rejected.
var readers = map[string]func(*fields) Condition{
	City{}.Kind(): func(f *fields) Condition {
		return City{Op: f.str("op"), Values: canonicalCities(f.strings("values"))}
	},
	Event{}.Kind(): func(f *fields) Condition {
		return Event{Event: f.str("event"), Did: f.boolean("did"), WithinDays: f.integer("within_days")}
	},
	AbandonedCart{}.Kind(): func(f *fields) Condition {
		return AbandonedCart{WithinDays: f.integer("within_days")}
	},
	PurchaseCount{}.Kind(): func(f *fields) Condition {
		return PurchaseCount{Op: f.str("op"), Value: f.integer("value"), WithinDays: f.integer("within_days")}
	},
	TotalSpent{}.Kind(): func(f *fields) Condition {
		return TotalSpent{Op: f.str("op"), AmountTRY: f.integer("amount_try"), WithinDays: f.integer("within_days")}
	},
	SignedUp{}.Kind(): func(f *fields) Condition {
		return SignedUp{Op: f.str("op"), Days: f.integer("days")}
	},
}

// Kinds lists the names of all kinds of condition, in alphabetical order.
func Kinds() []string { return slices.Sorted(maps.Keys(readers)) }

// City selects users by the city they live in.
type City struct {
	Op     string   `json:"op"` // "in" or "not_in"
	Values []string `json:"values"`
}

func (City) Kind() string { return "city" }

func (c City) Validate() error {
	errs := []error{oneOf("op", c.Op, "in", "not_in")}
	if len(c.Values) == 0 {
		errs = append(errs, fieldError{"values", "must not be empty"})
	}
	for _, value := range c.Values {
		if !slices.Contains(Cities, value) {
			errs = append(errs, fieldError{"values", strictjson.Quote(value) + " is not a known city"})
		}
	}
	return errors.Join(errs...)
}

// Event selects users who did, or didn't, add to cart or purchase recently.
type Event struct {
	Event      string `json:"event"` // "cart_add" or "purchase"
	Did        bool   `json:"did"`
	WithinDays int    `json:"within_days"`
}

func (Event) Kind() string { return "event" }

func (e Event) Validate() error {
	return errors.Join(
		oneOf("event", e.Event, "cart_add", "purchase"),
		between("within_days", e.WithinDays, 1, maxDays),
	)
}

// AbandonedCart selects users who added to cart recently and have not
// purchased anything since the latest cart add.
type AbandonedCart struct {
	WithinDays int `json:"within_days"`
}

func (AbandonedCart) Kind() string { return "abandoned_cart" }

func (a AbandonedCart) Validate() error {
	return between("within_days", a.WithinDays, 1, maxDays)
}

// PurchaseCount selects users by how many purchases they made recently.
type PurchaseCount struct {
	Op         string `json:"op"` // "gte" or "lte"
	Value      int    `json:"value"`
	WithinDays int    `json:"within_days"`
}

func (PurchaseCount) Kind() string { return "purchase_count" }

func (p PurchaseCount) Validate() error {
	return errors.Join(
		oneOf("op", p.Op, "gte", "lte"),
		between("value", p.Value, lowest(p.Op), maxPurchases),
		between("within_days", p.WithinDays, 1, maxDays),
	)
}

// TotalSpent selects users by how much they purchased recently, in whole lira.
type TotalSpent struct {
	Op         string `json:"op"` // "gte" or "lte"
	AmountTRY  int    `json:"amount_try"`
	WithinDays int    `json:"within_days"`
}

func (TotalSpent) Kind() string { return "total_spent" }

func (t TotalSpent) Validate() error {
	return errors.Join(
		oneOf("op", t.Op, "gte", "lte"),
		between("amount_try", t.AmountTRY, lowest(t.Op), maxAmountTRY),
		between("within_days", t.WithinDays, 1, maxDays),
	)
}

// SignedUp selects users by how long ago they signed up.
type SignedUp struct {
	Op   string `json:"op"` // "within" or "before"
	Days int    `json:"days"`
}

func (SignedUp) Kind() string { return "signed_up" }

func (s SignedUp) Validate() error {
	return errors.Join(
		oneOf("op", s.Op, "within", "before"),
		between("days", s.Days, 1, maxDays),
	)
}

// lowest is the smallest number a comparison may use. "At least 0" is true for
// everyone, while "at most 0" means none.
func lowest(op string) int {
	if op == "gte" {
		return 1
	}
	return 0
}

func oneOf(field, value, first, second string) error {
	if value == first || value == second {
		return nil
	}
	return fieldError{field, fmt.Sprintf("must be %q or %q", first, second)}
}

func between(field string, value, low, high int) error {
	if value >= low && value <= high {
		return nil
	}
	return fieldError{field, fmt.Sprintf("must be between %d and %d", low, high)}
}
