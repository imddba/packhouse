package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"example.com/packhouse/internal/api"
	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/auth"
	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/downloads"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/format"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
	"example.com/packhouse/internal/testkit"
)

type fakeRepoStore struct {
	repos []engine.Repository
	err   error
}

func (f *fakeRepoStore) GetRepository(context.Context, string) (engine.Repository, error) {
	return engine.Repository{}, apperr.New(apperr.NotFound, "repository not found")
}

func (f *fakeRepoStore) GetRepositoryByID(context.Context, int64) (engine.Repository, error) {
	return engine.Repository{}, apperr.New(apperr.NotFound, "repository not found")
}

func (f *fakeRepoStore) ListRepositories(context.Context) ([]engine.Repository, error) {
	return f.repos, f.err
}

func (f *fakeRepoStore) CreateRepository(_ context.Context, r engine.Repository) (engine.Repository, error) {
	return r, nil
}

func (f *fakeRepoStore) UpdateRepository(_ context.Context, r engine.Repository) (engine.Repository, error) {
	return r, nil
}

func (f *fakeRepoStore) DeleteRepository(context.Context, int64) error {
	return nil
}

type fakeBlobs struct {
	mu      sync.Mutex
	missing map[string]bool
	checked []string
}

func (f *fakeBlobs) Put(context.Context, string, string, io.Reader, string) error {
	return nil
}

func (f *fakeBlobs) Get(context.Context, string, string, *engine.ByteRange) (io.ReadCloser, engine.ObjectInfo, error) {
	return nil, engine.ObjectInfo{}, apperr.New(apperr.NotFound, "missing")
}

func (f *fakeBlobs) Head(context.Context, string, string) (engine.ObjectInfo, error) {
	return engine.ObjectInfo{}, apperr.New(apperr.NotFound, "missing")
}

func (f *fakeBlobs) Delete(context.Context, string, string) error {
	return nil
}

func (f *fakeBlobs) CheckBucket(_ context.Context, bucket string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checked = append(f.checked, bucket)
	if f.missing[bucket] {
		return apperr.New(apperr.Unavailable, "bucket "+bucket+" is not reachable")
	}
	return nil
}

func (f *fakeBlobs) Copy(context.Context, string, string, string) error {
	return nil
}

func (f *fakeBlobs) CreateBucket(context.Context, string) error {
	return nil
}

type fakePinger struct{ err error }

func (f fakePinger) Ping(context.Context) error {
	return f.err
}

type recordingAdapter struct {
	format engine.Format
	repo   engine.Repository
	path   string
	who    engine.Principal
	calls  int
	panic  any
}

func (a *recordingAdapter) Format() model.Format {
	return a.format
}

func (a *recordingAdapter) ExtractToken(*http.Request) string {
	return ""
}

func (a *recordingAdapter) ServeRepository(w http.ResponseWriter, _ *http.Request, repo engine.Repository, p string, who engine.Principal) {
	a.calls++
	a.repo, a.path, a.who = repo, p, who
	if a.panic != nil {
		panic(a.panic)
	}
	w.WriteHeader(http.StatusTeapot)
	_, _ = io.WriteString(w, "served")
}

type harness struct {
	srv     *Server
	handler http.Handler
	logs    *bytes.Buffer
	metrics *obs.Metrics
	adapter *recordingAdapter
	blobs   *fakeBlobs
	repos   *fakeRepoStore
}

func defaultRepos() []engine.Repository {
	return []engine.Repository{
		{ID: 1, Name: "maven-releases", Format: model.FormatMaven, Type: engine.TypeHosted, Bucket: "hosted"},
		{ID: 2, Name: "maven-snapshots", Format: model.FormatMaven, Type: engine.TypeHosted, Bucket: "hosted"},
		{ID: 3, Name: "maven-central", Format: model.FormatMaven, Type: engine.TypeProxy, Bucket: "cache"},
		{ID: 4, Name: "maven-public", Format: model.FormatMaven, Type: engine.TypeGroup},
		{ID: 5, Name: "npm-hosted", Format: "npm", Type: engine.TypeHosted, Bucket: "npm"},
	}
}

