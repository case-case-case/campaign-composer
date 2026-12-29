// Command worker sends the messages of approved campaigns.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/db"
	"campaigncomposer/internal/logging"
	"campaigncomposer/internal/provider"
	"campaigncomposer/internal/queue"
	"campaigncomposer/internal/ratelimit"
	"campaigncomposer/internal/worker"
)

const sendTimeout = 5 * time.Second

func main() {
	logging.Setup(os.Stderr)
	if err := run(); err != nil {
		slog.Error("worker stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	address := os.Getenv("PROVIDER_URL")
	if err := checkProviderURL(address); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := db.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer pool.Close()

	w := worker.New(queue.New(pool), ratelimit.New(pool), provider.New(address, sendTimeout), slog.Default())
	slog.Info("worker started")
	errs := make([]error, len(channel.All))
	var channels sync.WaitGroup
	for i, ch := range channel.All {
		channels.Go(func() { errs[i] = w.Run(ctx, ch) })
	}
	channels.Wait()
	slog.Info("worker finished")
	return errors.Join(errs...)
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
