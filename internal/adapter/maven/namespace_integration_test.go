//go:build integration

package maven_test

import (
	"net/http"
	"strings"
	"testing"

	"example.com/packhouse/internal/testkit/apptest"
)

const nsPassword = "namespace-user-password"

func (f *fixture) registerNamespace(prefix, owner string) {
	f.deployer.t.Helper()
	body := map[string]string{"format": "maven", "prefix": prefix, "owner_group": owner}
	if status := f.admin.JSON(http.MethodPost, "/api/v1/namespaces", body, nil); status != http.StatusCreated {
		f.deployer.t.Fatalf("register namespace %s: status %d", prefix, status)
	}
}

func (f *fixture) userToken(name string, groups []string, ownerGroup string) string {
	t := f.deployer.t
	t.Helper()
	body := map[string]any{"username": name, "password": nsPassword, "groups": groups}
	if status := f.admin.JSON(http.MethodPost, "/api/v1/users", body, nil); status != http.StatusCreated {
		t.Fatalf("create user %s: status %d", name, status)
	}
	c := f.env.Client(t)
	if status := c.JSON(http.MethodPost, "/api/v1/session", map[string]string{"username": name, "password": nsPassword}, nil); status != http.StatusOK {
		t.Fatalf("login %s: status %d", name, status)
	}
	if status := c.JSON(http.MethodPut, "/api/v1/session/password", map[string]string{"current_password": nsPassword, "new_password": nsPassword + "x"}, nil); status != http.StatusNoContent {
		t.Fatalf("change password %s: status %d", name, status)
	}
	var out struct {
		Secret string `json:"secret"`
	}
	in := map[string]any{"name": name, "scopes": []string{"read", "write"}}
	if ownerGroup != "" {
		in["owner_group"] = ownerGroup
	}
	if status := c.JSON(http.MethodPost, "/api/v1/tokens", in, &out); status != http.StatusCreated {
		t.Fatalf("create token for %s: status %d", name, status)
	}
	return out.Secret
}

func TestPublishingNameThatExistsUpstreamIsRejected(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.upstream.Put("org/example/taken/maven-metadata.xml", clientMetadata("org.example", "taken", "3.0"))
	takenJar := "maven-releases/org/example/taken/0.1/taken-0.1.jar"
	r := f.deployer.do(http.MethodPut, takenJar, []byte("x"), nil)
	expectStatus(t, "publish taken name", r.status, http.StatusConflict)
	apptest.Contains(t, r.body, "register an internal namespace")
	expectStatus(t, "publish taken name through group", f.deployer.put("maven-public/org/example/taken/0.1/taken-0.1.jar", []byte("x")), http.StatusConflict)
	if hits := f.upstream.Hits("org/example/taken/maven-metadata.xml"); hits != 2 {
		t.Errorf("upstream probe hits = %d, want 2", hits)
	}

	f.deployer.deployFile("maven-releases/org/example/fresh/1.0/fresh-1.0.jar", []byte("fresh"))
	f.upstream.Put("org/example/fresh/maven-metadata.xml", clientMetadata("org.example", "fresh", "9.9"))
	f.deployer.mustPut("maven-releases/org/example/fresh/1.0/fresh-1.0.pom", pomFor("org.example", "fresh", "1.0"))
	f.deployer.mustPut("maven-releases/org/example/fresh/1.1/fresh-1.1.jar", []byte("existing package"))

	f.registerNamespace("org.example.taken", "pkg-admins")
	f.deployer.mustPut(takenJar, []byte("internal"))
	if got := string(f.anon.mustGet("maven-public/org/example/taken/0.1/taken-0.1.jar").body); got != "internal" {
		t.Errorf("namespaced artifact via group = %q", got)
	}

	f.upstream.Put("org/example/other/maven-metadata.xml", clientMetadata("org.example", "other", "1.0"))
	if status := f.admin.JSON(http.MethodPut, "/api/v1/repositories/maven-snapshots", map[string]any{"upstream_name_check": false}, nil); status != http.StatusOK {
		t.Fatalf("disable name check: status %d", status)
	}
	f.deployer.mustPut("maven-snapshots/org/example/other/1.0-SNAPSHOT/other-1.0-SNAPSHOT.jar", []byte("snap"))

	f.upstream.FailWith(http.StatusInternalServerError)
	r = f.deployer.do(http.MethodPut, "maven-releases/org/example/unknown/1.0/unknown-1.0.jar", []byte("x"), nil)
	expectStatus(t, "publish while upstream is down", r.status, http.StatusServiceUnavailable)
	f.deployer.mustPut("maven-releases/org/example/fresh/1.2/fresh-1.2.jar", []byte("known package needs no probe"))
}

