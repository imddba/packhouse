//go:build integration

package npm_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func (f *fixture) upstreamPackage(name string, versions ...string) map[string][]byte {
	f.t.Helper()
	tgz := map[string][]byte{}
	for _, v := range versions {
		tgz[v] = tarball(f.t, name, v, map[string]any{"upstream": true})
		f.upstream.Put(tarballPath(name, v), tgz[v])
	}
	f.upstream.Put(name, upstreamDocument(f.t, registry, name, tgz, map[string]string{"latest": versions[len(versions)-1]}))
	return tgz
}

func TestSameNameShield(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.upstreamPackage("@corp/ui", "1.0.0", "2.0.0")
	if doc := f.anon.document("npm-group", "@corp/ui"); len(doc.Versions) != 2 {
		t.Fatalf("upstream package through the group = %+v", doc.Versions)
	}
	f.configure("npm-hosted", map[string]any{"upstream_name_check": false})
	f.dev.publish("npm-hosted", "@corp/ui", "1.5.0", nil, "internal")
	var repo struct {
		Shield *bool `json:"same_name_shield"`
	}
	if status := f.admin.JSON(http.MethodGet, "/api/v1/repositories/npm-group", nil, &repo); status != http.StatusOK || repo.Shield == nil || !*repo.Shield {
		t.Fatalf("npm groups shield by default: %d %+v", status, repo)
	}
	doc := f.anon.document("npm-group", "@corp/ui")
	if len(doc.Versions) != 1 || doc.Tags["latest"] != "1.5.0" || doc.Tags["internal"] != "1.5.0" {
		t.Fatalf("shielded document = %+v", doc)
	}
	expectStatus(t, "shielded upstream tarball", f.anon.get("npm-group/"+tarballPath("@corp/ui", "2.0.0")), http.StatusNotFound)
	if doc := f.anon.document("npm-proxy", "@corp/ui"); len(doc.Versions) != 2 {
		t.Fatalf("the proxy itself is not shielded: %+v", doc.Versions)
	}

	f.configure("npm-group", map[string]any{"same_name_shield_exceptions": []string{"@corp/*"}})
	doc = f.anon.document("npm-group", "@corp/ui")
	if len(doc.Versions) != 3 || doc.Tags["latest"] != "1.5.0" {
		t.Fatalf("document with a shield exception = %+v", doc)
	}
	if got := f.anon.mustGet("npm-group/" + tarballPath("@corp/ui", "2.0.0")); len(got.body) == 0 {
		t.Fatal("upstream tarball with a shield exception")
	}
	f.configure("npm-group", map[string]any{"same_name_shield_exceptions": []string{}, "same_name_shield": false})
	if doc := f.anon.document("npm-group", "@corp/ui"); len(doc.Versions) != 3 {
		t.Fatalf("document with the shield off = %+v", doc.Versions)
	}
	f.configure("npm-group", map[string]any{"same_name_shield": true})
	if doc := f.anon.document("npm-group", "@corp/ui"); len(doc.Versions) != 1 {
		t.Fatalf("document with the shield on again = %+v", doc.Versions)
	}
	expectStatus(t, "unpublish the shadow", f.dev.do(http.MethodDelete, "npm-hosted/"+escape("@corp/ui")+"/-rev/1-x", nil, nil), http.StatusOK)
	if doc := f.anon.document("npm-group", "@corp/ui"); len(doc.Versions) != 2 || doc.Tags["latest"] != "2.0.0" {
		t.Fatalf("document after the hosted versions are gone = %+v", doc)
	}
}

func TestGroupMergesMembers(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.configure("npm-group", map[string]any{"same_name_shield": false})
	f.configure("npm-hosted", map[string]any{"upstream_name_check": false})
	up := f.upstreamPackage("merged", "1.0.0", "3.0.0")
	hosted := f.dev.publish("npm-hosted", "merged", "1.0.0", nil)
	f.dev.publish("npm-hosted", "merged", "2.0.0", nil)
	doc := f.anon.document("npm-group", "merged")
	if len(doc.Versions) != 3 || doc.Tags["latest"] != "2.0.0" || doc.Time["created"] != "2020-01-01T00:00:00.000Z" {
		t.Fatalf("merged document = %+v", doc)
	}
	if doc.Versions["1.0.0"].Dist.Integrity != integrity(hosted) {
		t.Fatal("the hosted member wins for versions both members have")
	}
	if got := f.anon.mustGet("npm-group/" + tarballPath("merged", "3.0.0")); !bytes.Equal(got.body, up["3.0.0"]) {
		t.Fatal("upstream-only tarball through the group")
	}
	if got := f.anon.mustGet("npm-group/" + tarballPath("merged", "1.0.0")); !bytes.Equal(got.body, hosted) {
		t.Fatal("hosted tarball through the group")
	}
	write := f.dev.document("npm-group", "merged?write=true")
	if len(write.Versions) != 2 {
		t.Fatalf("write document lists only the write member: %+v", write.Versions)
	}
	f.configure("npm-group", map[string]any{"write_member": ""})
	expectStatus(t, "publish to a group without write member", f.dev.put("npm-group/merged", publishBody(t, "merged", "4.0.0", tarball(t, "merged", "4.0.0", nil), nil)), http.StatusMethodNotAllowed)
	expectStatus(t, "write document without write member", f.dev.get("npm-group/merged?write=true"), http.StatusMethodNotAllowed)
	expectStatus(t, "portal upload to a group without write member", portalUpload(t, f, "npm-group", tarball(t, "merged", "4.0.0", nil), ""), http.StatusMethodNotAllowed)
}

