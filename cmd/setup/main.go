// Command setup prepares the database and exits.
package main

import (
	"context"
	"log/slog"
	"os"

	"campaigncomposer/internal/db"
)

func main() {
	if err := db.Migrate(context.Background(), os.Getenv("DATABASE_URL")); err != nil {
		slog.Error("setup failed", "error", err)
		os.Exit(1)
	}
	slog.Info("database is migrated")
}
