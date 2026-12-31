package gomod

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
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/obs"
)

type fixedAuthz bool

func (f fixedAuthz) Can(context.Context, engine.Principal, engine.Repository, string, engine.Action) bool {
	return bool(f)
}

func newTestAdapter(allow bool, policy SumDBPolicy) (*Adapter, *bytes.Buffer) {
	var logs bytes.Buffer
	return New(Options{Authz: fixedAuthz(allow), Logger: slog.New(slog.NewTextHandler(&logs, nil)), Metrics: obs.NewMetrics(), SumDBPolicy: policy}), &logs
}

var (
	hostedRepo = engine.Repository{Name: "go-hosted", Format: engine.FormatGo, Type: engine.TypeHosted}
	proxyRepo  = engine.Repository{Name: "go-proxy", Format: engine.FormatGo, Type: engine.TypeProxy, Config: engine.RepoConfig{Proxy: &engine.ProxyConfig{UpstreamURL: "http://127.0.0.1:1/"}}}
	member     = engine.Principal{Username: "dev"}
)

func serve(a *Adapter, method, p string, body io.Reader, repo engine.Repository, who engine.Principal) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/repository/"+repo.Name+"/"+p, body)
	w := httptest.NewRecorder()
	a.ServeRepository(w, r, repo, p, who)
	return w
}

func TestAdapterFormatTokenAndDefaults(t *testing.T) {
	t.Parallel()
	a, _ := newTestAdapter(true, nil)
	if a.Format() != engine.FormatGo || a.sumdb == nil || a.sumdb(context.Background(), "x") != nil {
		t.Fatal("adapter must report the go format and allow sumdb lookups by default")
	}
	basic := httptest.NewRequest(http.MethodGet, "/", nil)
	basic.SetBasicAuth("dev", "pkg_basic")
	bearer := httptest.NewRequest(http.MethodGet, "/", nil)
	bearer.Header.Set("Authorization", "Bearer  pkg_bearer ")
	if a.ExtractToken(basic) != "pkg_basic" || a.ExtractToken(bearer) != "pkg_bearer" || a.ExtractToken(httptest.NewRequest(http.MethodGet, "/", nil)) != "" {
		t.Fatal("token extraction failed")
	}
}

func TestRequestsRejectedBeforeTouchingStorage(t *testing.T) {
	t.Parallel()
	allow, _ := newTestAdapter(true, nil)
	denyAll, _ := newTestAdapter(false, nil)
	zip := testModule + "/@v/v1.0.0.zip"
	cases := []struct {
		name   string
		a      *Adapter
		method string
		path   string
		repo   engine.Repository
		who    engine.Principal
		status int
	}{
		{"unsupported method", allow, http.MethodPatch, zip, hostedRepo, member, http.StatusMethodNotAllowed},
		{"anonymous read denied", denyAll, http.MethodGet, zip, hostedRepo, engine.Anonymous(), http.StatusUnauthorized},
		{"user read denied", denyAll, http.MethodGet, zip, hostedRepo, member, http.StatusForbidden},
		{"unknown path", allow, http.MethodGet, "nodot/@v/list", hostedRepo, member, http.StatusNotFound},
		{"upload to proxy", allow, http.MethodPut, zip, proxyRepo, member, http.StatusMethodNotAllowed},
		{"anonymous upload", denyAll, http.MethodPut, zip, hostedRepo, engine.Anonymous(), http.StatusUnauthorized},
		{"upload to list", allow, http.MethodPut, testModule + "/@v/list", hostedRepo, member, http.StatusBadRequest},
		{"upload non-canonical", allow, http.MethodPut, testModule + "/@v/v1.0.zip", hostedRepo, member, http.StatusBadRequest},
		{"delete on proxy", allow, http.MethodDelete, zip, proxyRepo, member, http.StatusMethodNotAllowed},
		{"delete denied", denyAll, http.MethodDelete, zip, hostedRepo, member, http.StatusForbidden},
		{"sumdb on hosted", allow, http.MethodGet, "sumdb/sum.golang.org/supported", hostedRepo, member, http.StatusNotFound},
		{"sumdb other name", allow, http.MethodGet, "sumdb/sum.example.org/supported", proxyRepo, member, http.StatusNotFound},
		{"hosted branch query", allow, http.MethodGet, testModule + "/@v/main.info", hostedRepo, member, http.StatusNotFound},
	}
	for _, c := range cases {
		w := serve(c.a, c.method, c.path, strings.NewReader(""), c.repo, c.who)
		if w.Code != c.status {
			t.Errorf("%s: status %d, want %d: %s", c.name, w.Code, c.status, w.Body)
		}
	}
	if w := serve(allow, http.MethodPatch, zip, nil, hostedRepo, member); w.Header().Get("Allow") != "GET, HEAD, PUT, DELETE" {
		t.Errorf("Allow = %q", w.Header().Get("Allow"))
	}
	if w := serve(denyAll, http.MethodGet, zip, nil, hostedRepo, engine.Anonymous()); w.Header().Get("WWW-Authenticate") == "" {
		t.Error("anonymous denial must challenge for credentials")
	}
}

