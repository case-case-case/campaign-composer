package llm

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

const (
	defaultModel = "claude-opus-5-6"

	// maxTokens includes the model's thinking, which is always on.
	maxTokens = 16_000

	// How long a call may take, with the retries that the SDK makes. The API first
	// compiles a schema that is new to it, and the one of the segment is larger.
	segmentLimit  = 90 * time.Second
	messagesLimit = 120 * time.Second

	// maxBody is how many bytes of a response are read. Around the text it has
	// the encrypted thinking and, in a stream, over 100 bytes for every piece.
	maxBody = 4 << 20
)

type claude struct {
	api   anthropic.Client
	model string
}

// FromEnv returns Claude if ANTHROPIC_API_KEY is set, with the model in
// ANTHROPIC_MODEL if there is one, and otherwise the mock. If the key turns out
// to be wrong the calls fail: they never fall back to the mock.
func FromEnv() Client {
	key := strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY"))
	if key == "" {
		return NewMock()
	}
	return NewClaude(key, strings.TrimSpace(os.Getenv("ANTHROPIC_MODEL")))
}

// NewClaude returns a client of the Claude API. An empty model is the default one.
func NewClaude(apiKey, model string, opts ...option.RequestOption) Client {
	if model == "" {
		model = defaultModel
	}
	opts = append([]option.RequestOption{
		// The SDK would take a base URL, headers and other credentials from the
		// environment, and could send a brief elsewhere without anyone noticing.
		option.WithoutEnvironmentDefaults(),
		// It could also copy briefs into traces.
		option.WithoutOpenTelemetry(),
		option.WithAPIKey(apiKey),
	}, opts...)
	return &claude{anthropic.NewClient(opts...), model}
}

func (c *claude) Name() string { return c.model }

func (c *claude) ProposeSegment(ctx context.Context, r SegmentRequest) ([]byte, error) {
	limited, cancel := context.WithTimeout(ctx, segmentLimit)
	defer cancel()
	message, err := c.api.Messages.New(limited, c.params(segmentPrompt, segmentText(r), segmentSchema),
		option.WithMiddleware(limitBody))
	if err != nil || message == nil {
		return nil, explain(ctx, limited, err)
	}
	c.logTokens(ctx, message)
	return answer(message)
}

func (c *claude) WriteMessages(ctx context.Context, r MessagesRequest, onText func(field, text string)) ([]byte, error) {
	limited, cancel := context.WithTimeout(ctx, messagesLimit)
	defer cancel()
	stream := c.api.Messages.NewStreaming(limited, c.params(messagesPrompt, messagesText(r), messagesSchema),
		option.WithMiddleware(limitBody))
	defer stream.Close()

	fields := NewFieldStream(onText)
	var message anthropic.Message
	passed, complete := 0, false
	// Events that have already arrived would still be read after a cancellation.
	for !complete && limited.Err() == nil && stream.Next() {
		event := stream.Current()
		err := message.Accumulate(event)
		text := textOf(&message)
		switch {
		case err != nil, len(text) < passed: // the message can't start again
			return nil, explain(ctx, limited, err)
		case len(text) > MaxOutput:
			return nil, errTooLong
		}
		fields.Write([]byte(text[passed:]))
		passed = len(text)
		complete = event.Type == "message_stop"
	}
	// A lost connection can look like the normal end of a stream.
	if err := stream.Err(); err != nil || !complete {
		return nil, explain(ctx, limited, err)
	}
	c.logTokens(ctx, &message)
	return answer(&message)
}

// logTokens is how the cost of the calls can be measured. A call without a complete
// answer isn't in the log, but it may be billed too.
func (c *claude) logTokens(ctx context.Context, m *anthropic.Message) {
	slog.InfoContext(ctx, "llm tokens", "model", c.model, "input", m.Usage.InputTokens, "output", m.Usage.OutputTokens)
}

func (c *claude) params(prompt, text string, schema map[string]any) anthropic.MessageNewParams {
	return anthropic.MessageNewParams{
		Model:     c.model,
		MaxTokens: maxTokens,
		System:    []anthropic.TextBlockParam{{Text: prompt}},
		Messages:  []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock(text))},
		OutputConfig: anthropic.OutputConfigParam{
			Effort: anthropic.OutputConfigEffortMedium,
			Format: anthropic.JSONOutputFormatParam{Schema: schema},
		},
	}
}

var errTooLong = fmt.Errorf("%w: it is longer than %d bytes", ErrSchema, MaxOutput)

// answer returns the text of a complete message. Only end_turn promises that the
// text is whole and follows the schema.
func answer(m *anthropic.Message) ([]byte, error) {
	switch m.StopReason {
	case anthropic.StopReasonEndTurn:
	case anthropic.StopReasonRefusal:
		return nil, ErrRefused
	case anthropic.StopReasonMaxTokens, anthropic.StopReasonModelContextWindowExceeded:
		return nil, ErrCutOff
	default:
		// schema_enforcement_failed, and whatever we don't expect or know.
		return nil, ErrSchema
	}
	text := textOf(m)
	switch {
	case text == "":
		return nil, ErrSchema
	case len(text) > MaxOutput:
		return nil, errTooLong
	}
	return []byte(text), nil
}

// textOf joins the text of a message. Without tools there is one block of it,
// after the thinking.
func textOf(m *anthropic.Message) string {
	var text string
	for _, block := range m.Content {
		if block.Type == "text" {
			text += block.Text
		}
	}
	return text
}

// limitBody makes reading a response fail once it is longer than any real one.
func limitBody(r *http.Request, next option.MiddlewareNext) (*http.Response, error) {
	res, err := next(r)
	if err == nil {
		res.Body = http.MaxBytesReader(nil, res.Body, maxBody)
	}
	return res, err
}

// errorType is what the API's error types look like. Anything else in that place
// isn't one, and could be text of the request.
var errorType = regexp.MustCompile(`^[a-z_]{1,40}$`)

// explain turns an error of the SDK into one of ours. It keeps the status and
// the type, which tell a wrong key from an outage, and nothing else: the SDK's
// error holds the response and the request.
func explain(ctx, limited context.Context, err error) error {
	var tooLarge *http.MaxBytesError
	var response *anthropic.Error
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.As(err, &tooLarge):
		return errTooLong
	case limited.Err() != nil:
		return fmt.Errorf("%w: no complete answer in time", ErrUnavailable)
	case errors.As(err, &response):
		// An error in the middle of a stream comes with the stream's status, 200.
		detail := fmt.Sprintf("HTTP %d", response.StatusCode)
		if t := string(response.Type()); errorType.MatchString(t) {
			detail += ", " + t
		}
		return fmt.Errorf("%w: %s", ErrUnavailable, detail)
	}
	return fmt.Errorf("%w: no connection, or no readable answer", ErrUnavailable)
}
