// Command setup prepares the database and exits.
package main

import (
	"context"
	"log/slog"
	"os"
	"time"

	"campaigncomposer/internal/db"
	"campaigncomposer/internal/logging"
	"campaigncomposer/internal/seed"
)

func main() {
	logging.Setup(os.Stderr)
	if err := run(context.Background(), os.Getenv("DATABASE_URL")); err != nil {
		slog.Error("setup failed", "error", err)
		os.Exit(1)
	}
	slog.Info("database is ready")
}

func run(ctx context.Context, url string) error {
	if err := db.Migrate(ctx, url); err != nil {
		return err
	}
	pool, err := db.Open(ctx, url)
	if err != nil {
		return err
	}
	defer pool.Close()
	return seed.Run(ctx, pool, time.Now())
}
