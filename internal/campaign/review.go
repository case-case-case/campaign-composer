package campaign

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"campaigncomposer/internal/audience"
	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/content"
	"campaigncomposer/internal/db"
	"campaigncomposer/internal/segment"
)

const (
	// everyoneShare is the part of all users from which an audience needs the
	// same confirmation as a rule that has no conditions.
	everyoneShare = 0.5

	// maxSamples is how many people a review shows.
	maxSamples = 3
)

// Review is what the marketer decides on.
type Review struct {
	Counts        audience.Counts   `json:"counts"`
	Description   []string          `json:"description"` // the audience in words, from the rule
	Problems      []content.Problem `json:"problems"`    // each of them blocks the approval
	Confirmations []Confirmation    `json:"confirmations"`
	Samples       []Sample          `json:"samples"`
	SMSParts      int               `json:"sms_parts"` // for the longest SMS
}

// Confirmation is something the marketer has to agree to before the approval.
type Confirmation struct {
	Key     string `json:"key"`
	Message string `json:"message"`
}

// Sample shows how the text of the enabled channels reads for one person. It
// doesn't say that the person accepts all of these channels.
type Sample struct {
	FirstName    string `json:"first_name"`
	City         string `json:"city"`
	SMSBody      string `json:"sms_body"`
	EmailSubject string `json:"email_subject"`
	EmailBody    string `json:"email_body"`
}

// Review checks a draft against the people it would reach now. For an approved
// campaign it reports what was approved.
func (s *Service) Review(ctx context.Context, c Campaign) (Review, error) {
	r := Review{Description: []string{}, Problems: []content.Problem{}, Confirmations: []Confirmation{}, Samples: []Sample{}}
	if c.Rule != nil {
		r.Description = c.Rule.Describe()
	}
	var err error
	if c.Status == statusApproved {
		r.Counts, r.SMSParts, err = s.stored(ctx, c.ID)
	} else {
		err = s.reviewDraft(ctx, c, &r)
	}
	if err != nil {
		return Review{}, fmt.Errorf("review campaign: %w", err)
	}
	return r, nil
}

func (s *Service) reviewDraft(ctx context.Context, c Campaign, r *Review) error {
	now := s.Now()
	f, err := look(ctx, s.Pool, c, now)
	if err != nil {
		return err
	}
	r.Counts = f.counts
	r.Problems = append(r.Problems, f.problems(c)...)
	r.Confirmations = append(r.Confirmations, f.confirmations(c)...)
	if slices.Contains(c.Channels, channel.SMS) {
		r.SMSParts, _ = content.SMSParts(content.Render(c.Draft.SMSBody, f.longest["sms_body"]))
	}
	if c.Rule == nil {
		return nil
	}
	people, err := audience.Samples(ctx, s.Pool, *c.Rule, now, maxSamples)
	if err != nil {
		return err
	}
	for _, p := range people {
		v := values(p)
		sample := Sample{FirstName: p.FirstName, City: p.City}
		if slices.Contains(c.Channels, channel.SMS) {
			sample.SMSBody = content.Render(c.Draft.SMSBody, v)
		}
		if slices.Contains(c.Channels, channel.Email) {
			sample.EmailSubject = content.Render(c.Draft.EmailSubject, v)
			sample.EmailBody = content.Render(c.Draft.EmailBody, v)
		}
		r.Samples = append(r.Samples, sample)
	}
	return nil
}

// stored reads what an approval created.
func (s *Service) stored(ctx context.Context, id string) (counts audience.Counts, smsParts int, err error) {
	key, err := parseID(id)
	if err != nil {
		return counts, 0, err
	}
	if counts, err = storedCounts(ctx, s.Pool, key); err != nil {
		return counts, 0, err
	}
	var longest string
	err = s.Pool.QueryRow(ctx, `SELECT coalesce((SELECT body FROM messages
		WHERE campaign_id = $1 AND channel = 'sms'
		ORDER BY char_length(body) DESC, user_id LIMIT 1), '')`, key).Scan(&longest)
	if err != nil {
		return counts, 0, fmt.Errorf("read longest SMS: %w", err)
	}
	smsParts, _ = content.SMSParts(longest)
	return counts, smsParts, nil
}

