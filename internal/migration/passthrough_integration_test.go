//go:build integration

package migration_test

import (
	"bytes"
	"crypto/rand"
	"net/http"
	"strings"
	"testing"

	"example.com/packhouse/internal/testkit"
	"example.com/packhouse/internal/testkit/apptest"
)

var libC = mavenArtifact{"com.acme", "extra", "3.0"}

type nexusSource struct {
	URL         string `json:"url"`
	Repository  string `json:"repository"`
	Username    string `json:"username"`
	Password    string `json:"password"`
	HasPassword bool   `json:"has_password"`
}

type repoView struct {
	Name           string       `json:"name"`
	MigrationState string       `json:"migration_state"`
	Nexus          *nexusSource `json:"nexus"`
}

func (e *env) setState(repo, state string, nexus map[string]any) (int, repoView) {
	e.t.Helper()
	body := map[string]any{"state": state}
	if nexus != nil {
		body["nexus"] = nexus
	}
	var out repoView
	status := e.admin.JSON(http.MethodPut, "/api/v1/repositories/"+repo+"/migration", body, &out)
	return status, out
}

func (e *env) mustState(repo, state string, nexus map[string]any) repoView {
	e.t.Helper()
	status, out := e.setState(repo, state, nexus)
	if status != http.StatusOK {
		e.t.Fatalf("set %s to %s: %d", repo, state, status)
	}
	return out
}

func (e *env) source(repo string) map[string]any {
	return map[string]any{"url": e.nexus.URL, "repository": repo, "username": nexusUser, "password": nexusPass}
}

func (e *env) nexusCalls(method, prefix string) []testkit.NexusRequest {
	var out []testkit.NexusRequest
	for _, r := range e.nexus.Requests() {
		if r.Method == method && strings.HasPrefix(r.Path, prefix) {
			out = append(out, r)
		}
	}
	return out
}

func basic(user, pass string) http.Header {
	r, _ := http.NewRequest(http.MethodGet, "http://x", nil)
	r.SetBasicAuth(user, pass)
	return http.Header{"Authorization": {r.Header.Get("Authorization")}}
}

