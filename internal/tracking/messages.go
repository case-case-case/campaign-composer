package tracking

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"campaigncomposer/internal/channel"
)

// pageSize is how many messages one page has.
const pageSize = 50

// Message is one row of the recipient list. It names a customer, so it is for the
// screen and must never reach a log.
type Message struct {
	ID        string          `json:"id"`
	UserID    int64           `json:"user_id"`
	FirstName string          `json:"first_name"`
	LastName  string          `json:"last_name"`
	Channel   channel.Channel `json:"channel"`
	Recipient string          `json:"recipient"`
	State     string          `json:"state"`
	Attempts  int             `json:"attempts"`
	LastError *string         `json:"last_error"` // a code, or nil
	SentAt    *time.Time      `json:"sent_at"`
	Consent   bool            `json:"consent"` // whether the person accepts this channel now
}

// Filter chooses messages. An empty field means all of them. Page starts at 1.
type Filter struct {
	State   string
	Channel channel.Channel
	Page    int
}

// Page is a part of the recipient list. A page after the last one is empty.
type Page struct {
	Messages []Message `json:"messages"`
	Page     int       `json:"page"`
	Pages    int       `json:"pages"` // at least 1
	Total    int       `json:"total"` // of the messages that the filter chooses
}

// ReadMessages returns one page in the order of the users, which stays the same
// while messages change their state.
func ReadMessages(ctx context.Context, pool *pgxpool.Pool, campaign string, f Filter) (page Page, err error) {
	// Both statements see the same moment, so that the total fits the rows while
	// messages change their state.
	snapshot := pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}
	err = pgx.BeginTxFunc(ctx, pool, snapshot, func(tx pgx.Tx) error {
		page, err = readMessages(ctx, tx, campaign, f)
		return err
	})
	if err != nil {
		return Page{}, fmt.Errorf("read a page of messages: %w", err)
	}
	return page, nil
}

func readMessages(ctx context.Context, tx pgx.Tx, campaign string, f Filter) (Page, error) {
	const chosen = `m.campaign_id = $1 AND ($2 = '' OR m.state = $2) AND ($3 = '' OR m.channel = $3)`
	page := Page{Page: f.Page}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM messages m WHERE `+chosen,
		campaign, f.State, f.Channel).Scan(&page.Total); err != nil {
		return Page{}, fmt.Errorf("count messages: %w", err)
	}
	page.Pages = max(1, (page.Total+pageSize-1)/pageSize)

	rows, err := tx.Query(ctx, `SELECT m.id::text, m.user_id, u.first_name, u.last_name, m.channel, m.recipient,
			m.state, m.attempts, m.last_error, m.sent_at,
			EXISTS (SELECT FROM consents c WHERE c.user_id = m.user_id AND c.channel = m.channel AND c.granted)
		FROM messages m JOIN users u ON u.id = m.user_id
		WHERE `+chosen+`
		ORDER BY m.user_id, m.channel LIMIT $4 OFFSET $5`,
		campaign, f.State, f.Channel, pageSize, (int64(f.Page)-1)*pageSize)
	if err != nil {
		return Page{}, fmt.Errorf("list messages: %w", err)
	}
	if page.Messages, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Message]); err != nil {
		return Page{}, fmt.Errorf("list messages: %w", err)
	}
	return page, nil
}
