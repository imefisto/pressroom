// Package server holds Pressroom's HTTP handlers.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/imefisto/pressroom/internal/pages"
	"github.com/imefisto/pressroom/internal/tokens"
)

// Checker reports whether a dependency is reachable.
type Checker func(ctx context.Context) error

// Publisher stores a new page version.
type Publisher interface {
	Publish(ctx context.Context, in pages.Input) (pages.Result, error)
}

type Deps struct {
	AppURL    string
	Checks    map[string]Checker
	Publisher Publisher
	// Authenticate returns the token's ID, or an error if the token is invalid.
	Authenticate func(ctx context.Context, token string) (string, error)
}

// maxBodyBytes leaves room for JSON escaping on top of the html and markdown limits.
const maxBodyBytes = 2 * (pages.MaxHTMLBytes + pages.MaxMarkdownBytes)

func New(d Deps) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", d.healthz)
	mux.HandleFunc("PUT /api/v1/pages/{slug}", d.requireToken(d.publish))
	return mux
}

func (d Deps) healthz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()

	status := http.StatusOK
	body := ""
	for name, check := range d.Checks {
		if err := check(ctx); err != nil {
			status = http.StatusServiceUnavailable
			body += name + ": " + err.Error() + "\n"
		}
	}
	if body == "" {
		body = "ok\n"
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	w.Write([]byte(body))
}

type ctxKey struct{}

func (d Deps) requireToken(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		var id string
		var err error
		if ok && token != "" {
			id, err = d.Authenticate(r.Context(), token)
		}
		if !ok || token == "" || err != nil {
			if err != nil && !errors.Is(err, tokens.ErrInvalid) {
				slog.Error("authenticating token", "err", err)
			}
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeError(w, http.StatusUnauthorized, "missing or invalid API token")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, id)))
	}
}

type publishRequest struct {
	Title    string `json:"title"`
	HTML     string `json:"html"`
	Markdown string `json:"markdown"`
}

type publishResponse struct {
	Slug    string `json:"slug"`
	Version string `json:"version"`
	URL     string `json:"url"`
}

func (d Deps) publish(w http.ResponseWriter, r *http.Request) {
	var req publishRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}

	slug := r.PathValue("slug")
	tokenID, _ := r.Context().Value(ctxKey{}).(string)
	res, err := d.Publisher.Publish(r.Context(), pages.Input{
		Slug: slug, Title: req.Title, HTML: req.HTML, Markdown: req.Markdown, TokenID: tokenID,
	})
	var invalid pages.ValidationError
	switch {
	case errors.As(err, &invalid):
		writeError(w, http.StatusBadRequest, invalid.Error())
		return
	case err != nil:
		slog.Error("publishing page", "slug", slug, "err", err)
		writeError(w, http.StatusInternalServerError, "could not publish the page")
		return
	}

	status := http.StatusOK
	if res.Created {
		status = http.StatusCreated
	}
	writeJSON(w, status, publishResponse{Slug: slug, Version: res.Version, URL: d.AppURL + "/p/" + slug})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
