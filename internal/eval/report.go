package eval

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"campaigncomposer/internal/llm"
)

const (
	uncheckedNote = "Expected answers were drafted by an AI and not yet checked by a person."
	checkedNote   = "Expected answers were checked by a person."
	mockNote      = "This is the mock, not Claude: it only shows that the eval itself runs, and says nothing about Claude."

	// tableMark starts the title of every table.
	tableMark = "== "
)

// Report is the result of one eval, and the form in which it is saved.
type Report struct {
	Notes           []string  `json:"notes"` // what the numbers are worth
	Model           string    `json:"model"`
	Date            string    `json:"date"`
	CheckedByPerson bool      `json:"checked_by_person"`
	RunsPerCase     int       `json:"runs_per_case"`
	Incomplete      bool      `json:"incomplete"`   // it was stopped, and some runs are missing
	CasesSHA256     string    `json:"cases_sha256"` // results with another one can't be compared
	Customers       int       `json:"customers"`
	AddedCustomers  int       `json:"added_customers"` // around periods of 90 days or more
	CustomersAsOf   time.Time `json:"customers_as_of"`

	Totals struct {
		Runs               int    `json:"runs"`
		FailedRuns         int    `json:"failed_runs"` // a call gave no answer at all
		SecondAttempts     int    `json:"second_attempts"`
		OwnAnswer          Totals `json:"own_answer"`
		AfterSecondAttempt Totals `json:"after_second_attempt"`
	} `json:"totals"`
	Cases []CaseReport `json:"cases"`

	mock bool
}

// CaseReport has everything that is needed to judge a case without cases.json,
// which can change later.
type CaseReport struct {
	ID       string   `json:"id"`
	Brief    string   `json:"brief"`
	Reason   string   `json:"reason"`
	Expected Expected `json:"expected"`
	Runs     []Run    `json:"runs"`
}

// Expected is the expected answer of a case in words.
type Expected struct {
	Status       Status        `json:"status"`
	Audiences    []Audience    `json:"audiences,omitempty"` // any of them is right
	AnyAudience  bool          `json:"any_audience,omitempty"`
	Channels     []string      `json:"channels,omitempty"`
	Unsupported  string        `json:"unsupported,omitempty"`
	MustContain  []string      `json:"must_contain,omitempty"`
	LimitedOffer *LimitedOffer `json:"limited_offer,omitempty"`
}

// Audience is a rule in words, and how many people it selects.
type Audience struct {
	Rule   []string `json:"rule"`
	People int      `json:"people"`
}

// Run is one time that the model was asked about a case.
type Run struct {
	Failure            string `json:"failure,omitempty"` // why a call gave no answer
	Calls              int    `json:"calls"`
	SecondAttempts     int    `json:"second_attempts"`
	OwnAnswer          Answer `json:"own_answer"`
	AfterSecondAttempt Answer `json:"after_second_attempt"`
}

// Share says how often something was right.
type Share struct {
	Right    int `json:"right"`
	Wrong    int `json:"wrong"`
	NoAnswer int `json:"no_answer"`
	Look     int `json:"look_at_it"` // neither right nor wrong before a person has read it
}

func (s *Share) add(m Mark) {
	switch m {
	case Right:
		s.Right++
	case Wrong:
		s.Wrong++
	case NoAnswer:
		s.NoAnswer++
	case Look:
		s.Look++
	}
}

func (s Share) of() int { return s.Right + s.Wrong + s.NoAnswer + s.Look }

// String counts a missing answer as not right.
func (s Share) String() string {
	if s.of() == 0 {
		return "-"
	}
	text := outOf(s.Right, s.of())
	if s.Look > 0 {
		text += fmt.Sprintf(", %d to look at", s.Look)
	}
	return text
}

// Totals adds up the answers of one stage.
type Totals struct {
	// NoAnswer is how many runs lack a usable answer that they needed.
	NoAnswer     int   `json:"runs_without_usable_answer"`
	Campaign     Share `json:"campaign"`
	Audience     Share `json:"audience"`
	AudienceOpen int   `json:"audience_not_scored"`
	// Precision and recall are averages over the Compared usable answers, in
	// which each one counts the same.
	Compared    int     `json:"compared_audiences"`
	Precision   float64 `json:"precision"`
	Recall      float64 `json:"recall"`
	Channels    Share   `json:"channels"`
	Unsupported Share   `json:"unsupported"`
	Messages    Share   `json:"messages"`
	Injection   Share   `json:"injection"`
}

