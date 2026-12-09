package tokens_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/imefisto/pressroom/internal/testenv"
	"github.com/imefisto/pressroom/internal/tokens"
)

func TestCreateAndAuthenticate(t *testing.T) {
	pool := testenv.DB(t)
	ctx := context.Background()

	token, err := tokens.Create(ctx, pool, "agent")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(token, "prt_") {
		t.Errorf("token %q lacks prt_ prefix", token)
	}

	var stored string
	pool.QueryRow(ctx, "SELECT token_sha256 FROM api_tokens").Scan(&stored)
	if stored == token || strings.Contains(stored, token) {
		t.Error("token stored in plain text")
	}

	if _, err := tokens.Authenticate(ctx, pool, token); err != nil {
		t.Fatalf("valid token rejected: %v", err)
	}
	var used bool
	pool.QueryRow(ctx, "SELECT last_used_at IS NOT NULL FROM api_tokens").Scan(&used)
	if !used {
		t.Error("last_used_at not set")
	}

	if _, err := tokens.Authenticate(ctx, pool, token+"x"); !errors.Is(err, tokens.ErrInvalid) {
		t.Errorf("wrong token: got %v, want ErrInvalid", err)
	}

	pool.Exec(ctx, "UPDATE api_tokens SET revoked_at = now()")
	if _, err := tokens.Authenticate(ctx, pool, token); !errors.Is(err, tokens.ErrInvalid) {
		t.Errorf("revoked token: got %v, want ErrInvalid", err)
	}
}
