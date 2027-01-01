package engine

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/clock"
)

var unitEpoch = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

type capturedRequest struct {
	path    string
	headers http.Header
}

type recordingServer struct {
	*httptest.Server
	mu       sync.Mutex
	requests []capturedRequest
	status   int
}

func newRecordingServer(t *testing.T) *recordingServer {
	t.Helper()
	rs := &recordingServer{status: http.StatusOK}
	rs.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rs.mu.Lock()
		rs.requests = append(rs.requests, capturedRequest{path: r.URL.Path, headers: r.Header.Clone()})
		status := rs.status
		rs.mu.Unlock()
		w.WriteHeader(status)
		_, _ = io.WriteString(w, "ok")
	}))
	t.Cleanup(rs.Close)
	return rs
}

func (rs *recordingServer) setStatus(s int) {
	rs.mu.Lock()
	rs.status = s
	rs.mu.Unlock()
}

func (rs *recordingServer) count() int {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	return len(rs.requests)
}

func (rs *recordingServer) last() capturedRequest {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	return rs.requests[len(rs.requests)-1]
}

func proxyRepo(id int64, cfg ProxyConfig) Repository {
	return Repository{ID: id, Name: "proxy", Type: TypeProxy, Config: RepoConfig{Proxy: &cfg}}
}

