// Command api serves the web app and the HTTP API.
package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"campaigncomposer/internal/db"
	"campaigncomposer/internal/httpapi"
	"campaigncomposer/internal/llm"
	"campaigncomposer/internal/logging"
	"campaigncomposer/web"
)

const (
	address         = ":8080"
	shutdownTimeout = 5 * time.Second
)

func main() {
	logging.Setup(os.Stderr)
	if err := run(); err != nil {
		slog.Error("api stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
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
	server := &http.Server{
		Addr:              address,
		Handler:           httpapi.New(httpapi.Deps{Pool: pool, LLM: model, Web: app, Stopping: ctx}),
		ReadHeaderTimeout: 5 * time.Second,
		ErrorLog:          logging.Server(),
	}

	serveErr := make(chan error, 1)
	go func() { serveErr <- server.ListenAndServe() }()
	slog.Info("api listening", "address", address, "llm", model.Name())

	select {
	case err := <-serveErr:
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shut down: %w", err)
	}
	if err := <-serveErr; !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", err)
	}
	return nil
}
