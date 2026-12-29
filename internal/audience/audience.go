// Package audience counts and selects the people a segment rule reaches. Those
// that People returns will get a message.
package audience

import (
	"context"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/content"
	"campaigncomposer/internal/db"
	"campaigncomposer/internal/segment"
)

// Counts says how many people a rule matches, and how many of them may be sent
// to on each channel.
type Counts struct {
	Matching int `json:"matching"`
	SMS      int `json:"sms"`
	Email    int `json:"email"`
}

// Person is one matching user.
type Person struct {
	UserID    int64
	FirstName string
	City      string
	Recipient string // phone number or email address
}

// Count counts in one query, so that the numbers come from the same moment.
func Count(ctx context.Context, q db.Querier, rule segment.Rule, now time.Time) (Counts, error) {
	where, args, err := condition(rule, now, 3)
	if err != nil {
		return Counts{}, fmt.Errorf("count audience: %w", err)
	}
	var c Counts
	err = q.QueryRow(ctx, `SELECT count(*),
		count(*) FILTER (WHERE `+consented("$1")+`),
		count(*) FILTER (WHERE `+consented("$2")+`)
		FROM users u WHERE `+where,
		append([]any{channel.SMS, channel.Email}, args...)...).Scan(&c.Matching, &c.SMS, &c.Email)
	if err != nil {
		return Counts{}, fmt.Errorf("count audience: %w", err)
	}
	return c, nil
}

// People returns the matching users who have consent for the channel, ordered
// by user ID.
func People(ctx context.Context, q db.Querier, rule segment.Rule, now time.Time, ch channel.Channel) ([]Person, error) {
	var recipient string
	switch ch {
	case channel.SMS:
		recipient = "u.phone"
	case channel.Email:
		recipient = "u.email"
	default:
		return nil, fmt.Errorf("select people: unknown channel %q", ch)
	}
	where, args, err := condition(rule, now, 2)
	if err != nil {
		return nil, fmt.Errorf("select people: %w", err)
	}
	return people(ctx, q, "select people", `SELECT u.id, u.first_name, u.city, `+recipient+`
		FROM users u WHERE `+consented("$1")+` AND `+where+`
		ORDER BY u.id`, append([]any{ch}, args...))
}

// Longest returns the values of the person for whom text is longest once it is
// rendered, among those People returns. Ties go to the lowest user ID. It is
// empty when nobody can be reached or the text is the same for everyone.
func Longest(ctx context.Context, q db.Querier, rule segment.Rule, now time.Time, ch channel.Channel, text string) (content.Values, error) {
	if !content.HasVariables(text) {
		return content.Values{}, nil
	}
	list, err := People(ctx, q, rule, now, ch)
	if err != nil {
		return content.Values{}, fmt.Errorf("find longest text: %w", err)
	}
	return LongestIn(list, text), nil
}

// LongestIn is Longest for people who are already loaded. The approval needs
// it, because a second query could find other people than the ones it sends to.
func LongestIn(list []Person, text string) content.Values {
	var longest content.Values
	if !content.HasVariables(text) {
		return longest
	}
	most := -1
	for _, p := range list {
		v := content.Values{FirstName: p.FirstName, City: p.City}
		if n := utf8.RuneCountInString(content.Render(text, v)); n > most {
			longest, most = v, n
		}
	}
	return longest
}

// Samples returns up to n matching users who have consent for at least one
// channel, ordered by user ID. Recipient is left empty: a preview needs names
// and cities only.
func Samples(ctx context.Context, q db.Querier, rule segment.Rule, now time.Time, n int) ([]Person, error) {
	where, args, err := condition(rule, now, 2)
	if err != nil {
		return nil, fmt.Errorf("select samples: %w", err)
	}
	return people(ctx, q, "select samples", `SELECT u.id, u.first_name, u.city, ''
		FROM users u WHERE EXISTS (SELECT FROM consents c WHERE c.user_id = u.id AND c.granted)
		AND `+where+`
		ORDER BY u.id LIMIT $1`, append([]any{n}, args...))
}

// IDs returns every matching user, with or without consent. It is for evals,
// not for sending.
func IDs(ctx context.Context, q db.Querier, rule segment.Rule, now time.Time) (map[int64]bool, error) {
	where, args, err := condition(rule, now, 1)
	if err != nil {
		return nil, fmt.Errorf("select user IDs: %w", err)
	}
	rows, err := q.Query(ctx, `SELECT u.id FROM users u WHERE `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("select user IDs: %w", err)
	}
	list, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, fmt.Errorf("select user IDs: %w", err)
	}
	ids := make(map[int64]bool, len(list))
	for _, id := range list {
		ids[id] = true
	}
	return ids, nil
}

// condition is the only way this package turns a rule into SQL, so that a rule
// which fails validation never selects anyone, however it was built.
func condition(rule segment.Rule, now time.Time, firstArg int) (string, []any, error) {
	if err := rule.Validate(); err != nil {
		return "", nil, err
	}
	where, args := rule.Where(now, firstArg)
	return where, args, nil
}

// consented is true when the user has agreed to the channel. No row means no.
func consented(channelArg string) string {
	return "EXISTS (SELECT FROM consents c WHERE c.user_id = u.id AND c.channel = " + channelArg + " AND c.granted)"
}

// people reads Person rows. action says in errors what the caller was doing.
func people(ctx context.Context, q db.Querier, action, sql string, args []any) ([]Person, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Person])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	return found, nil
}
