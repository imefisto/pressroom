// Package tokens creates and checks API tokens. Only a SHA-256 hash of each
// token is stored; the token itself is shown once, when it is created.
package tokens

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const prefix = "prt_"

// ErrInvalid means the token is unknown or revoked.
var ErrInvalid = errors.New("invalid API token")

func hash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Create stores a new token with the given name and returns the token.
func Create(ctx context.Context, pool *pgxpool.Pool, name string) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	token := prefix + base64.RawURLEncoding.EncodeToString(b)
	_, err := pool.Exec(ctx, "INSERT INTO api_tokens (name, token_sha256) VALUES ($1, $2)", name, hash(token))
	if err != nil {
		return "", err
	}
	return token, nil
}

// Authenticate returns the ID of a valid, unrevoked token and records its use.
func Authenticate(ctx context.Context, pool *pgxpool.Pool, token string) (string, error) {
	var id string
	err := pool.QueryRow(ctx, `UPDATE api_tokens SET last_used_at = now()
		WHERE token_sha256 = $1 AND revoked_at IS NULL
		RETURNING id::text`, hash(token)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrInvalid
	}
	return id, err
}