func TestPassthroughForwardsReadsAndWritesToNexus(t *testing.T) {
	e := newEnv(t)
	e.nexus.AddRepository(testkit.NexusRepo{Name: "nx-rel", Format: "maven2", Type: "hosted"})
	big := make([]byte, 3<<20)
	if _, err := rand.Read(big); err != nil {
		t.Fatal(err)
	}
	e.nexus.Put("nx-rel", libA.path("jar"), big, testkit.Epoch)
	e.nexus.Put("nx-rel", libA.path("jar")+".sha1", []byte(sha1Hex(big)), testkit.Epoch)

	view := e.mustState("maven-releases", "passthrough", e.source("nx-rel"))
	if view.MigrationState != "passthrough" || view.Nexus == nil || !view.Nexus.HasPassword || view.Nexus.Password != "" || view.Nexus.Repository != "nx-rel" {
		t.Fatalf("repository view = %+v %+v", view, view.Nexus)
	}
	anon := e.Client(t)
	anon.Portal = false
	jar := "/repository/maven-releases/" + libA.path("jar")
	e.nexus.ResetRequests()
	status, body, header := anon.Do(http.MethodGet, jar, nil, nil)
	if status != http.StatusOK || !bytes.Equal(body, big) || header.Get("Etag") == "" {
		t.Fatalf("passthrough GET = %d (%d bytes)", status, len(body))
	}
	calls := e.nexusCalls(http.MethodGet, "/repository/nx-rel/")
	if len(calls) != 1 || calls[0].Authorization != basic(nexusUser, nexusPass).Get("Authorization") {
		t.Fatalf("nexus calls = %+v", calls)
	}
	if status, body, _ := anon.Do(http.MethodGet, jar+".sha1", nil, nil); status != http.StatusOK || string(body) != sha1Hex(big) {
		t.Fatalf("sha1 = %d %s", status, body)
	}
	e.nexus.ResetRequests()
	for _, p := range []string{"/repository/maven-releases/org/..;/..;/service/rest/v1/status", "/repository/maven-releases/org/%3B/x.jar"} {
		if status, _, _ := anon.Do(http.MethodGet, p, nil, nil); status != http.StatusBadRequest {
			t.Errorf("passthrough of %s = %d, want 400", p, status)
		}
	}
	if calls := e.nexusCalls(http.MethodGet, "/"); len(calls) != 0 {
		t.Errorf("paths with parameters reached Nexus: %+v", calls)
	}
	if status, body, header := anon.Do(http.MethodHead, jar, nil, nil); status != http.StatusOK || len(body) != 0 || header.Get("Content-Length") != "3145728" {
		t.Fatalf("HEAD = %d %v", status, header)
	}
	status, body, header = anon.Do(http.MethodGet, jar, nil, http.Header{"Range": {"bytes=10-19"}})
	if status != http.StatusPartialContent || !bytes.Equal(body, big[10:20]) || header.Get("Content-Range") != "bytes 10-19/3145728" {
		t.Fatalf("range = %d %v", status, header)
	}
	if status, _, _ := anon.Do(http.MethodGet, "/repository/maven-releases/"+libB.path("jar"), nil, nil); status != http.StatusNotFound {
		t.Fatalf("missing = %d", status)
	}

	pom := libB.pom()
	pomPath := "/repository/maven-releases/" + libB.path("pom")
	e.nexus.ResetRequests()
	if status, _, _ := anon.Do(http.MethodPut, pomPath, pom, basic(nexusUser, nexusPass)); status != http.StatusCreated {
		t.Fatalf("forwarded PUT = %d", status)
	}
	if got, ok := e.nexus.File("nx-rel", libB.path("pom")); !ok || !bytes.Equal(got, pom) {
		t.Fatal("PUT body did not reach Nexus")
	}
	puts := e.nexusCalls(http.MethodPut, "/repository/nx-rel/")
	if len(puts) != 1 || puts[0].Authorization != basic(nexusUser, nexusPass).Get("Authorization") {
		t.Fatalf("PUT calls = %+v", puts)
	}
	status, _, header = anon.Do(http.MethodPut, pomPath, pom, nil)
	if status != http.StatusUnauthorized || !strings.Contains(header.Get("Www-Authenticate"), "Nexus") {
		t.Fatalf("anonymous PUT = %d %v", status, header)
	}
	secret := e.admin.CreateToken("deploy", []string{"read", "write"}, nil)
	e.nexus.ResetRequests()
	if status, _, _ := anon.Do(http.MethodPut, pomPath, pom, basic("admin", secret)); status != http.StatusUnauthorized {
		t.Fatalf("PUT with a Packhouse token = %d", status)
	}
	if puts := e.nexusCalls(http.MethodPut, "/repository/nx-rel/"); len(puts) != 1 || puts[0].Authorization != "" {
		t.Fatalf("Packhouse token forwarded: %+v", puts)
	}
	if status, _, _ := anon.Do(http.MethodPut, pomPath, pom, http.Header{"Authorization": {"Bearer " + secret}}); status != http.StatusUnauthorized {
		t.Fatalf("PUT with a Packhouse bearer token = %d", status)
	}

	e.nexus.RespondWith("nx-rel", libB.path("jar"), http.StatusInternalServerError)
	if status, _, _ := anon.Do(http.MethodGet, "/repository/maven-releases/"+libB.path("jar"), nil, nil); status != http.StatusInternalServerError {
		t.Fatalf("nexus 500 = %d", status)
	}

	if status, body, _ := anon.Do(http.MethodGet, "/repository/maven-public/"+libA.path("jar"), nil, nil); status != http.StatusOK || !bytes.Equal(body, big) {
		t.Fatalf("group through passthrough member = %d", status)
	}
	if status := e.admin.Put("/repository/maven-public/"+libC.path("pom"), libC.pom()); status != http.StatusConflict {
		t.Fatalf("group write to a passthrough member = %d", status)
	}

	if status, metrics := e.get("/metrics"); status != http.StatusOK ||
		!strings.Contains(metrics, `pkg_nexus_requests_total{mode="passthrough",repo="maven-releases",result="forwarded"}`) ||
		!strings.Contains(metrics, `pkg_nexus_requests_total{mode="passthrough",repo="maven-releases",result="not_found"}`) ||
		!strings.Contains(metrics, `pkg_nexus_requests_total{mode="passthrough",repo="maven-releases",result="error"}`) {
		t.Fatalf("metrics = %d", status)
	}
}

