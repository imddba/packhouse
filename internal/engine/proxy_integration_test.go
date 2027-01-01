//go:build integration

package engine_test

import (
	"bytes"
	"context"
	"crypto/sha1" //nolint:gosec
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/testkit"
)

func sha1Hex(b []byte) string {
	sum := sha1.Sum(b) //nolint:gosec
	return hex.EncodeToString(sum[:])
}

func patterned(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte('a' + i%23)
	}
	return b
}

func (h *harness) open(repo engine.Repository, path string, opt engine.ProxyOptions) (engine.Content, error) {
	return h.eng.OpenProxy(h.ctx, repo, path, opt)
}

func (h *harness) mustOpen(t *testing.T, repo engine.Repository, path string, opt engine.ProxyOptions) string {
	t.Helper()
	c, err := h.open(repo, path, opt)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	return readContent(t, c)
}

func waitForHit(t *testing.T, up *testkit.Upstream, path string) {
	t.Helper()
	for up.Hits(path) == 0 {
		select {
		case <-t.Context().Done():
			t.Fatal("upstream was never contacted")
		default:
			runtime.Gosched()
		}
	}
}

func TestProxyCaching(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	up := testkit.NewUpstream(t)

	t.Run("fetches once then serves from cache", func(t *testing.T) {
		repo := h.proxy(up.URL, nil)
		body := []byte("central-jar")
		up.Put("g/a/1/a-1.jar", body)
		c := must(h.open(repo, "g/a/1/a-1.jar", engine.ProxyOptions{}))(t)
		if got := readContent(t, c); got != string(body) {
			t.Fatalf("content = %q", got)
		}
		if c.Stale || c.Source != repo.Name || c.ETag == "" || c.Asset.Checksums.SHA1 != sha1Hex(body) || c.Asset.Size != int64(len(body)) {
			t.Fatalf("content metadata = %+v", c)
		}
		if got := h.mustOpen(t, repo, "g/a/1/a-1.jar", engine.ProxyOptions{}); got != string(body) {
			t.Fatalf("cached content = %q", got)
		}
		part := h.mustOpen(t, repo, "g/a/1/a-1.jar", engine.ProxyOptions{Range: &engine.ByteRange{Start: 1, End: 3}})
		if part != "ent" {
			t.Fatalf("cached range = %q", part)
		}
		if up.Hits("g/a/1/a-1.jar") != 1 {
			t.Fatalf("upstream hits = %d", up.Hits("g/a/1/a-1.jar"))
		}
	})

	t.Run("range request on a miss is served from the fresh copy", func(t *testing.T) {
		repo := h.proxy(up.URL, nil)
		up.Put("g/r/1/r-1.jar", []byte("0123456789"))
		sink := &bufferSink{}
		c := must(h.open(repo, "g/r/1/r-1.jar", engine.ProxyOptions{Range: &engine.ByteRange{Start: 2, End: 4}, Sink: sink}))(t)
		if c.Streamed || sink.begun {
			t.Fatal("range requests must not stream through the sink")
		}
		if got := readContent(t, c); got != "234" {
			t.Fatalf("range = %q", got)
		}
	})

	t.Run("streams large artifacts to the sink while caching", func(t *testing.T) {
		repo := h.proxy(up.URL, nil)
		body := patterned(100 * 1024)
		up.Put("g/big/1/big-1.jar", body)
		sink := &bufferSink{}
		c := must(h.open(repo, "g/big/1/big-1.jar", engine.ProxyOptions{Sink: sink}))(t)
		if !c.Streamed || c.Body != nil || c.Source != repo.Name {
			t.Fatalf("content = %+v", c)
		}
		if !bytes.Equal(sink.buf.Bytes(), body) || sink.aborted || sink.info.ETag == "" {
			t.Fatalf("sink received %d bytes, aborted=%v info=%+v", sink.buf.Len(), sink.aborted, sink.info)
		}
		cached := must(h.open(repo, "g/big/1/big-1.jar", engine.ProxyOptions{Sink: &bufferSink{}}))(t)
		if cached.Streamed || readContent(t, cached) != string(body) {
			t.Fatal("cache hit must return a body instead of streaming")
		}
		if up.Hits("g/big/1/big-1.jar") != 1 {
			t.Fatalf("upstream hits = %d", up.Hits("g/big/1/big-1.jar"))
		}
	})

	t.Run("client write failure still completes the cache fill", func(t *testing.T) {
		repo := h.proxy(up.URL, nil)
		body := patterned(70 * 1024)
		up.Put("g/cw/1/cw-1.jar", body)
		sink := &bufferSink{failErr: errors.New("client went away")}
		c := must(h.open(repo, "g/cw/1/cw-1.jar", engine.ProxyOptions{Sink: sink}))(t)
		if !c.Streamed {
			t.Fatal("expected streamed result")
		}
		if got := h.mustOpen(t, repo, "g/cw/1/cw-1.jar", engine.ProxyOptions{}); got != string(body) {
			t.Fatal("cache fill incomplete after client failure")
		}
	})

	t.Run("negative cache suppresses upstream until it expires", func(t *testing.T) {
		repo := h.proxy(up.URL, func(c *engine.ProxyConfig) { c.NegativeTTLSeconds = 10 })
		p := "g/neg/1/neg-1.jar"
		for range 2 {
			if _, err := h.open(repo, p, engine.ProxyOptions{}); !apperr.Is(err, apperr.NotFound) {
				t.Fatalf("error = %v, want not found", err)
			}
		}
		if up.Hits(p) != 1 {
			t.Fatalf("upstream hits = %d, want 1", up.Hits(p))
		}
		up.Put(p, []byte("arrived"))
		if _, err := h.open(repo, p, engine.ProxyOptions{}); !apperr.Is(err, apperr.NotFound) {
			t.Fatalf("negative entry ignored: %v", err)
		}
		h.clk.Advance(11 * time.Second)
		if got := h.mustOpen(t, repo, p, engine.ProxyOptions{}); got != "arrived" {
			t.Fatalf("content = %q", got)
		}
		if up.Hits(p) != 2 {
			t.Fatalf("upstream hits = %d, want 2", up.Hits(p))
		}
	})

	t.Run("mutable entries revalidate with etag after ttl", func(t *testing.T) {
		repo := h.proxy(up.URL, func(c *engine.ProxyConfig) { c.MetadataTTLSeconds = 60 })
		p := "g/m/maven-metadata.xml"
		up.Put(p, []byte("v1"))
		opt := engine.ProxyOptions{Mutable: true}
		h.mustOpen(t, repo, p, opt)
		h.mustOpen(t, repo, p, opt)
		if up.Hits(p) != 1 {
			t.Fatalf("hits within ttl = %d", up.Hits(p))
		}
		h.clk.Advance(61 * time.Second)
		if got := h.mustOpen(t, repo, p, opt); got != "v1" {
			t.Fatalf("revalidated content = %q", got)
		}
		entry := must(h.raw.FindProxyEntry(h.ctx, repo.ID, p))(t)
		if up.Hits(p) != 2 || !entry.ExpiresAt.Equal(h.clk.Now().Add(60*time.Second)) {
			t.Fatalf("hits=%d expires=%v", up.Hits(p), entry.ExpiresAt)
		}
		h.mustOpen(t, repo, p, opt)
		if up.Hits(p) != 2 {
			t.Fatal("304 must refresh the ttl")
		}
		h.clk.Advance(61 * time.Second)
		up.Put(p, []byte("v2"))
		if got := h.mustOpen(t, repo, p, opt); got != "v2" {
			t.Fatalf("changed content = %q", got)
		}
		h.clk.Advance(61 * time.Second)
		up.Remove(p)
		if got := h.mustOpen(t, repo, p, opt); got != "v2" {
			t.Fatalf("content after upstream removal = %q", got)
		}
		if up.Hits(p) != 4 {
			t.Fatalf("hits = %d, want 4", up.Hits(p))
		}
	})

	t.Run("cache only mode never contacts upstream", func(t *testing.T) {
		repo := h.proxy(up.URL, func(c *engine.ProxyConfig) { c.MetadataTTLSeconds = 60; c.NegativeTTLSeconds = 5 })
		up.Put("g/co/1/co-1.jar", []byte("fixed"))
		up.Put("g/co/maven-metadata.xml", []byte("meta"))
		h.mustOpen(t, repo, "g/co/1/co-1.jar", engine.ProxyOptions{})
		h.mustOpen(t, repo, "g/co/maven-metadata.xml", engine.ProxyOptions{Mutable: true})
		if _, err := h.open(repo, "g/co/absent.jar", engine.ProxyOptions{}); !apperr.Is(err, apperr.NotFound) {
			t.Fatalf("error = %v", err)
		}
		h.clk.Advance(61 * time.Second)
		offline := repo
		pc := *repo.Config.Proxy
		pc.Mode = engine.ProxyCacheOnly
		offline.Config.Proxy = &pc
		if got := h.mustOpen(t, offline, "g/co/1/co-1.jar", engine.ProxyOptions{}); got != "fixed" {
			t.Fatalf("fixed content = %q", got)
		}
		if got := h.mustOpen(t, offline, "g/co/maven-metadata.xml", engine.ProxyOptions{Mutable: true}); got != "meta" {
			t.Fatalf("expired metadata = %q", got)
		}
		for _, p := range []string{"g/co/2/co-2.jar", "g/co/absent.jar"} {
			if _, err := h.open(offline, p, engine.ProxyOptions{}); !apperr.Is(err, apperr.NotFound) {
				t.Fatalf("%s error = %v, want not found", p, err)
			}
		}
		if up.Hits("g/co/2/co-2.jar") != 0 || up.Hits("g/co/maven-metadata.xml") != 1 || up.Hits("g/co/absent.jar") != 1 {
			t.Fatal("cache-only repository contacted upstream")
		}
	})

	t.Run("lost blob behind a fresh entry is fetched again", func(t *testing.T) {
		repo := h.proxy(up.URL, nil)
		p := "g/lost/1/lost-1.jar"
		up.Put(p, []byte("restore-me"))
		h.mustOpen(t, repo, p, engine.ProxyOptions{})
		testkit.NoErr(t, h.blobs.Blobs.Delete(h.ctx, repo.Bucket, repo.ObjectKey(p)), "delete blob")
		if got := h.mustOpen(t, repo, p, engine.ProxyOptions{}); got != "restore-me" {
			t.Fatalf("content = %q", got)
		}
		if up.Hits(p) != 2 {
			t.Fatalf("hits = %d", up.Hits(p))
		}
	})

	t.Run("concurrent requests share one fetch", func(t *testing.T) {
		repo := h.proxy(up.URL, nil)
		p := "g/sf/1/sf-1.jar"
		up.Put(p, []byte("shared"))
		release := up.Block()
		var wg sync.WaitGroup
		results := make([]string, 3)
		errs := make([]error, 3)
		for i := range results {
			wg.Add(1)
			go func() {
				defer wg.Done()
				c, err := h.open(repo, p, engine.ProxyOptions{})
				if err != nil {
					errs[i] = err
					return
				}
				defer func() { _ = c.Body.Close() }()
				b, err := io.ReadAll(c.Body)
				results[i], errs[i] = string(b), err
			}()
			if i == 0 {
				waitForHit(t, up, p)
			}
		}
		release()
		wg.Wait()
		for i := range results {
			if errs[i] != nil || results[i] != "shared" {
				t.Fatalf("request %d: %q, %v", i, results[i], errs[i])
			}
		}
	})
}

