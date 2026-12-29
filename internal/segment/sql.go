package segment

import (
	"strconv"
	"strings"
	"time"
)

// never is what a condition matches when it has a name we don't know. Falling
// through to one of the known names could select people nobody asked for.
const never = "FALSE"

// Where returns the SQL test a user of the table aliased u has to pass, and the
// values of its placeholders, which are numbered from firstArg. Callers must
// validate the rule first. Where only makes unknown names match nobody: other
// invalid values, such as an empty list of excluded cities, can match everyone.
func (r Rule) Where(now time.Time, firstArg int) (string, []any) {
	if len(r.Conditions) == 0 {
		return "TRUE", nil
	}
	a := &args{first: firstArg}
	parts := make([]string, len(r.Conditions))
	for i, condition := range r.Conditions {
		part := never
		if condition != nil {
			part = condition.where(a, now)
		}
		parts[i] = "(" + part + ")"
	}
	return strings.Join(parts, " AND "), a.values
}

// args collects the values of the placeholders.
type args struct {
	first  int
	values []any
}

// add keeps a value and returns its placeholder. PostgreSQL rejects a value that
// the SQL doesn't use, so only add one that goes into the returned fragment.
func (a *args) add(value any) string {
	a.values = append(a.values, value)
	return "$" + strconv.Itoa(a.first+len(a.values)-1)
}

// window limits a time column to the last days×24 hours, both ends included.
func (a *args) window(column string, now time.Time, days int) string {
	return column + " BETWEEN " + a.add(cutoff(now, days)) + " AND " + a.add(now)
}

func cutoff(now time.Time, days int) time.Time {
	return now.Add(-time.Duration(days) * 24 * time.Hour)
}

func (c City) where(a *args, _ time.Time) string {
	switch c.Op {
	case "in":
		return "u.city = ANY(" + a.add(c.Values) + "::text[])"
	case "not_in":
		return "u.city <> ALL(" + a.add(c.Values) + "::text[])"
	}
	return never
}

func (e Event) where(a *args, now time.Time) string {
	if e.Event != "cart_add" && e.Event != "purchase" {
		return never
	}
	exists := "EXISTS (SELECT FROM events e WHERE e.user_id = u.id AND e.type = " + a.add(e.Event) +
		" AND " + a.window("e.occurred_at", now, e.WithinDays) + ")"
	if e.Did {
		return exists
	}
	return "NOT " + exists
}

// A cart add with no purchase at or after it, up to now. If any cart add in the
// window passes, so does the latest one.
func (a AbandonedCart) where(bind *args, now time.Time) string {
	since, until := bind.add(cutoff(now, a.WithinDays)), bind.add(now)
	return "EXISTS (SELECT FROM events c WHERE c.user_id = u.id AND c.type = 'cart_add'" +
		" AND c.occurred_at BETWEEN " + since + " AND " + until +
		" AND NOT EXISTS (SELECT FROM events p WHERE p.user_id = u.id AND p.type = 'purchase'" +
		" AND p.occurred_at BETWEEN c.occurred_at AND " + until + "))"
}

func (p PurchaseCount) where(a *args, now time.Time) string {
	return purchases(a, now, "count(*)", p.Op, p.Value, p.WithinDays)
}

func (t TotalSpent) where(a *args, now time.Time) string {
	// Without coalesce, the sum of no purchases is NULL and "at most" would miss them.
	return purchases(a, now, "coalesce(sum(e.amount_try), 0)", t.Op, t.AmountTRY, t.WithinDays)
}

// purchases compares an aggregate of a user's recent purchases with a limit.
func purchases(a *args, now time.Time, aggregate, op string, limit, days int) string {
	var comparison string
	switch op {
	case "gte":
		comparison = " >= "
	case "lte":
		comparison = " <= "
	default:
		return never
	}
	return "(SELECT " + aggregate + " FROM events e WHERE e.user_id = u.id AND e.type = 'purchase'" +
		" AND " + a.window("e.occurred_at", now, days) + ")" + comparison + a.add(limit)
}

func (s SignedUp) where(a *args, now time.Time) string {
	switch s.Op {
	case "within":
		return a.window("u.signed_up_at", now, s.Days)
	case "before":
		return "u.signed_up_at < " + a.add(cutoff(now, s.Days))
	}
	return never
}
