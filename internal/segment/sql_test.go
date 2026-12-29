package segment_test

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"campaigncomposer/internal/segment"
	"campaigncomposer/internal/testdb"
)

var sqlNow = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

func TestEmptyRuleIsEveryone(t *testing.T) {
	sql, args := segment.Rule{}.Where(sqlNow, 1)
	if sql != "TRUE" || len(args) != 0 {
		t.Errorf("Where = %q with %v, want TRUE without arguments", sql, args)
	}
}

func TestPlaceholdersStartAtFirstArg(t *testing.T) {
	pool := testdb.New(t)
	rule := segment.Rule{Conditions: []segment.Condition{
		segment.City{Op: "in", Values: []string{"İzmir"}},
		segment.Event{Event: "purchase", Did: false, WithinDays: 7},
		segment.AbandonedCart{WithinDays: 7},
		segment.PurchaseCount{Op: "lte", Value: 1, WithinDays: 7},
		segment.TotalSpent{Op: "gte", AmountTRY: 1, WithinDays: 7},
		segment.SignedUp{Op: "before", Days: 7},
	}}
	where, args := rule.Where(sqlNow, 4)

	used := map[int]bool{}
	for _, match := range regexp.MustCompile(`\$(\d+)`).FindAllStringSubmatch(where, -1) {
		n, _ := strconv.Atoi(match[1])
		used[n] = true
	}
	for i := range args {
		if !used[4+i] {
			t.Errorf("$%d is not used in %s", 4+i, where)
		}
	}
	if len(used) != len(args) {
		t.Errorf("%d placeholders for %d arguments in %s", len(used), len(args), where)
	}

	// The server rejects the query unless every parameter up to the last one fits.
	query := "SELECT count(*) FROM users u WHERE u.city <> $1 AND u.city <> $2 AND u.city <> $3 AND " + where
	var n int
	err := pool.QueryRow(context.Background(), query, append([]any{"a", "b", "c"}, args...)...).Scan(&n)
	if err != nil {
		t.Errorf("run %s: %v", query, err)
	}
}

func TestUnknownNamesMatchNobody(t *testing.T) {
	tests := map[string]segment.Condition{
		"no city op":             segment.City{Values: []string{"İzmir"}},
		"city op in capitals":    segment.City{Op: "IN", Values: []string{"İzmir"}},
		"event, did":             segment.Event{Event: "view", Did: true, WithinDays: 7},
		"event, did not":         segment.Event{Event: "view", Did: false, WithinDays: 7},
		"purchase count op":      segment.PurchaseCount{Op: "eq", Value: 1, WithinDays: 7},
		"total spent op":         segment.TotalSpent{AmountTRY: 1, WithinDays: 7},
		"signed up op":           segment.SignedUp{Op: "after", Days: 7},
		"a condition left empty": nil,
	}
	for name, condition := range tests {
		rule := segment.Rule{Conditions: []segment.Condition{condition}}
		if sql, args := rule.Where(sqlNow, 1); sql != "(FALSE)" || len(args) != 0 {
			t.Errorf("%s: Where = %q with %v, want (FALSE) without arguments", name, sql, args)
		}
	}
}

func TestUnknownNameOutweighsGoodCondition(t *testing.T) {
	pool := testdb.New(t)
	_, err := pool.Exec(context.Background(), `INSERT INTO users (email, phone, city, signed_up_at)
		VALUES ('a@example.test', 'phone-a', 'İzmir', $1)`, sqlNow.Add(-time.Hour))
	if err != nil {
		t.Fatalf("add user: %v", err)
	}
	good := segment.SignedUp{Op: "within", Days: 7}
	for _, tt := range []struct {
		conditions []segment.Condition
		want       int
	}{
		{[]segment.Condition{good}, 1},
		{[]segment.Condition{segment.City{Op: "eq", Values: []string{"İzmir"}}, good}, 0},
	} {
		where, args := segment.Rule{Conditions: tt.conditions}.Where(sqlNow, 1)
		var n int
		err := pool.QueryRow(context.Background(), "SELECT count(*) FROM users u WHERE "+where, args...).Scan(&n)
		if err != nil || n != tt.want {
			t.Errorf("%s matched %d users, %v, want %d", where, n, err, tt.want)
		}
	}
}

func TestTextNeverReachesSQL(t *testing.T) {
	pool := testdb.New(t)
	const hostile = "x'; DROP TABLE users;--"
	for _, condition := range []segment.Condition{
		segment.City{Op: "in", Values: []string{hostile}},
		segment.City{Op: hostile, Values: []string{hostile}},
		segment.Event{Event: hostile, Did: true, WithinDays: 7},
		segment.PurchaseCount{Op: hostile, WithinDays: 7},
		segment.TotalSpent{Op: hostile, WithinDays: 7},
		segment.SignedUp{Op: hostile, Days: 7},
	} {
		where, args := segment.Rule{Conditions: []segment.Condition{condition}}.Where(sqlNow, 1)
		if strings.Contains(where, "DROP") {
			t.Fatalf("%s: rule text is in the SQL: %s", condition.Kind(), where)
		}
		rows, err := pool.Query(context.Background(), "SELECT u.id FROM users u WHERE "+where, args...)
		if err != nil {
			t.Fatalf("%s: %v", condition.Kind(), err)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			t.Fatalf("%s: %v", condition.Kind(), err)
		}
		// The value has to arrive as data, not be dropped on the way.
		if city, ok := condition.(segment.City); ok && city.Op == "in" {
			if len(args) != 1 || !slices.Equal(args[0].([]string), city.Values) {
				t.Errorf("city arguments = %v, want the values", args)
			}
		}
	}
	if _, err := pool.Exec(context.Background(), "SELECT FROM users"); err != nil {
		t.Errorf("users table: %v", err)
	}
}
