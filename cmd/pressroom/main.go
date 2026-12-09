// Command pressroom runs the Pressroom service.
//
//	pressroom [serve]                 run the service
//	pressroom token create --name N   create an API token and print it once
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/imefisto/pressroom/internal/config"
	"github.com/imefisto/pressroom/internal/db"
	"github.com/imefisto/pressroom/internal/pages"
	"github.com/imefisto/pressroom/internal/server"
	"github.com/imefisto/pressroom/internal/storage"
	"github.com/imefisto/pressroom/internal/tokens"
)

const usage = `usage:
  pressroom [serve]
  pressroom token create --name NAME`

func main() {
	if err := run(os.Args[1:]); err != nil {
		slog.Error("pressroom stopped", "err", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	switch {
	case len(args) == 0 || (len(args) == 1 && args[0] == "serve"):
		return serve()
	case len(args) >= 2 && args[0] == "token" && args[1] == "create":
		return createToken(args[2:])
	default:
		fmt.Fprintln(os.Stderr, usage)
		return errors.New("unknown command")
	}
}

// openDB connects to Postgres and applies pending migrations.
func openDB(ctx context.Context, cfg config.Config) (*pgxpool.Pool, error) {
	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, fmt.Errorf("postgres: %w", err)
	}
	if err := db.Migrate(ctx, pool); err != nil {
		pool.Close()
		return nil, fmt.Errorf("migrations: %w", err)
	}
	return pool, nil
}

func createToken(args []string) error {
	fs := flag.NewFlagSet("token create", flag.ContinueOnError)
	name := fs.String("name", "", "a name to recognise the token by, e.g. claude-code-research")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *name == "" {
		return errors.New("--name is required")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx := context.Background()
	pool, err := openDB(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()

	token, err := tokens.Create(ctx, pool, *name)
	if err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "Save this token now; it will not be shown again:")
	fmt.Println(token)
	return nil
}

func serve() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := openDB(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()

	bucket, err := storage.New(cfg.Storage)
	if err != nil {
		return fmt.Errorf("storage: %w", err)
	}

	handler := server.New(server.Deps{
		AppURL:    cfg.AppURL,
		Checks:    map[string]server.Checker{"postgres": pool.Ping, "storage": bucket.Check},
		Publisher: &pages.Publisher{DB: pool, Store: bucket},
		Authenticate: func(ctx context.Context, token string) (string, error) {
			return tokens.Authenticate(ctx, pool, token)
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
