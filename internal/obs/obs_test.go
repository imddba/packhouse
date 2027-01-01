package obs

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"
)

func TestNewLoggerLevelsAndFormats(t *testing.T) {
	t.Parallel()
	cases := []struct {
		level, format string
		debugShown    bool
		warnShown     bool
		jsonOut       bool
	}{
		{"debug", "json", true, true, true},
		{"info", "text", false, true, false},
		{"warn", "json", false, true, true},
		{"error", "json", false, false, true},
		{"bogus", "json", false, true, true},
	}
	for _, tc := range cases {
		var buf bytes.Buffer
		l := NewLogger(&buf, tc.level, tc.format)
		l.Debug("d")
		if got := buf.Len() > 0; got != tc.debugShown {
			t.Errorf("level %s: debug shown = %v, want %v", tc.level, got, tc.debugShown)
		}
		buf.Reset()
		l.Warn("w", FieldRepo, "maven-releases")
		if got := buf.Len() > 0; got != tc.warnShown {
			t.Errorf("level %s: warn shown = %v, want %v", tc.level, got, tc.warnShown)
		}
		if tc.warnShown && strings.HasPrefix(buf.String(), "{") != tc.jsonOut {
			t.Errorf("format %s: output %q", tc.format, buf.String())
		}
	}
}

func TestRequestIDRoundTrip(t *testing.T) {
	t.Parallel()
	if RequestID(context.Background()) != "" {
		t.Fatal("empty context should have no request id")
	}
	if got := RequestID(WithRequestID(context.Background(), "abc")); got != "abc" {
		t.Fatalf("RequestID = %q, want abc", got)
	}
}

func TestMetricsAndStatusClass(t *testing.T) {
	t.Parallel()
	m := NewMetrics()
	m.HTTPRequests.WithLabelValues("r", "maven", "2xx", "repository").Inc()
	families, err := m.Registry.Gather()
	if err != nil {
		t.Fatalf("Gather: %v", err)
	}
	found := false
	for _, f := range families {
		if f.GetName() == "pkg_http_requests_total" {
			found = true
		}
	}
	if !found {
		t.Fatal("pkg_http_requests_total not registered")
	}
	for code, want := range map[int]string{200: "2xx", 304: "3xx", 404: "4xx", 503: "5xx"} {
		if got := StatusClass(code); got != want {
			t.Errorf("StatusClass(%d) = %s, want %s", code, got, want)
		}
	}
}

func gathered(t *testing.T, m *Metrics) map[string]string {
	t.Helper()
	families, err := m.Registry.Gather()
	if err != nil {
		t.Fatalf("Gather: %v", err)
	}
	out := map[string]string{}
	for _, f := range families {
		out[f.GetName()] = f.String()
	}
	return out
}

func TestOperationalMetrics(t *testing.T) {
	t.Parallel()
	m := NewMetrics()
	m.SetBuildInfo("1.0.0", "abc123")
	m.ObserveS3("get", "pkg-maven", ResultNotFound, 20*time.Millisecond)
	m.ObserveDB("query", "repositories", ResultOK, time.Millisecond)
	m.ObserveDB("create", "audit_log", ResultError, time.Millisecond)
	m.RegisterBreakers(func() []BreakerState {
		return []BreakerState{{Repo: "maven-central", Upstream: "repo1.maven.org", Open: true}, {Repo: "npm-proxy", Upstream: "registry.npmjs.org"}}
	})
	m.RegisterRateLimitKeys(func() float64 { return 3 })
	var nilMetrics *Metrics
	nilMetrics.ObserveS3("get", "b", ResultOK, time.Second)
	nilMetrics.ObserveDB("query", "t", ResultOK, time.Second)
	got := gathered(t, m)
	for name, want := range map[string]string{
		"pkg_build_info":                  `value:"1.0.0"`,
		"pkg_s3_request_duration_seconds": `value:"get"`,
		"pkg_s3_requests_total":           `value:"not_found"`,
		"pkg_db_query_duration_seconds":   `value:"repositories"`,
		"pkg_db_query_errors_total":       `value:"create"`,
		"pkg_upstream_circuit_open":       `value:"repo1.maven.org"`,
		"pkg_rate_limit_tracked_keys":     `value:3`,
	} {
		if !strings.Contains(got[name], want) {
			t.Errorf("%s = %s, want it to contain %s", name, got[name], want)
		}
	}
	if strings.Count(got["pkg_upstream_circuit_open"], "metric:") != 2 {
		t.Errorf("breaker metrics = %s", got["pkg_upstream_circuit_open"])
	}
	if strings.Contains(got["pkg_db_query_errors_total"], `value:"query"`) {
		t.Error("successful statements must not count as errors")
	}
}
