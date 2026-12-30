// Command api serves the web app and the HTTP API.
package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"campaigncomposer/internal/db"
	"campaigncomposer/internal/httpapi"
	"campaigncomposer/internal/llm"
	"campaigncomposer/internal/logging"
	"campaigncomposer/web"
)

const address = ":8080"

// limits keep a client that is stuck from holding on to us.
type limits struct {
	read     time.Duration // for a request with its body
	write    time.Duration // from the end of the headers of a request to the end of its answer
	idle     time.Duration // for a connection between two requests
	shutdown time.Duration // for the requests that are open when the shutdown begins
}

// A stream has its own limit for each piece, in internal/httpapi.
var defaultLimits = limits{read: 10 * time.Second, write: 30 * time.Second, idle: time.Minute, shutdown: 5 * time.Second}

func main() {
	logging.Setup(os.Stderr)
	if err := run(); err != nil {
		slog.Error("api stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	hosts, err := allowedHosts(os.Getenv("ALLOWED_HOSTS"))
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := db.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer pool.Close()

	app, err := fs.Sub(web.Dist, "dist")
	if err != nil {
		return fmt.Errorf("open the web app: %w", err)
	}
	model := llm.FromEnv()
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	slog.Info("api listening", "address", address, "llm", model.Name())
	return serve(ctx, listener, httpapi.New(httpapi.Deps{Pool: pool, LLM: model, Hosts: hosts, Web: app, Stopping: ctx}), defaultLimits)
}

// serve answers requests until ctx is cancelled, and then lets the open ones
// finish.
func serve(ctx context.Context, listener net.Listener, handler http.Handler, l limits) error {
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: min(5*time.Second, l.read),
		// Go stops the first limit when the body has been read, and a stream
		// replaces the second one, so neither of them ends a stream.
		ReadTimeout:  l.read,
		WriteTimeout: l.write,
		IdleTimeout:  l.idle,
		ErrorLog:     logging.Server(),
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(listener) }()

	select {
	case err := <-serveErr:
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
	}

	limited, cancel := context.WithTimeout(context.Background(), l.shutdown)
	defer cancel()
	if err := server.Shutdown(limited); errors.Is(err, context.DeadlineExceeded) {
		slog.Warn("some requests didn't end in time, closing their connections")
		_ = server.Close()
	} else if err != nil {
		return fmt.Errorf("shut down: %w", err)
	}
	if err := <-serveErr; !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", err)
	}
	return nil
}

// allowedHosts reads a list of host names. A mistake in it is an error, because
// a name that never fits would look as if the api didn't work.
func allowedHosts(list string) ([]string, error) {
	var hosts []string
	for name := range strings.SplitSeq(list, ",") {
		name = strings.ToLower(strings.TrimSpace(name))
		if name == "" {
			continue
		}
		if strings.ContainsFunc(name, func(r rune) bool {
			return (r < 'a' || r > 'z') && (r < '0' || r > '9') && !slices.Contains([]rune(".-_"), r)
		}) {
			return nil, fmt.Errorf("ALLOWED_HOSTS: %q must be only a host name, without http:// and without a port", name)
		}
		hosts = append(hosts, name)
	}
	return hosts, nil
}
