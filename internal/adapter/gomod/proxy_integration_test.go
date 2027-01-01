//go:build integration

package gomod_test

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"sort"
	"strings"
	"testing"
	"time"
)

const (
	upMod = "github.com/up/Lib"
	upEsc = "github.com/up/!lib"
)

func multipartBody(t *testing.T, fields map[string]string, files map[string][]byte) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if err := mw.WriteField(k, fields[k]); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"mod", "zip"} {
		data, ok := files[name]
		if !ok {
			continue
		}
		w, err := mw.CreateFormFile(name, name+".bin")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), mw.FormDataContentType()
}

func TestProxyCachesImmutableFilesAndRefreshesMetadata(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	up := f.upstream
	zip := zipFor(t, upMod, "v1.0.0", true)
	up.Put(upEsc+"/@v/list", []byte("v1.0.0\n"))
	up.Put(upEsc+"/@latest", []byte(`{"Version":"v1.0.0","Time":"2025-01-01T00:00:00Z"}`))
	up.Put(upEsc+"/@v/v1.0.0.info", []byte(`{"Version":"v1.0.0","Time":"2025-01-01T00:00:00Z"}`))
	up.Put(upEsc+"/@v/master.info", []byte(`{"Version":"v1.0.1-0.20250101000000-abcdefabcdef","Time":"2025-01-01T00:00:00Z"}`))
	up.Put(upEsc+"/@v/v1.0.0.mod", modFor(upMod))
	up.Put(upEsc+"/@v/v1.0.0.zip", zip)

	for _, repo := range []string{"go-proxy", "go-group"} {
		if got := f.anon.mustGet(repo + "/" + upEsc + "/@v/list"); string(got.body) != "v1.0.0\n" {
			t.Fatalf("%s list = %q", repo, got.body)
		}
		if got := f.anon.mustGet(repo + "/" + upEsc + "/@latest"); !strings.Contains(string(got.body), "v1.0.0") {
			t.Fatalf("%s latest = %q", repo, got.body)
		}
		if got := f.anon.mustGet(repo + "/" + upEsc + "/@v/v1.0.0.info"); !strings.Contains(string(got.body), "v1.0.0") {
			t.Fatalf("%s info = %q", repo, got.body)
		}
		if got := f.anon.mustGet(repo + "/" + upEsc + "/@v/master.info"); !strings.Contains(string(got.body), "v1.0.1-0.") || got.header.Get("Cache-Control") != "no-cache" {
			t.Fatalf("%s branch info = %q %v", repo, got.body, got.header)
		}
		if got := f.anon.mustGet(repo + "/" + upEsc + "/@v/v1.0.0.mod"); !bytes.Equal(got.body, modFor(upMod)) {
			t.Fatalf("%s mod = %q", repo, got.body)
		}
		got := f.anon.mustGet(repo + "/" + upEsc + "/@v/v1.0.0.zip")
		if !bytes.Equal(got.body, zip) || got.header.Get("Content-Type") != "application/zip" {
			t.Fatalf("%s zip = %d bytes %v", repo, len(got.body), got.header)
		}
	}
	if hits := up.Hits(upEsc + "/@v/v1.0.0.zip"); hits != 1 {
		t.Errorf("zip fetched %d times, want 1", hits)
	}
	if hits := up.Hits(upEsc + "/@v/list"); hits != 1 {
		t.Errorf("list fetched %d times within the TTL, want 1", hits)
	}
	if r := f.anon.do(http.MethodGet, "go-proxy/"+upEsc+"/@v/v1.0.0.zip", nil, http.Header{"Range": {"bytes=0-1"}}); r.status != http.StatusPartialContent || string(r.body) != "PK" {
		t.Fatalf("cached range = %d %q", r.status, r.body)
	}

	up.Put(upEsc+"/@v/list", []byte("v1.0.0\nv1.1.0\n"))
	f.clock.Advance(6 * time.Minute)
	if got := f.anon.mustGet("go-group/" + upEsc + "/@v/list"); string(got.body) != "v1.0.0\nv1.1.0\n" {
		t.Fatalf("refreshed list = %q", got.body)
	}
	up.FailWith(http.StatusBadGateway)
	f.clock.Advance(6 * time.Minute)
	stale := f.anon.mustGet("go-proxy/" + upEsc + "/@v/list")
	if string(stale.body) != "v1.0.0\nv1.1.0\n" {
		t.Fatalf("stale list = %q", stale.body)
	}
	if got := f.anon.mustGet("go-proxy/" + upEsc + "/@v/v1.0.0.zip"); !bytes.Equal(got.body, zip) {
		t.Fatal("cached zip must be served while the upstream is down")
	}
	expectStatus(t, "uncached file with upstream down", f.anon.get("go-proxy/"+upEsc+"/@v/v1.1.0.zip"), http.StatusServiceUnavailable)
	expectStatus(t, "uncached list through group with upstream down", f.anon.get("go-group/github.com/up/other/@v/list"), http.StatusServiceUnavailable)
	up.FailWith(0)
	f.clock.Advance(2 * time.Minute)
	expectStatus(t, "missing upstream module", f.anon.get("go-proxy/github.com/up/missing/@v/list"), http.StatusNotFound)
	expectStatus(t, "missing upstream zip", f.anon.get("go-group/github.com/up/missing/@v/v1.0.0.zip"), http.StatusNotFound)
}

