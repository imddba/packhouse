//go:build integration

package gomod_test

import (
	"net/http"
	"testing"

	"example.com/packhouse/internal/testkit/apptest"
)

func (f *fixture) registerNamespace(prefix string) {
	f.dev.t.Helper()
	body := map[string]string{"format": "go", "prefix": prefix, "owner_group": "pkg-admins"}
	if status := f.admin.JSON(http.MethodPost, "/api/v1/namespaces", body, nil); status != http.StatusCreated {
		f.dev.t.Fatalf("register namespace %s: status %d", prefix, status)
	}
}

func TestPublishingModuleThatExistsUpstreamIsRejected(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.upstream.Put("github.com/taken/!mod/@v/list", []byte("v1.0.0\n"))
	r := f.dev.put("go-hosted/github.com/taken/!mod/@v/v0.1.0.mod", modFor("github.com/taken/Mod"))
	expectStatus(t, "publish taken module", r, http.StatusConflict)
	apptest.Contains(t, r.body, "register an internal namespace")
	zip := zipFor(t, "github.com/taken/Mod", "v0.1.0", true)
	expectStatus(t, "publish taken module zip", f.dev.put("go-hosted/github.com/taken/!mod/@v/v0.1.0.zip", zip), http.StatusConflict)

	f.registerNamespace("github.com/taken/")
	f.dev.publish("go-hosted", "github.com/taken/!mod", "github.com/taken/Mod", "v0.1.0")
	expectStatus(t, "internal module is not fetched upstream", f.anon.get("go-proxy/github.com/taken/!mod/@v/list"), http.StatusNotFound)
}

func TestPublishingWithUnreachableUpstreamIsUnavailable(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.upstream.FailWith(http.StatusBadGateway)
	expectStatus(t, "publish while upstream fails", f.dev.put("go-hosted/github.com/new/!mod/@v/v0.1.0.mod", modFor("github.com/new/Mod")), http.StatusServiceUnavailable)
}

func TestChecksumLookupsForInternalModulesAreRefused(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.upstream.Put("sumdb/lookup/git.example.com/team/!greeter@v1.0.0", []byte("1\ngit.example.com/team/Greeter v1.0.0 h1:x=\n"))
	expectStatus(t, "lookup before registration", f.anon.get("go-group/sumdb/sum.golang.org/lookup/git.example.com/team/!greeter@v1.0.0"), http.StatusOK)
	f.registerNamespace("git.example.com/")
	r := f.anon.get("go-group/sumdb/sum.golang.org/lookup/git.example.com/team/!greeter@v1.0.0")
	expectStatus(t, "lookup of internal module", r, http.StatusForbidden)
	apptest.Contains(t, r.body, "GONOSUMDB")
}
