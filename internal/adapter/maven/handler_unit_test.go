package maven

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/model"
)

type fixedAuthz bool

func (f fixedAuthz) Can(context.Context, engine.Principal, engine.Repository, string, engine.Action) bool {
	return bool(f)
}

func newTestAdapter(allow bool) (*Adapter, *bytes.Buffer) {
	var logs bytes.Buffer
	return New(nil, nil, fixedAuthz(allow), slog.New(slog.NewTextHandler(&logs, nil))), &logs
}

var (
	hostedRelease = engine.Repository{
		Name: "rel", Format: model.FormatMaven, Type: engine.TypeHosted,
		Config: engine.RepoConfig{Settings: Settings{VersionPolicy: VersionRelease}.Raw()},
	}
	proxyRepo = engine.Repository{Name: "px", Format: model.FormatMaven, Type: engine.TypeProxy}
	groupRepo = engine.Repository{Name: "grp", Format: model.FormatMaven, Type: engine.TypeGroup, Config: engine.RepoConfig{Group: &engine.GroupConfig{}}}
	member    = engine.Principal{Username: "dev"}
)

func serve(a *Adapter, method, p string, body io.Reader, repo engine.Repository, who engine.Principal) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/repository/"+repo.Name+"/"+p, body)
	w := httptest.NewRecorder()
	a.ServeRepository(w, r, repo, p, who)
	return w
}

func TestAdapterFormatAndTokenExtraction(t *testing.T) {
	t.Parallel()
	a, _ := newTestAdapter(true)
	if a.Format() != model.FormatMaven {
		t.Errorf("Format = %s", a.Format())
	}
	basic := httptest.NewRequest(http.MethodGet, "/", nil)
	basic.SetBasicAuth("dev", "pkg_secret")
	if got := a.ExtractToken(basic); got != "pkg_secret" {
		t.Errorf("basic token = %q", got)
	}
	bearer := httptest.NewRequest(http.MethodGet, "/", nil)
	bearer.Header.Set("Authorization", "Bearer  pkg_bearer ")
	if got := a.ExtractToken(bearer); got != "pkg_bearer" {
		t.Errorf("bearer token = %q", got)
	}
	if got := a.ExtractToken(httptest.NewRequest(http.MethodGet, "/", nil)); got != "" {
		t.Errorf("no credentials token = %q", got)
	}
}

func TestUnsupportedMethodReturns405WithAllowHeader(t *testing.T) {
	t.Parallel()
	a, _ := newTestAdapter(true)
	w := serve(a, http.MethodPatch, "org/example/lib/1.0/lib-1.0.jar", nil, hostedRelease, member)
	if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "GET, HEAD, PUT, DELETE" {
		t.Errorf("status %d allow %q", w.Code, w.Header().Get("Allow"))
	}
}

func TestFailLogsServerErrorsAndChallengesUnauthenticated(t *testing.T) {
	t.Parallel()
	a, logs := newTestAdapter(true)
	r := httptest.NewRequest(http.MethodGet, "/repository/rel/x", nil)
	w := httptest.NewRecorder()
	a.fail(w, r, errors.New("boom"))
	if w.Code != http.StatusInternalServerError || !strings.Contains(logs.String(), "maven request failed") {
		t.Errorf("status %d logs %q", w.Code, logs.String())
	}
	if strings.Contains(w.Body.String(), "boom") {
		t.Errorf("internal error detail leaked: %q", w.Body.String())
	}
	w = httptest.NewRecorder()
	a.fail(w, r, apperr.New(apperr.Unauthenticated, "authentication required"))
	if w.Code != http.StatusUnauthorized || w.Header().Get("WWW-Authenticate") != `Basic realm="packhouse"` {
		t.Errorf("status %d challenge %q", w.Code, w.Header().Get("WWW-Authenticate"))
	}
	if w.Body.String() != "authentication required\n" {
		t.Errorf("body = %q", w.Body.String())
	}
}

