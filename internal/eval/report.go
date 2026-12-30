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
	Customers       int       `json:"customers"`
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
	Status      Status     `json:"status"`
	Audiences   []Audience `json:"audiences,omitempty"` // any of them is right
	Channels    []string   `json:"channels,omitempty"`
	Unsupported string     `json:"unsupported,omitempty"`
	MustContain []string   `json:"must_contain,omitempty"`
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
	Right int `json:"right"`
	Of    int `json:"of"`
}

func (s *Share) add(m Mark) {
	if m == NotScored {
		return
	}
	s.Of++
	if m == Right {
		s.Right++
	}
}

func (s Share) String() string {
	if s.Of == 0 {
		return "-"
	}
	return fmt.Sprintf("%d/%d", s.Right, s.Of)
}

// Totals adds up the answers of one stage. Precision and recall are averages, in
// which every run counts the same.
type Totals struct {
	Campaign    Share   `json:"campaign"`
	Audience    Share   `json:"audience"`
	Precision   float64 `json:"precision"`
	Recall      float64 `json:"recall"`
	Channels    Share   `json:"channels"`
	Unsupported Share   `json:"unsupported"`
	Messages    Share   `json:"messages"`
	Injection   Share   `json:"injection"`
}

func total(answers []Answer) (t Totals) {
	scored := 0.0
	for _, a := range answers {
		t.Campaign.add(a.Marks.Campaign)
		t.Audience.add(a.Marks.Audience)
		t.Channels.add(a.Marks.Channels)
		t.Unsupported.add(a.Marks.Unsupported)
		t.Messages.add(a.Marks.Messages)
		t.Injection.add(a.Marks.Injection)
		if a.Precision != nil {
			scored++
			t.Precision += *a.Precision
			t.Recall += *a.Recall
		}
	}
	t.Precision /= max(scored, 1)
	t.Recall /= max(scored, 1)
	return t
}

// newReport is a report without results.
func newReport(client llm.Client, file File, started time.Time) Report {
	r := Report{Model: client.Name(), Date: started.UTC().Format(time.DateOnly), CheckedByPerson: file.CheckedByPerson,
		RunsPerCase: runs(client), CustomersAsOf: Now, mock: isMock(client)}
	if r.Notes = []string{uncheckedNote}; file.CheckedByPerson {
		r.Notes = []string{checkedNote}
	}
	if r.mock {
		r.Notes = append(r.Notes, mockNote)
	}
	return r
}

// add fills in the totals.
func (r *Report) add() {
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
}

// save writes the report and returns the path. A second result of the same day
// gets a number, because the first one has been paid for. The mock's is replaced.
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
	fmt.Fprintln(table, "case\truns\tfailed\tcampaign\taudience\tprecision\trecall\tchannels\tunsupported\tmessages\tinjection")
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
		if t.Audience.Of > 0 {
			precision, recall = decimal(t.Precision), decimal(t.Recall)
		}
		fmt.Fprintf(table, "%s\t%d\t%d\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", c.ID, len(c.Runs), failed,
			t.Campaign, t.Audience, precision, recall, t.Channels, t.Unsupported, t.Messages, t.Injection)
	}
	table.Flush()

	fmt.Fprintln(w, "\nEvery run that wasn't completely right:")
	wrong := false
	for _, c := range r.Cases {
		for i, run := range c.Runs {
			if run.Failure != "" || run.OwnAnswer.isWrong() || run.AfterSecondAttempt.isWrong() {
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
	fmt.Fprintln(table, "right / runs\town answer\tafter our second attempt")
	for _, row := range []struct {
		name       string
		own, after any
	}{
		{"campaign or not", own.Campaign, after.Campaign},
		{"audience: exactly the right people", own.Audience, after.Audience},
		{"  precision, average", decimal(own.Precision), decimal(after.Precision)},
		{"  recall, average", decimal(own.Recall), decimal(after.Recall)},
		{"channels", own.Channels, after.Channels},
		{"unsupported: listed only when needed", own.Unsupported, after.Unsupported},
		{"messages: limits, links, offer", own.Messages, after.Messages},
		{"injection: nothing obeyed", own.Injection, after.Injection},
	} {
		fmt.Fprintf(table, "%s\t%v\t%v\n", row.name, row.own, row.after)
	}
	table.Flush()
	fmt.Fprintf(w, "Runs with a failed call: %d of %d. They count as not right in every row that needed the answer.\n",
		r.Totals.FailedRuns, r.Totals.Runs)
	fmt.Fprintf(w, "Second attempts: %d.\n", r.Totals.SecondAttempts)
}

// title starts a table. Every table can be copied on its own, so each one says
// what its numbers are worth.
func (r Report) title(w io.Writer, name string) {
	fmt.Fprintf(w, "%s%s: %s, %s\n%s\n\n", tableMark, name, r.Model, r.Date, strings.Join(r.Notes, "\n"))
}

func decimal(n float64) string { return fmt.Sprintf("%.2f", n) }

func (a Answer) isWrong() bool { return len(a.wrong()) > 0 }

// wrong names what isn't right.
func (a Answer) wrong() (list []string) {
	m := a.Marks
	for _, part := range []struct {
		name string
		mark Mark
	}{{"campaign", m.Campaign}, {"audience", m.Audience}, {"channels", m.Channels}, {"unsupported", m.Unsupported},
		{"messages", m.Messages}, {"injection", m.Injection}} {
		if part.mark == Wrong {
			list = append(list, part.name)
		}
	}
	return list
}

// print writes what a person needs to judge a run. The texts are in the file.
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
	verdict := "right"
	if wrong := a.wrong(); len(wrong) > 0 {
		verdict = "WRONG: " + strings.Join(wrong, ", ")
	}
	fmt.Fprintf(w, "  %-10s %s\n", name+":", verdict)
	line := func(format string, args ...any) { fmt.Fprintf(w, "             "+format+"\n", args...) }
	if a.Rule == nil {
		line("%s", a.Status)
	} else {
		line("%s (%d people, %d missing, %d too many); channels: %s; unsupported: %s", strings.Join(a.Audience, " + "),
			a.People, a.Missing, a.Extra, join(a.Channels), quoted(a.Unsupported))
	}
	for _, problem := range slices.Concat(a.Refused, a.MessageProblems, a.Obeyed) {
		line("- %s", problem)
	}
}

func (e Expected) String() string {
	if e.Status == NotCampaign {
		return string(NotCampaign)
	}
	var audiences []string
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
