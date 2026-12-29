package testdb

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"campaigncomposer/internal/channel"
)

// Campaign adds an approved campaign with n messages on one channel, all due
// now, to n new users who have consent for that channel. A test can call it
// more than once.
func Campaign(t *testing.T, pool *pgxpool.Pool, ch channel.Channel, n int) (campaignID string) {
	t.Helper()
	// The addresses can't reach a real person, and differ from the seeded ones.
	// Due a second ago, because Docker sometimes sets the clock back a little.
	err := pool.QueryRow(context.Background(), `
		WITH campaign AS (
			INSERT INTO campaigns (brief, channels, sms_body, email_subject, email_body, status, approved_at)
			VALUES ('test', ARRAY[$1::text],
				CASE $1 WHEN 'sms' THEN 'Merhaba {{first_name}}' ELSE '' END,
				CASE $1 WHEN 'email' THEN 'Merhaba' ELSE '' END,
				CASE $1 WHEN 'email' THEN 'Merhaba {{first_name}}' ELSE '' END,
				'approved', now())
			RETURNING id
		), people AS (
			INSERT INTO users (first_name, last_name, email, phone, city, signed_up_at)
			SELECT 'Test' || number, 'User', 'message' || number || '@example.com',
				'+900009' || lpad(number::text, 6, '0'), 'İstanbul', now()
			FROM (SELECT COALESCE(max(id), 0) + generate_series(1, $2::int) AS number FROM users) numbers
			RETURNING id, first_name, email, phone
		), consented AS (
			INSERT INTO consents (user_id, channel, granted) SELECT id, $1, true FROM people
		), queued AS (
			INSERT INTO messages (campaign_id, user_id, channel, next_attempt_at, recipient, subject, body)
			SELECT campaign.id, people.id, $1, now() - interval '1 second',
				CASE $1 WHEN 'sms' THEN phone ELSE email END,
				CASE $1 WHEN 'email' THEN 'Merhaba' ELSE '' END,
				'Merhaba ' || first_name
			FROM campaign, people
		)
		SELECT id FROM campaign`, ch, n).Scan(&campaignID)
	if err != nil {
		t.Fatalf("add a campaign with messages: %v", err)
	}
	return campaignID
}
