package server

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"example.com/packhouse/internal/clientaddr"
	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/obs"
	"example.com/packhouse/internal/ratelimit"
	"example.com/packhouse/internal/testkit"
)

type limitHarness struct {
	clk     *clock.Fake
	metrics *obs.Metrics
	logs    *bytes.Buffer
	handler http.Handler
	status  int
}

func newLimitHarness(t *testing.T, limits func(c clock.Clock) Limits) *limitHarness {
	t.Helper()
	h := &limitHarness{clk: clock.NewFake(testkit.Epoch), metrics: obs.NewMetrics(), logs: &bytes.Buffer{}, status: http.StatusUnauthorized}
	trusted, err := clientaddr.ParsePrefixes([]string{"10.0.0.0/8"})
	if err != nil {
		t.Fatal(err)
	}
	s := New(Deps{
		Logger: slog.New(slog.NewJSONHandler(h.logs, nil)), Metrics: h.metrics, Clock: h.clk,
		ClientAddr: clientaddr.NewResolver(trusted), Limits: limits(h.clk),
	})
	inner := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(h.status) })
	h.handler = s.clientAddress(s.limitAPI(inner))
	return h
}

func (h *limitHarness) do(method, path, remote, forwarded string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader("{}"))
	req.RemoteAddr = remote
	if forwarded != "" {
		req.Header.Set(clientaddr.ForwardedFor, forwarded)
	}
	w := httptest.NewRecorder()
	h.handler.ServeHTTP(w, req)
	return w
}

func TestLoginFailuresThrottleTheClientAddress(t *testing.T) {
	t.Parallel()
	h := newLimitHarness(t, func(c clock.Clock) Limits {
		return Limits{Login: ratelimit.New(c, 100, 0), Failures: ratelimit.New(c, 3, 0)}
	})
	for i := range 3 {
		if w := h.do(http.MethodPost, loginPath, "10.0.0.1:1000", "198.51.100.7"); w.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d", i, w.Code)
		}
	}
	w := h.do(http.MethodPost, loginPath, "10.0.0.1:1000", "198.51.100.7")
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "20" {
		t.Fatalf("throttled login = %d retry-after %q", w.Code, w.Header().Get("Retry-After"))
	}
	var body map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body["code"] != "rate_limited" {
		t.Fatalf("body = %s", w.Body.String())
	}
	if w := h.do(http.MethodPost, loginPath, "10.0.0.2:1000", "198.51.100.8"); w.Code != http.StatusUnauthorized {
		t.Fatalf("other client behind the same proxy = %d", w.Code)
	}
	if w := h.do(http.MethodPost, loginPath, "198.51.100.9:1000", "198.51.100.7"); w.Code != http.StatusUnauthorized {
		t.Fatalf("spoofed forwarded header from an untrusted peer must not be used: %d", w.Code)
	}
	h.do(http.MethodPost, loginPath, "10.0.0.1:1000", "198.51.100.7")
	if got := testkit.MetricValue(t, h.metrics.Registry, "pkg_rate_limit_rejections_total", map[string]string{"limit": LimitAuthFailure}); got != 2 {
		t.Errorf("rejections = %v, want 2", got)
	}
	if got := testkit.MetricValue(t, h.metrics.Registry, "pkg_rate_limit_throttled_total", map[string]string{"limit": LimitAuthFailure}); got != 1 {
		t.Errorf("throttle starts = %v, want 1", got)
	}
	if n := strings.Count(h.logs.String(), "client address throttled"); n != 1 || !strings.Contains(h.logs.String(), `"remote":"198.51.100.7"`) {
		t.Errorf("logs = %s", h.logs.String())
	}
	h.clk.Advance(20 * time.Second)
	if w := h.do(http.MethodPost, loginPath, "10.0.0.1:1000", "198.51.100.7"); w.Code != http.StatusUnauthorized {
		t.Fatalf("after waiting = %d", w.Code)
	}
}

func TestSuccessfulLoginsCountOnlyAgainstTheLoginLimit(t *testing.T) {
	t.Parallel()
	h := newLimitHarness(t, func(c clock.Clock) Limits {
		return Limits{Login: ratelimit.New(c, 2, 0), Failures: ratelimit.New(c, 1, 0)}
	})
	h.status = http.StatusOK
	for range 2 {
		if w := h.do(http.MethodPost, loginPath, "192.0.2.1:1", ""); w.Code != http.StatusOK {
			t.Fatalf("login = %d", w.Code)
		}
	}
	if w := h.do(http.MethodPost, loginPath, "192.0.2.1:1", ""); w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "30" {
		t.Fatalf("third login = %d %v", w.Code, w.Header())
	}
	if w := h.do(http.MethodGet, loginPath, "192.0.2.1:1", ""); w.Code != http.StatusOK {
		t.Fatalf("reading the session is not a login attempt: %d", w.Code)
	}
}

func TestTokenAPILimitAndExemptNetworks(t *testing.T) {
	t.Parallel()
	h := newLimitHarness(t, func(c clock.Clock) Limits {
		return Limits{TokenAPI: ratelimit.New(c, 2, 0), Exempt: []netip.Prefix{netip.MustParsePrefix("203.0.113.0/24")}}
	})
	h.status = http.StatusOK
	h.do(http.MethodGet, tokensPath, "192.0.2.1:1", "")
	h.do(http.MethodDelete, tokensPath+"/7", "192.0.2.1:1", "")
	if w := h.do(http.MethodPost, tokensPath, "192.0.2.1:1", ""); w.Code != http.StatusTooManyRequests {
		t.Fatalf("third token request = %d", w.Code)
	}
	if w := h.do(http.MethodGet, "/api/v1/tokensx", "192.0.2.1:1", ""); w.Code != http.StatusOK {
		t.Fatalf("unrelated path = %d", w.Code)
	}
	for range 5 {
		if w := h.do(http.MethodGet, tokensPath, "203.0.113.5:1", ""); w.Code != http.StatusOK {
			t.Fatalf("exempt address = %d", w.Code)
		}
	}
	if got := (Limits{TokenAPI: ratelimit.New(h.clk, 1, 0)}).Tracked(); got != 0 {
		t.Fatalf("tracked = %v", got)
	}
	if (Limits{}).exempt("not-an-address") {
		t.Fatal("garbage must not be exempt")
	}
}
