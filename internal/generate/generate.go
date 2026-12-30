// Package generate turns a brief into a draft, with one model call for the
// audience and one for the text. Nothing a model returns is saved before our
// own checks have read it.
package generate

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"campaigncomposer/internal/audience"
	"campaigncomposer/internal/campaign"
	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/content"
	"campaigncomposer/internal/llm"
)

// What Run can generate.
const (
	All      = "all"      // the audience, and then the messages for it
	Messages = "messages" // the messages for the audience that is saved
)

// attempts is how often a model is asked, if its answers fail our checks.
const attempts = 2

// Runner generates drafts.
type Runner struct {
	LLM       llm.Client
	Campaigns *campaign.Service

	// OnCall, if set, is told how each model call ended: one of Calls and one of
	// Results.
	OnCall func(call, result string)
}

// What OnCall can be told.
var (
	Calls   = []string{SegmentCall, MessagesCall}
	Results = []string{ResultOK, resultStopped, ResultNotACampaign, ResultInvalidOutput,
		string(refused), string(cutOff), string(unavailable)}
)

// Names in Calls and Results. The evals use the exported ones.
const (
	SegmentCall  = "segment"
	MessagesCall = "messages"

	ResultOK            = "ok"
	ResultNotACampaign  = string(notACampaign)
	ResultInvalidOutput = string(invalidOutput)
	resultStopped       = "stopped" // by the marketer, by a shutdown or by a failure of ours
)

// Event is one step of the progress, for the marketer's screen. Data is written
// as JSON.
type Event struct {
	Name string
	Data any
}

type (
	segmentData struct {
		Revision    int               `json:"revision"`
		Description []string          `json:"description"`
		Unsupported []string          `json:"unsupported"`
		Channels    []channel.Channel `json:"channels"`
	}
	deltaData struct {
		Field string `json:"field"`
		Text  string `json:"text"`
	}
	finalData struct {
		Revision int `json:"revision"`
	}
	errorData struct {
		Code    failure `json:"code"`
		Message string  `json:"message"`
	}
)

// failure is the code of an error event.
type failure string

const (
	notACampaign  failure = "not_a_campaign"
	invalidOutput failure = "invalid_output"
	refused       failure = "refused"
	cutOff        failure = "cut_off"
	unavailable   failure = "unavailable"
	conflict      failure = "conflict"
	noAudience    failure = "no_audience"
	notFound      failure = "not_found"
	internal      failure = "internal"
)

func (f failure) Error() string { return string(f) }

// advice tells the marketer what to do.
var advice = map[failure]string{
	notACampaign:  "Bu metin bir kampanya isteğine benzemiyor. Kime, ne göndermek istediğinizi yazın.",
	invalidOutput: "Yapay zekâ kullanılabilir bir sonuç üretemedi. Tekrar deneyin ya da isteği daha açık yazın.",
	refused:       "Yapay zekâ bu isteği yanıtlamayı kabul etmedi. İsteği değiştirip tekrar deneyin.",
	cutOff:        "Yapay zekânın yanıtı çok uzadığı için yarıda kesildi. Tekrar deneyin ya da isteği kısaltın.",
	unavailable: "Yapay zekâya şu anda ulaşılamıyor. Biraz sonra tekrar deneyin. " +
		"Sorun sürerse API anahtarı yanlış olabilir; nedeni sunucunun günlüğünde yazar.",
	conflict: "Kampanya bu arada değişti ya da onaylandı, bu yüzden yeni sonuç kaydedilmedi. " +
		"Kampanyanın son halini kontrol edin.",
	noAudience: "Hedef kitle henüz belli değil. Önce hedef kitleyi oluşturun.",
	notFound:   "Kampanya bulunamadı. Kampanya listesinden tekrar açın.",
	internal:   "Beklenmeyen bir sorun oluştu. Tekrar deneyin.",
}

// Run generates a part of a campaign, saves it and reports each step to emit.
// revision is the one that the marketer sees; if the campaign has another one
// now, or gets one meanwhile, the result is dropped.
//
// A failure that the marketer can act on is an error event, and Run returns nil.
// It returns an error if emit fails, ctx is cancelled or something of ours
// breaks. Only the last of these also sends an error event.
func (r *Runner) Run(ctx context.Context, id string, revision int, part string, emit func(Event) error) error {
	j := &job{Runner: r, emit: emit}
	err := j.run(ctx, id, revision, part)
	var expected failure
	switch {
	case err == nil:
		return nil
	case j.emitErr != nil:
		return j.emitErr
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.As(err, &expected):
		return j.send("error", errorData{expected, advice[expected]})
	}
	// If this can't be sent either, the first error is still the one that matters.
	_ = j.send("error", errorData{internal, advice[internal]})
	return fmt.Errorf("generate: %w", err)
}

// job is one Run.
type job struct {
	*Runner
	emit     func(Event) error
	emitErr  error             // why emit failed; it isn't called again after that
	campaign campaign.Campaign // as last saved
}

func (j *job) send(name string, data any) error {
	if j.emitErr == nil {
		if err := j.emit(Event{name, data}); err != nil {
			j.emitErr = fmt.Errorf("send %s event: %w", name, err)
		}
	}
	return j.emitErr
}

func (j *job) run(ctx context.Context, id string, revision int, part string) error {
	if part != All && part != Messages {
		return errors.New("unknown part")
	}
	c, err := j.Campaigns.Get(ctx, id)
	if err != nil {
		return expect(err)
	}
	// Saving would find this too, but only after the model has been paid for.
	if c.Revision != revision || c.Status != campaign.StatusDraft {
		return conflict
	}
	j.campaign = c
	if part == All {
		if err := j.segment(ctx); err != nil {
			return err
		}
	}
	if j.campaign.Rule == nil {
		return noAudience
	}
	return j.messages(ctx)
}

