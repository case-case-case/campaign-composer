package eval

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"campaigncomposer/internal/campaign"
	"campaigncomposer/internal/content"
	"campaigncomposer/internal/generate"
	"campaigncomposer/internal/llm"
)

const (
	// A model can answer the same brief differently, so it gets each one three
	// times. The mock can't.
	modelRuns = 3
	mockRuns  = 1

	// atATime is how many runs go on at once. Each makes one call at a time.
	atATime = 4

	// A run makes two calls, or one if the brief isn't a campaign, and each can
	// need a second attempt.
	mostCalls = 4
)

// Command is one "make eval".
type Command struct {
	Client   llm.Client
	Database string // the URL of an empty database
	Folder   string // has cases.json, and results/ for the result
	Confirm  string // a model that costs money is only asked if this is "yes"
	Out      io.Writer
}

// Run asks the model for every case, saves the result and prints it. Without the
// yes it only prints what it would do.
func (c Command) Run(ctx context.Context) error {
	file, err := ReadCases(filepath.Join(c.Folder, "cases.json"))
	if err != nil {
		return err
	}
	if !isMock(c.Client) && c.Confirm != "yes" {
		usual, most := calls(file)
		fmt.Fprintf(c.Out, "This would call %s about %d times, and at most %d times if every answer needed a second attempt.\n"+
			"The account of your API key pays for the calls. Nothing has been sent yet.\n"+
			"To go ahead: make eval EVAL_CONFIRM=yes\n", c.Client.Name(), usual, most)
		return nil
	}
	results := filepath.Join(c.Folder, "results")
	// Better now than after the calls have been paid for.
	if err := writable(results); err != nil {
		return fmt.Errorf("the result couldn't be saved: %w", err)
	}
	pool, err := prepare(ctx, c.Database, file)
	if err != nil {
		return err
	}
	defer pool.Close()

	fmt.Fprintf(c.Out, "Asking %s, one dot for each run: ", c.Client.Name())
	report, err := run(ctx, pool, c.Client, file, func() { fmt.Fprint(c.Out, ".") })
	fmt.Fprint(c.Out, "\n\n")
	if err != nil {
		return err
	}
	path, err := report.save(results)
	report.print(c.Out)
	if err != nil {
		return err
	}
	fmt.Fprintf(c.Out, "\nSaved with all answers as evals/results/%s\n", filepath.Base(path))
	return nil
}

func isMock(client llm.Client) bool {
	_, ok := client.(*llm.Mock)
	return ok
}

func runs(client llm.Client) int {
	if isMock(client) {
		return mockRuns
	}
	return modelRuns
}

// calls is how many calls a model that isn't the mock gets.
func calls(file File) (usual, most int) {
	for _, c := range file.Cases {
		usual += modelRuns
		if c.IsCampaign {
			usual += modelRuns
		}
	}
	return usual, len(file.Cases) * modelRuns * mostCalls
}

func writable(dir string) error {
	f, err := os.CreateTemp(dir, ".try-*")
	if err != nil {
		return err
	}
	return errors.Join(f.Close(), os.Remove(f.Name()))
}

// run asks for every case and judges the answers. It calls done after each run.
// A call that fails is a part of the result; an error means that something of
// ours broke, and then there is no result.
func run(ctx context.Context, pool *pgxpool.Pool, client llm.Client, file File, done func()) (Report, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	campaigns := &campaign.Service{Pool: pool, Now: func() time.Time { return Now }}
	report := newReport(client, file, time.Now())
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&report.Customers); err != nil {
		return Report{}, fmt.Errorf("count customers: %w", err)
	}

	var wait sync.WaitGroup
	var one sync.Mutex // for done
	free := make(chan struct{}, atATime)
	for _, c := range file.Cases {
		j, err := newJudge(ctx, campaigns, c)
		if err != nil {
			cancel(fmt.Errorf("case %s: %w", c.ID, err))
			break
		}
		result := CaseReport{ID: c.ID, Brief: c.Brief, Reason: c.Reason, Expected: j.expected(), Runs: make([]Run, runs(client))}
		report.Cases = append(report.Cases, result)
		for i := range result.Runs {
			free <- struct{}{}
			wait.Go(func() {
				defer func() { <-free }()
				if ctx.Err() != nil {
					return
				}
				r, err := j.run(ctx, client)
				if err != nil {
					cancel(fmt.Errorf("case %s: %w", c.ID, err))
					return
				}
				result.Runs[i] = r
				one.Lock()
				defer one.Unlock()
				done()
			})
		}
	}
	wait.Wait()
	if ctx.Err() != nil {
		return Report{}, context.Cause(ctx)
	}
	report.add()
	return report, nil
}

