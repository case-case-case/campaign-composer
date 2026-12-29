package db_test

import (
	"context"
	"testing"

	"campaigncomposer/internal/db"
	"campaigncomposer/internal/testdb"
)

func TestMigrateTwiceIsSafe(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t) // the first migration

	if err := db.Migrate(ctx, pool.Config().ConnString()); err != nil {
		t.Fatalf("second migration: %v", err)
	}

	var slots int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM send_slots").Scan(&slots); err != nil {
		t.Fatalf("count send_slots: %v", err)
	}
	if slots != 2 {
		t.Errorf("send_slots has %d rows, want 2", slots)
	}
}
