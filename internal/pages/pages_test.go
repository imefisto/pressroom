package pages

import (
	"strings"
	"testing"
	"time"
)

func valid() Input {
	return Input{Slug: "q3-report", Title: "Q3", HTML: "<h1>Q3</h1>", Markdown: "# Q3"}
}

func TestValidate(t *testing.T) {
	if err := validate(valid()); err != nil {
		t.Fatalf("valid input rejected: %v", err)
	}
	cases := map[string]func(*Input){
		"empty slug":     func(in *Input) { in.Slug = "" },
		"uppercase slug": func(in *Input) { in.Slug = "Q3" },
		"leading dash":   func(in *Input) { in.Slug = "-q3" },
		"slash in slug":  func(in *Input) { in.Slug = "a/b" },
		"long slug":      func(in *Input) { in.Slug = strings.Repeat("a", 101) },
		"blank title":    func(in *Input) { in.Title = "  " },
		"long title":     func(in *Input) { in.Title = strings.Repeat("é", MaxTitleChars+1) },
		"no html":        func(in *Input) { in.HTML = "" },
		"huge html":      func(in *Input) { in.HTML = strings.Repeat("x", MaxHTMLBytes+1) },
		"no markdown":    func(in *Input) { in.Markdown = "" },
		"huge markdown":  func(in *Input) { in.Markdown = strings.Repeat("x", MaxMarkdownBytes+1) },
	}
	for name, mutate := range cases {
		in := valid()
		mutate(&in)
		if _, ok := validate(in).(ValidationError); !ok {
			t.Errorf("%s: want ValidationError", name)
		}
	}
	in := valid()
	in.Slug = strings.Repeat("a", 100)
	if err := validate(in); err != nil {
		t.Errorf("100-char slug rejected: %v", err)
	}
}

func TestNextVersion(t *testing.T) {
	now := time.Date(2026, 12, 6, 19, 18, 51, 123456789, time.FixedZone("ART", -3*3600))
	if got := nextVersion(now, ""); got != "20261206T221851.123456Z" {
		t.Errorf("first version = %s", got)
	}
	if got := nextVersion(now, "20261206T221851.123456Z"); got != "20261206T221851.123457Z" {
		t.Errorf("same microsecond: got %s, want bumped by 1µs", got)
	}
	if got := nextVersion(now, "20270101T000000.000000Z"); got != "20270101T000000.000001Z" {
		t.Errorf("clock behind latest: got %s", got)
	}
}
