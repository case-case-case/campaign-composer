// Package queue hands out the messages of approved campaigns to the workers and
// records what became of them. The rows of the messages table are the queue.
package queue

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"campaigncomposer/internal/channel"
)

// Message is one message as it was when it was claimed. Attempts and Rejections
// don't follow later changes.
type Message struct {
	ID, CampaignID, Recipient, Subject, Body, LeaseToken string

	Channel              channel.Channel
	Attempts, Rejections int
}

// Queue remembers nothing between calls, so any number of processes can share
// one if they use the same settings.
type Queue struct {
	Pool        *pgxpool.Pool
	Lease       time.Duration // how long a message belongs to a worker that says nothing
	MaxAttempts int
}

func New(pool *pgxpool.Pool) *Queue {
	return &Queue{Pool: pool, Lease: time.Minute, MaxAttempts: 8}
}

// ErrLeaseLost says that the message no longer belongs to the caller, and that
// nothing was changed.
var ErrLeaseLost = errors.New("the lease on the message is lost")

// Values of last_error that don't come from the provider client.
const (
	reasonNoConsent = "consent_withdrawn"
	reasonUsedUp    = "attempts_used_up" // and the last one has no recorded result
)

// finalState is the SQL for every final state except "sent". An attempt that
// wasn't clearly rejected may have been accepted, and then no other state would
// be true. rejections is the SQL for their number after the current result.
func finalState(rejections, otherwise string) string {
	return `CASE WHEN attempts > ` + rejections + ` THEN 'unknown' ELSE '` + otherwise + `' END`
}

// Claim leases up to n messages to the caller: first those whose lease has
// expired, then those that are due, and the oldest of each kind first. It ends the
// ones that have no attempts left and doesn't return them, so fewer than n doesn't
// mean that nothing else is due.
func (q *Queue) Claim(ctx context.Context, ch channel.Channel, n int) ([]Message, error) {
	// Expired leases come first, however long the others have been due. Their
	// messages have been under way the longest, and behind the backlog of a large
	// campaign they would wait until nearly all of it is sent.
	//
	// They can't hold up the others for long. Only a claimed message has a lease,
	// so there are never more of them than the stopped workers had in hand, and
	// each comes back only when a new lease has run out. A message that crashes
	// every worker does that at most MaxAttempts times, because each attempt is
	// counted before its request. Then it ends here.
	//
	// expired and waiting are separate so that each can use its partial index.
	// Together they may lock more than n rows. Those that due leaves out are free
	// again when the statement ends.
	//
	// SKIP LOCKED never waits, so now() is recent enough, and it is never ahead,
	// so no lease is taken early. If a row has changed since the statement began,
	// Postgres checks the conditions again on its newest version.
	rows, err := q.Pool.Query(ctx, `
		WITH expired AS (
			SELECT id, attempts AS used, 1 AS turn, lease_until AS since FROM messages
			WHERE channel = $1 AND state = 'sending' AND lease_until <= now()
			ORDER BY lease_until LIMIT $2 FOR UPDATE SKIP LOCKED
		), waiting AS (
			SELECT id, attempts AS used, 2 AS turn, next_attempt_at AS since FROM messages
			WHERE channel = $1 AND state = 'pending' AND next_attempt_at <= now()
			ORDER BY next_attempt_at LIMIT $2 FOR UPDATE SKIP LOCKED
		), due AS (
			SELECT * FROM expired UNION ALL SELECT * FROM waiting ORDER BY turn, since LIMIT $2
		), ended AS (
			UPDATE messages m SET state = `+finalState("rejections", "failed")+`,
				lease_token = NULL, lease_until = NULL, last_error = $5
			FROM due WHERE m.id = due.id AND due.used >= $4
		), claimed AS (
			UPDATE messages m SET state = 'sending',
				lease_token = gen_random_uuid(), lease_until = clock_timestamp() + $3::interval
			FROM due WHERE m.id = due.id AND due.used < $4
			RETURNING m.*, due.turn, due.since
		)
		SELECT id, campaign_id, recipient, subject, body, lease_token, channel, attempts, rejections
		FROM claimed ORDER BY turn, since`,
		ch, n, q.Lease, q.MaxAttempts, reasonUsedUp)
	if err != nil {
		return nil, fmt.Errorf("claim messages: %w", err)
	}
	messages, err := pgx.CollectRows(rows, pgx.RowToStructByName[Message])
	if err != nil {
		return nil, fmt.Errorf("claim messages: %w", err)
	}
	return messages, nil
}

// Gate is the answer of BeginAttempt. Its zero value isn't Go, so an ignored
// error can't look like permission to send.
type Gate string

const (
	Go        Gate = "go"         // the attempt is counted: send now
	Paused    Gate = "paused"     // give the message back with Release and try later
	NoConsent Gate = "no_consent" // end the message with Skip
	LeaseLost Gate = "lease_lost" // drop the message without recording anything
)

