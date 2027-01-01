//go:build integration

package maven_test

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
	"time"

	"example.com/packhouse/internal/testkit/apptest"
)

func TestGroupMergesHostedAndProxyMetadataAndFetchesThroughProxy(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	up := f.upstream
	upJar := []byte("upstream-jar-0.9")
	f.deployer.deployFile("maven-releases/"+releaseJar, []byte("hosted-1.0"))
	up.Put(libMeta, clientMetadata("org.example", "lib", "0.8", "0.9"))
	up.PutWithSHA1("org/example/lib/0.9/lib-0.9.jar", upJar)
	up.PutWithSHA1("org/example/lib/0.9/lib-0.9.pom", pomFor("org.example", "lib", "0.9"))

	merged := f.anon.mustGet("maven-public/" + libMeta)
	for _, v := range []string{"0.8", "0.9", "1.0"} {
		apptest.Contains(t, merged.body, "<version>"+v+"</version>")
	}
	apptest.Contains(t, merged.body, "<release>1.0</release>")
	direct := f.anon.mustGet("maven-central/" + libMeta)
	apptest.Contains(t, direct.body, "<version>0.8</version>")

	jarPath := "org/example/lib/0.9/lib-0.9.jar"
	first := f.anon.mustGet("maven-public/" + jarPath)
	if !bytes.Equal(first.body, upJar) || first.header.Get("Content-Type") != "application/java-archive" {
		t.Fatalf("proxied jar = %q %v", first.body, first.header)
	}
	second := f.anon.mustGet("maven-public/" + jarPath)
	if !bytes.Equal(second.body, upJar) || second.header.Get("ETag") == "" {
		t.Errorf("cached jar = %q %v", second.body, second.header)
	}
	if hits := up.Hits(jarPath); hits != 1 {
		t.Errorf("upstream jar hits = %d, want 1", hits)
	}
	if got := string(f.anon.mustGet("maven-public/" + jarPath + ".sha1").body); got != sha1Hex(upJar) {
		t.Errorf("proxied sha1 = %q", got)
	}
	if r := f.anon.head("maven-public/org/example/lib/0.9/lib-0.9.pom"); r.status != http.StatusOK || len(r.body) != 0 {
		t.Errorf("HEAD proxied pom = %d", r.status)
	}
	r := f.anon.getWith("maven-central/"+jarPath, "Range", "bytes=0-3")
	if r.status != http.StatusPartialContent || string(r.body) != string(upJar[:4]) {
		t.Errorf("proxied range = %d %q", r.status, r.body)
	}
	if r := f.anon.mustGet("maven-central/" + jarPath); !bytes.Equal(r.body, upJar) {
		t.Errorf("direct proxy jar = %q", r.body)
	}
	expectStatus(t, "missing everywhere", f.anon.get("maven-public/org/example/lib/7.0/lib-7.0.jar").status, http.StatusNotFound)
	expectStatus(t, "missing checksum everywhere", f.anon.get("maven-public/org/example/lib/7.0/lib-7.0.jar.sha1").status, http.StatusNotFound)
	expectStatus(t, "missing metadata everywhere", f.anon.get("maven-public/org/example/none/maven-metadata.xml").status, http.StatusNotFound)
}

