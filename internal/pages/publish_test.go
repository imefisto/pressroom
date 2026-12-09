package pages_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/imefisto/pressroom/internal/pages"
	"github.com/imefisto/pressroom/internal/testenv"
)

func TestPublishCreatesThenAddsVersions(t *testing.T) {
	pool := testenv.DB(t)
	bucket := testenv.Bucket(t)
	ctx := context.Background()
	fixed := time.Date(2026, 12, 6, 19, 0, 0, 0, time.UTC)
	p := &pages.Publisher{DB: pool, Store: bucket, Now: func() time.Time { return fixed }}
	slug := testenv.Slug()

	first, err := p.Publish(ctx, pages.Input{Slug: slug, Title: "Q3 sales", HTML: "<h1>v1</h1>", Markdown: "# v1"})
	if err != nil {
		t.Fatal(err)
	}
	if !first.Created || first.Version != "20261206T190000.000000Z" {
		t.Errorf("first publish = %+v", first)
	}

	// Same clock reading: the version key must still increase.
	second, err := p.Publish(ctx, pages.Input{Slug: slug, Title: "Q3 sales (final)", HTML: "<h1>v2</h1>", Markdown: "# v2"})
	if err != nil {
		t.Fatal(err)
	}
	if second.Created || second.Version <= first.Version {
		t.Errorf("second publish = %+v, first = %+v", second, first)
	}

	// Old version's files are untouched; new ones exist.
	for key, want := range map[string]string{
		"pages/" + slug + "/" + first.Version + ".html":  "<h1>v1</h1>",
		"pages/" + slug + "/" + first.Version + ".md":    "# v1",
		"pages/" + slug + "/" + second.Version + ".html": "<h1>v2</h1>",
		"pages/" + slug + "/" + second.Version + ".md":   "# v2",
	} {
		got, err := bucket.Get(ctx, key)
		if err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want %q", key, got, err, want)
		}
	}

	var latest, title string
	var public bool
	err = pool.QueryRow(ctx, `SELECT v.version, v.title, p.is_public FROM pages p
		JOIN page_versions v ON v.id = p.latest_version_id WHERE p.slug = $1`, slug).Scan(&latest, &title, &public)
	if err != nil {
		t.Fatal(err)
	}
	if latest != second.Version || title != "Q3 sales (final)" || public {
		t.Errorf("latest = %s %q public=%v", latest, title, public)
	}
}

func TestPublishConcurrentSameSlug(t *testing.T) {
	pool := testenv.DB(t)
	p := &pages.Publisher{DB: pool, Store: testenv.Bucket(t)}
	slug := testenv.Slug()

	const n = 8
	var wg sync.WaitGroup
	versions := make([]string, n)
	errs := make([]error, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := p.Publish(context.Background(), pages.Input{
				Slug: slug, Title: "t", HTML: fmt.Sprintf("<p>%d</p>", i), Markdown: "m",
			})
			versions[i], errs[i] = res.Version, err
		}()
	}
	wg.Wait()

	seen := map[string]bool{}
	for i := range n {
		if errs[i] != nil {
			t.Fatalf("publish %d: %v", i, errs[i])
		}
		if seen[versions[i]] {
			t.Errorf("duplicate version %s", versions[i])
		}
		seen[versions[i]] = true
	}
	var count int
	pool.QueryRow(context.Background(), "SELECT count(*) FROM page_versions").Scan(&count)
	if count != n {
		t.Errorf("page_versions = %d, want %d", count, n)
	}
}

func TestPublishLargeMarkdownIsIndexed(t *testing.T) {
	pool := testenv.DB(t)
	p := &pages.Publisher{DB: pool, Store: testenv.Bucket(t)}

	// ~1.9 MB of distinct words, more than a tsvector could hold if indexed whole.
	var b strings.Builder
	b.WriteString("needle ")
	for i := 0; b.Len() < pages.MaxMarkdownBytes-20; i++ {
		fmt.Fprintf(&b, "w%d ", i)
	}
	_, err := p.Publish(context.Background(), pages.Input{
		Slug: testenv.Slug(), Title: "big", HTML: "<p>big</p>", Markdown: b.String(),
	})
	if err != nil {
		t.Fatal(err)
	}
	var hits int
	pool.QueryRow(context.Background(),
		"SELECT count(*) FROM page_versions WHERE search @@ to_tsquery('simple', 'needle')").Scan(&hits)
	if hits != 1 {
		t.Errorf("search hits = %d, want 1", hits)
	}
}
