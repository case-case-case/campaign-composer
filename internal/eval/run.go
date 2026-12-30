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
	if !isMock(c.Client) {
		usual, most := calls(file)
		fmt.Fprintf(c.Out, "An eval calls %s about %d times, and at most %d times if every answer needs a second attempt.\n"+
			"The SDK repeats a call that fails on the way up to twice, and that isn't counted here.\n"+
			"The account of your API key pays for the calls.\n", c.Client.Name(), usual, most)
		if c.Confirm != "yes" {
			fmt.Fprint(c.Out, "Nothing has been sent yet. To go ahead: make eval EVAL_CONFIRM=yes\n")
			return nil
		}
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
	report, stopped := run(ctx, pool, c.Client, file, func() { fmt.Fprint(c.Out, ".") })
	fmt.Fprint(c.Out, "\n\n")
	if report.Totals.Runs == 0 {
		return stopped
	}
	path, err := report.save(results)
	report.print(c.Out)
	if err == nil {
		fmt.Fprintf(c.Out, "\nSaved with all answers as evals/results/%s\n", filepath.Base(path))
	}
	return errors.Join(stopped, err)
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
// A call that fails is a part of the result. An error means that the eval was
// stopped or that something of ours broke. The report then has the runs that
// were finished, because they have been paid for, and says that it is incomplete.
func run(ctx context.Context, pool *pgxpool.Pool, client llm.Client, file File, done func()) (Report, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	campaigns := &campaign.Service{Pool: pool, Now: func() time.Time { return Now }}
	report := newReport(client, file, time.Now())
	if err := pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE email LIKE $1) FROM users`, addedEmail("%")).
		Scan(&report.Customers, &report.AddedCustomers); err != nil {
		return Report{}, fmt.Errorf("count customers: %w", err)
	}

	var wait sync.WaitGroup
	var one sync.Mutex                          // for done
	finished := make([][]*Run, len(file.Cases)) // nil if it wasn't
	free := make(chan struct{}, atATime)
	for n, c := range file.Cases {
		finished[n] = make([]*Run, runs(client))
		j, err := newJudge(ctx, campaigns, c)
		if err != nil {
			cancel(fmt.Errorf("case %s: %w", c.ID, err))
			break
		}
		report.Cases = append(report.Cases, CaseReport{ID: c.ID, Brief: c.Brief, Reason: c.Reason, Expected: j.expected()})
		for i := range finished[n] {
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
				finished[n][i] = &r
				one.Lock()
				defer one.Unlock()
				done()
			})
		}
	}
	wait.Wait()
	for n := range report.Cases {
		for _, r := range finished[n] {
			if r != nil {
				report.Cases[n].Runs = append(report.Cases[n].Runs, *r)
			}
		}
	}
	report.add(len(file.Cases) * runs(client))
	if ctx.Err() != nil {
		return report, context.Cause(ctx)
	}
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

// expected puts the expected answer into words, for the person who reads or
// checks a result.
func (j *judge) expected() Expected {
	e := Expected{Status: NotCampaign}
	if !j.IsCampaign {
		return e
	}
	e.Status, e.Channels, e.MustContain, e.AnyAudience = Campaign, j.Channels, j.MustContain, j.AnyAudience
	e.LimitedOffer = j.LimitedOffer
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
