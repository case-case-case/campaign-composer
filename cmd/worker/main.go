// Command worker sends the messages of approved campaigns.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/db"
	"campaigncomposer/internal/logging"
	"campaigncomposer/internal/metrics"
	"campaigncomposer/internal/provider"
	"campaigncomposer/internal/queue"
	"campaigncomposer/internal/ratelimit"
	"campaigncomposer/internal/worker"
)

const (
	sendTimeout = 5 * time.Second
	// address is for health checks and metrics, inside the Docker network only.
	address = ":9090"
)

func main() {
	logging.Setup(os.Stderr)
	if err := run(); err != nil {
		slog.Error("worker stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	providerURL := os.Getenv("PROVIDER_URL")
	if err := checkProviderURL(providerURL); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := db.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer pool.Close()

	w := worker.New(queue.New(pool), ratelimit.New(pool), provider.New(providerURL, sendTimeout), slog.Default())
	numbers := metrics.NewWorker()
	w.OnResult = numbers.Attempt

	server := &http.Server{
		Addr: address, Handler: routes(numbers.Handler()),
		ReadHeaderTimeout: 5 * time.Second, ErrorLog: logging.Server(),
	}
	serveErr := make(chan error, 1)
	go func() {
		err := server.ListenAndServe()
		// Nobody can see how a worker without this server is doing, so it ends,
		// and Docker starts a new one.
		stop()
		serveErr <- err
	}()
	slog.Info("worker started", "address", address)
	errs := make([]error, len(channel.All))
	var channels sync.WaitGroup
	for i, ch := range channel.All {
		channels.Go(func() { errs[i] = w.Run(ctx, ch) })
	}
	channels.Wait()
	_ = server.Close()
	if err := <-serveErr; !errors.Is(err, http.ErrServerClosed) {
		errs = append(errs, fmt.Errorf("serve health and metrics: %w", err))
	}
	slog.Info("worker finished")
	return errors.Join(errs...)
}

// routes answers a health check as long as the process runs. What the workers
// depend on isn't part of it: they wait for it themselves, and a restart
// wouldn't bring it back.
func routes(numbers http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(http.ResponseWriter, *http.Request) {})
	mux.Handle("GET /metrics", numbers)
	return mux
}

// checkProviderURL says what is wrong without repeating the address, which may
// hold a password.
func checkProviderURL(address string) error {
	u, err := url.Parse(address)
	switch {
	case err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "":
		return errors.New("PROVIDER_URL must be http:// or https:// followed by a host")
	case u.User != nil:
		return errors.New("PROVIDER_URL must not contain a user name or password")
	}
	return nil
}
