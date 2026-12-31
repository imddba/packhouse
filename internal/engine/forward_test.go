package engine

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"example.com/packhouse/internal/apperr"
)

func TestForwardUsesAlternateBaseWithoutUpstreamCredentials(t *testing.T) {
	t.Parallel()
	var gotAuth, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotPath = r.Header.Get("Authorization"), r.URL.Path
		switch r.URL.Path {
		case "/sumdb/latest":
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			_, _ = io.WriteString(w, "tree")
		case "/sumdb/gone":
			w.WriteHeader(http.StatusGone)
		case "/sumdb/forbidden":
			w.WriteHeader(http.StatusForbidden)
		case "/sumdb/broken":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	e := bareEngine()
	repo := proxyRepo(7, ProxyConfig{UpstreamURL: "http://127.0.0.1:1/", Auth: UpstreamAuth{Type: "bearer", Token: "secret"}})
	fw, err := e.Forward(context.Background(), repo, srv.URL+"/sumdb", "latest")
	if err != nil {
		t.Fatalf("Forward: %v", err)
	}
	body, _ := io.ReadAll(fw.Body)
	_ = fw.Body.Close()
	if string(body) != "tree" || fw.ContentType != "text/plain; charset=utf-8" || fw.CacheControl != "no-cache" || gotPath != "/sumdb/latest" || gotAuth != "" {
		t.Fatalf("forwarded = %q %+v path %s auth %q", body, fw, gotPath, gotAuth)
	}
	cases := map[string]apperr.Code{"missing": apperr.NotFound, "gone": apperr.NotFound, "forbidden": apperr.BadGateway, "broken": apperr.Unavailable}
	for p, code := range cases {
		if _, err := e.Forward(context.Background(), repo, srv.URL+"/sumdb", p); !apperr.Is(err, code) {
			t.Errorf("%s: error %v, want %s", p, err, code)
		}
	}
	if e.upstreams.BreakerOpen(repo.ID) {
		t.Error("forwarding failures must not trip the main upstream breaker")
	}
}

func TestForwardRejectsUnsuitableRepositories(t *testing.T) {
	t.Parallel()
	e := bareEngine()
	ctx := context.Background()
	if _, err := e.Forward(ctx, Repository{Type: TypeHosted}, "http://x", "a"); !apperr.Is(err, apperr.Invalid) {
		t.Errorf("hosted: %v", err)
	}
	cacheOnly := proxyRepo(1, ProxyConfig{UpstreamURL: "http://x", Mode: ProxyCacheOnly})
	if _, err := e.Forward(ctx, cacheOnly, "http://x", "a"); !apperr.Is(err, apperr.NotFound) {
		t.Errorf("cache-only: %v", err)
	}
	if _, err := e.Forward(ctx, proxyRepo(2, ProxyConfig{UpstreamURL: "http://x"}), "relative", "a"); !apperr.Is(err, apperr.Invalid) {
		t.Errorf("invalid base: %v", err)
	}
	if _, err := e.Forward(ctx, proxyRepo(3, ProxyConfig{UpstreamURL: "http://x"}), "http://127.0.0.1:1", "a"); !apperr.Is(err, apperr.Unavailable) {
		t.Errorf("unreachable: %v", err)
	}
	if _, err := e.upstreams.getFor(Repository{ID: 4, Type: TypeProxy}, "http://x"); !apperr.Is(err, apperr.Invalid) {
		t.Errorf("missing proxy config: %v", err)
	}
}