func TestGroupMergesVersionListsAndPicksLatestAcrossMembers(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	up := f.upstream
	f.dev.publish("go-hosted", escMod, mod, "v1.0.0")
	f.dev.publish("go-hosted", escMod, mod, "v1.2.0-beta.1")
	up.Put(escMod+"/@v/list", []byte("v0.9.0\nv1.1.0\n"))
	up.Put(escMod+"/@latest", []byte(`{"Version":"v1.1.0","Time":"2025-01-01T00:00:00Z","Origin":{"VCS":"git"}}`))
	up.Put(escMod+"/@v/v0.9.0.info", []byte(`{"Version":"v0.9.0","Time":"2024-01-01T00:00:00Z"}`))

	if got := f.anon.mustGet("go-group/" + escMod + "/@v/list"); string(got.body) != "v0.9.0\nv1.0.0\nv1.1.0\nv1.2.0-beta.1\n" {
		t.Fatalf("merged list = %q", got.body)
	}
	if got := f.anon.mustGet("go-group/" + escMod + "/@latest"); !strings.Contains(string(got.body), `"Origin"`) {
		t.Fatalf("latest must come from the proxy member: %s", got.body)
	}
	if got := f.anon.mustGet("go-group/" + escMod + "/@v/v0.9.0.info"); !strings.Contains(string(got.body), "2024-01-01") {
		t.Fatalf("upstream-only info = %s", got.body)
	}
	f.dev.publish("go-hosted", escMod, mod, "v1.3.0")
	if got := f.anon.mustGet("go-group/" + escMod + "/@latest"); !strings.Contains(string(got.body), `"Version":"v1.3.0"`) {
		t.Fatalf("latest must come from the hosted member: %s", got.body)
	}
	if status := f.admin.JSON(http.MethodPut, "/api/v1/repositories/go-hosted", map[string]any{"visibility": "private"}, nil); status != http.StatusOK {
		t.Fatalf("make hosted private: %d", status)
	}
	if got := f.anon.mustGet("go-group/" + escMod + "/@v/list"); string(got.body) != "v0.9.0\nv1.1.0\n" {
		t.Fatalf("private member must be invisible to anonymous readers: %q", got.body)
	}
	if got := f.dev.mustGet("go-group/" + escMod + "/@v/list"); !strings.Contains(string(got.body), "v1.3.0") {
		t.Fatalf("token holder must see the private member: %q", got.body)
	}
}