func TestProxyChecksumVerification(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	up := testkit.NewUpstream(t)
	repo := h.proxy(up.URL, nil)
	body := []byte("verified-jar")
	wrong := func(context.Context) (engine.Checksums, error) {
		return engine.Checksums{SHA1: strings.Repeat("f", 40)}, nil
	}

	t.Run("mismatch aborts the streaming sink and caches nothing", func(t *testing.T) {
		p := "g/v/1/v-1.jar"
		up.Put(p, body)
		sink := &bufferSink{}
		c, err := h.open(repo, p, engine.ProxyOptions{Sink: sink, Expected: wrong})
		if err != nil || !c.Streamed || !sink.aborted {
			t.Fatalf("streamed=%v aborted=%v err=%v", c.Streamed, sink.aborted, err)
		}
		if sink.buf.Len() >= len(body) {
			t.Fatal("unverified bytes reached the client")
		}
		entry, err := h.raw.FindProxyEntry(h.ctx, repo.ID, p)
		if err != nil || !entry.FetchedAt.IsZero() {
			t.Fatalf("entry after mismatch = %+v, %v", entry, err)
		}
		if _, err := h.blobs.Head(h.ctx, repo.Bucket, repo.ObjectKey(p)); !apperr.Is(err, apperr.NotFound) {
			t.Fatalf("object kept after mismatch: %v", err)
		}
	})

	t.Run("mismatch without sink returns checksum error", func(t *testing.T) {
		p := "g/v/2/v-2.jar"
		up.Put(p, body)
		if _, err := h.open(repo, p, engine.ProxyOptions{Expected: wrong}); !apperr.Is(err, apperr.ChecksumMismatch) {
			t.Fatalf("error = %v, want checksum mismatch", err)
		}
	})

	t.Run("missing published checksum is tolerated", func(t *testing.T) {
		p := "g/v/3/v-3.jar"
		up.Put(p, body)
		got := h.mustOpen(t, repo, p, engine.ProxyOptions{Expected: func(context.Context) (engine.Checksums, error) {
			return engine.Checksums{}, apperr.New(apperr.NotFound, "no sha1")
		}})
		if got != string(body) {
			t.Fatalf("content = %q", got)
		}
	})

	t.Run("checksum lookup failure is returned", func(t *testing.T) {
		p := "g/v/4/v-4.jar"
		up.Put(p, body)
		boom := errors.New("lookup failed")
		_, err := h.open(repo, p, engine.ProxyOptions{Expected: func(context.Context) (engine.Checksums, error) { return engine.Checksums{}, boom }})
		if !errors.Is(err, boom) {
			t.Fatalf("error = %v", err)
		}
	})

	t.Run("matching checksum through Open passes the member", func(t *testing.T) {
		p := "g/v/5/v-5.jar"
		up.PutWithSHA1(p, body)
		var member engine.Repository
		c := must(h.eng.Open(h.ctx, repo, nil, p, engine.OpenOptions{Expected: func(_ context.Context, m engine.Repository) (engine.Checksums, error) {
			member = m
			return engine.Checksums{SHA1: sha1Hex(body)}, nil
		}}))(t)
		if readContent(t, c) != string(body) || member.ID != repo.ID {
			t.Fatalf("member = %+v", member)
		}
	})
}