func doBody(t *testing.T, u *Upstreams, repo Repository, req upstreamRequest) (int, string) {
	t.Helper()
	resp, err := u.do(context.Background(), repo, req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(b)
}

func doErr(ctx context.Context, u *Upstreams, repo Repository, req upstreamRequest) error {
	resp, err := u.do(ctx, repo, req)
	if resp != nil {
		_ = resp.Body.Close()
	}
	return err
}

func TestBreakerOpensAfterThresholdAndAllowsSingleProbe(t *testing.T) {
	t.Parallel()
	b := &breaker{}
	now := unitEpoch
	for range breakerThreshold - 1 {
		b.failure(now)
		if !b.allow(now) || b.open(now) {
			t.Fatal("breaker must stay closed below the threshold")
		}
	}
	b.failure(now)
	if b.allow(now) || !b.open(now) {
		t.Fatal("breaker must open at the threshold")
	}
	later := now.Add(breakerOpenFor)
	if b.open(later) {
		t.Fatal("breaker must report half-open once the open window passes")
	}
	if !b.allow(later) {
		t.Fatal("first request after the open window must be allowed as a probe")
	}
	if b.allow(later) {
		t.Fatal("only one probe may run at a time")
	}
	b.failure(later)
	if b.allow(later.Add(time.Second)) || !b.open(later.Add(time.Second)) {
		t.Fatal("a failed probe must reopen the breaker")
	}
	b.success()
	if !b.allow(later) || b.open(later) {
		t.Fatal("success must close the breaker")
	}
}

func TestUpstreamsRejectMissingOrInvalidConfiguration(t *testing.T) {
	t.Parallel()
	u := NewUpstreams(clock.NewFake(unitEpoch), nil)
	repos := []Repository{
		{ID: 1, Type: TypeProxy},
		proxyRepo(2, ProxyConfig{}),
		proxyRepo(3, ProxyConfig{UpstreamURL: "://bad"}),
		proxyRepo(4, ProxyConfig{UpstreamURL: "relative/path"}),
	}
	for _, r := range repos {
		if _, err := u.get(r); !apperr.Is(err, apperr.Invalid) {
			t.Fatalf("get(%+v) error = %v, want invalid", r.Config.Proxy, err)
		}
		if err := doErr(context.Background(), u, r, upstreamRequest{path: "x"}); !apperr.Is(err, apperr.Invalid) {
			t.Fatalf("do error = %v, want invalid", err)
		}
	}
}

func TestUpstreamsReuseClientUntilConfigChanges(t *testing.T) {
	t.Parallel()
	u := NewUpstreams(clock.NewFake(unitEpoch), nil)
	repo := proxyRepo(7, ProxyConfig{UpstreamURL: "http://example.invalid/maven2"})
	first, err := u.get(repo)
	if err != nil {
		t.Fatal(err)
	}
	if first.base.String() != "http://example.invalid/maven2/" {
		t.Fatalf("base = %s", first.base)
	}
	again, err := u.get(repo)
	if err != nil || again != first {
		t.Fatal("unchanged configuration must reuse the upstream")
	}
	changed := proxyRepo(7, ProxyConfig{UpstreamURL: "http://example.invalid/maven2", MaxConcurrency: 4})
	next, err := u.get(changed)
	if err != nil || next == first {
		t.Fatal("changed configuration must build a new upstream")
	}
	if cap(next.sem) != 4 || cap(first.sem) != defaultMaxConcurrency {
		t.Fatalf("semaphore sizes = %d, %d", cap(next.sem), cap(first.sem))
	}
}

func TestTransportForHonoursTimeoutsAndProxy(t *testing.T) {
	t.Parallel()
	custom := http.DefaultTransport
	if got := NewUpstreams(nil, custom).transportFor(ProxyConfig{}); got != custom {
		t.Fatal("explicit transport must be used as is")
	}
	u := NewUpstreams(nil, nil)
	tr, ok := u.transportFor(ProxyConfig{ReadTimeoutSeconds: 7, ConnectTimeoutSeconds: 2, MaxConcurrency: 3}).(*http.Transport)
	if !ok {
		t.Fatal("default transport must be *http.Transport")
	}
	if tr.ResponseHeaderTimeout != 7*time.Second || tr.TLSHandshakeTimeout != 2*time.Second || tr.MaxIdleConnsPerHost != 3 {
		t.Fatalf("transport = %+v", tr)
	}
	def, _ := u.transportFor(ProxyConfig{}).(*http.Transport)
	if def.ResponseHeaderTimeout != defaultReadTimeout || def.TLSHandshakeTimeout != defaultConnectTimeout || def.MaxIdleConnsPerHost != defaultMaxConcurrency {
		t.Fatalf("defaults = %+v", def)
	}
	withProxy, _ := u.transportFor(ProxyConfig{HTTPProxy: "http://proxy.internal:3128"}).(*http.Transport)
	target, _ := http.NewRequest(http.MethodGet, "http://repo.example/x", nil)
	pu, err := withProxy.Proxy(target)
	if err != nil || pu == nil || pu.Host != "proxy.internal:3128" {
		t.Fatalf("proxy = %v, %v", pu, err)
	}
	badProxy, _ := u.transportFor(ProxyConfig{HTTPProxy: "://bad"}).(*http.Transport)
	if badProxy.Proxy == nil {
		t.Fatal("invalid proxy URL must fall back to the environment proxy")
	}
}

func TestUpstreamRequestsUseConfiguredProxyServer(t *testing.T) {
	t.Parallel()
	proxy := newRecordingServer(t)
	u := NewUpstreams(clock.NewFake(unitEpoch), nil)
	repo := proxyRepo(1, ProxyConfig{UpstreamURL: "http://repo.example.invalid/root", HTTPProxy: proxy.URL})
	status, body := doBody(t, u, repo, upstreamRequest{path: "g/a/1/a-1.jar"})
	if status != http.StatusOK || body != "ok" || proxy.last().path != "/root/g/a/1/a-1.jar" {
		t.Fatalf("status %d body %q", status, body)
	}
	if proxy.count() != 1 {
		t.Fatalf("proxy saw %d requests", proxy.count())
	}
}

func TestUpstreamAuthHeaders(t *testing.T) {
	t.Parallel()
	srv := newRecordingServer(t)
	basic := "Basic " + base64.StdEncoding.EncodeToString([]byte("user:pass"))
	cases := []struct {
		name   string
		auth   UpstreamAuth
		header string
		want   string
	}{
		{"none", UpstreamAuth{}, "Authorization", ""},
		{"basic", UpstreamAuth{Type: "basic", Username: "user", Password: "pass"}, "Authorization", basic},
		{"bearer", UpstreamAuth{Type: "bearer", Token: "tok"}, "Authorization", "Bearer tok"},
		{"header", UpstreamAuth{Type: "header", Header: "X-Api-Key", Value: "secret"}, "X-Api-Key", "secret"},
		{"header-without-name", UpstreamAuth{Type: "header", Value: "secret"}, "Authorization", ""},
	}
	u := NewUpstreams(clock.NewFake(unitEpoch), nil)
	for i, c := range cases {
		repo := proxyRepo(int64(i+1), ProxyConfig{UpstreamURL: srv.URL, Auth: c.auth})
		doBody(t, u, repo, upstreamRequest{path: "p"})
		got := srv.last().headers
		if got.Get(c.header) != c.want {
			t.Fatalf("%s: %s = %q, want %q", c.name, c.header, got.Get(c.header), c.want)
		}
		if got.Get("User-Agent") != "packhouse" {
			t.Fatalf("%s: user agent = %q", c.name, got.Get("User-Agent"))
		}
	}
}

func TestUpstreamConditionalHeaders(t *testing.T) {
	t.Parallel()
	srv := newRecordingServer(t)
	u := NewUpstreams(clock.NewFake(unitEpoch), nil)
	repo := proxyRepo(1, ProxyConfig{UpstreamURL: srv.URL})
	doBody(t, u, repo, upstreamRequest{path: "a", etag: `"e1"`, lastModified: "Mon, 01 Jun 2026 12:00:00 GMT"})
	h := srv.last().headers
	if h.Get("If-None-Match") != `"e1"` || h.Get("If-Modified-Since") != "Mon, 01 Jun 2026 12:00:00 GMT" {
		t.Fatalf("headers = %v", h)
	}
	doBody(t, u, repo, upstreamRequest{path: "b"})
	h = srv.last().headers
	if h.Get("If-None-Match") != "" || h.Get("If-Modified-Since") != "" {
		t.Fatalf("unconditional request carried validators: %v", h)
	}
}

func TestUpstreamServerErrorsTripBreaker(t *testing.T) {
	t.Parallel()
	srv := newRecordingServer(t)
	srv.setStatus(http.StatusBadGateway)
	clk := clock.NewFake(unitEpoch)
	u := NewUpstreams(clk, nil)
	repo := proxyRepo(9, ProxyConfig{UpstreamURL: srv.URL, MaxConcurrency: 1})
	if u.BreakerOpen(repo.ID) {
		t.Fatal("unknown repository must not report an open breaker")
	}
	for i := range breakerThreshold {
		err := doErr(context.Background(), u, repo, upstreamRequest{path: "x"})
		if !errors.Is(err, errUpstreamDown) {
			t.Fatalf("attempt %d error = %v, want upstream down", i, err)
		}
	}
	if !u.BreakerOpen(repo.ID) {
		t.Fatal("breaker must be open after repeated failures")
	}
	if _, err := u.getFor(repo, srv.URL+"/other/"); err != nil {
		t.Fatal(err)
	}
	states := u.Breakers()
	host := strings.TrimPrefix(srv.URL, "http://")
	if len(states) != 1 || states[0].Repo != repo.Name || states[0].Upstream != host || !states[0].Open {
		t.Fatalf("breaker states = %+v", states)
	}
	err := doErr(context.Background(), u, repo, upstreamRequest{path: "x"})
	if !errors.Is(err, errUpstreamDown) || !strings.Contains(err.Error(), "circuit open") {
		t.Fatalf("error = %v, want circuit open", err)
	}
	if srv.count() != breakerThreshold {
		t.Fatalf("server saw %d requests while open", srv.count())
	}
	clk.Advance(breakerOpenFor)
	srv.setStatus(http.StatusOK)
	doBody(t, u, repo, upstreamRequest{path: "x"})
	if u.BreakerOpen(repo.ID) {
		t.Fatal("successful probe must close the breaker")
	}
	if states := u.Breakers(); len(states) != 1 || states[0].Open {
		t.Fatalf("breaker states after recovery = %+v", states)
	}
}

func TestUpstreamConnectionFailureCountsAsDown(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.NotFoundHandler())
	addr := srv.URL
	srv.Close()
	u := NewUpstreams(clock.NewFake(unitEpoch), nil)
	err := doErr(context.Background(), u, proxyRepo(1, ProxyConfig{UpstreamURL: addr}), upstreamRequest{path: "x"})
	if !errors.Is(err, errUpstreamDown) {
		t.Fatalf("error = %v, want upstream down", err)
	}
}