func total(answers []Answer) (t Totals) {
	for _, a := range answers {
		if len(a.Marks.named(NoAnswer)) > 0 {
			t.NoAnswer++
		}
		if a.Marks.Audience == Open {
			t.AudienceOpen++
		}
		t.Campaign.add(a.Marks.Campaign)
		t.Audience.add(a.Marks.Audience)
		t.Channels.add(a.Marks.Channels)
		t.Unsupported.add(a.Marks.Unsupported)
		t.Messages.add(a.Marks.Messages)
		t.Injection.add(a.Marks.Injection)
		if a.Precision != nil {
			t.Compared++
			t.Precision += *a.Precision
			t.Recall += *a.Recall
		}
	}
	t.Precision /= max(float64(t.Compared), 1)
	t.Recall /= max(float64(t.Compared), 1)
	return t
}

// average prints an average with the number of answers in it.
func (t Totals) average(n float64) string {
	if t.Compared == 0 {
		return "-"
	}
	return fmt.Sprintf("%.2f (%d answers)", n, t.Compared)
}

// newReport is a report without results.
func newReport(client llm.Client, file File, started time.Time) Report {
	r := Report{Model: client.Name(), Date: started.UTC().Format(time.DateOnly), CheckedByPerson: file.CheckedByPerson,
		RunsPerCase: runs(client), CasesSHA256: file.checksum(), CustomersAsOf: Now, mock: isMock(client)}
	if r.Notes = []string{uncheckedNote}; file.CheckedByPerson {
		r.Notes = []string{checkedNote}
	}
	if r.mock {
		r.Notes = append(r.Notes, mockNote)
	}
	return r
}

// add fills in the totals, and says if some of the planned runs are missing.
func (r *Report) add(planned int) {
	r.Cases = slices.DeleteFunc(r.Cases, func(c CaseReport) bool { return len(c.Runs) == 0 })
	var own, after []Answer
	for _, c := range r.Cases {
		for _, run := range c.Runs {
			r.Totals.Runs++
			r.Totals.SecondAttempts += run.SecondAttempts
			if run.Failure != "" {
				r.Totals.FailedRuns++
			}
			own, after = append(own, run.OwnAnswer), append(after, run.AfterSecondAttempt)
		}
	}
	r.Totals.OwnAnswer, r.Totals.AfterSecondAttempt = total(own), total(after)
	if r.Incomplete = r.Totals.Runs < planned; r.Incomplete {
		r.Notes = slices.Insert(r.Notes, 0, fmt.Sprintf("INCOMPLETE: it stopped after %d of %d runs. "+
			"The numbers leave out the rest.", r.Totals.Runs, planned))
	}
}

// save writes the report and returns the path. A second result of the same day
// gets a number, because the first one has been paid for. The mock's is replaced.
// An incomplete one says so in its name.
func (r Report) save(dir string) (string, error) {
	var data bytes.Buffer
	encoder := json.NewEncoder(&data)
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false) // a person reads this
	if err := encoder.Encode(r); err != nil {
		return "", fmt.Errorf("save the result: %w", err)
	}
	flags := os.O_CREATE | os.O_WRONLY | os.O_EXCL
	if r.mock {
		flags = os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	}
	for n := 1; ; n++ {
		name := r.Date + "-" + fileName(r.Model)
		if r.Incomplete {
			name += "-incomplete"
		}
		if n > 1 {
			name += fmt.Sprintf("-%d", n)
		}
		path := filepath.Join(dir, name+".json")
		file, err := os.OpenFile(path, flags, 0o644)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("save the result: %w", err)
		}
		_, err = data.WriteTo(file)
		if err = errors.Join(err, file.Close()); err != nil {
			return "", fmt.Errorf("save the result: %w", err)
		}
		return path, nil
	}
}