func TestProxyUpstreamFailures(t *testing.T) {
	t.Parallel()
	h := newHarness(t)

	t.Run("stale copy is served within grace and refused beyond it", func(t *testing.T) {
		up := testkit.NewUpstream(t)
		repo := h.proxy(up.URL, func(c *engine.ProxyConfig) { c.MetadataTTLSeconds = 60; c.StaleGraceSeconds = 600 })
		p := "g/s/maven-metadata.xml"
		up.Put(p, []byte("meta"))
		opt := engine.ProxyOptions{Mutable: true}
		h.mustOpen(t, repo, p, opt)
		h.clk.Advance(61 * time.Second)
		up.FailWith(http.StatusServiceUnavailable)
		c := must(h.open(repo, p, opt))(t)
		if !c.Stale || readContent(t, c) != "meta" {
			t.Fatal("expected stale content within grace")
		}
		h.clk.Advance(600 * time.Second)
		if _, err := h.open(repo, p, opt); !apperr.Is(err, apperr.Unavailable) {
			t.Fatalf("error beyond grace = %v, want unavailable", err)
		}
	})

	t.Run("breaker opens after repeated failures and probes after cooldown", func(t *testing.T) {
		up := testkit.NewUpstream(t)
		repo := h.proxy(up.URL, nil)
		p := "g/b/1/b-1.jar"
		up.FailWith(http.StatusInternalServerError)
		for range 3 {
			if _, err := h.open(repo, p, engine.ProxyOptions{}); !apperr.Is(err, apperr.Unavailable) {
				t.Fatalf("error = %v, want unavailable", err)
			}
		}
		if !h.ups.BreakerOpen(repo.ID) {
			t.Fatal("breaker must be open")
		}
		if _, err := h.open(repo, p, engine.ProxyOptions{}); !apperr.Is(err, apperr.Unavailable) {
			t.Fatalf("error = %v, want unavailable", err)
		}
		if up.Hits(p) != 3 {
			t.Fatalf("hits while open = %d", up.Hits(p))
		}
		up.FailWith(0)
		up.Put(p, []byte("back"))
		h.clk.Advance(60 * time.Second)
		if got := h.mustOpen(t, repo, p, engine.ProxyOptions{}); got != "back" {
			t.Fatalf("content = %q", got)
		}
		if h.ups.BreakerOpen(repo.ID) {
			t.Fatal("breaker must close after a successful probe")
		}
	})

	t.Run("client errors from upstream are bad gateway", func(t *testing.T) {
		up := testkit.NewUpstream(t)
		repo := h.proxy(up.URL, nil)
		up.FailWith(http.StatusForbidden)
		if _, err := h.open(repo, "g/f/1/f-1.jar", engine.ProxyOptions{}); !apperr.Is(err, apperr.BadGateway) {
			t.Fatalf("error = %v, want bad gateway", err)
		}
	})

	t.Run("upstream credentials are sent", func(t *testing.T) {
		up := testkit.NewUpstream(t)
		up.Put("g/auth/1/auth-1.jar", []byte("secret"))
		anonymous := h.proxy(up.URL, nil)
		cases := []struct {
			auth   engine.UpstreamAuth
			header string
		}{
			{engine.UpstreamAuth{Type: "basic", Username: "u", Password: "p"}, "Basic " + base64.StdEncoding.EncodeToString([]byte("u:p"))},
			{engine.UpstreamAuth{Type: "bearer", Token: "tkn"}, "Bearer tkn"},
			{engine.UpstreamAuth{Type: "header", Header: "Authorization", Value: "Custom abc"}, "Custom abc"},
		}
		for _, c := range cases {
			up.RequireAuth(c.header)
			repo := h.proxy(up.URL, func(pc *engine.ProxyConfig) { pc.Auth = c.auth })
			if got := h.mustOpen(t, repo, "g/auth/1/auth-1.jar", engine.ProxyOptions{}); got != "secret" {
				t.Fatalf("%s: content = %q", c.auth.Type, got)
			}
			if _, err := h.open(anonymous, "g/auth/1/auth-1.jar", engine.ProxyOptions{}); !apperr.Is(err, apperr.BadGateway) {
				t.Fatalf("anonymous error = %v, want bad gateway", err)
			}
		}
	})

	t.Run("redirects to other hosts are followed and cached", func(t *testing.T) {
		up := testkit.NewUpstream(t)
		up.Put("g/rd/1/rd-1.jar", []byte("elsewhere"))
		redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, up.URL+"g/rd/1/rd-1.jar", http.StatusFound)
		}))
		t.Cleanup(redirector.Close)
		repo := h.proxy(redirector.URL, nil)
		if got := readContent(t, must(h.open(repo, "g/rd/1/rd-1.jar", engine.ProxyOptions{}))(t)); got != "elsewhere" {
			t.Fatalf("body = %q", got)
		}
		_ = readContent(t, must(h.open(repo, "g/rd/1/rd-1.jar", engine.ProxyOptions{}))(t))
		if hits := up.Hits("g/rd/1/rd-1.jar"); hits != 1 {
			t.Fatalf("download host hits = %d, want 1 (second read from cache)", hits)
		}
	})

	t.Run("interrupted transfers resume with range requests", func(t *testing.T) {
		body := patterned(200 * 1024)
		srv, requests := cuttingUpstream(t, body, 1, true)
		repo := h.proxy(srv.URL, nil)
		p := "g/rs/1/rs-1.jar"
		sink := &bufferSink{}
		expected := func(context.Context) (engine.Checksums, error) {
			return engine.Checksums{SHA1: sha1Hex(body)}, nil
		}
		c := must(h.open(repo, p, engine.ProxyOptions{Sink: sink, Expected: expected}))(t)
		if !c.Streamed || sink.aborted || !bytes.Equal(sink.buf.Bytes(), body) {
			t.Fatalf("streamed=%v aborted=%v got %d of %d bytes", c.Streamed, sink.aborted, sink.buf.Len(), len(body))
		}
		if got := requests(); got != 2 {
			t.Fatalf("upstream requests = %d, want 2", got)
		}
		if got := h.mustOpen(t, repo, p, engine.ProxyOptions{}); got != string(body) {
			t.Fatal("resumed transfer was not cached completely")
		}
	})

	t.Run("interrupted transfers are not resumed when upstream ignores the range", func(t *testing.T) {
		srv, requests := cuttingUpstream(t, patterned(200*1024), 1, false)
		repo := h.proxy(srv.URL, nil)
		sink := &bufferSink{}
		c, err := h.open(repo, "g/ri/1/ri-1.jar", engine.ProxyOptions{Sink: sink})
		if err != nil || !c.Streamed || !sink.aborted {
			t.Fatalf("streamed=%v aborted=%v err=%v", c.Streamed, sink.aborted, err)
		}
		if got := requests(); got != 2 {
			t.Fatalf("upstream requests = %d, want 2", got)
		}
	})

	t.Run("resuming gives up after three attempts", func(t *testing.T) {
		srv, requests := cuttingUpstream(t, patterned(200*1024), 100, true)
		repo := h.proxy(srv.URL, nil)
		if _, err := h.open(repo, "g/rl/1/rl-1.jar", engine.ProxyOptions{}); !apperr.Is(err, apperr.Unavailable) {
			t.Fatalf("error = %v, want unavailable", err)
		}
		if got := requests(); got != 4 {
			t.Fatalf("upstream requests = %d, want 4", got)
		}
	})

	t.Run("mutable content is not resumed", func(t *testing.T) {
		srv, requests := cuttingUpstream(t, patterned(200*1024), 1, true)
		repo := h.proxy(srv.URL, nil)
		if _, err := h.open(repo, "g/rm/maven-metadata.xml", engine.ProxyOptions{Mutable: true}); !apperr.Is(err, apperr.Unavailable) {
			t.Fatalf("error = %v, want unavailable", err)
		}
		if got := requests(); got != 1 {
			t.Fatalf("upstream requests = %d, want 1", got)
		}
	})

	t.Run("truncated upstream body is not cached", func(t *testing.T) {
		truncating := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "100")
			_, _ = io.WriteString(w, "short")
		}))
		t.Cleanup(truncating.Close)
		repo := h.proxy(truncating.URL, nil)
		if _, err := h.open(repo, "g/t/1/t-1.jar", engine.ProxyOptions{}); !apperr.Is(err, apperr.Unavailable) {
			t.Fatalf("error = %v, want unavailable", err)
		}
		sink := &bufferSink{}
		c, err := h.open(repo, "g/t/2/t-2.jar", engine.ProxyOptions{Sink: sink})
		if err != nil || !c.Streamed || !sink.aborted {
			t.Fatalf("streamed=%v aborted=%v err=%v", c.Streamed, sink.aborted, err)
		}
	})
}