func TestReadDeniedForAnonymousAndMembers(t *testing.T) {
	t.Parallel()
	a, _ := newTestAdapter(false)
	w := serve(a, http.MethodGet, "org/example/lib/1.0/lib-1.0.jar", nil, hostedRelease, engine.Anonymous())
	if w.Code != http.StatusUnauthorized || w.Header().Get("WWW-Authenticate") == "" {
		t.Errorf("anonymous status %d", w.Code)
	}
	w = serve(a, http.MethodGet, "org/example/lib/1.0/lib-1.0.jar", nil, hostedRelease, member)
	if w.Code != http.StatusForbidden {
		t.Errorf("member status %d", w.Code)
	}
}

func TestGetOfNonLayoutPathIsNotFound(t *testing.T) {
	t.Parallel()
	a, _ := newTestAdapter(true)
	w := serve(a, http.MethodGet, "not/a/layout", nil, hostedRelease, member)
	if w.Code != http.StatusNotFound {
		t.Errorf("status %d", w.Code)
	}
}

func TestPutRejectedBeforeReachingStorage(t *testing.T) {
	t.Parallel()
	a, _ := newTestAdapter(true)
	cases := []struct {
		name   string
		repo   engine.Repository
		path   string
		body   string
		status int
	}{
		{"proxy repository", proxyRepo, "org/example/lib/1.0/lib-1.0.jar", "x", http.StatusMethodNotAllowed},
		{"group without write member", groupRepo, "org/example/lib/1.0/lib-1.0.jar", "x", http.StatusMethodNotAllowed},
		{"invalid layout", hostedRelease, "org/example/lib/1.0/other-1.0.jar", "x", http.StatusBadRequest},
		{"directory", hostedRelease, "org/example/lib/", "x", http.StatusBadRequest},
		{"snapshot into release repository", hostedRelease, "org/example/lib/1.0-SNAPSHOT/lib-1.0-SNAPSHOT.jar", "x", http.StatusBadRequest},
		{"metadata without plugins is accepted and ignored", hostedRelease, "org/example/lib/maven-metadata.xml", "<metadata/>", http.StatusCreated},
		{"metadata with malformed plugins", hostedRelease, "org/example/maven-metadata.xml", "<metadata><plugins><plugin>", http.StatusBadRequest},
		{"metadata checksum is accepted and ignored", hostedRelease, "org/example/lib/maven-metadata.xml.sha1", "abc", http.StatusCreated},
	}
	for _, tc := range cases {
		w := serve(a, http.MethodPut, tc.path, strings.NewReader(tc.body), tc.repo, member)
		if w.Code != tc.status {
			t.Errorf("%s: status %d, want %d (%s)", tc.name, w.Code, tc.status, w.Body.String())
		}
	}
}

func TestPutMetadataLargerThanLimitIsRejected(t *testing.T) {
	t.Parallel()
	a, _ := newTestAdapter(true)
	body := bytes.Repeat([]byte("a"), maxSmallBody+1)
	w := serve(a, http.MethodPut, "org/example/lib/maven-metadata.xml", bytes.NewReader(body), hostedRelease, member)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("status %d", w.Code)
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) {
	return 0, errors.New("connection reset")
}

func TestPutWithUnreadableBodyIsInvalid(t *testing.T) {
	t.Parallel()
	a, _ := newTestAdapter(true)
	for _, p := range []string{"org/example/lib/maven-metadata.xml", "org/example/lib/1.0/lib-1.0.jar.sha1"} {
		w := serve(a, http.MethodPut, p, failingReader{}, hostedRelease, member)
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d", p, w.Code)
		}
	}
}

func TestPutAndDeleteDenied(t *testing.T) {
	t.Parallel()
	a, _ := newTestAdapter(false)
	p := "org/example/lib/1.0/lib-1.0.jar"
	if w := serve(a, http.MethodPut, p, strings.NewReader("x"), hostedRelease, engine.Anonymous()); w.Code != http.StatusUnauthorized {
		t.Errorf("anonymous put status %d", w.Code)
	}
	if w := serve(a, http.MethodPut, p, strings.NewReader("x"), hostedRelease, member); w.Code != http.StatusForbidden {
		t.Errorf("member put status %d", w.Code)
	}
	if w := serve(a, http.MethodDelete, p, nil, hostedRelease, engine.Anonymous()); w.Code != http.StatusUnauthorized {
		t.Errorf("anonymous delete status %d", w.Code)
	}
	if w := serve(a, http.MethodDelete, p, nil, proxyRepo, member); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("proxy delete status %d", w.Code)
	}
}