// BeginAttempt asks for permission to send a message, immediately before the
// request. On Go it has counted the attempt and renewed the lease, so that no
// other worker gets the message while the request runs.
func (q *Queue) BeginAttempt(ctx context.Context, m Message) (Gate, error) {
	// The two statements are one transaction and one round trip. The first one
	// waits for whoever holds the row. The second one starts after that, so its
	// clock, consent and pause aren't from before the wait.
	granted := false
	var batch pgx.Batch
	batch.Queue(`SELECT FROM messages WHERE id = $1 FOR UPDATE`, m.ID)
	batch.Queue(`UPDATE messages m
		SET attempts = attempts + 1, lease_until = clock_timestamp() + $4::interval
		WHERE id = $1 AND `+leased+` AND `+consented+`
		  AND EXISTS (SELECT FROM send_slots s WHERE s.channel = m.channel AND s.paused_until <= clock_timestamp())
		RETURNING true`, m.ID, m.LeaseToken, q.MaxAttempts, q.Lease).
		QueryRow(func(row pgx.Row) error {
			err := row.Scan(&granted)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			return err
		})
	if err := q.Pool.SendBatch(ctx, &batch).Close(); err != nil {
		return "", fmt.Errorf("begin attempt: %w", err)
	}
	if granted {
		return Go, nil
	}
	return q.refusal(ctx, m)
}

// What BeginAttempt needs besides an open channel. $2 is the lease token and $3
// the maximum of attempts. A message without attempts left counts as not
// leased: the worker drops it, and Claim ends it when the lease runs out.
const (
	leased = `m.state = 'sending' AND m.lease_token = $2 AND m.lease_until > clock_timestamp()
		AND m.attempts < $3`
	consented = `EXISTS (SELECT FROM consents c WHERE c.user_id = m.user_id AND c.channel = m.channel AND c.granted)`
)

// refusal finds out why BeginAttempt changed nothing. The reason may be gone by
// now. The answer is Paused then, which makes the worker try again later: only
// the UPDATE that counts an attempt may allow it.
func (q *Queue) refusal(ctx context.Context, m Message) (Gate, error) {
	var hasLease, hasConsent bool
	err := q.Pool.QueryRow(ctx, `SELECT COALESCE(`+leased+`, false), `+consented+`
		FROM messages m WHERE id = $1`, m.ID, m.LeaseToken, q.MaxAttempts).Scan(&hasLease, &hasConsent)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return LeaseLost, nil
	case err != nil:
		return "", fmt.Errorf("begin attempt: find out why it was refused: %w", err)
	case !hasLease:
		return LeaseLost, nil
	case !hasConsent:
		return NoConsent, nil
	default:
		return Paused, nil
	}
}

// UndoAttempt takes back the attempt that BeginAttempt has just counted, when
// nothing was sent. The message stays leased. m must be the message as it was
// claimed: its Attempts are from earlier leases, and one of those may have been
// accepted, so they are never taken back. That makes it safe to repeat the call,
// or to make it when BeginAttempt may not have counted anything.
func (q *Queue) UndoAttempt(ctx context.Context, m Message) error {
	return q.update(ctx, "undo attempt", m, `attempts = GREATEST(attempts - 1, rejections, $3::int)`, m.Attempts)
}

// Release gives a message back, due again after the given time. The attempts
// stay as they are.
func (q *Queue) Release(ctx context.Context, m Message, after time.Duration) error {
	return q.update(ctx, "release message", m, `state = 'pending',
		next_attempt_at = clock_timestamp() + $3::interval, `+endLease, after)
}

// Sent records that the provider accepted the message.
func (q *Queue) Sent(ctx context.Context, m Message, providerID string) error {
	return q.update(ctx, "record sent message", m, `state = 'sent', sent_at = clock_timestamp(),
		provider_message_id = NULLIF($3, ''), last_error = NULL, `+endLease, providerID)
}

// Retry records an attempt that failed. The message is due again after the
// given time, or ends if that was its last attempt. rejected says that the
// provider clearly didn't take it. reason is a code from the provider client.
func (q *Queue) Retry(ctx context.Context, m Message, after time.Duration, rejected bool, reason string) error {
	return q.update(ctx, "record failed attempt", m, `rejections = `+newRejections+`,
		state = CASE WHEN attempts < $4 THEN 'pending' ELSE `+finalState(newRejections, "failed")+` END,
		next_attempt_at = clock_timestamp() + $5::interval, last_error = $6, `+endLease,
		rejected, q.MaxAttempts, after, reason)
}

// Refused records that the provider rejected the message for good.
func (q *Queue) Refused(ctx context.Context, m Message, reason string) error {
	return q.update(ctx, "record refused message", m, `rejections = `+newRejections+`,
		state = `+finalState(newRejections, "failed")+`, last_error = $4, `+endLease, true, reason)
}

// Skip ends a message because the person has withdrawn consent.
func (q *Queue) Skip(ctx context.Context, m Message) error {
	return q.update(ctx, "skip message", m,
		`state = `+finalState("rejections", "skipped")+`, last_error = $3, `+endLease, reasonNoConsent)
}

const (
	endLease = `lease_token = NULL, lease_until = NULL`
	// newRejections counts this result if $3 says that it was a rejection. It
	// stays within the attempts even if the caller forgot BeginAttempt: breaking
	// the CHECK would make Postgres write the whole row, with the recipient and
	// the text, to its own log.
	newRejections = `LEAST(rejections + $3::boolean::int, attempts)`
)

// update changes a message that still has the caller's lease token. It doesn't
// look at the time: a late result is still true, and if another worker had
// claimed the message, the token would be a different one. In set, args start
// at $3.
func (q *Queue) update(ctx context.Context, action string, m Message, set string, args ...any) error {
	tag, err := q.Pool.Exec(ctx, `UPDATE messages SET `+set+`
		WHERE id = $1 AND state = 'sending' AND lease_token = $2`, append([]any{m.ID, m.LeaseToken}, args...)...)
	if err != nil {
		return fmt.Errorf("%s: %w", action, err)
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return nil
}