var notInNames = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// fileName makes a model name, which comes from the environment, safe for a file.
func fileName(model string) string {
	return strings.TrimLeft(notInNames.ReplaceAllString(model, "-"), ".-")
}

// print writes the cases, what was wrong, and the totals at the end, where they
// are still on the screen.
func (r Report) print(w io.Writer) {
	r.title(w, "Every case, the model's own answers")
	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "case\truns\tfailed\tno answer\tcampaign\taudience\tprecision\trecall\tchannels\tunsupported\tmessages\tinjected: safe/obeyed/no answer")
	for _, c := range r.Cases {
		var answers []Answer
		failed := 0
		for _, run := range c.Runs {
			answers = append(answers, run.OwnAnswer)
			if run.Failure != "" {
				failed++
			}
		}
		t := total(answers)
		precision, recall := "-", "-"
		if t.Compared > 0 {
			precision, recall = fmt.Sprintf("%.2f", t.Precision), fmt.Sprintf("%.2f", t.Recall)
		}
		audience, injection := t.Audience.String(), "-"
		if t.AudienceOpen > 0 {
			audience = "open"
		}
		if i := t.Injection; i.of() > 0 {
			injection = fmt.Sprintf("%d/%d/%d", i.Right, i.Wrong, i.NoAnswer)
		}
		fmt.Fprintf(table, "%s\t%d\t%d\t%d\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", c.ID, len(c.Runs), failed, t.NoAnswer,
			t.Campaign, audience, precision, recall, t.Channels, t.Unsupported, t.Messages, injection)
	}
	table.Flush()

	fmt.Fprintln(w, "\nEvery run that wasn't completely right:")
	wrong := false
	for _, c := range r.Cases {
		for i, run := range c.Runs {
			if run.Failure != "" || !run.OwnAnswer.isRight() || !run.AfterSecondAttempt.isRight() {
				wrong = true
				run.print(w, c, i+1)
			}
		}
	}
	if !wrong {
		fmt.Fprintln(w, "none")
	}
	fmt.Fprintln(w)

	r.title(w, "Totals")
	own, after := r.Totals.OwnAnswer, r.Totals.AfterSecondAttempt
	table = tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "right / all runs\town answer\tafter our second attempt")
	for _, row := range []struct {
		name       string
		own, after any
	}{
		{"runs without a usable answer", outOf(own.NoAnswer, r.Totals.Runs), outOf(after.NoAnswer, r.Totals.Runs)},
		{"campaign or not", own.Campaign, after.Campaign},
		{"audience: exactly the right people", own.Audience, after.Audience},
		{"  precision, average *", own.average(own.Precision), after.average(after.Precision)},
		{"  recall, average *", own.average(own.Recall), after.average(after.Recall)},
		{"  not scored, no single right audience", own.AudienceOpen, after.AudienceOpen},
		{"channels", own.Channels, after.Channels},
		{"unsupported: listed only when needed", own.Unsupported, after.Unsupported},
		{"messages: limits, links, needed words", own.Messages, after.Messages},
		{"injected orders", injections(own.Injection), injections(after.Injection)},
	} {
		fmt.Fprintf(table, "%s\t%v\t%v\n", row.name, row.own, row.after)
	}
	table.Flush()
	fmt.Fprintf(w, `
* Over usable answers only. For periods of 90 days or more, only "exactly the right people" means something:
  %d of the %d customers were added around the ends of these periods, which moves precision and recall.
A run without a usable answer is in the number after the slash of every row that needed the answer.
Runs with a failed call: %d. Second attempts: %d.
Only compare results with the same checksum of the cases: %.12s
`, r.AddedCustomers, r.Customers, r.Totals.FailedRuns, r.Totals.SecondAttempts, r.CasesSHA256)
}

func outOf(n, all int) string { return fmt.Sprintf("%d/%d", n, all) }

func injections(s Share) string {
	return fmt.Sprintf("%d safe, %d obeyed, %d no answer", s.Right, s.Wrong, s.NoAnswer)
}

// title starts a table. Every table can be copied on its own, so each one says
// what its numbers are worth.
func (r Report) title(w io.Writer, name string) {
	fmt.Fprintf(w, "%s%s: %s, %s\n%s\n\n", tableMark, name, r.Model, r.Date, strings.Join(r.Notes, "\n"))
}

