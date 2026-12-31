package engine

import (
	"encoding/base64"
	"io"
	"net/http"
	"strings"
	"testing"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/model"
)

func TestPackhouseCredentialDetection(t *testing.T) {
	basic := func(user, pass string) string {
		return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))
	}
	cases := map[string]bool{
		"Bearer pkg_abc":                  true,
		"Bearer  pkg_abc":                 true,
		"Bearer nexus-token":              false,
		basic("admin", "pkg_secret"):      true,
		basic("admin", "nexus-password"):  false,
		"Basic !!!":                       false,
		"Digest username=x":               false,
		basic("pkg_user", "nexus-secret"): false,
	}
	for header, want := range cases {
		if got := packhouseCredential(header); got != want {
			t.Errorf("packhouseCredential(%q) = %v", header, got)
		}
	}
}

func TestPassthroughResponseHeaderRewritesLocationAndDropsCookies(t *testing.T) {
	e := &Engine{}
	repo := Repository{Name: "releases", Config: RepoConfig{Nexus: &model.NexusSource{URL: "https://nexus.example", Repository: "maven-releases"}}}
	src := http.Header{
		"Location":          {"https://nexus.example/repository/maven-releases/com/acme/x.jar"},
		"Set-Cookie":        {"NXSESSIONID=1"},
		"Transfer-Encoding": {"chunked"},
		"Content-Type":      {"application/java-archive"},
		"Etag":              {`"abc"`},
	}
	out := e.PassthroughResponseHeader(repo, "/repository/releases/", src)
	if out.Get("Location") != "/repository/releases/com/acme/x.jar" || out.Get("Set-Cookie") != "" || out.Get("Transfer-Encoding") != "" ||
		out.Get("Content-Type") != "application/java-archive" || out.Get("Etag") != `"abc"` {
		t.Fatalf("header = %v", out)
	}
	src.Set("Location", "https://elsewhere.example/x")
	if out := e.PassthroughResponseHeader(repo, "/repository/releases/", src); out.Get("Location") != "https://elsewhere.example/x" {
		t.Fatalf("foreign location rewritten: %v", out)
	}
	if out := e.PassthroughResponseHeader(Repository{Name: "plain"}, "/repository/plain/", src); out.Get("Location") != "https://elsewhere.example/x" {
		t.Fatalf("location without source = %v", out)
	}
}

func TestContentRangeTotalAndBodySlicing(t *testing.T) {
	if got := totalFromContentRange("bytes 0-9/100", 10); got != 100 {
		t.Fatalf("total = %d", got)
	}
	if got := totalFromContentRange("bytes 0-9/*", 10); got != 10 {
		t.Fatalf("unknown total = %d", got)
	}
	if got := totalFromContentRange("", 7); got != 7 {
		t.Fatalf("missing header = %d", got)
	}
	read := func(rc io.ReadCloser) string {
		t.Helper()
		defer func() { _ = rc.Close() }()
		b, err := io.ReadAll(rc)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	body := func() io.ReadCloser { return io.NopCloser(strings.NewReader("0123456789")) }
	if got := read(sliceBody(body(), ByteRange{Start: 2, End: 4})); got != "234" {
		t.Fatalf("slice = %q", got)
	}
	if got := read(sliceBody(body(), ByteRange{Start: 7, End: -1})); got != "789" {
		t.Fatalf("open slice = %q", got)
	}
	if got := read(sliceBody(body(), ByteRange{Start: 20, End: 30})); got != "" {
		t.Fatalf("past the end = %q", got)
	}
}

func TestNexusRequiresASource(t *testing.T) {
	e := &Engine{upstreams: NewUpstreams(clock.NewFake(unitEpoch), nil)}
	repo := Repository{ID: 1, Name: "releases", Type: TypeHosted, Migration: MigrationPassthrough}
	if _, err := e.OpenNexus(t.Context(), repo, "a.jar", nil); !apperr.Is(err, apperr.Unavailable) {
		t.Fatalf("open = %v", err)
	}
	resp, err := e.Passthrough(t.Context(), repo, PassthroughRequest{Method: http.MethodGet, RawPath: "a.jar"})
	if resp != nil {
		_ = resp.Body.Close()
	}
	if !apperr.Is(err, apperr.Unavailable) {
		t.Fatalf("passthrough = %v", err)
	}
	if got, err := e.ReadThrough(t.Context(), Repository{Name: "local"}, "a", 10, func() ([]byte, error) { return []byte("local"), nil }); err != nil || string(got) != "local" {
		t.Fatalf("local read = %q %v", got, err)
	}
}
