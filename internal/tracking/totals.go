// Package tracking reports how far an approved campaign has got.
package tracking

import (
	"context"
	"fmt"
	"math"

	"github.com/jackc/pgx/v5"

	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/db"
)

// States lists every state of a message, as the table spells them.
var States = []string{"pending", "sending", "sent", "failed", "skipped", "unknown"}

// Totals is the whole progress of one campaign. It never says what changed, so a
// viewer who missed some of them needs only the next one.
type Totals struct {
	// Completed means approved, with every message in a final state.
	Completed bool                              `json:"completed"`
	Channels  map[channel.Channel]ChannelTotals `json:"channels"` // always all channels
	Errors    []RecentError                     `json:"errors"`   // the largest groups first
}

// ChannelTotals counts the messages of one channel by state.
type ChannelTotals struct {
	Pending  int `json:"pending"`
	Retrying int `json:"retrying"` // the part of Pending that has been tried before
	Sending  int `json:"sending"`
	Sent     int `json:"sent"`
	Failed   int `json:"failed"`
	Skipped  int `json:"skipped"`
	Unknown  int `json:"unknown"`
	// PerSecond is how many were accepted per second, over the last few seconds and
	// with one decimal. It is 0 once the campaign is completed.
	PerSecond float64 `json:"per_second"`
	// PausedReason is why the channel is paused now, for every campaign. It is
	// empty if it isn't, or if this campaign has nothing left to send there.
	PausedReason string `json:"paused_reason"`
}

// RecentError counts the messages of one channel that aren't sent and whose last
// problem was the same. Reason is the stored code.
type RecentError struct {
	Channel channel.Channel `json:"channel"`
	Reason  string          `json:"reason"`
	Count   int             `json:"count"`
}

const (
	speedSeconds = 5  // the time that PerSecond looks back
	maxErrors    = 10 // groups
)

// ReadTotals counts everything in one statement, so that all numbers are from the
// same moment. campaign has to be the ID of a campaign.
func ReadTotals(ctx context.Context, q db.Querier, campaign string) (Totals, error) {
	rows, err := q.Query(ctx, `
		WITH mine AS (
			SELECT channel, state, attempts, last_error, sent_at FROM messages WHERE campaign_id = $1
		), errors AS (
			SELECT channel, last_error AS reason, count(*) AS count FROM mine
			WHERE last_error IS NOT NULL AND state <> 'sent'
			GROUP BY channel, last_error ORDER BY count(*) DESC, channel, last_error LIMIT $3
		)
		SELECT s.channel,
			COALESCE(c.status = 'approved', false),
			(SELECT COALESCE(jsonb_agg(e ORDER BY count DESC, channel, reason), '[]') FROM errors e),
			count(*) FILTER (WHERE m.state = 'pending'),
			count(*) FILTER (WHERE m.state = 'pending' AND m.attempts > 0),
			count(*) FILTER (WHERE m.state = 'sending'),
			count(*) FILTER (WHERE m.state = 'sent'),
			count(*) FILTER (WHERE m.state = 'failed'),
			count(*) FILTER (WHERE m.state = 'skipped'),
			count(*) FILTER (WHERE m.state = 'unknown'),
			-- Right after the approval there haven't been that many seconds yet.
			count(*) FILTER (WHERE m.sent_at > now() - $2 * interval '1 second') /
				GREATEST(1, LEAST($2, EXTRACT(EPOCH FROM now() - c.approved_at)))::float8,
			CASE WHEN s.paused_until > now() THEN COALESCE(s.pause_reason, '') ELSE '' END
		FROM send_slots s LEFT JOIN campaigns c ON c.id = $1 LEFT JOIN mine m ON m.channel = s.channel
		GROUP BY s.channel, c.id`, campaign, speedSeconds, maxErrors)
	if err != nil {
		return Totals{}, fmt.Errorf("read totals: %w", err)
	}
	totals := Totals{Channels: map[channel.Channel]ChannelTotals{}}
	var ch channel.Channel
	var c ChannelTotals
	open := 0
	if _, err := pgx.ForEachRow(rows, []any{&ch, &totals.Completed, &totals.Errors, &c.Pending, &c.Retrying, &c.Sending,
		&c.Sent, &c.Failed, &c.Skipped, &c.Unknown, &c.PerSecond, &c.PausedReason}, func() error {
		if c.Pending+c.Sending == 0 {
			c.PausedReason = "" // it holds up nothing
		}
		c.PerSecond = math.Round(c.PerSecond*10) / 10
		totals.Channels[ch] = c
		open += c.Pending + c.Sending
		return nil
	}); err != nil {
		return Totals{}, fmt.Errorf("read totals: %w", err)
	}
	totals.Completed = totals.Completed && open == 0
	if totals.Completed {
		// These are the last totals that a viewer gets, so they stay on the screen.
		for ch, c := range totals.Channels {
			c.PerSecond = 0
			totals.Channels[ch] = c
		}
	}
	return totals, nil
}
