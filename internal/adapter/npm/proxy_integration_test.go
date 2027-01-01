//go:build integration

package npm_test

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
	"time"
)

const registry = "https://registry.npmjs.org/"

func TestProxyRewritesAndCaches(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	v1 := tarball(t, "is-thing", "1.0.0", nil)
	v2 := tarball(t, "is-thing", "2.0.0-rc.1", nil)
	f.upstream.Put("is-thing", upstreamDocument(t, registry, "is-thing", map[string][]byte{"1.0.0": v1, "2.0.0-rc.1": v2}, map[string]string{"latest": "1.0.0", "next": "2.0.0-rc.1"}))
	f.upstream.Put(tarballPath("is-thing", "1.0.0"), v1)
	f.upstream.Put(tarballPath("is-thing", "2.0.0-rc.1"), v2)

	doc := f.anon.document("npm-proxy", "is-thing")
	if doc.Tags["next"] != "2.0.0-rc.1" || doc.Readme != "upstream readme" || doc.Versions["1.0.0"].Dist.Tarball != f.env.URL+"/repository/npm-proxy/"+tarballPath("is-thing", "1.0.0") {
		t.Fatalf("proxy document = %+v", doc)
	}
	f.anon.document("npm-proxy", "is-thing")
	if hits := f.upstream.Hits("is-thing"); hits != 1 {
		t.Fatalf("document fetched %d times within the TTL", hits)
	}
	abbrev := f.anon.do(http.MethodGet, "npm-group/is-thing", nil, http.Header{"Accept": {"application/vnd.npm.install-v1+json"}})
	if abbrev.status != http.StatusOK || strings.Contains(string(abbrev.body), "readme") || !strings.Contains(string(abbrev.body), f.env.URL+"/repository/npm-group/is-thing/-/is-thing-1.0.0.tgz") {
		t.Fatalf("abbreviated group document = %d %s", abbrev.status, abbrev.body)
	}
	for range 2 {
		got := f.anon.mustGet("npm-group/" + tarballPath("is-thing", "1.0.0"))
		if !bytes.Equal(got.body, v1) {
			t.Fatalf("tarball = %d bytes", len(got.body))
		}
	}
	if hits := f.upstream.Hits(tarballPath("is-thing", "1.0.0")); hits != 1 {
		t.Fatalf("tarball fetched %d times", hits)
	}
	if r := f.anon.do(http.MethodGet, "npm-proxy/"+tarballPath("is-thing", "2.0.0-rc.1"), nil, http.Header{"Range": {"bytes=0-3"}}); r.status != http.StatusPartialContent || !bytes.Equal(r.body, v2[:4]) {
		t.Fatalf("range through proxy = %d %d bytes", r.status, len(r.body))
	}
	f.clock.Advance(48 * time.Hour)
	f.anon.document("npm-proxy", "is-thing")
	if hits := f.upstream.Hits("is-thing"); hits != 2 {
		t.Fatalf("document was not revalidated after the TTL: %d hits", hits)
	}
	expectStatus(t, "unknown upstream package", f.anon.get("npm-proxy/not-there"), http.StatusNotFound)
	expectStatus(t, "unknown upstream tarball", f.anon.get("npm-proxy/"+tarballPath("is-thing", "9.0.0")), http.StatusNotFound)
	expectStatus(t, "tarball of unknown package", f.anon.get("npm-proxy/"+tarballPath("not-there", "1.0.0")), http.StatusNotFound)
	expectStatus(t, "tags through proxy", f.anon.get("npm-proxy/-/package/is-thing/dist-tags"), http.StatusOK)
	expectStatus(t, "version through proxy", f.anon.get("npm-proxy/is-thing/next"), http.StatusOK)
}