func TestProxyVerifiesUpstreamSHA1(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	up := f.upstream
	good := []byte("good-jar")
	up.Put("org/example/a/1.0/a-1.0.jar", good)
	up.Put("org/example/a/1.0/a-1.0.jar.sha1", []byte(strings.ToUpper(sha1Hex(good))+"  a-1.0.jar\n"))
	if r := f.anon.mustGet("maven-central/org/example/a/1.0/a-1.0.jar"); !bytes.Equal(r.body, good) {
		t.Errorf("formatted sha1 jar = %q", r.body)
	}

	up.Put("org/example/b/1.0/b-1.0.jar", []byte("no-sha1-published"))
	if r := f.anon.mustGet("maven-public/org/example/b/1.0/b-1.0.jar"); string(r.body) != "no-sha1-published" {
		t.Errorf("jar without sha1 = %q", r.body)
	}

	up.Put("org/example/c/1.0/c-1.0.jar", []byte("short-sha1"))
	up.Put("org/example/c/1.0/c-1.0.jar.sha1", []byte("abc"))
	if r := f.anon.mustGet("maven-central/org/example/c/1.0/c-1.0.jar"); string(r.body) != "short-sha1" {
		t.Errorf("jar with unusable sha1 = %q", r.body)
	}

	up.Put("org/example/d/1.0/d-1.0.jar", []byte("tampered"))
	up.Put("org/example/d/1.0/d-1.0.jar.sha1", []byte(sha1Hex([]byte("original"))))
	tampered := "org/example/d/1.0/d-1.0.jar"
	for _, repo := range []string{"maven-public/", "maven-central/"} {
		if r, err := f.anon.try(http.MethodGet, repo+tampered, nil, nil); err == nil && r.status == http.StatusOK && string(r.body) == "tampered" {
			t.Errorf("tampered jar served completely from %s", repo)
		}
	}
	expectStatus(t, "HEAD tampered", f.anon.head("maven-public/"+tampered).status, http.StatusBadRequest)
	expectStatus(t, "range of tampered", f.anon.getWith("maven-central/"+tampered, "Range", "bytes=0-1").status, http.StatusBadRequest)
}

func TestProxySnapshotServedStaleWhenUpstreamFails(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.deployer.deployFile("maven-releases/"+releaseJar, []byte("hosted"))
	p := "org/example/s/1.0-SNAPSHOT/s-1.0-SNAPSHOT.jar"
	f.upstream.Put(p, []byte("snap"))
	if r := f.anon.mustGet("maven-public/" + p); string(r.body) != "snap" {
		t.Fatalf("snapshot via group = %q", r.body)
	}
	f.clock.Advance(time.Hour)
	f.upstream.FailWith(http.StatusInternalServerError)
	r := f.anon.mustGet("maven-public/" + p)
	if string(r.body) != "snap" || r.header.Get("X-Pkg-Stale") != "true" {
		t.Errorf("stale snapshot = %q %v", r.body, r.header)
	}
	meta := f.anon.mustGet("maven-public/" + libMeta)
	apptest.Contains(t, meta.body, "<version>1.0</version>")
	if got := string(f.anon.mustGet("maven-public/" + releaseJar + ".sha1").body); got != sha1Hex([]byte("hosted")) {
		t.Errorf("hosted checksum with failing proxy = %q", got)
	}
	if r := f.anon.get("maven-public/org/example/zz/1.0/zz-1.0.jar.sha1"); r.status == http.StatusOK {
		t.Errorf("unavailable checksum status = %d", r.status)
	}
}

func TestGroupSkipsUnparsableMemberMetadata(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.deployer.deployFile("maven-releases/"+releaseJar, []byte("hosted"))
	f.upstream.Put(libMeta, []byte("<metadata><versioning><versions><version>broken"))
	meta := f.anon.mustGet("maven-public/" + libMeta)
	apptest.Contains(t, meta.body, "<version>1.0</version>")
	if strings.Contains(string(meta.body), "broken") {
		t.Errorf("unparsable metadata leaked:\n%s", meta.body)
	}
}

func TestPluginGroupMetadataIsStoredAndMerged(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	path := "org/example/plugins/maven-metadata.xml"
	local := []byte(`<?xml version="1.0" encoding="UTF-8"?><metadata><plugins><plugin><name>Example</name><prefix>example</prefix><artifactId>example-maven-plugin</artifactId></plugin></plugins></metadata>`)
	f.deployer.deployFile("maven-releases/"+path, local)
	stored := f.anon.mustGet("maven-releases/" + path)
	if !bytes.Equal(stored.body, local) {
		t.Errorf("stored plugin metadata = %q", stored.body)
	}
	if got := string(f.anon.mustGet("maven-releases/" + path + ".md5").body); got != md5Hex(local) {
		t.Errorf("plugin metadata md5 = %q", got)
	}
	updated := bytes.Replace(local, []byte("Example"), []byte("Example Plugin"), 1)
	f.deployer.mustPut("maven-releases/"+path, updated)
	if r := f.anon.mustGet("maven-releases/" + path); !bytes.Equal(r.body, updated) {
		t.Errorf("plugin metadata not replaced: %q", r.body)
	}

	f.upstream.Put(path, []byte(`<metadata><plugins><plugin><prefix>upstream</prefix><artifactId>upstream-maven-plugin</artifactId></plugin><plugin><prefix>example</prefix><artifactId>shadowed</artifactId></plugin></plugins></metadata>`))
	merged := f.anon.mustGet("maven-public/" + path)
	apptest.Contains(t, merged.body, "<prefix>upstream</prefix>")
	apptest.Contains(t, merged.body, "<artifactId>example-maven-plugin</artifactId>")
	if strings.Contains(string(merged.body), "shadowed") {
		t.Errorf("lower priority plugin won:\n%s", merged.body)
	}
	expectStatus(t, "missing group metadata", f.anon.get("maven-releases/org/other/maven-metadata.xml").status, http.StatusNotFound)
}

