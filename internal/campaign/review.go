package campaign

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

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
	SMSParts      int               `json:"sms_parts"` // the most that one person's SMS takes
	// Lengths says, by field, how long the longest text gets. A draft has them for
	// its enabled channels. Without anyone to write to, a text that depends on the
	// person has none.
	Lengths map[string]int `json:"lengths"`
}

// Confirmation is something the marketer has to agree to before the approval.
type Confirmation struct {
	Key     string `json:"key"`
	Message string `json:"message"`
}

// Sample is what one of the recipients gets. The text of a channel that doesn't
// reach this person is empty.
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
	r := Review{Description: []string{}, Problems: []content.Problem{}, Confirmations: []Confirmation{}, Samples: []Sample{}, Lengths: map[string]int{}}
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
	f, err := look(ctx, s.Pool, c, s.Now())
	if err != nil {
		return err
	}
	r.Counts = f.counts
	r.Problems = append(r.Problems, f.problems(c)...)
	r.Confirmations = append(r.Confirmations, f.confirmations(c)...)
	r.Samples = append(r.Samples, f.samples(c.Draft)...)
	r.SMSParts = f.smsParts(c.Draft.SMSBody)
	r.Lengths = f.lengths(c)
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
	rows, err := s.Pool.Query(ctx, `SELECT DISTINCT body FROM messages WHERE campaign_id = $1 AND channel = 'sms'`, key)
	if err != nil {
		return counts, 0, fmt.Errorf("read SMS text: %w", err)
	}
	var body string
	if _, err := pgx.ForEachRow(rows, []any{&body}, func() error {
		parts, _ := content.SMSParts(body)
		smsParts = max(smsParts, parts)
		return nil
	}); err != nil {
		return counts, 0, fmt.Errorf("read SMS text: %w", err)
	}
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
	return f.textProblems(c)
}

// TextProblems checks the text of a draft by the rules of the review, also when
// nobody can be reached.
func (s *Service) TextProblems(ctx context.Context, c Campaign) ([]content.Problem, error) {
	f, err := look(ctx, s.Pool, c, s.Now())
	if err != nil {
		return nil, fmt.Errorf("check text: %w", err)
	}
	return f.textProblems(c), nil
}

func (f facts) textProblems(c Campaign) []content.Problem {
	var problems []content.Problem
	for _, ch := range channel.All {
		if !slices.Contains(c.Channels, ch) {
			continue
		}
		if len(f.people[ch]) == 0 {
			problems = append(problems, withoutPeople(c.Draft, ch)...)
			continue
		}
		found := content.Validate(c.Draft, []channel.Channel{ch}, f.longest)
		problems = append(append(problems, found...), blankForSome(c.Draft, ch, f.people[ch], found)...)
	}
	return problems
}

// blankForSome finds the texts that leave nothing for somebody. Validation has
// only seen the longest one: "{{city}}" alone is blank for a person without a
// city. found has the texts that are blank for everyone.
func blankForSome(d content.Draft, ch channel.Channel, people []audience.Person, found []content.Problem) []content.Problem {
	var problems []content.Problem
	for _, t := range textsOf(d, ch) {
		if content.HasOwnText(t.text) || slices.ContainsFunc(found, func(p content.Problem) bool {
			return p.Field == t.field && p.Code == "empty"
		}) {
			continue
		}
		if slices.ContainsFunc(people, func(p audience.Person) bool { return blank(content.Render(t.text, values(p))) }) {
			problems = append(problems, blankProblem(t.field))
		}
	}
	return problems
}

func blankProblem(field string) content.Problem {
	return content.Problem{Field: field, Code: "empty",
		Message: "Bu metin bazı kişiler için boş kalıyor. Alanların yanına başka sözcükler de yazın."}
}

// fieldText is one text of a draft, with the name that problems use for it.
type fieldText struct{ field, text string }

func textsOf(d content.Draft, ch channel.Channel) []fieldText {
	if ch == channel.SMS {
		return []fieldText{{"sms_body", d.SMSBody}}
	}
	return []fieldText{{"email_subject", d.EmailSubject}, {"email_body", d.EmailBody}}
}

// lengths measures each text for the person who makes it longest.
func (f facts) lengths(c Campaign) map[string]int {
	lengths := map[string]int{}
	if c.Rule == nil {
		return lengths
	}
	for _, ch := range c.Channels {
		for _, t := range textsOf(c.Draft, ch) {
			if len(f.people[ch]) > 0 || !content.HasVariables(t.text) {
				lengths[t.field] = utf8.RuneCountInString(content.Render(t.text, f.longest[t.field]))
			}
		}
	}
	return lengths
}

// withoutPeople checks the text of a channel that reaches nobody. A length that
// depends on the person is left out, because there is no person to be true for.
func withoutPeople(d content.Draft, ch channel.Channel) []content.Problem {
	text := map[string]string{"sms_body": d.SMSBody, "email_subject": d.EmailSubject, "email_body": d.EmailBody}
	values := map[string]content.Values{"sms_body": anyone, "email_subject": anyone, "email_body": anyone}
	return slices.DeleteFunc(content.Validate(d, []channel.Channel{ch}, values), func(p content.Problem) bool {
		return p.Code == "too_long" && content.HasVariables(text[p.Field])
	})
}

// samples shows the recipients with the lowest IDs, whichever channel they are
// reached by.
func (f facts) samples(d content.Draft) []Sample {
	found := map[int64]Sample{}
	for ch, people := range f.people {
		// The lists are in order of ID, so nobody further down can be among the first.
		for _, p := range people[:min(len(people), maxSamples)] {
			sample := found[p.UserID]
			sample.FirstName, sample.City = p.FirstName, p.City
			switch ch {
			case channel.SMS:
				sample.SMSBody = content.Render(d.SMSBody, values(p))
			case channel.Email:
				sample.EmailSubject = content.Render(d.EmailSubject, values(p))
				sample.EmailBody = content.Render(d.EmailBody, values(p))
			}
			found[p.UserID] = sample
		}
	}
	ids := slices.Sorted(maps.Keys(found))
	var list []Sample
	for _, id := range ids[:min(len(ids), maxSamples)] {
		list = append(list, found[id])
	}
	return list
}

// smsParts is the most SMS that the message of one person takes. That need not
// be the longest one: a letter outside GSM-7 cuts a part from 160 characters to 70.
func (f facts) smsParts(body string) int {
	most := 0
	for _, p := range f.people[channel.SMS] {
		parts, _ := content.SMSParts(content.Render(body, values(p)))
		most = max(most, parts)
		if !content.HasVariables(body) {
			break // the same for everyone
		}
	}
	return most
}

// confirmations lists what the marketer has to agree to. Our code finds these,
// whatever Claude says about its own output.
func (f facts) confirmations(c Campaign) []Confirmation {
	var list []Confirmation
	if c.Rule != nil && f.isEveryone(*c.Rule) {
		list = append(list, Confirmation{"targets_everyone", fmt.Sprintf(
			"Hedef kitle çok geniş: %s kişi, tüm kullanıcılara oranı %%%d. Kitlenin doğru olduğunu onaylayın.",
			segment.Thousands(f.counts.Matching), f.counts.Matching*100/max(f.users, 1))})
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