func TestPassthroughPrivateRepositoriesAndUnreachableNexus(t *testing.T) {
	e := newEnv(t)
	e.nexus.AddRepository(testkit.NexusRepo{Name: "nx-rel", Format: "maven2", Type: "hosted"})
	e.nexus.Put("nx-rel", libA.path("jar"), libA.jar(), testkit.Epoch)
	e.nexus.RequireAuth(nexusUser, nexusPass, false)
	e.mustState("maven-releases", "passthrough", e.source("nx-rel"))
	anon := e.Client(t)
	anon.Portal = false
	jar := "/repository/maven-releases/" + libA.path("jar")
	if status, _, _ := anon.Do(http.MethodGet, jar, nil, nil); status != http.StatusOK {
		t.Fatalf("public repository uses the configured reader = %d", status)
	}
	if status := e.admin.JSON(http.MethodPut, "/api/v1/repositories/maven-releases", map[string]any{"visibility": "private"}, nil); status != http.StatusOK {
		t.Fatalf("make private: %d", status)
	}
	e.App.Repos.Invalidate()
	if status, _, _ := anon.Do(http.MethodGet, jar, nil, nil); status != http.StatusUnauthorized {
		t.Fatalf("private repository without client credentials = %d", status)
	}
	if status, body, _ := anon.Do(http.MethodGet, jar, nil, basic(nexusUser, nexusPass)); status != http.StatusOK || !bytes.Equal(body, libA.jar()) {
		t.Fatalf("private repository with Nexus credentials = %d", status)
	}

	e.mustState("maven-snapshots", "passthrough", map[string]any{"url": "http://127.0.0.1:1", "repository": "gone"})
	if status, _, _ := anon.Do(http.MethodGet, "/repository/maven-snapshots/com/acme/x/1.0-SNAPSHOT/maven-metadata.xml", nil, nil); status != http.StatusServiceUnavailable {
		t.Fatalf("unreachable Nexus = %d", status)
	}
	if status, _ := anon.Get("/repository/maven-public/" + libB.path("jar")); status == http.StatusOK {
		t.Fatalf("group with unreachable member = %d", status)
	}
}

func TestDualReadPrefersLocalAndFallsBackToNexus(t *testing.T) {
	e := newEnv(t)
	e.nexus.AddRepository(testkit.NexusRepo{Name: "nx-rel", Format: "maven2", Type: "hosted"})
	e.putMaven("nx-rel", tool, testkit.Epoch)
	e.nexus.Put("nx-rel", libB.path("jar"), []byte("stale nexus copy"), testkit.Epoch)
	if status := e.admin.Put("/repository/maven-releases/"+libB.path("jar"), libB.jar()); status != http.StatusCreated {
		t.Fatalf("local upload: %d", status)
	}
	if status := e.admin.Put("/repository/maven-releases/"+libB.path("pom"), libB.pom()); status != http.StatusCreated {
		t.Fatalf("local upload: %d", status)
	}

	e.mustState("maven-releases", "dual_read", e.source("nx-rel"))
	anon := e.Client(t)
	anon.Portal = false
	base := "/repository/maven-releases/"
	e.nexus.ResetRequests()
	if status, body := anon.Get(base + libB.path("jar")); status != http.StatusOK || !bytes.Equal(body, libB.jar()) {
		t.Fatalf("local hit = %d %s", status, body)
	}
	if calls := e.nexusCalls(http.MethodGet, "/repository/"); len(calls) != 0 {
		t.Fatalf("local hit asked Nexus: %+v", calls)
	}
	if status, body := anon.Get(base + tool.path("jar")); status != http.StatusOK || !bytes.Equal(body, tool.jar()) {
		t.Fatalf("fallback jar = %d %s", status, body)
	}
	if status, body := anon.Get(base + tool.path("jar") + ".sha1"); status != http.StatusOK || string(body) != sha1Hex(tool.jar()) {
		t.Fatalf("fallback sha1 = %d %s", status, body)
	}
	if status, body := anon.Get(base + tool.dir() + "/maven-metadata.xml"); status != http.StatusOK || !strings.Contains(string(body), "<version>"+tool.Version+"</version>") {
		t.Fatalf("fallback metadata = %d %s", status, body)
	}
	if status, body := anon.Get(base + libB.dir() + "/maven-metadata.xml"); status != http.StatusOK || !strings.Contains(string(body), libB.Version) {
		t.Fatalf("local metadata = %d %s", status, body)
	}
	resp := anon.Request(http.MethodGet, base+tool.path("jar"), nil, http.Header{"Range": {"bytes=4-8"}})
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("fallback range = %d", resp.StatusCode)
	}
	if status, _ := anon.Get(base + libC.path("jar")); status != http.StatusNotFound {
		t.Fatalf("missing everywhere = %d", status)
	}
	if status, _ := anon.Get(base + libC.path("jar") + ".sha1"); status != http.StatusNotFound {
		t.Fatalf("missing checksum = %d", status)
	}

	e.nexus.ResetRequests()
	if status := e.admin.Put(base+libC.path("pom"), libC.pom()); status != http.StatusCreated {
		t.Fatalf("dual read write = %d", status)
	}
	if puts := e.nexusCalls(http.MethodPut, "/repository/"); len(puts) != 0 {
		t.Fatalf("write reached Nexus: %+v", puts)
	}
	if status, body := anon.Get(base + libC.path("pom")); status != http.StatusOK || !bytes.Equal(body, libC.pom()) {
		t.Fatalf("local write read back = %d", status)
	}
	if status, body := anon.Get("/repository/maven-public/" + tool.path("jar")); status != http.StatusOK || !bytes.Equal(body, tool.jar()) {
		t.Fatalf("group fallback = %d", status)
	}
	if status, body := anon.Get("/repository/maven-public/" + tool.dir() + "/maven-metadata.xml"); status != http.StatusOK || !strings.Contains(string(body), tool.Version) {
		t.Fatalf("group metadata = %d %s", status, body)
	}

	e.mustState("maven-releases", "passthrough", nil)
	if status, body := anon.Get(base + libB.path("jar")); status != http.StatusOK || string(body) != "stale nexus copy" {
		t.Fatalf("rollback to passthrough = %d %s", status, body)
	}
	view := e.mustState("maven-releases", "local", nil)
	if view.Nexus == nil || view.Nexus.URL != e.nexus.URL {
		t.Fatalf("source should be kept for a later rollback: %+v", view.Nexus)
	}
	if status, _ := anon.Get(base + tool.path("jar")); status != http.StatusNotFound {
		t.Fatalf("local only = %d", status)
	}
	if status, body := anon.Get(base + libB.path("jar")); status != http.StatusOK || !bytes.Equal(body, libB.jar()) {
		t.Fatalf("local only hit = %d", status)
	}
	if status, metrics := e.get("/metrics"); status != http.StatusOK ||
		!strings.Contains(metrics, `pkg_nexus_requests_total{mode="dual_read",repo="maven-releases",result="forwarded"}`) ||
		!strings.Contains(metrics, `pkg_nexus_requests_total{mode="dual_read",repo="maven-releases",result="not_found"}`) {
		t.Fatalf("metrics = %d", status)
	}
}