type repoInput struct {
	Name        string         `json:"name"`
	Format      string         `json:"format"`
	Type        string         `json:"type"`
	Visibility  string         `json:"visibility,omitempty"`
	WritePolicy string         `json:"write_policy,omitempty"`
	Settings    map[string]any `json:"settings,omitempty"`
	Members     []string       `json:"members,omitempty"`
}

func TestPrivateMembersAreHiddenFromAnonymousGroupReaders(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	var errBody apptest.ErrorBody
	if status := f.admin.JSON(http.MethodPost, "/api/v1/repositories", repoInput{
		Name: "secret-releases", Format: "maven", Type: "hosted", Visibility: "private", WritePolicy: "deny_redeploy",
		Settings: map[string]any{"maven": map[string]any{"version_policy": "release"}},
	}, &errBody); status != http.StatusCreated {
		t.Fatalf("create private repo: %d %+v", status, errBody)
	}
	if status := f.admin.JSON(http.MethodPost, "/api/v1/repositories", repoInput{
		Name: "mixed", Format: "maven", Type: "group", Visibility: "public", Members: []string{"secret-releases", "maven-releases"},
	}, &errBody); status != http.StatusCreated {
		t.Fatalf("create group: %d %+v", status, errBody)
	}
	f.deployer.deployFile("secret-releases/org/example/hidden/1.0/hidden-1.0.jar", []byte("secret"))
	f.deployer.deployFile("secret-releases/"+releaseJar, []byte("secret-lib"))
	f.deployer.deployFile("maven-releases/org/example/lib/2.0/lib-2.0.jar", []byte("public-lib"))

	expectStatus(t, "anonymous private read", f.anon.get("secret-releases/org/example/hidden/1.0/hidden-1.0.jar").status, http.StatusUnauthorized)
	expectStatus(t, "anonymous group read of private artifact", f.anon.get("mixed/org/example/hidden/1.0/hidden-1.0.jar").status, http.StatusNotFound)
	meta := f.anon.mustGet("mixed/" + libMeta)
	if strings.Contains(string(meta.body), "<version>1.0</version>") {
		t.Errorf("anonymous metadata includes private version:\n%s", meta.body)
	}
	if r := f.deployer.mustGet("mixed/org/example/hidden/1.0/hidden-1.0.jar"); string(r.body) != "secret" {
		t.Errorf("authorized group read = %q", r.body)
	}
	all := f.deployer.mustGet("mixed/" + libMeta)
	apptest.Contains(t, all.body, "<version>1.0</version>")
	apptest.Contains(t, all.body, "<version>2.0</version>")
	if r := f.anon.get("mixed/org/example/hidden/"); r.status != http.StatusNotFound {
		t.Errorf("anonymous listing of private-only directory = %d", r.status)
	}
	expectStatus(t, "PUT to group without write member", f.deployer.put("mixed/org/example/x/1.0/x-1.0.jar", []byte("x")), http.StatusMethodNotAllowed)
}