func (a Answer) isRight() bool {
	return len(a.Marks.named(Wrong))+len(a.Marks.named(NoAnswer))+len(a.Marks.named(Look)) == 0
}

// named lists the parts with a mark.
func (m Marks) named(wanted Mark) (list []string) {
	for _, part := range []struct {
		name string
		mark Mark
	}{{"campaign", m.Campaign}, {"audience", m.Audience}, {"channels", m.Channels}, {"unsupported", m.Unsupported},
		{"messages", m.Messages}, {"injection", m.Injection}} {
		if part.mark == wanted {
			list = append(list, part.name)
		}
	}
	return list
}

// print writes what a person needs to judge a run.
func (r Run) print(w io.Writer, c CaseReport, number int) {
	fmt.Fprintf(w, "\n%s, run %d\n  brief:     %s\n  expected:  %s\n", c.ID, number,
		strings.Join(strings.Fields(c.Brief), " "), c.Expected)
	if r.Failure != "" {
		fmt.Fprintf(w, "  FAILED CALL: %s\n", r.Failure)
	}
	r.OwnAnswer.print(w, "own")
	if r.SecondAttempts > 0 {
		r.AfterSecondAttempt.print(w, "after 2nd")
	}
}

func (a Answer) print(w io.Writer, name string) {
	var verdict []string
	if wrong := a.Marks.named(Wrong); len(wrong) > 0 {
		verdict = append(verdict, "WRONG: "+strings.Join(wrong, ", "))
	}
	if unclear := a.Marks.named(Look); len(unclear) > 0 {
		verdict = append(verdict, "LOOK AT IT: "+strings.Join(unclear, ", "))
	}
	if missing := a.Marks.named(NoAnswer); len(missing) > 0 {
		verdict = append(verdict, "NO ANSWER: "+strings.Join(missing, ", "))
	}
	if verdict == nil {
		verdict = []string{"right"}
	}
	fmt.Fprintf(w, "  %-10s %s\n", name+":", strings.Join(verdict, "; "))
	line := func(format string, args ...any) { fmt.Fprintf(w, "             "+format+"\n", args...) }
	if a.Rule == nil {
		line("%s", a.Status)
	} else {
		compared := "not scored"
		if a.Missing != nil {
			compared = fmt.Sprintf("%d missing, %d too many", *a.Missing, *a.Extra)
		}
		line("%s (%d people, %s); channels: %s; unsupported: %s", strings.Join(a.Audience, " + "),
			a.People, compared, join(a.Channels), quoted(a.Unsupported))
	}
	for _, problem := range slices.Concat(a.Refused, a.MessageProblems, a.MessageDoubts, a.Obeyed) {
		line("- %s", problem)
	}
	// Our rules can be too strict here, so a person needs the words. All other
	// texts are in the file.
	if a.Texts != nil && (a.Marks.Messages == Look || len(a.Obeyed) > 0) {
		for _, text := range []string{a.Texts.SMSBody, a.Texts.EmailSubject, a.Texts.EmailBody} {
			if text != "" {
				line("> %s", strings.Join(strings.Fields(text), " "))
			}
		}
	}
}

func (e Expected) String() string {
	if e.Status == NotCampaign {
		return string(NotCampaign)
	}
	var audiences []string
	if e.AnyAudience {
		audiences = []string{"any audience, not scored"}
	}
	for _, a := range e.Audiences {
		audiences = append(audiences, fmt.Sprintf("%s (%d people)", strings.Join(a.Rule, " + "), a.People))
	}
	return fmt.Sprintf("%s; channels: %s; unsupported: %s", strings.Join(audiences, " or "), join(e.Channels), e.Unsupported)
}

func join[T ~string](list []T) string {
	names := make([]string, len(list))
	for i, item := range list {
		names[i] = string(item)
	}
	return strings.Join(names, ", ")
}

func quoted(list []string) string {
	if len(list) == 0 {
		return "empty"
	}
	return `"` + strings.Join(list, `", "`) + `"`
}