func TestGoModulesThroughDualReadAndPassthrough(t *testing.T) {
	e := newEnv(t)
	e.nexus.AddRepository(testkit.NexusRepo{Name: "nx-go", Format: "go", Type: "hosted"})
	mod := "example.com/nexus/lib/@v/"
	e.nexus.Put("nx-go", mod+"list", []byte("v1.0.0\nv1.1.0\n"), testkit.Epoch)
	e.nexus.Put("nx-go", mod+"v1.1.0.info", []byte(`{"Version":"v1.1.0","Time":"2026-01-01T00:00:00Z"}`), testkit.Epoch)
	e.nexus.Put("nx-go", mod+"v1.1.0.mod", []byte("module example.com/nexus/lib\n"), testkit.Epoch)
	e.nexus.Put("nx-go", mod+"v1.1.0.zip", []byte("zip bytes"), testkit.Epoch)
	e.nexus.Put("nx-go", "example.com/nexus/lib/@latest", []byte(`{"Version":"v1.1.0"}`), testkit.Epoch)
	anon := e.Client(t)
	anon.Portal = false
	check := func(repo string) {
		t.Helper()
		for p, want := range map[string]string{
			mod + "list":                    "v1.1.0",
			mod + "v1.1.0.info":             `"v1.1.0"`,
			mod + "v1.1.0.mod":              "module example.com/nexus/lib",
			mod + "v1.1.0.zip":              "zip bytes",
			"example.com/nexus/lib/@latest": "v1.1.0",
		} {
			status, body := anon.Get("/repository/" + repo + "/" + p)
			if status != http.StatusOK || !strings.Contains(string(body), want) {
				t.Fatalf("%s %s = %d %s", repo, p, status, body)
			}
		}
		if status, _ := anon.Get("/repository/" + repo + "/example.com/nexus/lib/@v/v9.9.9.info"); status != http.StatusNotFound {
			t.Fatalf("%s missing version = %d", repo, status)
		}
	}
	e.mustState("go-hosted", "dual_read", e.source("nx-go"))
	check("go-hosted")
	check("go-group")
	e.mustState("go-hosted", "passthrough", nil)
	check("go-hosted")
	check("go-group")
}

