// Package testenv connects integration tests to the Postgres and S3 services
// from compose.yaml. Tests are skipped unless PRESSROOM_TEST_DATABASE_URL is set.
package testenv

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/imefisto/pressroom/internal/config"
	"github.com/imefisto/pressroom/internal/db"
	"github.com/imefisto/pressroom/internal/storage"
)

func randomName(prefix string) string {
	b := make([]byte, 6)
	rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

// DB returns a pool on a fresh, migrated schema that is dropped when the test ends.
func DB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("PRESSROOM_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("PRESSROOM_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	schema := randomName("test_")

	admin, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}

	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		admin.Close()
	})
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	return pool
}

// Bucket returns the bucket from the compose stack (moto by default).
func Bucket(t *testing.T) *storage.Bucket {
	t.Helper()
	endpoint := os.Getenv("PRESSROOM_TEST_S3_ENDPOINT")
	if endpoint == "" {
		endpoint = "localhost:5000"
	}
	b, err := storage.New(config.Storage{
		Endpoint: endpoint, Region: "us-east-1", Bucket: "pressroom",
		AccessKeyID: "test", SecretKey: "test", ForcePathStyle: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Check(context.Background()); err != nil {
		t.Fatalf("test bucket: %v", err)
	}
	return b
}

// Slug returns a unique slug so tests sharing the bucket don't collide.
func Slug() string { return randomName("t-") }
