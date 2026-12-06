// Command pressroom runs the Pressroom service.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/imefisto/pressroom/internal/config"
	"github.com/imefisto/pressroom/internal/server"
)

func main() {
	if err := run(); err != nil {
		slog.Error("pressroom stopped", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("postgres: %w", err)
	}
	defer db.Close()

	lookup := minio.BucketLookupAuto
	if cfg.Storage.ForcePathStyle {
		lookup = minio.BucketLookupPath
	}
	store, err := minio.New(cfg.Storage.Endpoint, &minio.Options{
		Creds:        credentials.NewStaticV4(cfg.Storage.AccessKeyID, cfg.Storage.SecretKey, ""),
		Secure:       cfg.Storage.Secure,
		Region:       cfg.Storage.Region,
		BucketLookup: lookup,
	})
	if err != nil {
		return fmt.Errorf("storage: %w", err)
	}

	handler := server.New(map[string]server.Checker{
		"postgres": db.Ping,
		"storage": func(ctx context.Context) error {
			exists, err := store.BucketExists(ctx, cfg.Storage.Bucket)
			if err != nil {
				return err
			}
			if !exists {
				return fmt.Errorf("bucket %q does not exist", cfg.Storage.Bucket)
			}
			return nil
		},
	})

	srv := &http.Server{Addr: cfg.ListenAddr, Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	errc := make(chan error, 1)
	go func() {
		slog.Info("listening", "addr", cfg.ListenAddr)
		errc <- srv.ListenAndServe()
	}()

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return err
	}
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
