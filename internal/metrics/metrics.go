// Package metrics exports numbers in the Prometheus format. Every label value is
// from a fixed list, so that no text from outside gets into a label.
package metrics

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/provider"
	"campaigncomposer/internal/tracking"
)

const (
	// maxAge is how old the numbers from the database may be. Scraping more
	// often doesn't make more queries.
	maxAge     = 5 * time.Second
	queryLimit = 3 * time.Second
)

// API has the metrics of the api: what is in the database, and the model calls.
type API struct {
	registry *prometheus.Registry
	calls    *prometheus.CounterVec
}

// NewAPI returns the metrics of the api. Only the api exports the numbers from
// the database: two workers would report them twice.
//
// calls and results are all that Call can be told, from internal/generate. This
// package doesn't import it, because the client for Claude would come with it into
// the worker.
func NewAPI(pool *pgxpool.Pool, calls, results []string) *API {
	return newAPI(pool, calls, results, maxAge)
}

func newAPI(pool *pgxpool.Pool, calls, results []string, maxAge time.Duration) *API {
	m := &API{registry: prometheus.NewRegistry(), calls: prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "llm_calls_total",
		Help: "Model calls by how they ended. A second attempt is a call of its own. " +
			"If its text is saved although it still has problems, it counts as ok.",
	}, []string{"call", "result"})}
	// Everything starts at 0, because a missing number can't be told from a new one.
	for _, call := range calls {
		for _, result := range results {
			m.calls.WithLabelValues(call, result)
		}
	}
	m.registry.MustRegister(m.calls, &stored{pool: pool, maxAge: maxAge})
	return m
}

// Call counts one model call. It has the form of generate.Runner.OnCall.
func (m *API) Call(call, result string) { m.calls.WithLabelValues(call, result).Inc() }

// Handler answers a scrape.
func (m *API) Handler() http.Handler { return handler(m.registry) }

// Worker has the metrics of one worker process.
type Worker struct {
	registry *prometheus.Registry
	attempts *prometheus.CounterVec
	duration *prometheus.HistogramVec
}

// NewWorker returns the metrics of a worker.
func NewWorker() *Worker {
	m := &Worker{
		registry: prometheus.NewRegistry(),
		attempts: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "send_attempts_total", Help: "Requests to the provider by outcome.",
		}, []string{"channel", "outcome"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "send_duration_seconds", Help: "How long a request to the provider took, whatever its outcome.",
			Buckets: []float64{.025, .05, .1, .25, .5, 1, 2.5, 5}, // a request times out after 5 seconds
		}, []string{"channel"}),
	}
	for _, ch := range channel.All {
		for outcome := provider.Accepted; outcome <= provider.NotSent; outcome++ {
			m.attempts.WithLabelValues(string(ch), outcome.String())
		}
		m.duration.WithLabelValues(string(ch))
	}
	m.registry.MustRegister(m.attempts, m.duration)
	return m
}

// Attempt counts one request. It has the form of worker.Worker.OnResult.
func (m *Worker) Attempt(ch channel.Channel, outcome provider.Outcome, took time.Duration) {
	m.attempts.WithLabelValues(string(ch), outcome.String()).Inc()
	m.duration.WithLabelValues(string(ch)).Observe(took.Seconds())
}

// Handler answers a scrape.
func (m *Worker) Handler() http.Handler { return handler(m.registry) }

func handler(registry *prometheus.Registry) http.Handler {
	return promhttp.HandlerFor(registry, promhttp.HandlerOpts{})
}

var (
	messagesDesc = prometheus.NewDesc("campaign_messages", "Messages of all campaigns by state.", []string{"channel", "state"}, nil)
	oldestDesc   = prometheus.NewDesc("queue_oldest_due_seconds", "How long the message that has waited longest is due. 0 if none is.", nil, nil)
)

// stored reads its numbers from the database when somebody asks for them.
type stored struct {
	pool   *pgxpool.Pool
	maxAge time.Duration

	mu      sync.Mutex
	readAt  time.Time
	metrics []prometheus.Metric
}

func (s *stored) Describe(out chan<- *prometheus.Desc) {
	out <- messagesDesc
	out <- oldestDesc
}

// Collect leaves the numbers out if they can't be read: old ones would look like
// a queue that stands still.
func (s *stored) Collect(out chan<- prometheus.Metric) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.readAt.IsZero() || time.Since(s.readAt) >= s.maxAge {
		var err error
		if s.metrics, err = s.read(); err != nil {
			slog.Error("can't read the metrics", "error", err)
		}
		s.readAt = time.Now() // after an error too, so that it isn't asked more often then
	}
	for _, metric := range s.metrics {
		out <- metric
	}
}

func (s *stored) read() ([]prometheus.Metric, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryLimit)
	defer cancel()
	type key struct {
		channel channel.Channel
		state   string
	}
	counts := map[key]float64{}
	rows, err := s.pool.Query(ctx, `SELECT channel, state, count(*)::float8 FROM messages GROUP BY channel, state`)
	if err != nil {
		return nil, err
	}
	var k key
	var n float64
	if _, err := pgx.ForEachRow(rows, []any{&k.channel, &k.state, &n}, func() error { counts[k] = n; return nil }); err != nil {
		return nil, err
	}
	// Due means what it means for a worker: waiting, or left behind by one that
	// has crashed.
	var oldest float64
	if err := s.pool.QueryRow(ctx, `SELECT COALESCE(EXTRACT(EPOCH FROM now() - min(since)), 0)::float8 FROM (
			SELECT min(next_attempt_at) AS since FROM messages WHERE state = 'pending' AND next_attempt_at <= now()
			UNION ALL
			SELECT min(lease_until) FROM messages WHERE state = 'sending' AND lease_until <= now()
		) due`).Scan(&oldest); err != nil {
		return nil, err
	}

	metrics := []prometheus.Metric{prometheus.MustNewConstMetric(oldestDesc, prometheus.GaugeValue, oldest)}
	for _, ch := range channel.All {
		for _, state := range tracking.States {
			metrics = append(metrics, prometheus.MustNewConstMetric(messagesDesc, prometheus.GaugeValue,
				counts[key{ch, state}], string(ch), state))
		}
	}
	return metrics, nil
}