func TestParseRange(t *testing.T) {
	t.Parallel()
	cases := []struct {
		header     string
		start, end int64
		ok         bool
	}{
		{"bytes=0-99", 0, 99, true},
		{"bytes=100-", 100, -1, true},
		{"bytes=5-5", 5, 5, true},
		{"", 0, 0, false},
		{"items=0-1", 0, 0, false},
		{"bytes=0-1,4-5", 0, 0, false},
		{"bytes=-500", 0, 0, false},
		{"bytes=5", 0, 0, false},
		{"bytes=x-1", 0, 0, false},
		{"bytes=-1-2", 0, 0, false},
		{"bytes=5-1", 0, 0, false},
		{"bytes=1-y", 0, 0, false},
	}
	for _, tc := range cases {
		got := parseRange(tc.header)
		if (got != nil) != tc.ok {
			t.Errorf("parseRange(%q) = %+v, want ok=%v", tc.header, got, tc.ok)
			continue
		}
		if got != nil && (got.Start != tc.start || got.End != tc.end) {
			t.Errorf("parseRange(%q) = %+v", tc.header, got)
		}
	}
}

func TestContentTypeByExtension(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"a.jar": "application/java-archive", "a.war": "application/java-archive", "a.ear": "application/java-archive",
		"a.pom": "application/xml", "maven-metadata.xml": "application/xml",
		"a.zip": "application/zip", "a.tar.gz": "application/gzip", "a.tgz": "application/gzip",
		"a.jar.asc": "text/plain; charset=utf-8", "a.txt": "text/plain; charset=utf-8",
		"a.json": "application/json", "a.module": "application/json",
		"a.so": "application/octet-stream",
	}
	for p, want := range cases {
		if got := contentType(p); got != want {
			t.Errorf("contentType(%q) = %q, want %q", p, got, want)
		}
	}
}

func TestChecksumHelpers(t *testing.T) {
	t.Parallel()
	sums := engine.Checksums{SHA1: "s1", MD5: "m5", SHA256: "s256", SHA512: "s512"}
	for algo, want := range map[string]string{"sha1": "s1", "md5": "m5", "sha256": "s256", "sha512": "s512", "crc32": ""} {
		if got := pickSum(sums, algo); got != want {
			t.Errorf("pickSum(%s) = %q", algo, got)
		}
	}
	if got := firstField([]byte("  ABC123  lib-1.0.jar\n")); got != "ABC123" {
		t.Errorf("firstField = %q", got)
	}
	if got := firstField([]byte(" \n")); got != "" {
		t.Errorf("firstField of blank = %q", got)
	}
	if got := cacheControl(Path{Coord: Coord{Snapshot: true}}); got != "no-cache" {
		t.Errorf("snapshot cache = %q", got)
	}
	if got := cacheControl(Path{}); !strings.Contains(got, "immutable") {
		t.Errorf("release cache = %q", got)
	}
}

func TestCheckVersionPolicy(t *testing.T) {
	t.Parallel()
	snap := Coord{Snapshot: true}
	rel := Coord{}
	repo := func(p VersionPolicy) engine.Repository {
		return engine.Repository{Config: engine.RepoConfig{Settings: Settings{VersionPolicy: p}.Raw()}}
	}
	if checkVersionPolicy(repo(VersionRelease), snap) == nil || checkVersionPolicy(repo(VersionRelease), rel) != nil {
		t.Error("release policy misapplied")
	}
	if checkVersionPolicy(repo(VersionSnapshot), rel) == nil || checkVersionPolicy(repo(VersionSnapshot), snap) != nil {
		t.Error("snapshot policy misapplied")
	}
	if checkVersionPolicy(repo(VersionMixed), rel) != nil || checkVersionPolicy(repo(VersionMixed), snap) != nil {
		t.Error("mixed policy rejected a version")
	}
}

