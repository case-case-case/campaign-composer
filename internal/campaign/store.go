// Package campaign owns the campaign: its drafts and edits, the review that the
// marketer sees, and the approval that creates the messages.
package campaign

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/content"
	"campaigncomposer/internal/segment"
)

// Values of Campaign.Status, as the table spells them.
const (
	StatusDraft    = "draft"
	StatusApproved = "approved"
)

const (
	// maxText is how much of a message field is stored. Text over its sending
	// limit is stored too, because the marketer may still be typing.
	maxText = 10_000

	// listed is how many campaigns List returns.
	listed = 100
)

var (
	ErrNotFound = errors.New("campaign not found")
	// ErrConflict means that the campaign was approved, or changed since the
	// revision that the caller knows.
	ErrConflict = errors.New("campaign was changed or approved")
)

// InvalidError says why something was not saved or approved. Its lists are for
// the marketer and can name a customer.
type InvalidError struct {
	Problems             []content.Problem
	MissingConfirmations []Confirmation
}

// Error has field names and codes only, so that it is safe to log.
func (e *InvalidError) Error() string {
	var reasons []string
	for _, p := range e.Problems {
		reasons = append(reasons, p.Field+" "+p.Code)
	}
	for _, c := range e.MissingConfirmations {
		reasons = append(reasons, "unconfirmed "+c.Key)
	}
	return "invalid campaign: " + strings.Join(reasons, ", ")
}

// Campaign is a draft, or an approved campaign, which never changes again.
type Campaign struct {
	ID    string `json:"id"`
	Brief string `json:"brief"`
	// Rule is nil as long as there is no audience. A rule without conditions is
	// something else: it means everyone.
	Rule *segment.Rule `json:"rule"`
	// Unsupported are the parts of the brief that the rule can't express.
	Unsupported []string          `json:"unsupported"`
	Channels    []channel.Channel `json:"channels"`
	Draft       content.Draft     `json:"draft"`
	// Revision goes up with every change, but not with the approval.
	Revision   int        `json:"revision"`
	Status     string     `json:"status"` // StatusDraft or StatusApproved
	CreatedAt  time.Time  `json:"created_at"`
	ApprovedAt *time.Time `json:"approved_at"`
}

// Service reads and writes campaigns. Now is the clock.
type Service struct {
	Pool *pgxpool.Pool
	Now  func() time.Time
}

// Create starts a draft that has a brief and nothing else.
func (s *Service) Create(ctx context.Context, brief string) (Campaign, error) {
	var in input
	brief = in.brief(brief)
	if err := in.err(); err != nil {
		return Campaign{}, err
	}
	c, err := scan(s.Pool.QueryRow(ctx, `INSERT INTO campaigns (brief, created_at) VALUES ($1, $2)
		RETURNING `+columns, brief, s.Now()))
	if err != nil {
		return Campaign{}, fmt.Errorf("create campaign: %w", err)
	}
	return c, nil
}

// Get returns one campaign, or ErrNotFound.
func (s *Service) Get(ctx context.Context, id string) (Campaign, error) {
	key, err := parseID(id)
	if err != nil {
		return Campaign{}, err
	}
	c, err := scan(s.Pool.QueryRow(ctx, `SELECT `+columns+` FROM campaigns WHERE id = $1`, key))
	if errors.Is(err, pgx.ErrNoRows) {
		return Campaign{}, ErrNotFound
	}
	if err != nil {
		return Campaign{}, fmt.Errorf("read campaign: %w", err)
	}
	return c, nil
}

// List returns the newest campaigns, without their rule and message text.
func (s *Service) List(ctx context.Context) ([]Campaign, error) {
	rows, err := s.Pool.Query(ctx, `SELECT id::text, brief, NULL::jsonb, unsupported, channels, '', '', '',
		revision, status, created_at, approved_at
		FROM campaigns ORDER BY created_at DESC, id LIMIT $1`, listed)
	if err != nil {
		return nil, fmt.Errorf("list campaigns: %w", err)
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Campaign, error) { return scan(row) })
	if err != nil {
		return nil, fmt.Errorf("list campaigns: %w", err)
	}
	return list, nil
}