func TestNamespaceRules(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.upstreamPackage("@internal/secret", "1.0.0")
	f.upstreamPackage("left-pad", "1.3.0")
	f.registerNamespace("@Internal")
	expectStatus(t, "internal namespace through proxy", f.anon.get("npm-proxy/"+escape("@internal/secret")), http.StatusNotFound)
	expectStatus(t, "internal namespace tarball", f.anon.get("npm-proxy/"+tarballPath("@internal/secret", "1.0.0")), http.StatusNotFound)
	expectStatus(t, "internal namespace through group", f.anon.get("npm-group/"+escape("@internal/secret")), http.StatusNotFound)
	if hits := f.upstream.Hits("@internal/secret") + f.upstream.Hits(tarballPath("@internal/secret", "1.0.0")); hits != 0 {
		t.Fatalf("upstream asked for an internal package %d times", hits)
	}
	r := f.dev.put("npm-group/left-pad", publishBody(t, "left-pad", "9.0.0", tarball(t, "left-pad", "9.0.0", nil), nil))
	if r.status != http.StatusConflict || !strings.Contains(string(r.body), "namespace") {
		t.Fatalf("publishing a name that exists upstream = %d %s", r.status, r.body)
	}
	f.dev.publish("npm-group", "@internal/secret", "2.0.0", nil)
	f.dev.publish("npm-group", "fresh-name", "1.0.0", nil)
	if doc := f.anon.document("npm-group", "@internal/secret"); len(doc.Versions) != 1 {
		t.Fatalf("internal package = %+v", doc.Versions)
	}
}

func mergedRetryBody(t *testing.T, name, version string, existing ...string) []byte {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(publishBody(t, name, version, tarball(t, name, version, nil), nil), &doc); err != nil {
		t.Fatal(err)
	}
	versions := doc["versions"].(map[string]any)
	tags := doc["dist-tags"].(map[string]any)
	for _, v := range existing {
		versions[v] = manifest(name, v, nil)
		tags["old-"+v] = v
	}
	doc["_rev"] = "7-merged"
	return mustJSON(t, doc)
}

func TestNpm9MergedRetryGetsTheOriginalConflict(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d := f.dev
	d.publish("npm-hosted", lib, "1.0.0", nil)
	d.publish("npm-hosted", lib, "1.1.0", nil)
	expectStatus(t, "unpublish 1.1.0", d.do(http.MethodDelete, "npm-hosted/"+tarballPath(lib, "1.1.0")+"/-rev/2-x", nil, nil), http.StatusOK)
	r := d.put("npm-group/"+escape(lib), mergedRetryBody(t, lib, "1.1.0", "1.0.0"))
	if r.status != http.StatusConflict || !strings.Contains(string(r.body), "never reuses a version number") {
		t.Fatalf("merged retry of a reused version = %d %s", r.status, r.body)
	}
	expectStatus(t, "merged retry of a new version", d.put("npm-group/"+escape(lib), mergedRetryBody(t, lib, "1.2.0", "1.0.0")), http.StatusCreated)
	doc := f.anon.document("npm-hosted", lib)
	if doc.Versions["1.2.0"].Version != "1.2.0" || doc.Tags["latest"] != "1.2.0" || doc.Tags["old-1.0.0"] != "" {
		t.Fatalf("document after merged publish = %+v %v", doc.Versions, doc.Tags)
	}
	expectStatus(t, "merged document with an unknown version", d.put("npm-hosted/"+escape(lib), mergedRetryBody(t, lib, "1.3.0", "0.9.0")), http.StatusBadRequest)
	expectStatus(t, "merged document of a new package", d.put("npm-hosted/"+escape("@team/fresh"), mergedRetryBody(t, "@team/fresh", "1.0.0", "0.1.0")), http.StatusBadRequest)

	f.upstreamPackage("left-pad", "1.3.0")
	for _, repo := range []string{"npm-group", "npm-hosted"} {
		r = d.get(repo + "/left-pad?write=true")
		if r.status != http.StatusConflict || !strings.Contains(string(r.body), "register an internal namespace") {
			t.Fatalf("%s write document of a name that exists upstream = %d %s", repo, r.status, r.body)
		}
	}
	expectStatus(t, "plain document of a name that exists only upstream", f.anon.get("npm-hosted/left-pad"), http.StatusNotFound)
	expectStatus(t, "write document of a new name", d.get("npm-group/brand-new?write=true"), http.StatusNotFound)
	expectStatus(t, "write document of an existing package", d.get("npm-group/"+escape(lib)+"?write=true"), http.StatusOK)
}