func TestSumDBSupportedAndPolicyRefusal(t *testing.T) {
	t.Parallel()
	a, _ := newTestAdapter(true, nil)
	w := serve(a, http.MethodGet, "sumdb/sum.golang.org/supported", nil, proxyRepo, member)
	if w.Code != http.StatusOK || w.Body.Len() != 0 {
		t.Fatalf("supported = %d %q", w.Code, w.Body)
	}
	custom := proxyRepo
	custom.Config.Proxy = &engine.ProxyConfig{UpstreamURL: "http://127.0.0.1:1/", SumDBName: "sum.example.org", SumDBURL: "http://127.0.0.1:1/sumdb"}
	if w := serve(a, http.MethodHead, "sumdb/sum.example.org/supported", nil, custom, member); w.Code != http.StatusOK {
		t.Fatalf("custom sumdb supported = %d", w.Code)
	}
	var asked []string
	refuse := func(_ context.Context, mod string) error {
		asked = append(asked, mod)
		if strings.HasPrefix(mod, "git.example.com/") {
			return apperr.New(apperr.NotFound, "internal modules are not in the public checksum database")
		}
		return nil
	}
	guarded, logs := newTestAdapter(true, refuse)
	w = serve(guarded, http.MethodGet, "sumdb/sum.golang.org/lookup/git.example.com/!team/lib@v1.0.0", nil, proxyRepo, member)
	if w.Code != http.StatusNotFound || !strings.Contains(logs.String(), "checksum database lookup refused") {
		t.Fatalf("refused lookup = %d, logs %s", w.Code, logs)
	}
	if len(asked) != 1 || asked[0] != "git.example.com/Team/lib" {
		t.Fatalf("policy asked about %v", asked)
	}
	if w := serve(guarded, http.MethodGet, "sumdb/sum.golang.org/supported", nil, proxyRepo, member); w.Code != http.StatusOK || len(asked) != 1 {
		t.Fatalf("non-lookup path must not consult the policy: %d %v", w.Code, asked)
	}
}

func TestSumDBConfigDefaults(t *testing.T) {
	t.Parallel()
	if _, _, ok := SumDBConfig(hostedRepo); ok {
		t.Error("hosted repositories have no checksum database")
	}
	name, url, ok := SumDBConfig(proxyRepo)
	if !ok || name != DefaultSumDBName || url != DefaultSumDBURL {
		t.Errorf("defaults = %s %s %v", name, url, ok)
	}
}

func TestFailLogsServerErrors(t *testing.T) {
	t.Parallel()
	a, logs := newTestAdapter(true, nil)
	w := httptest.NewRecorder()
	a.fail(w, httptest.NewRequest(http.MethodGet, "/repository/x/y", nil), errors.New("disk on fire"))
	if w.Code != http.StatusInternalServerError || !strings.Contains(logs.String(), "go request failed") || strings.Contains(w.Body.String(), "disk on fire") {
		t.Fatalf("fail = %d %q, logs %s", w.Code, w.Body, logs)
	}
}

func TestServeSmallHandlesConditionalAndHeadRequests(t *testing.T) {
	t.Parallel()
	body := []byte("v1.0.0\n")
	w := httptest.NewRecorder()
	serveSmall(w, httptest.NewRequest(http.MethodGet, "/", nil), body, contentList, "no-cache")
	etag := w.Header().Get("ETag")
	if w.Code != http.StatusOK || w.Body.String() != "v1.0.0\n" || etag == "" || w.Header().Get("Content-Type") != contentList {
		t.Fatalf("GET = %d %q %v", w.Code, w.Body, w.Header())
	}
	cond := httptest.NewRequest(http.MethodGet, "/", nil)
	cond.Header.Set("If-None-Match", etag)
	w = httptest.NewRecorder()
	serveSmall(w, cond, body, contentList, "no-cache")
	if w.Code != http.StatusNotModified || w.Body.Len() != 0 {
		t.Fatalf("conditional GET = %d", w.Code)
	}
	w = httptest.NewRecorder()
	serveSmall(w, httptest.NewRequest(http.MethodHead, "/", nil), body, contentList, "no-cache")
	if w.Code != http.StatusOK || w.Body.Len() != 0 || w.Header().Get("Content-Length") != "7" {
		t.Fatalf("HEAD = %d %v", w.Code, w.Header())
	}
}