func TestChecksumDatabaseForwarding(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	up := f.upstream
	up.Put("sumdb/latest", []byte("go.sum database tree\n42\n"))
	up.Put("sumdb/lookup/github.com/up/!lib@v1.0.0", []byte("123\ngithub.com/up/Lib v1.0.0 h1:x=\n"))
	up.Put("sumdb/tile/8/0/000", []byte("tile-bytes"))
	for _, repo := range []string{"go-proxy", "go-group"} {
		if got := f.anon.mustGet(repo + "/sumdb/sum.golang.org/supported"); len(got.body) != 0 {
			t.Fatalf("%s supported = %q", repo, got.body)
		}
		if got := f.anon.mustGet(repo + "/sumdb/sum.golang.org/latest"); !strings.Contains(string(got.body), "go.sum database tree") {
			t.Fatalf("%s latest = %q", repo, got.body)
		}
		if got := f.anon.mustGet(repo + "/sumdb/sum.golang.org/lookup/github.com/up/!lib@v1.0.0"); !strings.Contains(string(got.body), "h1:x=") {
			t.Fatalf("%s lookup = %q", repo, got.body)
		}
		if got := f.anon.do(http.MethodHead, repo+"/sumdb/sum.golang.org/tile/8/0/000", nil, nil); got.status != http.StatusOK || len(got.body) != 0 {
			t.Fatalf("%s HEAD tile = %d", repo, got.status)
		}
		expectStatus(t, repo+" unknown lookup", f.anon.get(repo+"/sumdb/sum.golang.org/lookup/github.com/up/none@v1.0.0"), http.StatusNotFound)
		expectStatus(t, repo+" other database", f.anon.get(repo+"/sumdb/sum.example.org/latest"), http.StatusNotFound)
	}
	expectStatus(t, "hosted repositories do not serve the checksum database", f.anon.get("go-hosted/sumdb/sum.golang.org/supported"), http.StatusNotFound)
	if hits := up.Hits("sumdb/latest"); hits != 2 {
		t.Errorf("checksum database requests are forwarded, not cached: %d hits", hits)
	}
	up.FailWith(http.StatusForbidden)
	expectStatus(t, "upstream refuses", f.anon.get("go-proxy/sumdb/sum.golang.org/latest"), http.StatusBadGateway)
	up.FailWith(http.StatusInternalServerError)
	expectStatus(t, "upstream down", f.anon.get("go-proxy/sumdb/sum.golang.org/latest"), http.StatusServiceUnavailable)
	up.FailWith(0)
	if status := f.admin.JSON(http.MethodPut, "/api/v1/repositories/go-proxy", map[string]any{"proxy": map[string]any{"upstream_url": up.URL, "mode": "cache_only"}, "settings": map[string]any{"go": map[string]any{"sumdb_name": "sum.example.org", "sumdb_url": up.URL + "sumdb/"}}}, nil); status != http.StatusOK {
		t.Fatalf("switch proxy to cache-only: %d", status)
	}
	expectStatus(t, "renamed database", f.anon.get("go-group/sumdb/sum.example.org/supported"), http.StatusOK)
	expectStatus(t, "cache-only proxies do not forward", f.anon.get("go-group/sumdb/sum.example.org/latest"), http.StatusNotFound)
}

func TestSameNameShieldIsOptInForGo(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	up := f.upstream
	hostedMod, hostedEsc := "github.com/up/Shared", "github.com/up/!shared"
	up.Put(hostedEsc+"/@v/list", []byte("v0.9.0\n"))
	up.Put(hostedEsc+"/@v/v0.9.0.info", []byte(`{"Version":"v0.9.0","Time":"2025-01-01T00:00:00Z"}`))
	up.Put(hostedEsc+"/@v/v0.9.0.mod", modFor(hostedMod))
	if status := f.admin.JSON(http.MethodPut, "/api/v1/repositories/go-hosted", map[string]any{"upstream_name_check": false}, nil); status != http.StatusOK {
		t.Fatalf("disable name check: %d", status)
	}
	f.dev.publish("go-hosted", hostedEsc, hostedMod, "v1.0.0")
	if list := f.anon.mustGet("go-group/" + hostedEsc + "/@v/list"); string(list.body) != "v0.9.0\nv1.0.0\n" {
		t.Fatalf("merged list = %q", list.body)
	}
	if status := f.admin.JSON(http.MethodPut, "/api/v1/repositories/go-group", map[string]any{"same_name_shield": true}, nil); status != http.StatusOK {
		t.Fatalf("enable shield: %d", status)
	}
	if list := f.anon.mustGet("go-group/" + hostedEsc + "/@v/list"); string(list.body) != "v1.0.0\n" {
		t.Fatalf("shielded list = %q", list.body)
	}
	expectStatus(t, "shielded upstream mod", f.anon.get("go-group/"+hostedEsc+"/@v/v0.9.0.mod"), http.StatusNotFound)
	if got := f.anon.mustGet("go-proxy/" + hostedEsc + "/@v/v0.9.0.mod"); !bytes.Equal(got.body, modFor(hostedMod)) {
		t.Fatalf("proxy itself = %q", got.body)
	}
}