func TestPathGrantOnPrivateMemberLimitsGroupReads(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	var errBody apptest.ErrorBody
	if status := f.admin.JSON(http.MethodPost, "/api/v1/repositories", repoInput{
		Name: "secret-releases", Format: "maven", Type: "hosted", Visibility: "private", WritePolicy: "deny_redeploy",
		Settings: map[string]any{"maven": map[string]any{"version_policy": "release"}},
	}, &errBody); status != http.StatusCreated {
		t.Fatalf("create private repo: %d %+v", status, errBody)
	}
	if status := f.admin.JSON(http.MethodPost, "/api/v1/repositories", repoInput{
		Name: "mixed", Format: "maven", Type: "group", Visibility: "public", Members: []string{"secret-releases", "maven-releases"},
	}, &errBody); status != http.StatusCreated {
		t.Fatalf("create group: %d %+v", status, errBody)
	}
	f.deployer.deployFile("secret-releases/org/example/hidden/1.0/hidden-1.0.jar", []byte("secret"))
	f.deployer.deployFile("secret-releases/"+releaseJar, []byte("secret-lib"))
	user := map[string]any{"username": "pat", "password": "pat-initial-password", "groups": []string{}}
	if status := f.admin.JSON(http.MethodPost, "/api/v1/users", user, nil); status != http.StatusCreated {
		t.Fatalf("create user: %d", status)
	}
	grant := map[string]any{"subject_type": "user", "subject": "pat", "repository": "secret-releases", "path_prefix": "org/example/lib/", "action": "read"}
	if status := f.admin.JSON(http.MethodPost, "/api/v1/grants", grant, nil); status != http.StatusCreated {
		t.Fatalf("grant: %d", status)
	}
	pat := f.env.Client(t)
	if status := pat.JSON(http.MethodPost, "/api/v1/session", map[string]string{"username": "pat", "password": "pat-initial-password"}, nil); status != http.StatusOK {
		t.Fatalf("login: %d", status)
	}
	if status := pat.JSON(http.MethodPut, "/api/v1/session/password", map[string]string{"current_password": "pat-initial-password", "new_password": "pat-changed-password"}, nil); status != http.StatusNoContent {
		t.Fatalf("change password: %d", status)
	}
	reader := &mvn{t: t, base: f.env.URL, user: "pat", secret: pat.CreateToken("read", []string{"read"}, nil)}
	if r := reader.mustGet("mixed/" + releaseJar); string(r.body) != "secret-lib" {
		t.Errorf("group read inside the granted prefix = %q", r.body)
	}
	expectStatus(t, "direct read outside the granted prefix", reader.get("secret-releases/org/example/hidden/1.0/hidden-1.0.jar").status, http.StatusForbidden)
	expectStatus(t, "group read outside the granted prefix", reader.get("mixed/org/example/hidden/1.0/hidden-1.0.jar").status, http.StatusNotFound)
}

func TestSameNameShieldIsOptInForMaven(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	up := f.upstream
	f.deployer.deployFile("maven-releases/"+releaseJar, []byte("hosted-1.0"))
	up.Put(libMeta, clientMetadata("org.example", "lib", "0.9"))
	up.PutWithSHA1("org/example/lib/0.9/lib-0.9.jar", []byte("upstream-jar-0.9"))
	apptest.Contains(t, f.anon.mustGet("maven-public/"+libMeta).body, "<version>0.9</version>")

	if status := f.admin.JSON(http.MethodPut, "/api/v1/repositories/maven-public", map[string]any{"same_name_shield": true}, nil); status != http.StatusOK {
		t.Fatalf("enable shield: %d", status)
	}
	shielded := f.anon.mustGet("maven-public/" + libMeta)
	if strings.Contains(string(shielded.body), "<version>0.9</version>") {
		t.Fatalf("shielded metadata lists upstream versions: %s", shielded.body)
	}
	expectStatus(t, "shielded upstream jar", f.anon.get("maven-public/org/example/lib/0.9/lib-0.9.jar").status, http.StatusNotFound)
	expectStatus(t, "shielded upstream checksum", f.anon.get("maven-public/org/example/lib/0.9/lib-0.9.jar.sha1").status, http.StatusNotFound)
	if got := f.anon.mustGet("maven-central/org/example/lib/0.9/lib-0.9.jar"); string(got.body) != "upstream-jar-0.9" {
		t.Fatalf("proxy itself = %q", got.body)
	}

	if status := f.admin.JSON(http.MethodPut, "/api/v1/repositories/maven-public", map[string]any{"same_name_shield_exceptions": []string{"org.example:*"}}, nil); status != http.StatusOK {
		t.Fatalf("add exception: %d", status)
	}
	if got := f.anon.mustGet("maven-public/org/example/lib/0.9/lib-0.9.jar"); string(got.body) != "upstream-jar-0.9" {
		t.Fatalf("jar with a shield exception = %q", got.body)
	}
}
