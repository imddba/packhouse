//go:build integration

package api_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/testkit/apptest"
)

type purgeResult struct {
	Repository string `json:"repository"`
	Files      []struct {
		Path   string `json:"path"`
		SHA256 string `json:"sha256"`
	} `json:"files"`
	Package       string `json:"package"`
	Version       string `json:"version"`
	VersionPurged bool   `json:"version_purged"`
	Denied        bool   `json:"denied"`
}

var portalHeader = http.Header{"Content-Type": {"application/json"}, "X-Pkg-Client": {"portal"}}

func purge(t *testing.T, c *apptest.Client, body map[string]any, header http.Header) (int, purgeResult, apptest.ErrorBody) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	status, data, _ := c.Do(http.MethodPost, "/api/internal/purge", raw, header)
	var res purgeResult
	var eb apptest.ErrorBody
	if status == http.StatusOK {
		if err := json.Unmarshal(data, &res); err != nil {
			t.Fatalf("decode purge: %v: %s", err, data)
		}
	} else {
		_ = json.Unmarshal(data, &eb)
	}
	return status, res, eb
}

func expectPurgeError(t *testing.T, c *apptest.Client, body map[string]any, header http.Header, status int, code apperr.Code) {
	t.Helper()
	got, _, eb := purge(t, c, body, header)
	if got != status || eb.Code != string(code) {
		t.Fatalf("purge %v: status %d code %q (%s), want %d %q", body, got, eb.Code, eb.Message, status, code)
	}
}

const purgeJar = "com/acme/lib/1.0/lib-1.0.jar"

func TestPurgeAcceptsOnlyPortalSessionsOfAdministrators(t *testing.T) {
	t.Parallel()
	env, _ := newEnv(t)
	admin := env.Admin(t)
	uploadJar(t, admin, "maven-releases", "com.acme", "lib", "1.0", "jar")
	body := map[string]any{"repository": "maven-releases", "target": "file", "path": purgeJar, "reason": "leaked secret"}

	secret := admin.CreateToken("admin-token", []string{"read", "write", "delete"}, nil)
	expectPurgeError(t, env.TokenClient(t, secret), body, portalHeader, http.StatusForbidden, apperr.Forbidden)
	admin.Token = secret
	expectPurgeError(t, admin, body, portalHeader, http.StatusForbidden, apperr.Forbidden)
	admin.Token = ""
	expectPurgeError(t, admin, body, http.Header{"Content-Type": {"application/json"}, "X-Pkg-Client": {"cli"}}, http.StatusForbidden, apperr.Forbidden)
	expectPurgeError(t, admin, body, http.Header{"Content-Type": {"application/json"}}, http.StatusForbidden, apperr.Forbidden)
	anon := env.Client(t)
	anon.Portal = false
	expectPurgeError(t, anon, body, portalHeader, http.StatusUnauthorized, apperr.Unauthenticated)

	deleter, _ := newUser(t, env, admin, "deleter")
	repoAdmin, _ := newUser(t, env, admin, "owner")
	for user, action := range map[string]string{"deleter": "delete", "owner": "admin"} {
		grant := map[string]string{"subject_type": "user", "subject": user, "repository": "maven-releases", "action": action}
		if status := admin.JSON(http.MethodPost, "/api/v1/grants", grant, nil); status != http.StatusCreated {
			t.Fatalf("grant %s: %d", user, status)
		}
	}
	expectPurgeError(t, deleter, body, portalHeader, http.StatusForbidden, apperr.Forbidden)

	expectPurgeError(t, repoAdmin, map[string]any{"repository": "maven-releases", "target": "file", "path": purgeJar}, portalHeader, http.StatusBadRequest, apperr.Invalid)
	expectPurgeError(t, repoAdmin, map[string]any{"repository": "maven-releases", "target": "everything", "reason": "r"}, portalHeader, http.StatusBadRequest, apperr.Invalid)
	expectPurgeError(t, repoAdmin, map[string]any{"repository": "maven-releases", "target": "file", "path": purgeJar, "reason": "r", "deny": true}, portalHeader, http.StatusBadRequest, apperr.Invalid)
	expectPurgeError(t, admin, map[string]any{"repository": "maven-public", "target": "file", "path": purgeJar, "reason": "r"}, portalHeader, http.StatusBadRequest, apperr.Invalid)
	expectPurgeError(t, admin, map[string]any{"repository": "maven-central", "target": "version", "package": "a:b", "version": "1", "reason": "r"}, portalHeader, http.StatusBadRequest, apperr.Invalid)
	expectPurgeError(t, admin, map[string]any{"repository": "missing", "target": "file", "path": "a", "reason": "r"}, portalHeader, http.StatusNotFound, apperr.NotFound)
	expectPurgeError(t, admin, map[string]any{"repository": "maven-releases", "target": "file", "path": "a", "reason": "r", "extra": 1}, portalHeader, http.StatusBadRequest, apperr.Invalid)

	status, res, eb := purge(t, repoAdmin, body, portalHeader)
	if status != http.StatusOK || len(res.Files) != 1 || res.Files[0].SHA256 != sha256Hex("jar") || res.Package != "com.acme:lib" {
		t.Fatalf("repository admin purge: %d %+v %+v", status, res, eb)
	}
	if status, _ := env.Client(t).Get("/repository/maven-releases/" + purgeJar); status != http.StatusNotFound {
		t.Fatalf("purged file still served: %d", status)
	}
}