func newHarness(t *testing.T, db Pinger, portal fstest.MapFS) *harness {
	t.Helper()
	var logs bytes.Buffer
	repos := &fakeRepoStore{repos: defaultRepos()}
	blobs := &fakeBlobs{missing: map[string]bool{}}
	adapter := &recordingAdapter{format: model.FormatMaven}
	formats, err := format.NewRegistry(adapter)
	if err != nil {
		t.Fatal(err)
	}
	clk := clock.NewFake(testkit.Epoch)
	metrics := obs.NewMetrics()
	srv := New(Deps{
		Logger:  slog.New(slog.NewJSONHandler(&logs, nil)),
		Metrics: metrics,
		Clock:   clk,
		Repos:   engine.NewRepoCache(repos, clk),
		Blobs:   blobs,
		DB:      db,
		API:     api.New(api.Deps{}),
		Formats: formats,
		Portal:  portal,
	})
	return &harness{srv: srv, handler: srv.Handler(), logs: &logs, metrics: metrics, adapter: adapter, blobs: blobs, repos: repos}
}

func testPortal() fstest.MapFS {
	return fstest.MapFS{
		"index.html":       {Data: []byte("<!doctype html><title>portal</title>")},
		"assets/app.js":    {Data: []byte("console.log(1)")},
		"favicon.svg":      {Data: []byte("<svg/>")},
		"assets/nested/.k": {Data: []byte("k")},
	}
}

func (h *harness) do(method, target string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.handler.ServeHTTP(w, httptest.NewRequest(method, target, nil))
	return w
}

var requestIDPattern = regexp.MustCompile(`^[0-9a-f]{16}$`)

func TestHealthzReturnsOKWithRequestID(t *testing.T) {
	t.Parallel()
	h := newHarness(t, fakePinger{}, testPortal())
	w := h.do(http.MethodGet, "/healthz")
	if w.Code != http.StatusOK || w.Body.String() != "ok\n" || w.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Fatalf("healthz = %d %q %v", w.Code, w.Body.String(), w.Header())
	}
	if !requestIDPattern.MatchString(w.Header().Get("X-Request-Id")) {
		t.Errorf("request id = %q", w.Header().Get("X-Request-Id"))
	}
	if other := h.do(http.MethodGet, "/healthz").Header().Get("X-Request-Id"); other == w.Header().Get("X-Request-Id") {
		t.Errorf("request ids repeat: %q", other)
	}
	if strings.Contains(h.logs.String(), `"msg":"request"`) {
		t.Errorf("ops endpoints should not be access logged: %s", h.logs.String())
	}
}