// facts are what the database says about the audience of a campaign. The review
// and the approval both decide from them, so that they follow the same rules.
type facts struct {
	people  map[channel.Channel][]audience.Person // who gets a message, by enabled channel
	longest map[string]content.Values             // who makes each text longest, by field
	counts  audience.Counts
	users   int // all users there are
}

// look collects the facts. Without a rule there are none: that isn't the same
// as everyone.
func look(ctx context.Context, q db.Querier, c Campaign, now time.Time) (facts, error) {
	f := facts{people: map[channel.Channel][]audience.Person{}}
	if c.Rule == nil {
		return f, nil
	}
	var err error
	for _, ch := range c.Channels {
		if f.people[ch], err = audience.People(ctx, q, *c.Rule, now, ch); err != nil {
			return facts{}, err
		}
	}
	sms, email := f.people[channel.SMS], f.people[channel.Email]
	f.longest = map[string]content.Values{
		"sms_body":      audience.LongestIn(sms, c.Draft.SMSBody),
		"email_subject": audience.LongestIn(email, c.Draft.EmailSubject),
		"email_body":    audience.LongestIn(email, c.Draft.EmailBody),
	}
	if f.counts, err = audience.Count(ctx, q, *c.Rule, now); err != nil {
		return facts{}, err
	}
	if err := q.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&f.users); err != nil {
		return facts{}, fmt.Errorf("count users: %w", err)
	}
	return f, nil
}

// problems lists what blocks the approval.
func (f facts) problems(c Campaign) []content.Problem {
	if c.Rule == nil {
		return []content.Problem{{Field: "audience", Code: "no_audience",
			Message: "Hedef kitle henüz belli değil. Önce hedef kitleyi oluşturun."}}
	}
	reachable := 0
	for _, people := range f.people {
		reachable += len(people)
	}
	if reachable == 0 {
		return []content.Problem{{Field: "audience", Code: "nobody_reachable",
			Message: "Bu hedef kitlede açık kanallardan mesaj alabilecek kimse yok. Koşulları ya da kanalları değiştirin."}}
	}
	return content.Validate(c.Draft, c.Channels, f.longest)
}

// confirmations lists what the marketer has to agree to. Our code finds these,
// whatever Claude says about its own output.
func (f facts) confirmations(c Campaign) []Confirmation {
	var list []Confirmation
	if c.Rule != nil && f.isEveryone(*c.Rule) {
		list = append(list, Confirmation{"targets_everyone", fmt.Sprintf(
			"Hedef kitle çok geniş: %d kişi, tüm kullanıcılara oranı %%%d. Kitlenin doğru olduğunu onaylayın.",
			f.counts.Matching, f.counts.Matching*100/max(f.users, 1))})
	}
	if urls := content.ForeignURLs(c.Brief, c.Draft, c.Channels); len(urls) > 0 {
		list = append(list, Confirmation{"foreign_urls",
			"Mesajlarda, kampanya isteğinde olmayan bağlantı var: " + strings.Join(urls, ", ") +
				". Bağlantıların doğru olduğunu onaylayın."})
	}
	if len(c.Unsupported) > 0 {
		list = append(list, Confirmation{"unsupported_parts",
			"İsteğin şu kısımları hedef kitleye uygulanamadı: " + strings.Join(c.Unsupported, "; ") +
				". Kitlenin bu haliyle uygun olduğunu onaylayın."})
	}
	return list
}

// isEveryone counts people instead of reading the conditions, because a rule
// that names every city also reaches everyone.
func (f facts) isEveryone(rule segment.Rule) bool {
	matching := f.counts.Matching
	return len(rule.Conditions) == 0 ||
		matching > 0 && float64(matching) >= everyoneShare*float64(f.users)
}

func values(p audience.Person) content.Values {
	return content.Values{FirstName: p.FirstName, City: p.City}
}