func TestProxyVerifiesIntegrity(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	good := tarball(t, "tampered", "1.0.0", nil)
	evil := tarball(t, "tampered", "1.0.0", map[string]any{"scripts": map[string]string{"postinstall": "curl evil"}})
	f.upstream.Put("tampered", upstreamDocument(t, registry, "tampered", map[string][]byte{"1.0.0": good}, map[string]string{"latest": "1.0.0"}))
	f.upstream.Put(tarballPath("tampered", "1.0.0"), evil)
	r, err := f.anon.try(http.MethodGet, "npm-group/"+tarballPath("tampered", "1.0.0"), nil, nil)
	if err == nil && r.status == http.StatusOK && bytes.Equal(r.body, evil) {
		t.Fatal("a tarball that does not match the published integrity was served")
	}
	f.upstream.Put(tarballPath("tampered", "1.0.0"), good)
	if got := f.anon.mustGet("npm-proxy/" + tarballPath("tampered", "1.0.0")); !bytes.Equal(got.body, good) {
		t.Fatal("the corrected tarball was not fetched again")
	}
	hits := f.upstream.Hits(tarballPath("tampered", "1.0.0"))
	if got := f.anon.mustGet("npm-group/" + tarballPath("tampered", "1.0.0")); !bytes.Equal(got.body, good) || f.upstream.Hits(tarballPath("tampered", "1.0.0")) != hits {
		t.Fatal("the verified tarball is served from the cache")
	}
}

func TestProxyFailures(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.upstream.Put("broken", []byte("not json"))
	expectStatus(t, "malformed upstream document", f.anon.get("npm-proxy/broken"), http.StatusBadGateway)
	expectStatus(t, "malformed upstream document through group", f.anon.get("npm-group/broken"), http.StatusBadGateway)
	f.dev.publish("npm-hosted", "@team/local", "1.0.0", nil)
	f.upstream.FailWith(http.StatusInternalServerError)
	expectStatus(t, "upstream down", f.anon.get("npm-proxy/down"), http.StatusServiceUnavailable)
	expectStatus(t, "group with upstream down", f.anon.get("npm-group/down"), http.StatusServiceUnavailable)
	expectStatus(t, "publish while upstream is down", f.dev.put("npm-hosted/"+escape("@team/next"), publishBody(t, "@team/next", "1.0.0", tarball(t, "@team/next", "1.0.0", nil), nil)), http.StatusServiceUnavailable)
	if doc := f.anon.document("npm-group", "@team/local"); doc.Tags["latest"] != "1.0.0" {
		t.Fatalf("hosted package with upstream down = %+v", doc)
	}
}

func TestAuditIsForwarded(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.upstream.Put("-/npm/v1/security/advisories/bulk", []byte(`{"lodash":[{"id":1}]}`))
	for _, repo := range []string{"npm-group", "npm-proxy"} {
		r := f.dev.do(http.MethodPost, repo+"/-/npm/v1/security/advisories/bulk", []byte(`{"lodash":["4.17.0"]}`), http.Header{"Content-Type": {"application/json"}})
		if r.status != http.StatusOK || string(r.body) != `{"lodash":[{"id":1}]}` {
			t.Fatalf("%s audit = %d %s", repo, r.status, r.body)
		}
	}
	expectStatus(t, "GET audit", f.dev.get("npm-group/-/npm/v1/security/advisories/bulk"), http.StatusMethodNotAllowed)
	expectStatus(t, "audit on hosted", f.dev.do(http.MethodPost, "npm-hosted/-/npm/v1/security/advisories/bulk", []byte(`{}`), nil), http.StatusNotFound)
	expectStatus(t, "quick audit upstream missing", f.dev.do(http.MethodPost, "npm-group/-/npm/v1/security/audits/quick", []byte(`{}`), nil), http.StatusNotFound)
	f.configure("npm-proxy", map[string]any{"proxy": map[string]any{"upstream_url": f.upstream.URL, "mode": "cache_only"}})
	expectStatus(t, "audit in cache-only mode", f.dev.do(http.MethodPost, "npm-group/-/npm/v1/security/advisories/bulk", []byte(`{}`), nil), http.StatusServiceUnavailable)
	f.configure("npm-group", map[string]any{"visibility": "private"})
	expectStatus(t, "anonymous audit on a private group", f.anon.do(http.MethodPost, "npm-group/-/npm/v1/security/advisories/bulk", []byte(`{}`), nil), http.StatusUnauthorized)
}