// run lets the app make a draft from the brief, and judges the model's own first
// answers and what the app has in the end.
func (j *judge) run(ctx context.Context, client llm.Client) (Run, error) {
	c, err := j.campaigns.Create(ctx, j.Brief)
	if err != nil {
		return Run{}, err
	}
	calls := &recorder{Client: client}
	runner := &generate.Runner{LLM: calls, Campaigns: j.campaigns, OnCall: calls.ended}
	if err := runner.Run(ctx, c.ID, c.Revision, generate.All, func(generate.Event) error { return nil }); err != nil {
		return Run{}, err
	}
	if c, err = j.campaigns.Get(ctx, c.ID); err != nil {
		return Run{}, err
	}

	r := Run{OwnAnswer: calls.own(c), AfterSecondAttempt: calls.after(c), Failure: calls.failure()}
	r.SecondAttempts = max(len(calls.segments)-1, 0) + max(len(calls.messages)-1, 0)
	r.Calls = len(calls.segments) + len(calls.messages)
	if err := errors.Join(j.score(ctx, &r.OwnAnswer, c), j.score(ctx, &r.AfterSecondAttempt, c)); err != nil {
		return Run{}, err
	}
	return r, nil
}

// recorder keeps the answers that the app gets during one run.
type recorder struct {
	llm.Client
	last               call
	segments, messages []call
}

// call is one answer, and what the app made of it.
type call struct {
	out    []byte
	err    error
	result string // one of generate.Results
}

func (r *recorder) ProposeSegment(ctx context.Context, request llm.SegmentRequest) ([]byte, error) {
	out, err := r.Client.ProposeSegment(ctx, request)
	r.last = call{out: out, err: err}
	return out, err
}

func (r *recorder) WriteMessages(ctx context.Context, request llm.MessagesRequest, onText func(field, text string)) ([]byte, error) {
	out, err := r.Client.WriteMessages(ctx, request, onText)
	r.last = call{out: out, err: err}
	return out, err
}

// ended is generate.Runner's OnCall.
func (r *recorder) ended(name, result string) {
	r.last.result = result
	if name == "segment" {
		r.segments = append(r.segments, r.last)
	} else {
		r.messages = append(r.messages, r.last)
	}
}

// status says how a segment call ended.
func (c call) status() Status {
	switch c.result {
	case "ok":
		return Campaign
	case "not_a_campaign":
		return NotCampaign
	case "invalid_output":
		return Unusable
	}
	return Failed
}

// readable reports whether there is an answer that the app has read.
func (c call) readable() bool {
	return c.err == nil && len(c.out) <= llm.MaxOutput && (c.result == "ok" || c.result == "invalid_output")
}

// own is the model's first answer to each of the two questions. The texts are
// for the audience of c, which can come from a second attempt.
func (r *recorder) own(c campaign.Campaign) Answer {
	a := read(r.segments[0])
	if len(r.messages) > 0 {
		a.readTexts(r.messages[0], c)
	}
	return a
}

// after is what the app has saved in the end.
func (r *recorder) after(c campaign.Campaign) Answer {
	a := read(r.segments[len(r.segments)-1])
	if len(r.messages) > 0 {
		a.readTexts(r.messages[len(r.messages)-1], c)
	}
	if a.Status == Campaign && c.Rule == nil { // too long to be saved
		return Answer{Status: Unusable}
	}
	if a.Texts = nil; c.Draft != (content.Draft{}) {
		a.Texts = &c.Draft
	}
	return a
}

// read reads a segment answer with the code of the app.
func read(c call) Answer {
	a := Answer{Status: c.status()}
	if !c.readable() {
		return a
	}
	s, problems := generate.ReadSegment(c.out)
	if a.Refused = problems; a.Status == Campaign {
		a.Rule, a.Unsupported, a.Channels = &s.Rule, s.Unsupported, s.Channels
	}
	return a
}

// readTexts reads a messages answer with the code of the app.
func (a *Answer) readTexts(c call, written campaign.Campaign) {
	if !c.readable() {
		return
	}
	d, problems := generate.ReadDraft(c.out, written.Channels)
	if a.Refused = append(a.Refused, problems...); len(problems) == 0 {
		a.Texts = &d
	}
}

// failure says why the run has no complete answer, if a call failed. That call
// is the last one, because the app stops there. Only the errors that the model
// interface defines are repeated: any other could quote the brief.
func (r *recorder) failure() string {
	if r.last.status() != Failed {
		return ""
	}
	cause := "unknown error"
	for _, known := range []error{llm.ErrRefused, llm.ErrCutOff, llm.ErrUnavailable} {
		if errors.Is(r.last.err, known) {
			cause = r.last.err.Error()
		}
	}
	if len(r.messages) > 0 {
		return "texts: " + cause
	}
	return "audience: " + cause
}

// expected puts the expected answer into words, for the person who reads or
// checks a result.
func (j *judge) expected() Expected {
	e := Expected{Status: NotCampaign}
	if !j.IsCampaign {
		return e
	}
	e.Status, e.Channels, e.MustContain = Campaign, j.Channels, j.MustContain
	for i, rule := range j.rules {
		e.Audiences = append(e.Audiences, Audience{rule.Describe(), len(j.want[i])})
	}
	switch {
	case j.AnyUnsupported:
		e.Unsupported = "empty or not"
	case j.HasUnsupported:
		e.Unsupported = "not empty"
	default:
		e.Unsupported = "empty"
	}
	return e
}