func TestInternalNamespaceIsNeverFetchedUpstream(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	meta := "com/internal/lib/maven-metadata.xml"
	jar := "com/internal/lib/1.0/lib-1.0.jar"
	f.upstream.Put(meta, clientMetadata("com.internal", "lib", "6.6.6"))
	f.upstream.PutWithSHA1(jar, []byte("malicious"))
	f.upstream.PutWithSHA1("com/internalx/lib/1.0/lib-1.0.jar", []byte("public"))
	f.registerNamespace("com.internal", "pkg-admins")

	expectStatus(t, "proxy metadata", f.anon.get("maven-central/"+meta).status, http.StatusNotFound)
	expectStatus(t, "proxy jar", f.anon.get("maven-central/"+jar).status, http.StatusNotFound)
	expectStatus(t, "group jar before publish", f.anon.get("maven-public/"+jar).status, http.StatusNotFound)
	f.deployer.deployFile("maven-releases/"+jar, []byte("internal"))
	if got := string(f.anon.mustGet("maven-public/" + jar).body); got != "internal" {
		t.Errorf("group jar = %q", got)
	}
	merged := f.anon.mustGet("maven-public/" + meta)
	if strings.Contains(string(merged.body), "6.6.6") {
		t.Errorf("upstream version leaked into merged metadata:\n%s", merged.body)
	}
	if hits := f.upstream.Hits(meta) + f.upstream.Hits(jar) + f.upstream.Hits(jar+".sha1"); hits != 0 {
		t.Errorf("upstream contacted %d times for an internal namespace", hits)
	}
	if got := string(f.anon.mustGet("maven-central/com/internalx/lib/1.0/lib-1.0.jar").body); got != "public" {
		t.Errorf("sibling prefix = %q", got)
	}
}

func TestNamespaceOwnershipControlsWrites(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	grant := map[string]any{"subject_type": "group", "subject": "team-a", "repository": "maven-releases", "action": "write"}
	if status := f.admin.JSON(http.MethodPost, "/api/v1/grants", grant, nil); status != http.StatusCreated {
		t.Fatalf("create grant: status %d", status)
	}
	f.registerNamespace("com.owned", "team-b")
	f.registerNamespace("com.owned.shared", "team-a")
	alice := f.as(f.userToken("alice", []string{"team-a"}, ""))
	bob := f.as(f.userToken("bob", []string{"team-b"}, ""))
	teamB := f.as(f.userToken("carol", []string{"team-b"}, "team-b"))

	expectStatus(t, "granted non-owner in namespace", alice.put("maven-releases/com/owned/x/1.0/x-1.0.jar", []byte("x")), http.StatusForbidden)
	alice.mustPut("maven-releases/org/free/x/1.0/x-1.0.jar", []byte("x"))
	alice.mustPut("maven-releases/com/owned/shared/x/1.0/x-1.0.jar", []byte("x"))
	bob.mustPut("maven-releases/com/owned/x/1.0/x-1.0.jar", []byte("x"))
	teamB.mustPut("maven-releases/com/owned/y/1.0/y-1.0.jar", []byte("y"))
	expectStatus(t, "owner outside namespace without grant", bob.put("maven-releases/org/free/y/1.0/y-1.0.jar", []byte("y")), http.StatusForbidden)
	expectStatus(t, "parent owner inside a nested namespace", bob.put("maven-releases/com/owned/shared/z/1.0/z-1.0.jar", []byte("z")), http.StatusForbidden)
	expectStatus(t, "owner delete is unchanged", bob.del("maven-releases/com/owned/x/1.0/x-1.0.jar"), http.StatusForbidden)
	f.deployer.mustPut("maven-releases/com/owned/admin/1.0/admin-1.0.jar", []byte("admin"))

	var repo struct {
		CanWrite bool `json:"can_write"`
	}
	c := f.env.Client(t)
	if status := c.JSON(http.MethodPost, "/api/v1/session", map[string]string{"username": "bob", "password": nsPassword + "x"}, nil); status != http.StatusOK {
		t.Fatalf("login bob: status %d", status)
	}
	if status := c.JSON(http.MethodGet, "/api/v1/repositories/maven-releases", nil, &repo); status != http.StatusOK || !repo.CanWrite {
		t.Errorf("namespace owner can_write = %v (status %d)", repo.CanWrite, status)
	}
}