// Edit is what the marketer changed. A nil field stays as it is.
type Edit struct {
	Brief                            *string
	Rule                             *segment.Rule
	Channels                         *[]channel.Channel
	SMSBody, EmailSubject, EmailBody *string
}

// Update saves an edit. A new brief clears the audience and all text, which were
// made for the old one, so it can't come together with other changes.
func (s *Service) Update(ctx context.Context, id string, revision int, e Edit) (Campaign, error) {
	var in input
	if e.Brief != nil {
		brief := in.brief(*e.Brief)
		if e != (Edit{Brief: e.Brief}) {
			in.refuse("brief", "not_alone", "Kampanya isteği değişince hedef kitle ve mesajlar silinir. "+
				"İsteği diğer değişikliklerden ayrı kaydedin.")
		}
		if err := in.err(); err != nil {
			return Campaign{}, err
		}
		return s.write(ctx, id, revision, `brief = $3, rule = NULL, unsupported = '[]',
			sms_body = '', email_subject = '', email_body = ''`, brief)
	}

	var rule []byte
	if e.Rule != nil {
		rule = in.rule(*e.Rule)
	}
	var channels []channel.Channel
	if e.Channels != nil {
		channels = in.channels(*e.Channels)
	}
	sms := in.optionalText("sms_body", e.SMSBody)
	subject := in.optionalText("email_subject", e.EmailSubject)
	body := in.optionalText("email_body", e.EmailBody)
	if err := in.err(); err != nil {
		return Campaign{}, err
	}
	return s.write(ctx, id, revision, `rule = COALESCE($3, rule), channels = COALESCE($4, channels),
		sms_body = COALESCE($5, sms_body), email_subject = COALESCE($6, email_subject),
		email_body = COALESCE($7, email_body)`, rule, channels, sms, subject, body)
}

// SaveSegment saves a new audience and clears the text written for the old one.
func (s *Service) SaveSegment(ctx context.Context, id string, revision int, rule segment.Rule, unsupported []string, channels []channel.Channel) (Campaign, error) {
	var in input
	data := in.rule(rule)
	channels = in.channels(channels)
	if err := in.err(); err != nil {
		return Campaign{}, err
	}
	parts := []string{} // not nil, which would be saved as null
	for _, part := range unsupported {
		if part = content.Normalize(part); part != "" {
			parts = append(parts, part)
		}
	}
	return s.write(ctx, id, revision, `rule = $3, unsupported = $4, channels = $5,
		sms_body = '', email_subject = '', email_body = ''`, data, parts, channels)
}

// SaveMessages replaces all message text.
func (s *Service) SaveMessages(ctx context.Context, id string, revision int, d content.Draft) (Campaign, error) {
	var in input
	sms := in.text("sms_body", d.SMSBody)
	subject := in.text("email_subject", d.EmailSubject)
	body := in.text("email_body", d.EmailBody)
	if err := in.err(); err != nil {
		return Campaign{}, err
	}
	return s.write(ctx, id, revision, `sms_body = $3, email_subject = $4, email_body = $5`, sms, subject, body)
}

// write is the only way a draft changes. It is a single UPDATE, so that Postgres
// checks the status and the revision again after waiting for another writer.
// set is fixed SQL whose placeholders start at $3.
func (s *Service) write(ctx context.Context, id string, revision int, set string, args ...any) (Campaign, error) {
	key, err := parseID(id)
	if err != nil {
		return Campaign{}, err
	}
	// bigint, because a request can hold a number that the column can't.
	c, err := scan(s.Pool.QueryRow(ctx, `UPDATE campaigns SET `+set+`, revision = revision + 1
		WHERE id = $1 AND revision = $2::bigint AND status = 'draft'
		RETURNING `+columns, append([]any{key, revision}, args...)...))
	if errors.Is(err, pgx.ErrNoRows) {
		if _, err := s.Get(ctx, id); err != nil {
			return Campaign{}, err
		}
		return Campaign{}, ErrConflict
	}
	if err != nil {
		return Campaign{}, fmt.Errorf("save campaign: %w", err)
	}
	return c, nil
}

