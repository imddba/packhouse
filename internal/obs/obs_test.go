package obs

import (
	"bytes"
	"context"
	"strings"
	"testing"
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