func TestProxyFetchLease(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	up := testkit.NewUpstream(t)

	holdLease := func(repo engine.Repository, p string, d time.Duration) {
		now := h.clk.Now()
		got := must(h.raw.AcquireFetchLease(h.ctx, repo.ID, p, "n2", now, now.Add(d)))(t)
		if !got {
			t.Fatal("peer could not take the lease")
		}
	}

	t.Run("waits for a peer that completes the fetch", func(t *testing.T) {
		repo := h.proxy(up.URL, nil)
		p := "g/l/1/l-1.jar"
		body := []byte("peer-fetched")
		up.Put(p, body)
		holdLease(repo, p, 2*time.Minute)
		h.store.onFindProxy(func(call int) {
			if call != 2 {
				return
			}
			h.seedBlob(repo, p, body)
			now := h.clk.Now()
			must(h.raw.SaveProxyEntry(h.ctx, engine.ProxyEntry{RepositoryID: repo.ID, Path: p, Size: int64(len(body)), SHA1: sha1Hex(body), FetchedAt: now, ExpiresAt: now}))(t)
			testkit.NoErr(t, h.raw.ReleaseFetchLease(h.ctx, repo.ID, p, "n2"), "release")
		})
		defer h.store.onFindProxy(nil)
		if got := h.mustOpen(t, repo, p, engine.ProxyOptions{}); got != string(body) {
			t.Fatalf("content = %q", got)
		}
		if up.Hits(p) != 0 {
			t.Fatal("waiting node must not contact upstream")
		}
	})

	t.Run("peer recording a negative result is honoured", func(t *testing.T) {
		repo := h.proxy(up.URL, nil)
		p := "g/l/2/l-2.jar"
		holdLease(repo, p, 2*time.Minute)
		h.store.onFindProxy(func(call int) {
			if call != 2 {
				return
			}
			now := h.clk.Now()
			must(h.raw.SaveProxyEntry(h.ctx, engine.ProxyEntry{RepositoryID: repo.ID, Path: p, Negative: true, FetchedAt: now, ExpiresAt: now.Add(time.Minute)}))(t)
		})
		defer h.store.onFindProxy(nil)
		if _, err := h.open(repo, p, engine.ProxyOptions{}); !apperr.Is(err, apperr.NotFound) {
			t.Fatalf("error = %v, want not found", err)
		}
		if up.Hits(p) != 0 {
			t.Fatal("waiting node must not contact upstream")
		}
	})

	t.Run("fetches itself when the peer gives up the lease", func(t *testing.T) {
		repo := h.proxy(up.URL, nil)
		p := "g/l/3/l-3.jar"
		up.Put(p, []byte("self"))
		holdLease(repo, p, 2*time.Minute)
		h.store.onFindProxy(func(call int) {
			if call == 3 {
				testkit.NoErr(t, h.raw.ReleaseFetchLease(h.ctx, repo.ID, p, "n2"), "release")
			}
		})
		defer h.store.onFindProxy(nil)
		if got := h.mustOpen(t, repo, p, engine.ProxyOptions{}); got != "self" {
			t.Fatalf("content = %q", got)
		}
		if up.Hits(p) != 1 {
			t.Fatalf("hits = %d", up.Hits(p))
		}
	})

	t.Run("fetches itself after waiting out a stuck peer", func(t *testing.T) {
		repo := h.proxy(up.URL, nil)
		p := "g/l/4/l-4.jar"
		up.Put(p, []byte("eventually"))
		holdLease(repo, p, time.Hour)
		start := h.clk.Now()
		if got := h.mustOpen(t, repo, p, engine.ProxyOptions{}); got != "eventually" {
			t.Fatalf("content = %q", got)
		}
		if waited := h.clk.Now().Sub(start); waited < 30*time.Second {
			t.Fatalf("waited %v, want at least 30s", waited)
		}
	})

	t.Run("lease errors are returned", func(t *testing.T) {
		repo := h.proxy(up.URL, nil)
		boom := errors.New("lease table locked")
		h.store.onAcquire(func() (bool, error, bool) { return false, boom, true })
		defer h.store.onAcquire(nil)
		if _, err := h.open(repo, "g/l/5/l-5.jar", engine.ProxyOptions{}); !errors.Is(err, boom) {
			t.Fatalf("error = %v", err)
		}
	})

	t.Run("cancellation while waiting stops the request", func(t *testing.T) {
		repo := h.proxy(up.URL, nil)
		ctx, cancel := context.WithCancel(h.ctx)
		defer cancel()
		h.store.onAcquire(func() (bool, error, bool) {
			cancel()
			return false, nil, true
		})
		defer h.store.onAcquire(nil)
		up.Put("g/l/6/l-6.jar", []byte("x"))
		if _, err := h.eng.OpenProxy(ctx, repo, "g/l/6/l-6.jar", engine.ProxyOptions{}); err == nil {
			t.Fatal("expected an error after cancellation")
		}
	})

	t.Run("release failure is only logged", func(t *testing.T) {
		repo := h.proxy(up.URL, nil)
		up.Put("g/l/7/l-7.jar", []byte("ok"))
		h.store.fail("ReleaseFetchLease", errors.New("release failed"))
		defer h.store.fail("ReleaseFetchLease", nil)
		if got := h.mustOpen(t, repo, "g/l/7/l-7.jar", engine.ProxyOptions{}); got != "ok" {
			t.Fatalf("content = %q", got)
		}
	})
}

