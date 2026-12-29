package campaign

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"campaigncomposer/internal/audience"
	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/content"
	"campaigncomposer/internal/db"
)

// Approval says how many messages were created.
type Approval struct {
	SMS   int `json:"sms"`
	Email int `json:"email"`
}

// Approve creates one message for each person and channel, and closes the
// campaign for good. confirmed holds the keys of the confirmations the marketer
// gave for this revision. Approving the same revision again changes nothing and
// returns the same numbers.
func (s *Service) Approve(ctx context.Context, id string, revision int, confirmed []string) (Approval, error) {
	key, err := parseID(id)
	if err != nil {
		return Approval{}, err
	}
	var approval Approval
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var err error
		approval, err = s.approve(ctx, tx, key, revision, confirmed)
		return err
	})
	var invalid *InvalidError
	switch {
	case err == nil:
		return approval, nil
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrConflict), errors.As(err, &invalid):
		return Approval{}, err
	}
	return Approval{}, fmt.Errorf("approve campaign: %w", err)
}

func (s *Service) approve(ctx context.Context, tx pgx.Tx, key pgtype.UUID, revision int, confirmed []string) (Approval, error) {
	// Everything is decided after this lock. A second click and an edit wait
	// here, or make us wait, and then see what the other one did.
	c, err := scan(tx.QueryRow(ctx, `SELECT `+columns+` FROM campaigns WHERE id = $1 FOR UPDATE`, key))
	if errors.Is(err, pgx.ErrNoRows) {
		return Approval{}, ErrNotFound
	}
	if err != nil {
		return Approval{}, fmt.Errorf("lock campaign: %w", err)
	}
	if c.Revision != revision {
		return Approval{}, ErrConflict
	}
	if c.Status == statusApproved {
		counts, err := storedCounts(ctx, tx, key)
		return Approval{SMS: counts.SMS, Email: counts.Email}, err
	}

	// The people found here are the ones that are checked and written to. They
	// are not read a second time, because the answer could be different.
	now := s.Now()
	f, err := look(ctx, tx, c, now)
	if err != nil {
		return Approval{}, err
	}
	invalid := InvalidError{Problems: f.problems(c)}
	for _, needed := range f.confirmations(c) {
		if !slices.Contains(confirmed, needed.Key) {
			invalid.MissingConfirmations = append(invalid.MissingConfirmations, needed)
		}
	}
	if len(invalid.Problems)+len(invalid.MissingConfirmations) > 0 {
		return Approval{}, &invalid
	}

	for _, ch := range c.Channels {
		rows, err := messages(key, c.Draft, ch, f.people[ch])
		if err != nil {
			return Approval{}, err
		}
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"messages"},
			[]string{"campaign_id", "user_id", "channel", "recipient", "subject", "body"}, pgx.CopyFromRows(rows)); err != nil {
			return Approval{}, fmt.Errorf("create %s messages: %w", ch, err)
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE campaigns SET status = 'approved', approved_at = $2 WHERE id = $1`, key, now); err != nil {
		return Approval{}, fmt.Errorf("close campaign: %w", err)
	}
	return Approval{SMS: len(f.people[channel.SMS]), Email: len(f.people[channel.Email])}, nil
}

// messages renders the rows of one channel. The text and the recipient are
// stored, so that every attempt sends exactly what was approved.
func messages(campaign pgtype.UUID, d content.Draft, ch channel.Channel, people []audience.Person) ([][]any, error) {
	subject, body, limit := "", d.SMSBody, content.MaxSMSBody
	if ch == channel.Email {
		subject, body, limit = d.EmailSubject, d.EmailBody, content.MaxEmailBody
	}
	rows := make([][]any, len(people))
	for i, p := range people {
		subject, body := content.Render(subject, values(p)), content.Render(body, values(p))
		// Validation saw only the longest text. For somebody without a city,
		// "{{city}}" alone leaves nothing.
		if field := blankField(ch, subject, body); field != "" {
			return nil, &InvalidError{Problems: []content.Problem{{Field: field, Code: "empty",
				Message: "Bu metin bazı kişiler için boş kalıyor. Alanların yanına başka sözcükler de yazın."}}}
		}
		// Validation has refused this already, unless it has a mistake.
		if utf8.RuneCountInString(subject) > content.MaxEmailSubject || utf8.RuneCountInString(body) > limit {
			return nil, fmt.Errorf("the %s message for user %d is over the limit", ch, p.UserID)
		}
		rows[i] = []any{campaign, p.UserID, string(ch), p.Recipient, subject, body}
	}
	return rows, nil
}

// blankField names the field that has nothing to show, if there is one.
func blankField(ch channel.Channel, subject, body string) string {
	switch {
	case ch == channel.SMS && blank(body):
		return "sms_body"
	case ch == channel.Email && blank(subject):
		return "email_subject"
	case ch == channel.Email && blank(body):
		return "email_body"
	}
	return ""
}

// storedCounts counts the messages of an approved campaign. Matching is the
// number of different people.
func storedCounts(ctx context.Context, q db.Querier, campaign pgtype.UUID) (audience.Counts, error) {
	var c audience.Counts
	err := q.QueryRow(ctx, `SELECT count(DISTINCT user_id),
		count(*) FILTER (WHERE channel = 'sms'), count(*) FILTER (WHERE channel = 'email')
		FROM messages WHERE campaign_id = $1`, campaign).Scan(&c.Matching, &c.SMS, &c.Email)
	if err != nil {
		return audience.Counts{}, fmt.Errorf("count messages: %w", err)
	}
	return c, nil
}
