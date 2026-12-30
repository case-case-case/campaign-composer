// Package httpapi serves the HTTP API and the web app. It is the only way into
// the application.
package httpapi

import (
	"context"
	"io/fs"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"campaigncomposer/internal/campaign"
	"campaigncomposer/internal/generate"
	"campaigncomposer/internal/llm"
	"campaigncomposer/internal/metrics"
	"campaigncomposer/internal/tracking"
)

const (
	// totalsInterval is how often a campaign that somebody watches is counted.
	totalsInterval = time.Second

	// pingInterval is how often an open stream sends something, whatever happens.
	pingInterval = 15 * time.Second

	// writeLimit is how long a browser may take to accept one piece of a stream.
	// It is shorter than the time that cmd/api has for a shutdown.
	writeLimit = 3 * time.Second
)

// Deps is what the handlers need.
type Deps struct {
	Pool *pgxpool.Pool
	LLM  llm.Client
	// Hosts are the names that the api answers to besides those of this computer,
	// in lower case.
	Hosts []string
	// Web is the built web app, with index.html at the top. Without that file
	// there is no app yet.
	Web fs.FS
	// Stopping is cancelled when the server shuts down. That ends the open
	// streams, which http.Server.Shutdown would wait for. Nil means never.
	Stopping context.Context
}

type api struct {
	Deps
	campaigns *campaign.Service
	generator *generate.Runner
	hub       *tracking.Hub
	metrics   *metrics.API

	ping, writeLimit time.Duration
}

// New returns the handler for every route.
func New(deps Deps) http.Handler { return newAPI(deps).handler() }

func newAPI(deps Deps) *api {
	if deps.Stopping == nil {
		deps.Stopping = context.Background()
	}
	campaigns := &campaign.Service{Pool: deps.Pool, Now: time.Now}
	numbers := metrics.NewAPI(deps.Pool, generate.Calls, generate.Results)
	return &api{
		Deps:      deps,
		campaigns: campaigns,
		generator: &generate.Runner{LLM: deps.LLM, Campaigns: campaigns, OnCall: numbers.Call},
		hub:       tracking.NewHub(deps.Pool, totalsInterval),
		metrics:   numbers,
		ping:      pingInterval, writeLimit: writeLimit,
	}
}

func (a *api) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", handleHealthz)
	mux.HandleFunc("GET /readyz", handleReadyz(a.Pool))
	mux.Handle("GET /metrics", a.metrics.Handler())

	for pattern, h := range map[string]handler{
		"GET /api/meta":                          a.meta,
		"POST /api/campaigns":                    a.createCampaign,
		"GET /api/campaigns":                     a.listCampaigns,
		"GET /api/campaigns/{id}":                a.getCampaign,
		"PATCH /api/campaigns/{id}":              a.updateCampaign,
		"POST /api/campaigns/{id}/generate":      a.generate,
		"POST /api/campaigns/{id}/approve":       a.approveCampaign,
		"GET /api/campaigns/{id}/events":         a.events,
		"GET /api/campaigns/{id}/messages":       a.listMessages,
		"PUT /api/users/{id}/consents/{channel}": a.putConsent,
		// What isn't a route of the API must not look like a page of the app.
		"/api":  noRoute,
		"/api/": noRoute,
		"/":     a.static,
	} {
		mux.Handle(pattern, h)
	}
	return logRequests(secure(a.Hosts, mux))
}
