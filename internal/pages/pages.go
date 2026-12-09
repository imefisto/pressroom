// Package pages publishes page versions: immutable files in storage, then a
// Postgres transaction that records the version and moves the latest pointer.
package pages

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	MaxHTMLBytes     = 5 << 20
	MaxMarkdownBytes = 2 << 20
	MaxTitleChars    = 300

	// searchChars caps how much markdown goes into the full-text index, to stay
	// well below Postgres's 1 MB tsvector limit.
	searchChars = 200_000

	versionLayout = "20060102T150405.000000Z"
)

var slugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,99}$`)

// ValidationError is a problem with the caller's input.
type ValidationError string

func (e ValidationError) Error() string { return string(e) }

// Store writes objects to S3-compatible storage.
type Store interface {
	Put(ctx context.Context, key, contentType string, data []byte) error
}

type Publisher struct {
	DB    *pgxpool.Pool
	Store Store
	Now   func() time.Time // nil means time.Now
}

type Input struct {
	Slug     string
	Title    string
	HTML     string
	Markdown string
	TokenID  string
}

type Result struct {
	Version string
	Created bool // true if this publish created the page
}

func validate(in Input) error {
	switch {
	case !slugRe.MatchString(in.Slug):
		return ValidationError("slug must be 1-100 characters of a-z, 0-9 and '-', starting with a letter or digit")
	case strings.TrimSpace(in.Title) == "":
		return ValidationError("title is required")
	case len([]rune(in.Title)) > MaxTitleChars:
		return ValidationError(fmt.Sprintf("title is longer than %d characters", MaxTitleChars))
	case in.HTML == "":
		return ValidationError("html is required")
	case len(in.HTML) > MaxHTMLBytes:
		return ValidationError(fmt.Sprintf("html is larger than %d bytes", MaxHTMLBytes))
	case in.Markdown == "":
		return ValidationError("markdown is required")
	case len(in.Markdown) > MaxMarkdownBytes:
		return ValidationError(fmt.Sprintf("markdown is larger than %d bytes", MaxMarkdownBytes))
	}
	return nil
}

// nextVersion returns the version key for now, bumped past latest if needed so
// keys of one page always increase, even with clock skew or same-microsecond publishes.
func nextVersion(now time.Time, latest string) string {
	key := now.UTC().Format(versionLayout)
	if latest != "" && key <= latest {
		if t, err := time.Parse(versionLayout, latest); err == nil {
			key = t.Add(time.Microsecond).Format(versionLayout)
		}
	}
	return key
}

func objectKey(slug, version, ext string) string {
	return "pages/" + slug + "/" + version + "." + ext
}

// Publish stores a new version of the page and makes it the latest, creating
// the page (private) if the slug is new.
//
// Publishes to the same slug are serialized with a transaction-scoped advisory
// lock, held while the files are written. Files are written before the version
// row exists, so a failure leaves only unreferenced files, never a version
// that points at missing ones.
func (p *Publisher) Publish(ctx context.Context, in Input) (Result, error) {
	if err := validate(in); err != nil {
		return Result{}, err
	}
	now := time.Now
	if p.Now != nil {
		now = p.Now
	}

	tx, err := p.DB.Begin(ctx)
	if err != nil {
		return Result{}, err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('pressroom-page:' || $1))", in.Slug); err != nil {
		return Result{}, err
	}

	var pageID, latest string
	err = tx.QueryRow(ctx, `SELECT p.id::text, coalesce(v.version, '')
		FROM pages p LEFT JOIN page_versions v ON v.id = p.latest_version_id
		WHERE p.slug = $1`, in.Slug).Scan(&pageID, &latest)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Result{}, err
	}

	version := nextVersion(now(), latest)
	if err := p.Store.Put(ctx, objectKey(in.Slug, version, "html"), "text/html; charset=utf-8", []byte(in.HTML)); err != nil {
		return Result{}, fmt.Errorf("storing html: %w", err)
	}
	if err := p.Store.Put(ctx, objectKey(in.Slug, version, "md"), "text/markdown; charset=utf-8", []byte(in.Markdown)); err != nil {
		return Result{}, fmt.Errorf("storing markdown: %w", err)
	}

	created := pageID == ""
	if created {
		if err := tx.QueryRow(ctx, "INSERT INTO pages (slug) VALUES ($1) RETURNING id::text", in.Slug).Scan(&pageID); err != nil {
			return Result{}, err
		}
	}

	sum := sha256.Sum256([]byte(in.HTML))
	var tokenID *string
	if in.TokenID != "" {
		tokenID = &in.TokenID
	}
	var versionID string
	err = tx.QueryRow(ctx, `INSERT INTO page_versions
		(page_id, version, title, html_size, html_sha256, md_source, search, api_token_id)
		VALUES ($1, $2, $3, $4, $5, 'agent',
			setweight(to_tsvector('simple', $3), 'A') || setweight(to_tsvector('simple', left($6, $7)), 'B'),
			$8)
		RETURNING id::text`,
		pageID, version, in.Title, len(in.HTML), hex.EncodeToString(sum[:]), in.Markdown, searchChars, tokenID,
	).Scan(&versionID)
	if err != nil {
		return Result{}, err
	}
	if _, err := tx.Exec(ctx, "UPDATE pages SET latest_version_id = $1, updated_at = now() WHERE id = $2", versionID, pageID); err != nil {
		return Result{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Result{}, err
	}
	return Result{Version: version, Created: created}, nil
}