// columns are what scan reads, in this order.
const columns = `id::text, brief, rule, unsupported, channels, sms_body, email_subject, email_body,
	revision, status, created_at, approved_at`

func scan(row pgx.Row) (Campaign, error) {
	var c Campaign
	var rule []byte
	err := row.Scan(&c.ID, &c.Brief, &rule, &c.Unsupported, &c.Channels,
		&c.Draft.SMSBody, &c.Draft.EmailSubject, &c.Draft.EmailBody,
		&c.Revision, &c.Status, &c.CreatedAt, &c.ApprovedAt)
	if err != nil {
		return Campaign{}, err
	}
	// NULL has to stay nil. ParseRule refuses anything else that isn't a
	// complete rule, so that nothing turns into "everyone" by accident.
	if rule != nil {
		parsed, err := segment.ParseRule(rule)
		if err != nil {
			return Campaign{}, fmt.Errorf("read rule: %w", err)
		}
		c.Rule = &parsed
	}
	return c, nil
}

// parseID accepts an ID only as we write it. Anything else can't exist.
func parseID(id string) (pgtype.UUID, error) {
	var key pgtype.UUID
	if err := key.Scan(id); err != nil || key.String() != strings.ToLower(id) {
		return pgtype.UUID{}, ErrNotFound
	}
	return key, nil
}

// input prepares what a caller wants to save and collects everything wrong with
// it, so that the marketer sees all of it at once.
type input struct {
	problems []content.Problem
}

func (in *input) err() error {
	if len(in.problems) == 0 {
		return nil
	}
	return &InvalidError{Problems: in.problems}
}

func (in *input) refuse(field, code, message string) {
	in.problems = append(in.problems, content.Problem{Field: field, Code: code, Message: message})
}

func (in *input) brief(brief string) string {
	brief = content.Normalize(brief)
	if blank(brief) {
		in.refuse("brief", "empty", "Kampanya isteği boş. Kime, ne göndermek istediğinizi yazın.")
	}
	in.limit("brief", brief, content.MaxBrief)
	return brief
}

func (in *input) text(field, text string) string {
	text = content.Normalize(text)
	in.limit(field, text, maxText)
	return text
}

func (in *input) optionalText(field string, text *string) *string {
	if text == nil {
		return nil
	}
	normal := in.text(field, *text)
	return &normal
}

func (in *input) limit(field, text string, limit int) {
	if n := utf8.RuneCountInString(text); n > limit {
		in.problems = append(in.problems, content.Problem{Field: field, Code: "too_long", Length: n, Limit: limit,
			Message: fmt.Sprintf("%d karakter, en fazla %d olabilir.", n, limit)})
	}
}

// blank reports whether nothing of the text would show on a screen. content
// decides that, so that a brief and a message follow the same rule.
func blank(text string) bool {
	problems := content.Validate(content.Draft{SMSBody: text}, []channel.Channel{channel.SMS},
		map[string]content.Values{"sms_body": anyone})
	return slices.ContainsFunc(problems, func(p content.Problem) bool { return p.Code == "empty" })
}

// anyone takes the place of a person when only the text itself is checked.
var anyone = content.Values{FirstName: "x", City: "x"}

// rule returns the JSON to store.
func (in *input) rule(rule segment.Rule) []byte {
	err := rule.Validate()
	var data []byte
	if err == nil {
		data, err = json.Marshal(rule)
	}
	if err != nil {
		in.refuse("audience", "invalid_rule", "Hedef kitle koşulları geçersiz. Koşulları kontrol edin.")
	}
	return data
}

func (in *input) channels(list []channel.Channel) []channel.Channel {
	if len(list) == 0 {
		in.refuse("channels", "no_channels", "Açık kanal yok. SMS ya da e-posta kanalını açın.")
	}
	for i, ch := range list {
		if !slices.Contains(channel.All, ch) || slices.Contains(list[:i], ch) {
			in.refuse("channels", "invalid_channels", "Kanal seçimi geçersiz. SMS ve e-posta en fazla birer kez seçilebilir.")
			break
		}
	}
	return list
}