func TestServeSmallHonoursETagAndHead(t *testing.T) {
	t.Parallel()
	body := []byte("<metadata/>")
	etag := `"` + engine.SumBytes(body).SHA1 + `"`
	w := httptest.NewRecorder()
	serveSmall(w, httptest.NewRequest(http.MethodGet, "/", nil), body, "application/xml", "no-cache")
	if w.Code != http.StatusOK || w.Body.String() != string(body) || w.Header().Get("ETag") != etag || w.Header().Get("Content-Length") != "11" {
		t.Errorf("get: %d %q %v", w.Code, w.Body.String(), w.Header())
	}
	w = httptest.NewRecorder()
	head := httptest.NewRequest(http.MethodHead, "/", nil)
	serveSmall(w, head, body, "application/xml", "no-cache")
	if w.Code != http.StatusOK || w.Body.Len() != 0 || w.Header().Get("Content-Type") != "application/xml" {
		t.Errorf("head: %d %q", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	cond := httptest.NewRequest(http.MethodGet, "/", nil)
	cond.Header.Set("If-None-Match", etag)
	serveSmall(w, cond, body, "application/xml", "no-cache")
	if w.Code != http.StatusNotModified || w.Body.Len() != 0 {
		t.Errorf("conditional: %d %q", w.Code, w.Body.String())
	}
}

func TestResponseSinkWritesHeadersAndBody(t *testing.T) {
	t.Parallel()
	w := httptest.NewRecorder()
	s := &responseSink{w: w, contentType: "application/java-archive", cache: "public"}
	if err := s.Begin(engine.ObjectInfo{Size: 3, ContentType: "application/octet-stream"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Write([]byte("abc")); err != nil {
		t.Fatal(err)
	}
	s.Abort()
	if !s.aborted || w.Code != http.StatusOK || w.Body.String() != "abc" {
		t.Errorf("sink = %+v code %d body %q", s, w.Code, w.Body.String())
	}
	if w.Header().Get("Content-Type") != "application/java-archive" || w.Header().Get("Content-Length") != "3" || w.Header().Get("Cache-Control") != "public" {
		t.Errorf("headers = %v", w.Header())
	}
	w = httptest.NewRecorder()
	s = &responseSink{w: w, contentType: "application/java-archive"}
	_ = s.Begin(engine.ObjectInfo{Size: -1, ContentType: "text/x-custom"})
	if w.Header().Get("Content-Type") != "text/x-custom" || w.Header().Get("Content-Length") != "" {
		t.Errorf("unknown size headers = %v", w.Header())
	}
}

func TestUploadCoordinatesValidation(t *testing.T) {
	t.Parallel()
	ok := UploadCoordinates{GroupID: "org.example", ArtifactID: "lib", Version: "1.0"}
	if err := ok.validate(); err != nil {
		t.Fatalf("valid coordinates rejected: %v", err)
	}
	bad := []UploadCoordinates{
		{ArtifactID: "lib", Version: "1.0"},
		{GroupID: "org.example", Version: "1.0"},
		{GroupID: "org.example", ArtifactID: "lib"},
		{GroupID: "org..example", ArtifactID: "lib", Version: "1.0"},
		{GroupID: "org.example", ArtifactID: "lib/evil", Version: "1.0"},
		{GroupID: "org.example", ArtifactID: "lib", Version: "1.0 beta"},
		{GroupID: "org.example", ArtifactID: "lib", Version: "1.0-SNAPSHOT"},
	}
	for _, c := range bad {
		if err := c.validate(); !apperr.Is(err, apperr.Invalid) {
			t.Errorf("validate(%+v) = %v, want invalid", c, err)
		}
	}
}

func TestGeneratePOM(t *testing.T) {
	t.Parallel()
	pom := string(GeneratePOM("org.example", "lib", "1.0", "war"))
	for _, want := range []string{
		"<?xml", `<project xmlns="http://maven.apache.org/POM/4.0.0">`, "<modelVersion>4.0.0</modelVersion>",
		"<groupId>org.example</groupId>", "<artifactId>lib</artifactId>", "<version>1.0</version>", "<packaging>war</packaging>",
	} {
		if !strings.Contains(pom, want) {
			t.Errorf("POM missing %s:\n%s", want, pom)
		}
	}
	if strings.Contains(string(GeneratePOM("g", "a", "1", "")), "packaging") {
		t.Error("empty packaging should be omitted")
	}
}