func TestParseRange(t *testing.T) {
	t.Parallel()
	if r := parseRange("bytes=2-5"); r == nil || r.Start != 2 || r.End != 5 {
		t.Errorf("bounded range = %+v", r)
	}
	if r := parseRange("bytes=3-"); r == nil || r.Start != 3 || r.End != -1 {
		t.Errorf("open range = %+v", r)
	}
	for _, h := range []string{"", "items=1-2", "bytes=1-2,4-5", "bytes=-5", "bytes=x-1", "bytes=-1-2", "bytes=5-2", "bytes=1-x", "bytes=1"} {
		if r := parseRange(h); r != nil {
			t.Errorf("parseRange(%q) = %+v", h, r)
		}
	}
}

func TestResponseSinkWritesHeadersAndBody(t *testing.T) {
	t.Parallel()
	w := httptest.NewRecorder()
	s := &responseSink{w: w, contentType: contentZip}
	if err := s.Begin(engine.ObjectInfo{Size: 3}); err != nil {
		t.Fatal(err)
	}
	if err := s.Write([]byte("abc")); err != nil {
		t.Fatal(err)
	}
	s.Abort()
	if !s.aborted || w.Code != http.StatusOK || w.Body.String() != "abc" || w.Header().Get("Content-Length") != "3" || w.Header().Get("Content-Type") != contentZip {
		t.Fatalf("sink = %d %q %v", w.Code, w.Body, w.Header())
	}
}

func TestInfoTimeUsesPseudoVersionTimestamp(t *testing.T) {
	t.Parallel()
	published := time.Date(2026, 6, 1, 12, 0, 0, 0, time.FixedZone("x", 7200))
	if got := infoTime("v1.0.0", published); !got.Equal(published) || got.Location() != time.UTC {
		t.Errorf("release time = %v", got)
	}
	if got := infoTime("v0.0.0-20250102030405-abcdefabcdef", published); !got.Equal(time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)) {
		t.Errorf("pseudo-version time = %v", got)
	}
}

func TestMemberResultSkipsUnavailableMembers(t *testing.T) {
	t.Parallel()
	var res memberResult
	if err := res.record(apperr.New(apperr.NotFound, "x")); err != nil || res.found {
		t.Fatal("not found must be skipped")
	}
	if !apperr.Is(res.missing(), apperr.NotFound) {
		t.Fatal("missing without other errors must be not found")
	}
	if err := res.record(apperr.New(apperr.Unavailable, "down")); err != nil {
		t.Fatal("unavailable must be skipped")
	}
	if err := res.record(apperr.New(apperr.Forbidden, "no")); !apperr.Is(err, apperr.Forbidden) {
		t.Fatal("other errors must be returned")
	}
	if !apperr.Is(res.missing(), apperr.Unavailable) {
		t.Fatal("missing must report the first unavailable member")
	}
	if err := res.record(nil); err != nil || !res.found {
		t.Fatal("success must mark the result as found")
	}
}

func TestUploadRejectsNonGoAndUnwritableRepositories(t *testing.T) {
	t.Parallel()
	a, _ := newTestAdapter(true, nil)
	ctx := context.Background()
	pub := Publication{Module: testModule, Version: "v1.0.0"}
	if _, _, err := a.Upload(ctx, engine.Repository{Format: engine.FormatMaven, Type: engine.TypeHosted}, member, pub); !apperr.Is(err, apperr.Invalid) {
		t.Errorf("maven repository: %v", err)
	}
	if _, _, err := a.Upload(ctx, proxyRepo, member, pub); !apperr.Is(err, apperr.MethodNotAllowed) {
		t.Errorf("proxy repository: %v", err)
	}
	group := engine.Repository{Format: engine.FormatGo, Type: engine.TypeGroup}
	if _, _, err := a.Upload(ctx, group, member, pub); !apperr.Is(err, apperr.MethodNotAllowed) {
		t.Errorf("group without write member: %v", err)
	}
	if _, _, err := a.Upload(ctx, hostedRepo, member, Publication{Module: "nodot", Version: "v1.0.0"}); !apperr.Is(err, apperr.Invalid) {
		t.Errorf("invalid module: %v", err)
	}
	denied, _ := newTestAdapter(false, nil)
	if _, _, err := denied.Upload(ctx, hostedRepo, member, pub); !apperr.Is(err, apperr.Forbidden) {
		t.Errorf("forbidden: %v", err)
	}
	if _, _, err := denied.Upload(ctx, hostedRepo, engine.Anonymous(), pub); !apperr.Is(err, apperr.Unauthenticated) {
		t.Errorf("anonymous: %v", err)
	}
}