type auditView struct {
	Items []struct {
		Actor      string         `json:"actor"`
		Action     string         `json:"action"`
		Repository string         `json:"repository"`
		Path       string         `json:"path"`
		Result     string         `json:"result"`
		Details    map[string]any `json:"details"`
	} `json:"items"`
}

func TestPurgeFileThenVersionIsAuditedAndBlocksRepublish(t *testing.T) {
	t.Parallel()
	env, _ := newEnv(t)
	admin := env.Admin(t)
	uploaded := uploadJar(t, admin, "maven-releases", "com.acme", "lib", "1.0", "jar")
	uploadJar(t, admin, "maven-releases", "com.acme", "lib", "1.1", "jar11")
	var pom string
	for _, a := range uploaded.Assets {
		if a.Path != purgeJar {
			pom = a.Path
		}
	}

	status, res, eb := purge(t, admin, map[string]any{"repository": "maven-releases", "target": "file", "path": purgeJar, "reason": "secret in jar"}, portalHeader)
	if status != http.StatusOK || len(res.Files) != 1 || res.VersionPurged {
		t.Fatalf("file purge: %d %+v %+v", status, res, eb)
	}
	expectPurgeError(t, admin, map[string]any{"repository": "maven-releases", "target": "file", "path": purgeJar, "reason": "again"}, portalHeader, http.StatusNotFound, apperr.NotFound)

	status, res, eb = purge(t, admin, map[string]any{"repository": "maven-releases", "target": "version", "package": "com.acme:lib", "version": "1.0", "reason": "withdraw"}, portalHeader)
	if status != http.StatusOK || !res.VersionPurged || len(res.Files) != 1 || res.Files[0].Path != pom || res.Version != "1.0" {
		t.Fatalf("version purge: %d %+v %+v", status, res, eb)
	}
	if status, _ := env.Client(t).Get("/repository/maven-releases/" + pom); status != http.StatusNotFound {
		t.Fatalf("purged pom still served: %d", status)
	}
	parts := append(coords("com.acme", "lib", "1.0"), field("generate_pom", "true"), file("lib.jar", "jar"))
	if status, _, eb := upload(t, admin, "maven-releases", parts...); status != http.StatusConflict {
		t.Fatalf("republish purged version: %d %+v", status, eb)
	}

	var audit auditView
	if status := admin.JSON(http.MethodGet, "/api/v1/audit", nil, &audit); status != http.StatusOK {
		t.Fatalf("audit: %d", status)
	}
	var purges int
	for _, e := range audit.Items {
		if e.Action != "purge" {
			continue
		}
		purges++
		if e.Actor != "admin" || e.Repository != "maven-releases" || e.Details["reason"] == nil {
			t.Fatalf("audit entry = %+v", e)
		}
		if e.Result == "success" && e.Details["target"] == "version" {
			files, _ := e.Details["files"].([]any)
			first, _ := files[0].(map[string]any)
			if e.Path != "com.acme:lib@1.0" || len(files) != 1 || first["sha256"] == "" || first["path"] != pom || e.Details["version"] != "1.0" {
				t.Fatalf("version audit = %+v", e)
			}
		}
	}
	if purges != 3 {
		t.Fatalf("purge audit entries = %d", purges)
	}
}

