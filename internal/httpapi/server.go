// Package httpapi serves the HTTP API.
package httpapi

import (
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Deps is what the handlers need.
type Deps struct {
	Pool *pgxpool.Pool
}

// New returns the handler for every route.
func New(deps Deps) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", handleHealthz)
	mux.HandleFunc("GET /readyz", handleReadyz(deps.Pool))
	return mux
}
