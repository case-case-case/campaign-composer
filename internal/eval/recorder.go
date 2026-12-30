package eval

import (
	"context"
	"errors"

	"campaigncomposer/internal/campaign"
	"campaigncomposer/internal/content"
	"campaigncomposer/internal/generate"
	"campaigncomposer/internal/llm"
)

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
	if name == generate.SegmentCall {
		r.segments = append(r.segments, r.last)
	} else {
		r.messages = append(r.messages, r.last)
	}
}

// status says how a segment call ended.
func (c call) status() Status {
	switch c.result {
	case generate.ResultOK:
		return Campaign
	case generate.ResultNotACampaign:
		return NotCampaign
	case generate.ResultInvalidOutput:
		return Unusable
	}
	return Failed
}

// readable reports whether there is an answer that the app has read.
func (c call) readable() bool {
	return c.err == nil && len(c.out) <= llm.MaxOutput && (c.result == generate.ResultOK || c.result == generate.ResultInvalidOutput)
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