// segment generates and saves the audience.
func (j *job) segment(ctx context.Context) error {
	c := j.campaign
	var s Segment
	err := j.call(ctx, SegmentCall, func(previous string, errs []string) ([]byte, error) {
		return j.LLM.ProposeSegment(ctx, llm.SegmentRequest{Brief: c.Brief, Previous: previous, Errors: errs})
	}, func(out []byte, _ bool) (problems []string, err error) {
		if s, problems = ReadSegment(out); len(problems) == 0 && !s.IsCampaign {
			return nil, notACampaign
		}
		return problems, nil
	})
	if err != nil {
		return err
	}
	if c, err = j.Campaigns.SaveSegment(ctx, c.ID, c.Revision, s.Rule, s.Unsupported, s.Channels); err != nil {
		return expect(err)
	}
	j.campaign = c
	if err := j.send("segment", segmentData{c.Revision, c.Rule.Describe(), c.Unsupported, c.Channels}); err != nil {
		return err
	}
	counts, err := audience.Count(ctx, j.Campaigns.Pool, *c.Rule, j.Campaigns.Now())
	if err != nil {
		return err
	}
	return j.send("audience", counts)
}

// messages generates and saves the text. Until it is saved, the campaign keeps
// the text it had, so what is streamed can't be approved.
func (j *job) messages(ctx context.Context) error {
	c := j.campaign
	var d content.Draft
	err := j.call(ctx, MessagesCall, func(previous string, errs []string) ([]byte, error) {
		if len(errs) > 0 {
			if err := j.send("content_reset", struct{}{}); err != nil {
				return nil, err
			}
		}
		return j.write(ctx, llm.MessagesRequest{Brief: c.Brief, Audience: c.Rule.Describe(), Unsupported: c.Unsupported,
			Channels: c.Channels, Previous: previous, Errors: errs})
	}, func(out []byte, last bool) (problems []string, err error) {
		// The last answer is saved with its problems. The review shows them, and
		// they block the approval until the marketer has corrected the text.
		if d, problems = ReadDraft(out, c.Channels); len(problems) > 0 || last {
			return problems, nil
		}
		return j.check(ctx, d)
	})
	if err != nil {
		return err
	}
	if c, err = j.Campaigns.SaveMessages(ctx, c.ID, c.Revision, d); err != nil {
		return expect(err)
	}
	return j.send("content_final", finalData{c.Revision})
}

var errTooLong = errors.New("the model streams too much")

// write asks for the text once and streams it to the marketer. It stops the
// model when nobody is listening any more, or when it doesn't come to an end.
func (j *job) write(ctx context.Context, r llm.MessagesRequest) ([]byte, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	size := 0
	out, err := j.LLM.WriteMessages(ctx, r, func(field, text string) {
		if size += len(text); size > llm.MaxOutput {
			cancel()
			return
		}
		if ch, ok := channelOf[field]; !ok || !slices.Contains(r.Channels, ch) {
			return
		}
		if j.send("content_delta", deltaData{field, text}) != nil {
			cancel()
		}
	})
	if size > llm.MaxOutput {
		return nil, errTooLong
	}
	return out, err
}

// call asks the model, and asks again if the answer fails our checks. read
// returns what is wrong with an answer, for the model to correct.
func (j *job) call(ctx context.Context, name string, ask func(previous string, errs []string) ([]byte, error),
	read func(out []byte, last bool) (problems []string, err error)) error {
	var previous string
	var errs []string
	for attempt := range attempts {
		started := time.Now()
		out, err := ask(previous, errs)
		took := time.Since(started)

		var problems []string
		var details []any
		switch {
		case j.emitErr != nil:
			err = j.emitErr
		case ctx.Err() != nil:
			err = ctx.Err()
		case errors.Is(err, llm.ErrSchema):
			problems, err = []string{"the answer doesn't follow the JSON schema"}, nil
		case errors.Is(err, errTooLong), err == nil && len(out) > llm.MaxOutput:
			problems, err = []string{fmt.Sprintf("the answer is longer than %d bytes", llm.MaxOutput)}, nil
		case errors.Is(err, llm.ErrRefused):
			err = refused
		case errors.Is(err, llm.ErrCutOff):
			err = cutOff
		case err != nil:
			// This one holds only a status and a type, which tell a wrong key from
			// an outage. Any other error could quote the brief or the answer.
			if errors.Is(err, llm.ErrUnavailable) {
				details = []any{"cause", err.Error()}
			}
			err = unavailable
		default:
			problems, err = read(out, attempt == attempts-1)
		}
		outcome := result(problems, err)
		slog.InfoContext(ctx, "llm call", append([]any{"campaign", j.campaign.ID, "call", name,
			"result", outcome, "duration", took}, details...)...)
		if j.OnCall != nil {
			j.OnCall(name, outcome)
		}
		if err != nil || len(problems) == 0 {
			return err
		}
		previous, errs = feedback(out, problems)
	}
	return invalidOutput
}

// result is how one attempt ended, as one of Results.
func result(problems []string, err error) string {
	var expected failure
	switch {
	case errors.As(err, &expected):
		return string(expected)
	case err != nil:
		return resultStopped
	case len(problems) > 0:
		return ResultInvalidOutput
	}
	return ResultOK
}

// expect turns the errors of the campaign service that aren't our fault into
// the failure that the marketer sees.
func expect(err error) error {
	var invalid *campaign.InvalidError
	switch {
	case errors.Is(err, campaign.ErrConflict):
		return conflict
	case errors.Is(err, campaign.ErrNotFound):
		return notFound
	case errors.As(err, &invalid): // longer than what is stored
		return invalidOutput
	}
	return err
}
