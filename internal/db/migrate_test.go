package db_test

import (
	"context"
	"testing"

	"github.com/imefisto/pressroom/internal/db"
	"github.com/imefisto/pressroom/internal/testenv"
)

func TestMigrateIsIdempotent(t *testing.T) {
	pool := testenv.DB(t) // already migrated once
	if err := db.Migrate(context.Background(), pool); err != nil {
		t.Fatalf("second run: %v", err)
	}
	var n int
	pool.QueryRow(context.Background(), "SELECT count(*) FROM schema_migrations").Scan(&n)
	if n != 1 {
		t.Errorf("schema_migrations rows = %d, want 1", n)
	}
}