func TestSetRepositoryMigrationValidation(t *testing.T) {
	e := newEnv(t)
	cases := []struct {
		repo  string
		body  map[string]any
		want  int
		label string
	}{
		{"maven-releases", map[string]any{"state": "copy"}, http.StatusBadRequest, "unknown state"},
		{"maven-releases", map[string]any{"state": "passthrough"}, http.StatusBadRequest, "no source"},
		{"maven-central", map[string]any{"state": "dual_read", "nexus": e.source("x")}, http.StatusBadRequest, "dual read on proxy"},
		{"maven-releases", map[string]any{"state": "passthrough", "nexus": map[string]any{"url": "ftp://nexus"}}, http.StatusBadRequest, "scheme"},
		{"maven-releases", map[string]any{"state": "passthrough", "nexus": map[string]any{"url": "https://" + "u:p@nexus"}}, http.StatusBadRequest, "userinfo"},
		{"maven-releases", map[string]any{"state": "passthrough", "nexus": map[string]any{"url": "https://nexus", "repository": "a/b"}}, http.StatusBadRequest, "repository path"},
		{"missing", map[string]any{"state": "local"}, http.StatusNotFound, "unknown repository"},
	}
	for _, c := range cases {
		var errBody apptest.ErrorBody
		if status := e.admin.JSON(http.MethodPut, "/api/v1/repositories/"+c.repo+"/migration", c.body, &errBody); status != c.want {
			t.Fatalf("%s: %d %+v", c.label, status, errBody)
		}
	}
	anon := e.Client(t)
	if status := anon.JSON(http.MethodPut, "/api/v1/repositories/maven-releases/migration", map[string]any{"state": "local"}, nil); status != http.StatusUnauthorized {
		t.Fatalf("anonymous = %d", status)
	}

	e.mustState("maven-central", "passthrough", e.source("central"))
	view := e.mustState("maven-releases", "dual_read", map[string]any{"url": e.nexus.URL + "/", "repository": "nx-rel", "username": nexusUser, "password": nexusPass})
	if view.Nexus.URL != e.nexus.URL || !view.Nexus.HasPassword {
		t.Fatalf("view = %+v", view.Nexus)
	}
	view = e.mustState("maven-releases", "dual_read", map[string]any{"url": e.nexus.URL, "repository": "nx-rel", "username": nexusUser})
	if !view.Nexus.HasPassword {
		t.Fatal("password should be kept when only the other fields change")
	}
	view = e.mustState("maven-releases", "dual_read", map[string]any{"url": e.nexus.URL, "repository": "nx-rel", "username": "someone-else"})
	if view.Nexus.HasPassword {
		t.Fatal("password must not carry over to another user")
	}
	if status, _ := e.setState("maven-releases", "dual_read", map[string]any{"url": ""}); status != http.StatusBadRequest {
		t.Fatalf("clearing the source while dual read = %d", status)
	}
	view = e.mustState("maven-releases", "local", map[string]any{"url": ""})
	if view.Nexus != nil || view.MigrationState != "local" {
		t.Fatalf("cleared = %+v", view)
	}
	var list struct {
		Items []repoView `json:"items"`
	}
	if status := anon.JSON(http.MethodGet, "/api/v1/repositories", nil, &list); status != http.StatusOK {
		t.Fatalf("list = %d", status)
	}
	for _, r := range list.Items {
		if r.Nexus != nil {
			t.Fatalf("Nexus source leaked to a non-admin: %+v", r)
		}
		if r.Name == "maven-central" && r.MigrationState != "passthrough" {
			t.Fatalf("state = %+v", r)
		}
	}
	var audit struct {
		Items []struct {
			Action     string `json:"action"`
			Repository string `json:"repository"`
		} `json:"items"`
	}
	if status := e.admin.JSON(http.MethodGet, "/api/v1/audit?limit=100", nil, &audit); status != http.StatusOK {
		t.Fatalf("audit = %d", status)
	}
	changes := 0
	for _, a := range audit.Items {
		if a.Action == "repository_migration_state" {
			changes++
		}
	}
	if changes != 5 {
		t.Fatalf("audit entries = %d", changes)
	}
}
