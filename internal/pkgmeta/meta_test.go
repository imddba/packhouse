package pkgmeta

import (
	"strings"
	"testing"

	"example.com/packhouse/internal/model"
)

func TestRepositoryURL(t *testing.T) {
	cases := map[string]string{
		"git+https://github.com/acme/lib.git":          "https://github.com/acme/lib",
		"https://git.example.com/team/lib/":            "https://git.example.com/team/lib",
		"git://github.com/acme/lib.git":                "https://github.com/acme/lib",
		"git@git.example.com:team/lib.git":             "https://git.example.com/team/lib",
		"ssh://git@git.example.com:2222/team/lib.git":  "https://git.example.com/team/lib",
		"git+ssh://git@github.com/acme/lib.git":        "https://github.com/acme/lib",
		"scm:git:https://git.example.com/team/lib.git": "https://git.example.com/team/lib",
		"scm:git:git@git.example.com:team/lib.git":     "https://git.example.com/team/lib",
		"github:acme/lib":                              "https://github.com/acme/lib",
		"gitlab:acme/lib":                              "https://gitlab.com/acme/lib",
		"acme/lib":                                     "https://github.com/acme/lib",
		"http://git.example.com/team/lib?x=1#frag":     "https://git.example.com/team/lib",
		"":                        "",
		"javascript:alert(1)":     "",
		"file:///etc/passwd":      "",
		"https://":                "",
		"https://git.example.com": "",
		"https://" + strings.Repeat("a", MaxURL) + "/x": "",
	}
	for in, want := range cases {
		if got := RepositoryURL(in); got != want {
			t.Errorf("RepositoryURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWebURLAndClip(t *testing.T) {
	for in, want := range map[string]string{
		"https://example.com/x":          "https://example.com/x",
		" http://example.com ":           "http://example.com",
		"javascript:alert(1)":            "",
		"//example.com":                  "",
		"https://user:pw@example.com/":   "",
		"ftp://example.com/":             "",
		"https://example.com/\u00e9?q=1": "https://example.com/%C3%A9?q=1",
	} {
		if got := WebURL(in); got != want {
			t.Errorf("WebURL(%q) = %q, want %q", in, got, want)
		}
	}
	if got := Clip("  a\tb\nc\x00d  ", 100); got != "a b cd" {
		t.Errorf("Clip = %q", got)
	}
	if got := Clip(strings.Repeat("é", 10), 5); got != "éé" {
		t.Errorf("Clip multibyte = %q", got)
	}
}

func TestNormalize(t *testing.T) {
	deps := make([]model.Dependency, 0, MaxDependencies+5)
	deps = append(deps, model.Dependency{Name: " "})
	for range MaxDependencies + 4 {
		deps = append(deps, model.Dependency{Name: "a", Version: "1", Scope: strings.Repeat("s", 100)})
	}
	d := Normalize(model.VersionDetails{
		Description: strings.Repeat("d", MaxDescription+10), License: " MIT ", Homepage: "javascript:x", RepositoryURL: "https://ok.example/r",
		Dependencies: deps, Deprecated: " old ", Retractions: []model.Retraction{{Low: "v1.0.0", High: "v1.0.0", Rationale: " bad\n"}},
	})
	if len(d.Description) != MaxDescription || d.License != "MIT" || d.Homepage != "" || d.RepositoryURL != "https://ok.example/r" {
		t.Fatalf("normalized = %+v", d)
	}
	if len(d.Dependencies) != MaxDependencies || len(d.Dependencies[0].Scope) != 64 || d.Deprecated != "old" || d.Retractions[0].Rationale != "bad" {
		t.Fatalf("normalized dependencies = %d %+v %q", len(d.Dependencies), d.Dependencies[0], d.Deprecated)
	}
}

func TestNormalizeKeywordsAndAuthors(t *testing.T) {
	keywords := []string{" http ", "HTTP", "", strings.Repeat("k", MaxKeyword+5)}
	for i := range MaxKeywords + 5 {
		keywords = append(keywords, "kw"+strings.Repeat("x", i))
	}
	d := Normalize(model.VersionDetails{Keywords: keywords, Authors: []string{"Ann <ann@example.com>", "  ", "ann <ann@example.com>", "Bob\nSmith"}})
	if len(d.Keywords) != MaxKeywords || d.Keywords[0] != "http" || len(d.Keywords[1]) != MaxKeyword {
		t.Fatalf("keywords = %d %q", len(d.Keywords), d.Keywords[:2])
	}
	if len(d.Authors) != 2 || d.Authors[0] != "Ann <ann@example.com>" || d.Authors[1] != "Bob Smith" {
		t.Fatalf("authors = %q", d.Authors)
	}
	if empty := Normalize(model.VersionDetails{}); empty.Keywords != nil || empty.Authors != nil {
		t.Fatalf("empty = %+v", empty)
	}
}
