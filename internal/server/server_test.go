package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/imefisto/pressroom/internal/pages"
	"github.com/imefisto/pressroom/internal/tokens"
)

func ok(context.Context) error   { return nil }
func down(context.Context) error { return errors.New("connection refused") }

func do(h http.Handler, method, path, auth, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHealthzOK(t *testing.T) {
	rec := do(New(Deps{Checks: map[string]Checker{"postgres": ok, "storage": ok}}), "GET", "/healthz", "", "")
	if rec.Code != http.StatusOK || rec.Body.String() != "ok\n" {
		t.Errorf("got %d %q", rec.Code, rec.Body.String())
	}
}

func TestHealthzFailing(t *testing.T) {
	rec := do(New(Deps{Checks: map[string]Checker{"postgres": ok, "storage": down}}), "GET", "/healthz", "", "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "storage: connection refused") {
		t.Errorf("body = %q", rec.Body.String())
	}
}

type fakePublisher struct {
	got pages.Input
	res pages.Result
	err error
}

func (f *fakePublisher) Publish(_ context.Context, in pages.Input) (pages.Result, error) {
	f.got = in
	return f.res, f.err
}

func publishHandler(p *fakePublisher) http.Handler {
	return New(Deps{
		AppURL:    "https://app.example.com",
		Publisher: p,
		Authenticate: func(_ context.Context, token string) (string, error) {
			if token == "good" {
				return "token-1", nil
			}
			return "", tokens.ErrInvalid
		},
	})
}

const body = `{"title":"Q3","html":"<h1>Q3</h1>","markdown":"# Q3"}`

func TestPublishCreated(t *testing.T) {
	p := &fakePublisher{res: pages.Result{Version: "20261206T190000.000000Z", Created: true}}
	rec := do(publishHandler(p), "PUT", "/api/v1/pages/q3", "Bearer good", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	var resp publishResponse
	json.NewDecoder(rec.Body).Decode(&resp)
	want := publishResponse{Slug: "q3", Version: "20261206T190000.000000Z", URL: "https://app.example.com/p/q3"}
	if resp != want {
		t.Errorf("response = %+v, want %+v", resp, want)
	}
	wantIn := pages.Input{Slug: "q3", Title: "Q3", HTML: "<h1>Q3</h1>", Markdown: "# Q3", TokenID: "token-1"}
	if p.got != wantIn {
		t.Errorf("publisher got %+v", p.got)
	}
}

func TestPublishUpdated(t *testing.T) {
	p := &fakePublisher{res: pages.Result{Version: "v"}}
	if rec := do(publishHandler(p), "PUT", "/api/v1/pages/q3", "Bearer good", body); rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
}

func TestPublishErrors(t *testing.T) {
	cases := []struct {
		name, auth, body string
		pubErr           error
		want             int
	}{
		{"no token", "", body, nil, 401},
		{"bad token", "Bearer nope", body, nil, 401},
		{"not bearer", "Basic good", body, nil, 401},
		{"bad json", "Bearer good", `{`, nil, 400},
		{"unknown field", "Bearer good", `{"title":"t","htm":"x"}`, nil, 400},
		{"validation", "Bearer good", body, pages.ValidationError("title is required"), 400},
		{"internal", "Bearer good", body, errors.New("db down"), 500},
	}
	for _, c := range cases {
		p := &fakePublisher{err: c.pubErr}
		rec := do(publishHandler(p), "PUT", "/api/v1/pages/q3", c.auth, c.body)
		if rec.Code != c.want {
			t.Errorf("%s: status = %d, want %d (body %s)", c.name, rec.Code, c.want, rec.Body)
		}
		if c.want == 500 && strings.Contains(rec.Body.String(), "db down") {
			t.Errorf("%s: internal error leaked to client", c.name)
		}
	}
}

func TestPublishBodyTooLarge(t *testing.T) {
	big := `{"title":"t","html":"` + strings.Repeat("a", maxBodyBytes) + `"}`
	if rec := do(publishHandler(&fakePublisher{}), "PUT", "/api/v1/pages/q3", "Bearer good", big); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("status = %d, want 413", rec.Code)
	}
}