func TestPurgeProxyCacheAndDenyRule(t *testing.T) {
	t.Parallel()
	env, up := newUpstreamEnv(t)
	admin := env.Admin(t)
	const evil = "org/evil/1/evil-1.jar"
	up.Put(evil, []byte("evil"))
	anon := env.Client(t)
	if status, body := anon.Get("/repository/maven-central/" + evil); status != http.StatusOK || string(body) != "evil" {
		t.Fatalf("first fetch: %d %s", status, body)
	}
	status, res, eb := purge(t, admin, map[string]any{"repository": "maven-central", "target": "file", "path": evil, "reason": "malware", "deny": true}, portalHeader)
	if status != http.StatusOK || !res.Denied || len(res.Files) != 1 || res.Files[0].SHA256 != sha256Hex("evil") {
		t.Fatalf("proxy purge: %d %+v %+v", status, res, eb)
	}
	hits := up.Hits(evil)
	if status, _ := anon.Get("/repository/maven-central/" + evil); status != http.StatusNotFound {
		t.Fatalf("denied path served: %d", status)
	}
	if status, _ := anon.Get("/repository/maven-public/" + evil); status != http.StatusNotFound {
		t.Fatalf("denied path served through group: %d", status)
	}
	if up.Hits(evil) != hits {
		t.Fatal("denied path reached the upstream")
	}
	var repo repoView
	var raw map[string]any
	admin.JSON(http.MethodGet, "/api/v1/repositories/maven-central", nil, &raw)
	proxy, _ := raw["proxy"].(map[string]any)
	if deny, _ := proxy["deny_paths"].([]any); len(deny) != 1 || deny[0] != evil {
		t.Fatalf("deny_paths = %v", proxy["deny_paths"])
	}
	update := map[string]any{"proxy": map[string]any{"upstream_url": up.URL, "metadata_ttl_seconds": 60}}
	if status := admin.JSON(http.MethodPut, "/api/v1/repositories/maven-central", update, &raw); status != http.StatusOK {
		t.Fatalf("update keeping deny list: %d", status)
	}
	proxy, _ = raw["proxy"].(map[string]any)
	if deny, _ := proxy["deny_paths"].([]any); len(deny) != 1 {
		t.Fatalf("deny list lost on update: %v", proxy)
	}
	expectError(t, admin, http.MethodPut, "/api/v1/repositories/maven-central", map[string]any{"proxy": map[string]any{"upstream_url": up.URL, "deny_paths": []string{"../x"}}}, http.StatusBadRequest, apperr.Invalid)
	clear := map[string]any{"proxy": map[string]any{"upstream_url": up.URL, "deny_paths": []string{" ", "org/other/", "org/other/"}}}
	if status := admin.JSON(http.MethodPut, "/api/v1/repositories/maven-central", clear, &repo); status != http.StatusOK {
		t.Fatalf("replace deny list: %d", status)
	}
	if status, body := anon.Get("/repository/maven-central/" + evil); status != http.StatusOK || string(body) != "evil" {
		t.Fatalf("fetch after removing the deny rule: %d %s", status, body)
	}
	if status, _ := anon.Get("/repository/maven-central/org/other/x.jar"); status != http.StatusNotFound {
		t.Fatalf("prefix deny not applied: %d", status)
	}

	status, res, _ = purge(t, admin, map[string]any{"repository": "maven-central", "target": "file", "path": evil, "reason": "refresh"}, portalHeader)
	if status != http.StatusOK || res.Denied || len(res.Files) != 1 {
		t.Fatalf("plain cache purge: %d %+v", status, res)
	}
	if status, _ := anon.Get("/repository/maven-central/" + evil); status != http.StatusOK || up.Hits(evil) != hits+2 {
		t.Fatalf("refetch after purge: %d hits %d", status, up.Hits(evil))
	}
}
