package clientaddr

import (
	"net/http/httptest"
	"testing"
)

func mustResolver(t *testing.T, entries ...string) Resolver {
	t.Helper()
	p, err := ParsePrefixes(entries)
	if err != nil {
		t.Fatal(err)
	}
	return NewResolver(p)
}

func TestResolve(t *testing.T) {
	t.Parallel()
	lb := mustResolver(t, "10.0.0.0/24", "fd00::/8", "192.0.2.9")
	cases := []struct {
		name   string
		r      Resolver
		remote string
		xff    []string
		want   string
	}{
		{"no trusted proxies ignores header", NewResolver(nil), "203.0.113.5:4000", []string{"198.51.100.1"}, "203.0.113.5"},
		{"untrusted peer ignores spoofed header", lb, "203.0.113.5:4000", []string{"198.51.100.1"}, "203.0.113.5"},
		{"trusted peer uses forwarded client", lb, "10.0.0.2:4000", []string{"198.51.100.1"}, "198.51.100.1"},
		{"spoofed leftmost entry is skipped", lb, "10.0.0.2:4000", []string{"1.1.1.1, 198.51.100.1"}, "198.51.100.1"},
		{"chain of trusted proxies", lb, "10.0.0.2:4000", []string{"198.51.100.1, 192.0.2.9", "10.0.0.7"}, "198.51.100.1"},
		{"all hops trusted yields leftmost", lb, "10.0.0.2:4000", []string{"10.0.0.8, 10.0.0.9"}, "10.0.0.8"},
		{"garbage stops at last trusted hop", lb, "10.0.0.2:4000", []string{"nonsense, 10.0.0.9"}, "10.0.0.9"},
		{"trusted peer without header", lb, "10.0.0.2:4000", nil, "10.0.0.2"},
		{"ipv6 peer and client", lb, "[fd00::1]:4000", []string{"2001:db8::5"}, "2001:db8::5"},
		{"ipv4 mapped peer is unmapped", lb, "[::ffff:10.0.0.3]:4000", []string{"198.51.100.4"}, "198.51.100.4"},
		{"forwarded entry with port", lb, "10.0.0.2:4000", []string{"198.51.100.1:5555"}, "198.51.100.1"},
		{"unparsable remote is returned as is", lb, "pipe", nil, "pipe"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest("GET", "/", nil)
			req.RemoteAddr = tc.remote
			for _, v := range tc.xff {
				req.Header.Add(ForwardedFor, v)
			}
			if got := tc.r.Resolve(req); got != tc.want {
				t.Fatalf("Resolve = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParsePrefixesRejectsGarbage(t *testing.T) {
	t.Parallel()
	if _, err := ParsePrefixes([]string{"10.0.0.0/33"}); err == nil {
		t.Fatal("want error for bad prefix")
	}
	if _, err := ParsePrefixes([]string{"host.example"}); err == nil {
		t.Fatal("want error for host name")
	}
	p, err := ParsePrefixes([]string{" 10.1.2.3/8 ", "", "2001:db8::1"})
	if err != nil || len(p) != 2 || p[0].String() != "10.0.0.0/8" || p[1].Bits() != 128 {
		t.Fatalf("ParsePrefixes = %v, %v", p, err)
	}
}

func TestFromContext(t *testing.T) {
	t.Parallel()
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "[2001:db8::1]:80"
	if got := From(req); got != "2001:db8::1" {
		t.Fatalf("From without context = %q", got)
	}
	req = req.WithContext(With(req.Context(), "198.51.100.7"))
	if got := From(req); got != "198.51.100.7" {
		t.Fatalf("From with context = %q", got)
	}
	req.RemoteAddr = "odd"
	req = req.WithContext(With(req.Context(), ""))
	if got := From(req); got != "odd" {
		t.Fatalf("From fallback = %q", got)
	}
}