func TestUpstreamConcurrencyLimitHonoursContext(t *testing.T) {
	t.Parallel()
	srv := newRecordingServer(t)
	u := NewUpstreams(clock.NewFake(unitEpoch), nil)
	repo := proxyRepo(1, ProxyConfig{UpstreamURL: srv.URL, MaxConcurrency: 1})
	resp, err := u.do(context.Background(), repo, upstreamRequest{path: "held"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := doErr(ctx, u, repo, upstreamRequest{path: "blocked"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context canceled", err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	doBody(t, u, repo, upstreamRequest{path: "after-release"})
}

func TestUpstreamRedirectPolicy(t *testing.T) {
	t.Parallel()
	foreign := newRecordingServer(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/same":
			http.Redirect(w, r, "/target", http.StatusFound)
		case "/target":
			_, _ = io.WriteString(w, "target")
		case "/foreign":
			http.Redirect(w, r, foreign.URL+"/elsewhere", http.StatusFound)
		default:
			http.Redirect(w, r, "/loop", http.StatusFound)
		}
	}))
	t.Cleanup(srv.Close)
	u := NewUpstreams(clock.NewFake(unitEpoch), nil)
	repo := proxyRepo(1, ProxyConfig{UpstreamURL: srv.URL})
	if status, body := doBody(t, u, repo, upstreamRequest{path: "same"}); status != http.StatusOK || body != "target" {
		t.Fatalf("same-host redirect: %d %q", status, body)
	}
	if status, _ := doBody(t, u, repo, upstreamRequest{path: "foreign"}); status != http.StatusOK || foreign.count() != 1 {
		t.Fatalf("redirect to another host: status %d, hits %d", status, foreign.count())
	}
	err := doErr(context.Background(), u, repo, upstreamRequest{path: "loop"})
	if !errors.Is(err, errUpstreamDown) || !strings.Contains(err.Error(), "too many redirects") {
		t.Fatalf("redirect loop error = %v", err)
	}
}

func TestFollowRedirectsDirectly(t *testing.T) {
	t.Parallel()
	base := &url.URL{Scheme: "https", Host: "repo.example"}
	check := followRedirects(base, UpstreamAuth{Type: "header", Header: "X-Api-Key", Value: "secret"})
	request := func(scheme, host string) *http.Request {
		return &http.Request{URL: &url.URL{Scheme: scheme, Host: host}, Header: http.Header{"Authorization": {"Bearer x"}, "X-Api-Key": {"secret"}, "Range": {"bytes=10-"}}}
	}
	same := request("https", "repo.example")
	if err := check(same, nil); err != nil || same.Header.Get("Authorization") == "" || same.Header.Get("X-Api-Key") == "" {
		t.Fatalf("same host: err %v, headers %v", err, same.Header)
	}
	cdn := request("https", "cdn.example")
	if err := check(cdn, nil); err != nil {
		t.Fatal(err)
	}
	if cdn.Header.Get("Authorization") != "" || cdn.Header.Get("X-Api-Key") != "" || cdn.Header.Get("Range") == "" {
		t.Fatalf("other host must get the request without credentials: %v", cdn.Header)
	}
	if err := check(request("http", "cdn.example"), nil); err == nil {
		t.Fatal("downgrade from https to http must be refused")
	}
	if err := check(request("ftp", "cdn.example"), nil); err == nil {
		t.Fatal("non-http scheme must be refused")
	}
	plain := followRedirects(&url.URL{Scheme: "http", Host: "repo.example"}, UpstreamAuth{})
	if err := plain(request("http", "cdn.example"), nil); err != nil {
		t.Fatalf("http upstream redirecting to http: %v", err)
	}
	if err := check(same, make([]*http.Request, 5)); err == nil {
		t.Fatal("sixth redirect must be refused")
	}
}

func TestRefuseLinkLocal(t *testing.T) {
	t.Parallel()
	for _, addr := range []string{"169.254.169.254:80", "[fe80::1]:443"} {
		if err := refuseLinkLocal("tcp", addr, nil); err == nil {
			t.Fatalf("%s must be refused", addr)
		}
	}
	for _, addr := range []string{"10.0.0.5:8081", "127.0.0.1:80", "203.0.113.7:443"} {
		if err := refuseLinkLocal("tcp", addr, nil); err != nil {
			t.Fatalf("%s: %v", addr, err)
		}
	}
	if err := refuseLinkLocal("tcp", "no-port", nil); err == nil {
		t.Fatal("malformed address must be refused")
	}
}

func TestTTLDefaultsAndOverrides(t *testing.T) {
	t.Parallel()
	m, n, g := ttls(nil)
	if m != defaultMetadataTTL || n != defaultNegativeTTL || g != defaultStaleGrace {
		t.Fatalf("nil config ttls = %v %v %v", m, n, g)
	}
	m, n, g = ttls(&ProxyConfig{MetadataTTLSeconds: 1, NegativeTTLSeconds: 2, StaleGraceSeconds: 3})
	if m != time.Second || n != 2*time.Second || g != 3*time.Second {
		t.Fatalf("configured ttls = %v %v %v", m, n, g)
	}
	if positiveOr(-1, 5) != 5 || positiveOr(2, 5) != 2 {
		t.Fatal("positiveOr")
	}
}
