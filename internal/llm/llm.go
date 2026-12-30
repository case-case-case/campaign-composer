// Package llm asks a language model for an audience and for message text. What
// a model returns can't be trusted: the caller checks all of it.
package llm

import (
	"context"
	"errors"

	"campaigncomposer/internal/channel"
)

// The limits of one answer.
const (
	// MaxOutput is how many bytes of an answer are read. More is as invalid as
	// JSON of the wrong shape: a client stops there and returns ErrSchema, and
	// the caller refuses a longer answer in case a client doesn't.
	MaxOutput = 64 << 10

	// MaxUnsupported and MaxUnsupportedLength limit the list of unsupported
	// parts and the characters in each of them.
	MaxUnsupported       = 20
	MaxUnsupportedLength = 200
)

// How a call can fail, besides a cancelled context. The caller treats any other
// error as ErrUnavailable. Errors must not quote the brief or the answer.
var (
	ErrRefused     = errors.New("the model refused to answer")
	ErrCutOff      = errors.New("the answer was cut off")
	ErrSchema      = errors.New("the answer doesn't follow the schema")
	ErrUnavailable = errors.New("the model can't be reached")
)

// Client is a language model. Both calls return the JSON as the model wrote it.
type Client interface {
	// Name is shown to the marketer.
	Name() string
	// ProposeSegment returns {"is_campaign","conditions","unsupported","channels"}.
	ProposeSegment(ctx context.Context, r SegmentRequest) ([]byte, error)
	// WriteMessages returns {"sms_body","email_subject","email_body"}, and passes
	// on the text of these fields as it arrives. It calls onText one call at a
	// time and never after it has returned. It stops when ctx is cancelled.
	WriteMessages(ctx context.Context, r MessagesRequest, onText func(field, text string)) ([]byte, error)
}

// SegmentRequest asks who a brief is for. In a second attempt, Previous is the
// first answer, possibly cut, and Errors says in English what was wrong with it.
type SegmentRequest struct {
	Brief, Previous string
	Errors          []string
}

// MessagesRequest asks for message text. Audience describes the audience in
// Turkish and never holds customer data. Unsupported are the parts of the brief
// that the audience doesn't follow, in the words of the first answer. Previous and
// Errors are as in SegmentRequest.
type MessagesRequest struct {
	Brief       string
	Audience    []string
	Unsupported []string
	Channels    []channel.Channel
	Previous    string
	Errors      []string
}