func TestProxyStoreFailures(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	up := testkit.NewUpstream(t)
	boom := errors.New("boom")

	t.Run("lookup failure", func(t *testing.T) {
		repo := h.proxy(up.URL, nil)
		h.store.fail("FindProxyEntry", boom)
		defer h.store.fail("FindProxyEntry", nil)
		if _, err := h.open(repo, "x.jar", engine.ProxyOptions{}); !errors.Is(err, boom) {
			t.Fatalf("error = %v", err)
		}
	})

	t.Run("cached read failure", func(t *testing.T) {
		repo := h.proxy(up.URL, nil)
		up.Put("g/cr/1/cr-1.jar", []byte("x"))
		h.mustOpen(t, repo, "g/cr/1/cr-1.jar", engine.ProxyOptions{})
		h.blobs.fail("Get", boom)
		defer h.blobs.fail("Get", nil)
		if _, err := h.open(repo, "g/cr/1/cr-1.jar", engine.ProxyOptions{}); !errors.Is(err, boom) {
			t.Fatalf("error = %v", err)
		}
	})

	t.Run("saving a fetched entry fails", func(t *testing.T) {
		repo := h.proxy(up.URL, nil)
		up.Put("g/se/1/se-1.jar", []byte("x"))
		h.store.fail("SaveProxyEntry", boom)
		defer h.store.fail("SaveProxyEntry", nil)
		if _, err := h.open(repo, "g/se/1/se-1.jar", engine.ProxyOptions{}); !errors.Is(err, boom) {
			t.Fatalf("error = %v", err)
		}
		sink := &bufferSink{}
		c, err := h.open(repo, "g/se/1/se-1.jar", engine.ProxyOptions{Sink: sink})
		if err != nil || !c.Streamed || !sink.aborted {
			t.Fatalf("streamed=%v aborted=%v err=%v", c.Streamed, sink.aborted, err)
		}
		if _, err := h.open(repo, "g/se/missing.jar", engine.ProxyOptions{}); !errors.Is(err, boom) {
			t.Fatalf("negative save error = %v", err)
		}
	})

	t.Run("saving a revalidation falls back to the stale copy", func(t *testing.T) {
		repo := h.proxy(up.URL, func(c *engine.ProxyConfig) { c.MetadataTTLSeconds = 60 })
		p := "g/rv/maven-metadata.xml"
		up.Put(p, []byte("meta"))
		h.mustOpen(t, repo, p, engine.ProxyOptions{Mutable: true})
		h.clk.Advance(61 * time.Second)
		h.store.fail("SaveProxyEntry", boom)
		c := must(h.open(repo, p, engine.ProxyOptions{Mutable: true}))(t)
		if !c.Stale || readContent(t, c) != "meta" {
			t.Fatal("expected stale copy after 304 save failure")
		}
		up.Remove(p)
		c = must(h.open(repo, p, engine.ProxyOptions{Mutable: true}))(t)
		h.store.fail("SaveProxyEntry", nil)
		if !c.Stale || readContent(t, c) != "meta" {
			t.Fatal("expected stale copy after 404 save failure")
		}
	})

	t.Run("storage write failures", func(t *testing.T) {
		repo := h.proxy(up.URL, nil)
		up.Put("g/sw/1/sw-1.jar", []byte("x"))
		h.blobs.fail("Put", boom)
		_, err := h.open(repo, "g/sw/1/sw-1.jar", engine.ProxyOptions{})
		h.blobs.fail("Put", nil)
		if !apperr.Is(err, apperr.Unavailable) {
			t.Fatalf("error = %v, want unavailable", err)
		}
		h.blobs.fail("PutAfterRead", boom)
		_, err = h.open(repo, "g/sw/1/sw-1.jar", engine.ProxyOptions{})
		h.blobs.fail("PutAfterRead", nil)
		if !apperr.Is(err, apperr.Unavailable) || !errors.Is(err, boom) {
			t.Fatalf("error = %v, want unavailable", err)
		}
	})

	t.Run("entry vanishing after fetch is reported", func(t *testing.T) {
		repo := h.proxy(up.URL, nil)
		up.Put("g/vn/1/vn-1.jar", []byte("x"))
		h.store.onFindProxy(func(call int) {
			if call == 2 {
				h.store.fail("FindProxyEntry", boom)
			}
		})
		defer h.store.onFindProxy(nil)
		defer h.store.fail("FindProxyEntry", nil)
		if _, err := h.open(repo, "g/vn/1/vn-1.jar", engine.ProxyOptions{}); !apperr.Is(err, apperr.Unavailable) {
			t.Fatalf("error = %v, want unavailable", err)
		}
	})

	t.Run("misconfigured upstream", func(t *testing.T) {
		repo := h.proxy("not a url", nil)
		if _, err := h.open(repo, "x.jar", engine.ProxyOptions{}); !apperr.Is(err, apperr.Invalid) {
			t.Fatalf("error = %v, want invalid", err)
		}
	})
}

func cuttingUpstream(t *testing.T, body []byte, cuts int, honorRange bool) (*httptest.Server, func() int) {
	t.Helper()
	var mu sync.Mutex
	requests := 0
	const etag = `"resumable"`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests++
		n := requests
		mu.Unlock()
		start := 0
		if rng := r.Header.Get("Range"); honorRange && rng != "" && r.Header.Get("If-Range") == etag {
			v, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(rng, "bytes="), "-"))
			if err != nil {
				http.Error(w, "bad range", http.StatusBadRequest)
				return
			}
			start = v
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(body)-1, len(body)))
		}
		rest := body[start:]
		w.Header().Set("ETag", etag)
		w.Header().Set("Content-Length", strconv.Itoa(len(rest)))
		if start > 0 {
			w.WriteHeader(http.StatusPartialContent)
		}
		if n > cuts {
			_, _ = w.Write(rest)
			return
		}
		_, _ = w.Write(rest[:len(rest)/3])
		w.(http.Flusher).Flush()
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	}))
	t.Cleanup(srv.Close)
	return srv, func() int {
		mu.Lock()
		defer mu.Unlock()
		return requests
	}
}