func TestReadyzReportsDatabaseAndDistinctBuckets(t *testing.T) {
	t.Parallel()
	h := newHarness(t, fakePinger{}, testPortal())
	h.blobs.missing["cache"] = true
	w := h.do(http.MethodGet, "/readyz")
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("readyz = %d %v", w.Code, w.Header())
	}
	var body struct {
		Database string            `json:"database"`
		Buckets  map[string]string `json:"buckets"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Database != "ok" || body.Buckets["hosted"] != "ok" || body.Buckets["npm"] != "ok" || body.Buckets["cache"] != "bucket cache is not reachable" || len(body.Buckets) != 3 {
		t.Errorf("readyz body = %+v", body)
	}
	if len(h.blobs.checked) != 3 {
		t.Errorf("checked buckets = %v, want each distinct bucket once", h.blobs.checked)
	}
}

func TestReadyzFailsWhenNoBucketIsReachable(t *testing.T) {
	t.Parallel()
	h := newHarness(t, fakePinger{}, testPortal())
	for _, b := range []string{"hosted", "npm", "cache"} {
		h.blobs.missing[b] = true
	}
	if w := h.do(http.MethodGet, "/readyz"); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("readyz with storage down = %d %s", w.Code, w.Body.String())
	}
}

type countingPinger struct{ calls *int }

func (p countingPinger) Ping(context.Context) error {
	*p.calls++
	return nil
}

func TestReadyzFailsWhileDrainingButRequestsAreStillServed(t *testing.T) {
	t.Parallel()
	pings := 0
	h := newHarness(t, countingPinger{calls: &pings}, testPortal())
	if h.srv.Draining() {
		t.Fatal("a new server must not be draining")
	}
	if w := h.do(http.MethodGet, "/readyz"); w.Code != http.StatusOK || pings != 1 {
		t.Fatalf("readyz before drain = %d, pings = %d", w.Code, pings)
	}
	h.srv.Drain()
	w := h.do(http.MethodGet, "/readyz")
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Connection") != "close" {
		t.Fatalf("readyz while draining = %d %v", w.Code, w.Header())
	}
	if !strings.Contains(w.Body.String(), `"status":"draining"`) {
		t.Errorf("readyz body = %s", w.Body.String())
	}
	if pings != 1 {
		t.Errorf("draining readyz must not touch the database, pings = %d", pings)
	}
	if w := h.do(http.MethodGet, "/healthz"); w.Code != http.StatusOK {
		t.Errorf("healthz while draining = %d", w.Code)
	}
	if w := h.do(http.MethodGet, "/repository/maven-releases/g/a/1/a-1.jar"); w.Code != http.StatusTeapot || h.adapter.calls != 1 {
		t.Errorf("repository request while draining = %d, adapter calls = %d", w.Code, h.adapter.calls)
	}
}

func TestReadyzFailsWhenDatabaseIsDown(t *testing.T) {
	t.Parallel()
	h := newHarness(t, fakePinger{err: errors.New("connection refused")}, testPortal())
	h.repos.err = errors.New("database down")
	h.repos.repos = nil
	w := h.do(http.MethodGet, "/readyz")
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("readyz status = %d", w.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["database"] != "connection refused" {
		t.Errorf("database = %v", body["database"])
	}
	if buckets, ok := body["buckets"].(map[string]any); !ok || len(buckets) != 0 {
		t.Errorf("buckets = %v", body["buckets"])
	}
}

func TestMetricsEndpointExposesRequestCounters(t *testing.T) {
	t.Parallel()
	h := newHarness(t, fakePinger{}, testPortal())
	h.do(http.MethodGet, "/repository/maven-releases/org/x.jar")
	w := h.do(http.MethodGet, "/metrics")
	if w.Code != http.StatusOK {
		t.Fatalf("metrics status = %d", w.Code)
	}
	body := w.Body.String()
	for _, want := range []string{
		`pkg_http_requests_total{format="maven",kind="repository",repo="maven-releases",status_class="4xx"} 1`,
		"pkg_http_request_duration_seconds",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics missing %s", want)
		}
	}
}

func TestRepositoryRoutingDispatchesToFormatAdapter(t *testing.T) {
	t.Parallel()
	h := newHarness(t, fakePinger{}, testPortal())
	w := h.do(http.MethodGet, "/repository/maven-releases/org/example/lib/1.0/lib-1.0.jar")
	if w.Code != http.StatusTeapot || w.Body.String() != "served" {
		t.Fatalf("dispatch = %d %q", w.Code, w.Body.String())
	}
	if h.adapter.repo.Name != "maven-releases" || h.adapter.path != "org/example/lib/1.0/lib-1.0.jar" || !h.adapter.who.Anonymous {
		t.Errorf("adapter saw repo %s path %q who %+v", h.adapter.repo.Name, h.adapter.path, h.adapter.who)
	}
	if w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("Content-Security-Policy") != "sandbox" {
		t.Errorf("security headers = %v", w.Header())
	}
	if w := h.do(http.MethodGet, "/repository/maven-public/"); w.Code != http.StatusTeapot || h.adapter.path != "" {
		t.Errorf("root dispatch = %d path %q", w.Code, h.adapter.path)
	}
	logs := h.logs.String()
	for _, want := range []string{`"msg":"request"`, `"repo":"maven-releases"`, `"user":"anonymous"`, `"status":418`, `"bytes":6`} {
		if !strings.Contains(logs, want) {
			t.Errorf("access log missing %s: %s", want, logs)
		}
	}
}

func TestRepositoryRoutingErrors(t *testing.T) {
	t.Parallel()
	h := newHarness(t, fakePinger{}, testPortal())
	cases := []struct {
		target   string
		status   int
		location string
	}{
		{"/repository", http.StatusFound, "/"},
		{"/repository/", http.StatusNotFound, ""},
		{"/repository/maven-releases", http.StatusMovedPermanently, "/repository/maven-releases/"},
		{"/repository/missing/a/b", http.StatusNotFound, ""},
		{"/repository/npm-hosted/lodash", http.StatusNotImplemented, ""},
		{"/repository/maven-releases/org/./x", http.StatusBadRequest, ""},
		{"/repository/maven-releases/org//x", http.StatusBadRequest, ""},
	}
	for _, tc := range cases {
		w := h.do(http.MethodGet, tc.target)
		if w.Code != tc.status {
			t.Errorf("%s: status %d, want %d (%s)", tc.target, w.Code, tc.status, w.Body.String())
		}
		if tc.location != "" && w.Header().Get("Location") != tc.location {
			t.Errorf("%s: location %q", tc.target, w.Header().Get("Location"))
		}
	}
	if h.adapter.calls != 0 {
		t.Errorf("adapter called %d times for invalid requests", h.adapter.calls)
	}
}

func TestRepositoryLookupFailureIsReported(t *testing.T) {
	t.Parallel()
	h := newHarness(t, fakePinger{}, testPortal())
	h.repos.err = errors.New("database down")
	h.repos.repos = nil
	w := h.do(http.MethodGet, "/repository/maven-releases/x")
	if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "database down") {
		t.Errorf("lookup failure = %d %q", w.Code, w.Body.String())
	}
}

func TestRecovererTurnsPanicsIntoServerErrors(t *testing.T) {
	t.Parallel()
	h := newHarness(t, fakePinger{}, testPortal())
	h.adapter.panic = "kaboom"
	w := h.do(http.MethodGet, "/repository/maven-releases/x")
	if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "internal error") {
		t.Errorf("panic response = %d %q", w.Code, w.Body.String())
	}
	if !strings.Contains(h.logs.String(), "panic serving request") {
		t.Errorf("panic not logged: %s", h.logs.String())
	}
}

func TestRecovererRepanicsAbortHandler(t *testing.T) {
	t.Parallel()
	h := newHarness(t, fakePinger{}, testPortal())
	h.adapter.panic = http.ErrAbortHandler
	defer func() {
		rec := recover()
		if err, ok := rec.(error); !ok || !errors.Is(err, http.ErrAbortHandler) {
			t.Errorf("recovered %v, want http.ErrAbortHandler", rec)
		}
	}()
	h.do(http.MethodGet, "/repository/maven-releases/x")
	t.Error("abort handler panic was swallowed")
}

func TestAPIRoutesRunWithAnonymousIdentity(t *testing.T) {
	t.Parallel()
	h := newHarness(t, fakePinger{}, testPortal())
	w := h.do(http.MethodGet, "/api/v1/does-not-exist")
	if w.Code != http.StatusNotFound {
		t.Errorf("unknown api route = %d", w.Code)
	}
	if !strings.Contains(h.logs.String(), `"user":"anonymous"`) {
		t.Errorf("api access log missing user: %s", h.logs.String())
	}
}

func TestPortalServesFilesAndFallsBackToIndex(t *testing.T) {
	t.Parallel()
	h := newHarness(t, fakePinger{}, testPortal())
	index := h.do(http.MethodGet, "/")
	if index.Code != http.StatusOK || !strings.Contains(index.Body.String(), "<title>portal</title>") {
		t.Fatalf("index = %d %q", index.Code, index.Body.String())
	}
	hdr := index.Header()
	if hdr.Get("Cache-Control") != "no-cache" || hdr.Get("Content-Type") != "text/html; charset=utf-8" ||
		hdr.Get("X-Frame-Options") != "DENY" || hdr.Get("X-Content-Type-Options") != "nosniff" ||
		hdr.Get("Referrer-Policy") != "same-origin" || !strings.Contains(hdr.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Errorf("index headers = %v", hdr)
	}
	asset := h.do(http.MethodGet, "/assets/app.js")
	if asset.Code != http.StatusOK || asset.Body.String() != "console.log(1)" || asset.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Errorf("asset = %d %q %v", asset.Code, asset.Body.String(), asset.Header())
	}
	icon := h.do(http.MethodGet, "/favicon.svg")
	if icon.Code != http.StatusOK || icon.Header().Get("Cache-Control") != "" || icon.Body.String() != "<svg/>" {
		t.Errorf("favicon = %d %v", icon.Code, icon.Header())
	}
	for _, p := range []string{"/repositories/maven-releases", "/assets", "/assets/nested", "/../../etc/passwd"} {
		w := h.do(http.MethodGet, p)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "<title>portal</title>") {
			t.Errorf("SPA fallback %s = %d %q", p, w.Code, w.Body.String())
		}
	}
	if !strings.Contains(h.logs.String(), `"path":"/repositories/maven-releases"`) {
		t.Errorf("portal request not access logged: %s", h.logs.String())
	}
}

func TestPortalWithoutBuildReportsMissingIndex(t *testing.T) {
	t.Parallel()
	h := newHarness(t, fakePinger{}, fstest.MapFS{})
	w := h.do(http.MethodGet, "/anything")
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "portal is not built") {
		t.Errorf("missing portal = %d %q", w.Code, w.Body.String())
	}
}

func TestRouteKind(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"/repository/maven-releases/x": "repository",
		"/api/v1/session":              "api",
		"/healthz":                     "ops",
		"/readyz":                      "ops",
		"/metrics":                     "ops",
		"/":                            "portal",
		"/repository":                  "portal",
		"/healthz/extra":               "portal",
		"/downloads/packhouse-a-b":     "downloads",
	}
	for p, want := range cases {
		if got := routeKind(p); got != want {
			t.Errorf("routeKind(%q) = %q, want %q", p, got, want)
		}
	}
}

type flushRecorder struct {
	*httptest.ResponseRecorder
	flushed bool
}

func (f *flushRecorder) Flush() {
	f.flushed = true
}

func TestStatusRecorderTracksStatusAndBytes(t *testing.T) {
	t.Parallel()
	inner := &flushRecorder{ResponseRecorder: httptest.NewRecorder()}
	rec := &statusRecorder{ResponseWriter: inner}
	if _, err := rec.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	rec.WriteHeader(http.StatusTeapot)
	rec.Flush()
	if rec.status != http.StatusOK || rec.bytes != 5 || !inner.flushed {
		t.Errorf("recorder = status %d bytes %d flushed %v", rec.status, rec.bytes, inner.flushed)
	}
	if rec.Unwrap() != http.ResponseWriter(inner) {
		t.Error("Unwrap did not return the wrapped writer")
	}
	plain := &statusRecorder{ResponseWriter: httptest.NewRecorder()}
	plain.WriteHeader(http.StatusAccepted)
	plain.WriteHeader(http.StatusTeapot)
	plain.Flush()
	if plain.status != http.StatusAccepted {
		t.Errorf("first status should win, got %d", plain.status)
	}
	nonFlusher := &statusRecorder{ResponseWriter: struct{ http.ResponseWriter }{httptest.NewRecorder()}}
	nonFlusher.Flush()
}

func TestAnnotateWithoutRouteInfoIsNoop(t *testing.T) {
	t.Parallel()
	annotate(httptest.NewRequest(http.MethodGet, "/", nil), "r", "maven", "u")
}

func TestWriteAPIErrorUsesStableCodeAndRequestID(t *testing.T) {
	t.Parallel()
	r := httptest.NewRequest(http.MethodGet, "/api/v1/x", nil)
	r = r.WithContext(obs.WithRequestID(r.Context(), "req-1"))
	w := httptest.NewRecorder()
	writeAPIError(w, r, apperr.New(apperr.Unauthenticated, "invalid token"))
	if w.Code != http.StatusUnauthorized || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("status %d headers %v", w.Code, w.Header())
	}
	var body map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["code"] != string(apperr.Unauthenticated) || body["message"] != "invalid token" || body["request_id"] != "req-1" {
		t.Errorf("body = %v", body)
	}
}

func TestSecurityHeadersByRouteKind(t *testing.T) {
	t.Parallel()
	h := newHarness(t, fakePinger{}, testPortal())
	cases := map[string]string{"/": PortalCSP, "/assets/app.js": PortalCSP, "/healthz": APICSP, "/api/v1/nothing": APICSP, "/repository/maven-releases/a.jar": RepositoryCSP}
	for target, csp := range cases {
		hdr := h.do(http.MethodGet, target).Header()
		if hdr.Get("Content-Security-Policy") != csp || hdr.Get("X-Content-Type-Options") != "nosniff" || hdr.Get("Referrer-Policy") != "same-origin" {
			t.Errorf("%s headers = %v", target, hdr)
		}
		if hdr.Get("Strict-Transport-Security") != "" {
			t.Errorf("%s: HSTS without https base URL", target)
		}
	}
	portal := h.do(http.MethodGet, "/").Header()
	if portal.Get("Cross-Origin-Opener-Policy") != "same-origin" || portal.Get("X-Frame-Options") != "DENY" || portal.Get("Permissions-Policy") == "" {
		t.Errorf("portal headers = %v", portal)
	}
	for _, directive := range []string{"script-src 'self'", "img-src 'self' data: https:", "frame-ancestors 'none'", "base-uri 'none'", "form-action 'self'", "object-src 'none'"} {
		if !strings.Contains(PortalCSP, directive) {
			t.Errorf("portal CSP lacks %s", directive)
		}
	}
	if strings.Contains(PortalCSP, "unsafe") {
		t.Error("portal CSP must not allow unsafe sources")
	}
	h.srv.d.HSTS = true
	if got := h.do(http.MethodGet, "/").Header().Get("Strict-Transport-Security"); got != "max-age=31536000" {
		t.Errorf("HSTS = %q", got)
	}
}

func TestReadyzSetsReadinessGauge(t *testing.T) {
	t.Parallel()
	h := newHarness(t, fakePinger{err: errors.New("down")}, testPortal())
	h.blobs.missing["cache"] = true
	h.do(http.MethodGet, "/readyz")
	for target, want := range map[string]float64{"database": 0, "bucket:cache": 0, "bucket:hosted": 1} {
		if got := testkit.MetricValue(t, h.metrics.Registry, "pkg_readiness", map[string]string{"target": target}); got != want {
			t.Errorf("readiness %s = %v, want %v", target, got, want)
		}
	}
}

func TestSessionUsableOnRepositoryEndpoints(t *testing.T) {
	t.Parallel()
	active := auth.Identity{User: &auth.User{}}
	pending := auth.Identity{User: &auth.User{MustChangePassword: true}}
	cases := []struct {
		method string
		header bool
		id     auth.Identity
		want   bool
	}{
		{http.MethodGet, false, active, true},
		{http.MethodHead, false, active, true},
		{http.MethodPut, false, active, false},
		{http.MethodPost, false, active, false},
		{http.MethodDelete, true, active, true},
		{http.MethodGet, true, pending, false},
	}
	for _, c := range cases {
		r := httptest.NewRequest(c.method, "/repository/npm-hosted/x", nil)
		if c.header {
			r.Header.Set(api.ClientHeader, "portal")
		}
		if got := sessionUsable(r, c.id); got != c.want {
			t.Errorf("%s header=%v pending=%v: got %v", c.method, c.header, c.id.User.MustChangePassword, got)
		}
	}
}

func TestDownloadsServeTheRunningBinary(t *testing.T) {
	t.Parallel()
	h := newHarness(t, fakePinger{}, testPortal())
	if w := h.do(http.MethodGet, "/downloads/"+downloads.SelfName()); w.Code != http.StatusNotFound {
		t.Fatalf("without catalog = %d", w.Code)
	}
	self := filepath.Join(t.TempDir(), "packhouse")
	if err := os.WriteFile(self, []byte("binary"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "packhouse-windows-amd64.exe"), []byte("exe"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.srv.d.Downloads = downloads.New(dir, self)
	w := h.do(http.MethodGet, "/downloads/"+downloads.SelfName())
	if w.Code != http.StatusOK || w.Body.String() != "binary" {
		t.Fatalf("download = %d %q", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Content-Disposition"); got != `attachment; filename="packhouse"` {
		t.Fatalf("disposition = %q", got)
	}
	if w.Header().Get("Content-Type") != "application/octet-stream" || w.Header().Get("Content-Security-Policy") != APICSP {
		t.Fatalf("headers = %v", w.Header())
	}
	w = h.do(http.MethodHead, "/downloads/packhouse-windows-amd64.exe")
	if w.Code != http.StatusOK || w.Header().Get("Content-Length") != "3" || w.Header().Get("Content-Disposition") != `attachment; filename="packhouse.exe"` {
		t.Fatalf("head = %d %v", w.Code, w.Header())
	}
	if w := h.do(http.MethodGet, "/downloads/packhouse-plan9-amd64"); w.Code != http.StatusNotFound {
		t.Fatalf("unknown = %d", w.Code)
	}
}
