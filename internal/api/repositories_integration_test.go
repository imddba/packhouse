//go:build integration

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/config"
	"example.com/packhouse/internal/store/sqlstore"
	"example.com/packhouse/internal/testkit"
	"example.com/packhouse/internal/testkit/apptest"
)

func TestListAndGetRepositoriesRespectRoles(t *testing.T) {
	env, _ := newEnv(t)
	var anon repoList
	if status := env.Client(t).JSON(http.MethodGet, "/api/v1/repositories", nil, &anon); status != http.StatusOK {
		t.Fatalf("anonymous list: %d", status)
	}
	names := []string{}
	for _, r := range anon.Items {
		names = append(names, r.Name)
		if r.Bucket != nil || r.CanAdmin == nil || *r.CanAdmin || r.CanWrite == nil || *r.CanWrite {
			t.Fatalf("anonymous view leaks privileges: %+v", r)
		}
	}
	if strings.Join(names, ",") != "go-group,go-hosted,go-proxy,maven-central,maven-public,maven-releases,maven-snapshots,npm-group,npm-hosted,npm-proxy" {
		t.Fatalf("repositories = %v", names)
	}
	admin := env.Admin(t)
	var group repoView
	if status := admin.JSON(http.MethodGet, "/api/v1/repositories/maven-public", nil, &group); status != http.StatusOK {
		t.Fatalf("get group: %d", status)
	}
	if group.Type != "group" || strings.Join(group.Members, ",") != "maven-releases,maven-snapshots,maven-central" ||
		group.WriteMember == nil || *group.WriteMember != "maven-releases" || !*group.CanWrite || !*group.CanAdmin {
		t.Fatalf("group = %+v", group)
	}
	if !strings.HasSuffix(group.URL, "/repository/maven-public/") {
		t.Fatalf("url = %s", group.URL)
	}
	var hosted repoView
	if status := admin.JSON(http.MethodGet, "/api/v1/repositories/maven-releases", nil, &hosted); status != http.StatusOK {
		t.Fatalf("get hosted: %d", status)
	}
	if hosted.Bucket == nil || *hosted.WritePolicy != "deny_redeploy" || hosted.versionPolicy() != "release" || !*hosted.CanWrite {
		t.Fatalf("hosted = %+v", hosted)
	}
	var proxy repoView
	if status := admin.JSON(http.MethodGet, "/api/v1/repositories/maven-central", nil, &proxy); status != http.StatusOK {
		t.Fatalf("get proxy: %d", status)
	}
	if proxy.Proxy == nil || proxy.Proxy.Mode != "online" || proxy.WritePolicy != nil || *proxy.CanWrite {
		t.Fatalf("proxy = %+v", proxy)
	}
	expectError(t, admin, http.MethodGet, "/api/v1/repositories/missing", nil, http.StatusNotFound, apperr.NotFound)
}

func TestCreateRepositoryValidation(t *testing.T) {
	env, _ := newEnv(t)
	admin := env.Admin(t)
	user, _ := newUser(t, env, admin, "plain")
	ok := map[string]any{"name": "new-repo", "format": "maven", "type": "hosted"}
	expectError(t, env.Client(t), http.MethodPost, "/api/v1/repositories", ok, http.StatusUnauthorized, apperr.Unauthenticated)
	expectError(t, user, http.MethodPost, "/api/v1/repositories", ok, http.StatusForbidden, apperr.Forbidden)
	expectError(t, admin, http.MethodPost, "/api/v1/repositories", map[string]any{"name": "x", "bogus": 1}, http.StatusBadRequest, apperr.Invalid)
	cases := map[string]map[string]any{
		"bad name":           {"name": "-bad", "format": "maven", "type": "hosted"},
		"bad format":         {"name": "n1", "format": "cargo", "type": "hosted"},
		"bad type":           {"name": "n1", "format": "maven", "type": "virtual"},
		"bad visibility":     {"name": "n1", "format": "maven", "type": "hosted", "visibility": "secret"},
		"bad write policy":   {"name": "n1", "format": "maven", "type": "hosted", "write_policy": "sometimes"},
		"bad version policy": {"name": "n1", "format": "maven", "type": "hosted", "settings": map[string]any{"maven": map[string]any{"version_policy": "nightly"}}},
		"foreign settings":   {"name": "n1", "format": "maven", "type": "hosted", "settings": map[string]any{"go": map[string]any{"sumdb_name": "x"}}},
		"unknown setting":    {"name": "n1", "format": "maven", "type": "hosted", "settings": map[string]any{"maven": map[string]any{"bogus": 1}}},
		"bad sumdb url":      {"name": "n1", "format": "go", "type": "proxy", "proxy": map[string]any{"upstream_url": "http://x"}, "settings": map[string]any{"go": map[string]any{"sumdb_url": "ftp://x"}}},
		"bad sumdb name":     {"name": "n1", "format": "go", "type": "proxy", "proxy": map[string]any{"upstream_url": "http://x"}, "settings": map[string]any{"go": map[string]any{"sumdb_name": "a/b"}}},
		"negative max size":  {"name": "n1", "format": "maven", "type": "hosted", "max_file_size": -1},
		"proxy without cfg":  {"name": "n1", "format": "maven", "type": "proxy"},
		"proxy bad url":      {"name": "n1", "format": "maven", "type": "proxy", "proxy": map[string]any{"upstream_url": "ftp://x"}},
		"proxy bad mode":     {"name": "n1", "format": "maven", "type": "proxy", "proxy": map[string]any{"upstream_url": "http://x", "mode": "sideways"}},
		"missing member":     {"name": "n1", "format": "maven", "type": "group", "members": []string{"nope"}},
		"nested group":       {"name": "n1", "format": "maven", "type": "group", "members": []string{"maven-public"}},
		"proxy write member": {"name": "n1", "format": "maven", "type": "group", "members": []string{"maven-central"}, "write_member": "maven-central"},
	}
	for name, body := range cases {
		var eb struct {
			Code string `json:"code"`
		}
		status := admin.JSON(http.MethodPost, "/api/v1/repositories", body, &eb)
		if status != http.StatusBadRequest {
			t.Errorf("%s: status %d", name, status)
		}
	}
	expectError(t, admin, http.MethodPost, "/api/v1/repositories", map[string]any{"name": "maven-releases", "format": "maven", "type": "hosted"}, http.StatusConflict, apperr.Conflict)
}

func TestHostedRepositoryLifecycle(t *testing.T) {
	env, _ := newEnv(t)
	admin := env.Admin(t)
	anon := env.Client(t)
	var created repoView
	body := map[string]any{"name": "team-libs", "format": "maven", "type": "hosted", "allowed_names": []string{"com/acme/*"}, "max_file_size": 1024}
	if status := admin.JSON(http.MethodPost, "/api/v1/repositories", body, &created); status != http.StatusCreated {
		t.Fatalf("create: %d", status)
	}
	if created.Visibility != "public" || created.versionPolicy() != "mixed" || *created.WritePolicy != "deny_redeploy" ||
		len(created.AllowedNames) != 1 || created.MaxFileSize == nil || *created.MaxFileSize != 1024 || created.Bucket == nil {
		t.Fatalf("created = %+v", created)
	}
	var snap repoView
	if status := admin.JSON(http.MethodPost, "/api/v1/repositories", map[string]any{"name": "team-snaps", "format": "maven", "type": "hosted", "settings": map[string]any{"maven": map[string]any{"version_policy": "snapshot"}}}, &snap); status != http.StatusCreated {
		t.Fatalf("create snapshot repo: %d", status)
	}
	if *snap.WritePolicy != "allow_redeploy" {
		t.Fatalf("snapshot default write policy = %s", *snap.WritePolicy)
	}
	var updated repoView
	if status := admin.JSON(http.MethodPut, "/api/v1/repositories/team-libs", map[string]any{"visibility": "private", "write_policy": "read_only"}, &updated); status != http.StatusOK {
		t.Fatalf("update: %d", status)
	}
	if updated.Visibility != "private" || *updated.WritePolicy != "read_only" || updated.Description != nil {
		t.Fatalf("updated = %+v", updated)
	}
	if status := admin.JSON(http.MethodPut, "/api/v1/repositories/team-libs", map[string]any{"description": "  Team A libraries  "}, &updated); status != http.StatusOK || updated.Description == nil || *updated.Description != "Team A libraries" {
		t.Fatalf("describe: %d %+v", status, updated)
	}
	if status := admin.JSON(http.MethodPut, "/api/v1/repositories/team-libs", map[string]any{"visibility": "private"}, &updated); status != http.StatusOK || updated.Description == nil || *updated.Description != "Team A libraries" {
		t.Fatalf("omitted description must be kept: %d %+v", status, updated)
	}
	expectError(t, admin, http.MethodPut, "/api/v1/repositories/team-libs", map[string]any{"description": strings.Repeat("描", 501)}, http.StatusBadRequest, apperr.Invalid)
	var cleared repoView
	if status := admin.JSON(http.MethodPut, "/api/v1/repositories/team-libs", map[string]any{"description": ""}, &cleared); status != http.StatusOK || cleared.Description != nil {
		t.Fatalf("clear description: %d %+v", status, cleared)
	}
	expectError(t, anon, http.MethodGet, "/api/v1/repositories/team-libs", nil, http.StatusNotFound, apperr.NotFound)
	expectError(t, anon, http.MethodGet, "/api/v1/repositories/team-libs/browse", nil, http.StatusNotFound, apperr.NotFound)
	var list repoList
	anon.JSON(http.MethodGet, "/api/v1/repositories", nil, &list)
	for _, r := range list.Items {
		if r.Name == "team-libs" {
			t.Fatal("private repository listed for anonymous")
		}
	}
	if status := admin.JSON(http.MethodPut, "/api/v1/repositories/team-libs", map[string]any{"visibility": "hidden"}, nil); status != http.StatusOK {
		t.Fatalf("hide: %d", status)
	}
	list = repoList{}
	anon.JSON(http.MethodGet, "/api/v1/repositories", nil, &list)
	for _, r := range list.Items {
		if r.Name == "team-libs" {
			t.Fatal("hidden repository listed for anonymous")
		}
	}
	if status, _ := anon.Get("/api/v1/repositories/team-libs"); status != http.StatusOK {
		t.Fatalf("hidden repository direct get: %d", status)
	}
	list = repoList{}
	admin.JSON(http.MethodGet, "/api/v1/repositories", nil, &list)
	if len(list.Items) != 12 {
		t.Fatalf("admin sees %d repositories", len(list.Items))
	}
	expectError(t, admin, http.MethodPut, "/api/v1/repositories/team-libs", map[string]any{"visibility": "nope"}, http.StatusBadRequest, apperr.Invalid)
	expectError(t, admin, http.MethodPut, "/api/v1/repositories/team-libs", map[string]any{"unknown": true}, http.StatusBadRequest, apperr.Invalid)
	expectError(t, admin, http.MethodPut, "/api/v1/repositories/ghost", map[string]any{}, http.StatusNotFound, apperr.NotFound)
	user, _ := newUser(t, env, admin, "plain")
	expectError(t, user, http.MethodPut, "/api/v1/repositories/team-libs", map[string]any{}, http.StatusForbidden, apperr.Forbidden)
	expectError(t, user, http.MethodDelete, "/api/v1/repositories/team-libs", nil, http.StatusForbidden, apperr.Forbidden)
	expectError(t, admin, http.MethodDelete, "/api/v1/repositories/maven-releases", nil, http.StatusConflict, apperr.Conflict)
	if status := admin.JSON(http.MethodDelete, "/api/v1/repositories/team-libs", nil, nil); status != http.StatusNoContent {
		t.Fatalf("delete: %d", status)
	}
	expectError(t, admin, http.MethodDelete, "/api/v1/repositories/team-libs", nil, http.StatusNotFound, apperr.NotFound)
	var audit struct {
		Items []struct {
			Action     string `json:"action"`
			Repository string `json:"repository"`
		} `json:"items"`
	}
	admin.JSON(http.MethodGet, "/api/v1/audit?limit=200", nil, &audit)
	seen := map[string]bool{}
	for _, e := range audit.Items {
		if e.Repository == "team-libs" {
			seen[e.Action] = true
		}
	}
	if !seen["repository_create"] || !seen["repository_update"] || !seen["repository_delete"] {
		t.Fatalf("repository audit entries = %v", seen)
	}
}

func TestProxyAndGroupRepositoryLifecycle(t *testing.T) {
	env, _ := newEnv(t)
	admin := env.Admin(t)
	var proxy repoView
	body := map[string]any{
		"name": "upstream-a", "format": "maven", "type": "proxy",
		"proxy": map[string]any{
			"upstream_url": " https://repo.example.com/maven2/ ", "mode": "cache_only", "metadata_ttl_seconds": 60,
			"auth_type": "basic", "auth_username": "bot", "auth_secret": "s3cret",
		},
	}
	if status := admin.JSON(http.MethodPost, "/api/v1/repositories", body, &proxy); status != http.StatusCreated {
		t.Fatalf("create proxy: %d", status)
	}
	if proxy.Proxy == nil || proxy.Proxy.UpstreamURL != "https://repo.example.com/maven2/" || proxy.Proxy.Mode != "cache_only" ||
		proxy.Proxy.AuthType != "basic" || proxy.Proxy.AuthUsername == nil || *proxy.Proxy.MetadataTTL != 60 {
		t.Fatalf("proxy = %+v", proxy)
	}
	if status := admin.JSON(http.MethodPut, "/api/v1/repositories/upstream-a", map[string]any{"visibility": "public"}, &proxy); status != http.StatusOK || proxy.Proxy == nil {
		t.Fatalf("update proxy without settings: %d %+v", status, proxy)
	}
	updates := []map[string]any{
		{"upstream_url": "https://repo.example.com/maven2/", "auth_type": "basic", "auth_username": "bot"},
		{"upstream_url": "https://repo.example.com/maven2/", "auth_type": "bearer", "auth_secret": "tok"},
		{"upstream_url": "https://repo.example.com/maven2/", "auth_type": "header", "auth_header": "X-Key", "auth_secret": "v"},
		{"upstream_url": "https://repo.example.com/maven2/", "http_proxy": "http://proxy:3128"},
	}
	for _, u := range updates {
		if status := admin.JSON(http.MethodPut, "/api/v1/repositories/upstream-a", map[string]any{"proxy": u}, &proxy); status != http.StatusOK {
			t.Fatalf("update proxy %v: %d", u, status)
		}
	}
	credentialed := "https://u:p@repo.example.com/maven2/" //nolint:gosec

	secretProxy := map[string]any{"upstream_url": credentialed, "auth_type": "basic", "auth_username": "bot", "http_proxy": "http://user:pw@proxy:3128"} //nolint:gosec
	if status := admin.JSON(http.MethodPut, "/api/v1/repositories/upstream-a", map[string]any{"proxy": secretProxy}, &proxy); status != http.StatusOK ||
		proxy.Proxy.UpstreamURL != credentialed || proxy.Proxy.HTTPProxy == nil || proxy.Proxy.AuthUsername == nil {
		t.Fatalf("admin view of proxy settings = %d %+v", status, proxy.Proxy)
	}
	var public repoView
	if status := env.Client(t).JSON(http.MethodGet, "/api/v1/repositories/upstream-a", nil, &public); status != http.StatusOK || public.Proxy == nil ||
		public.Proxy.UpstreamURL != "https://repo.example.com/maven2/" || public.Proxy.HTTPProxy != nil || public.Proxy.AuthUsername != nil {
		t.Fatalf("anonymous view of proxy settings = %d %+v", status, public.Proxy)
	}
	var group repoView
	gbody := map[string]any{"name": "team-group", "format": "maven", "type": "group", "members": []string{"maven-releases", "upstream-a"}, "write_member": "maven-releases"}
	if status := admin.JSON(http.MethodPost, "/api/v1/repositories", gbody, &group); status != http.StatusCreated {
		t.Fatalf("create group: %d", status)
	}
	if strings.Join(group.Members, ",") != "maven-releases,upstream-a" || group.WriteMember == nil || group.Bucket != nil || group.Shield == nil || *group.Shield {
		t.Fatalf("group = %+v", group)
	}
	group = repoView{}
	if status := admin.JSON(http.MethodPut, "/api/v1/repositories/team-group", map[string]any{"same_name_shield": true, "same_name_shield_exceptions": []string{" org.example:* ", ""}}, &group); status != http.StatusOK {
		t.Fatalf("enable shield: %d", status)
	}
	if group.Shield == nil || !*group.Shield || strings.Join(group.Exceptions, ",") != "org.example:*" || group.WriteMember == nil {
		t.Fatalf("shielded group = %+v", group)
	}
	expectError(t, admin, http.MethodPut, "/api/v1/repositories/team-group", map[string]any{"same_name_shield_exceptions": []string{"[bad"}}, http.StatusBadRequest, apperr.Invalid)
	group = repoView{}
	if status := admin.JSON(http.MethodPut, "/api/v1/repositories/team-group", map[string]any{"members": []string{"upstream-a", "maven-snapshots"}, "write_member": ""}, &group); status != http.StatusOK {
		t.Fatalf("update group: %d", status)
	}
	if strings.Join(group.Members, ",") != "maven-snapshots,upstream-a" || group.WriteMember != nil || *group.CanWrite || !*group.Shield {
		t.Fatalf("updated group = %+v", group)
	}
	expectError(t, admin, http.MethodPut, "/api/v1/repositories/team-group", map[string]any{"write_member": "maven-releases"}, http.StatusBadRequest, apperr.Invalid)
	expectError(t, admin, http.MethodGet, "/api/v1/repositories/team-group/browse", nil, http.StatusBadRequest, apperr.Invalid)
	if status := admin.JSON(http.MethodDelete, "/api/v1/repositories/team-group", nil, nil); status != http.StatusNoContent {
		t.Fatalf("delete group: %d", status)
	}
	if status := admin.JSON(http.MethodDelete, "/api/v1/repositories/upstream-a", nil, nil); status != http.StatusNoContent {
		t.Fatalf("delete proxy: %d", status)
	}
}

func TestCreateRepositoryJoinsGroups(t *testing.T) {
	env, _ := newEnv(t)
	admin := env.Admin(t)
	for name, body := range map[string]map[string]any{
		"missing group":     {"name": "n1", "format": "npm", "type": "hosted", "groups": []string{"nope"}},
		"other format":      {"name": "n1", "format": "npm", "type": "hosted", "groups": []string{"maven-public"}},
		"not a group":       {"name": "n1", "format": "npm", "type": "hosted", "groups": []string{"npm-hosted"}},
		"group joins group": {"name": "n1", "format": "npm", "type": "group", "groups": []string{"npm-group"}},
	} {
		if status := admin.JSON(http.MethodPost, "/api/v1/repositories", body, nil); status != http.StatusBadRequest {
			t.Errorf("%s: status %d", name, status)
		}
	}
	expectError(t, admin, http.MethodGet, "/api/v1/repositories/n1", nil, http.StatusNotFound, apperr.NotFound)
	var private repoView
	body := map[string]any{"name": "npm-private", "format": "npm", "type": "hosted", "groups": []string{"npm-group", "npm-group"}}
	if status := admin.JSON(http.MethodPost, "/api/v1/repositories", body, &private); status != http.StatusCreated {
		t.Fatalf("create hosted in group: %d", status)
	}
	if private.MemberOf == nil || strings.Join(*private.MemberOf, ",") != "npm-group" {
		t.Fatalf("created = %+v", private)
	}
	var mirror repoView
	body = map[string]any{"name": "npm-mirror", "format": "npm", "type": "proxy", "proxy": map[string]any{"upstream_url": "https://registry.example/"}, "groups": []string{"npm-group"}}
	if status := admin.JSON(http.MethodPost, "/api/v1/repositories", body, &mirror); status != http.StatusCreated {
		t.Fatalf("create proxy in group: %d", status)
	}
	var group repoView
	if status := admin.JSON(http.MethodGet, "/api/v1/repositories/npm-group", nil, &group); status != http.StatusOK {
		t.Fatalf("get group: %d", status)
	}
	if strings.Join(group.Members, ",") != "npm-hosted,npm-private,npm-proxy,npm-mirror" || group.MemberOf != nil {
		t.Fatalf("members after joining = %v", group.Members)
	}
	var list repoList
	if status := admin.JSON(http.MethodGet, "/api/v1/repositories", nil, &list); status != http.StatusOK {
		t.Fatalf("list: %d", status)
	}
	for _, r := range list.Items {
		if r.Name == "maven-central" && (r.MemberOf == nil || strings.Join(*r.MemberOf, ",") != "maven-public") {
			t.Fatalf("maven-central member_of = %v", r.MemberOf)
		}
	}
	var anon repoView
	if status := env.Client(t).JSON(http.MethodGet, "/api/v1/repositories/npm-private", nil, &anon); status != http.StatusOK || anon.MemberOf != nil {
		t.Fatalf("anonymous view = %d %+v", status, anon.MemberOf)
	}
}

func TestCreateRepositoryFailsWhenBucketMissingAndAutoCreateDisabled(t *testing.T) {
	env := apptest.New(t, apptest.Options{Clock: clock.NewFake(testkit.Epoch), Configure: func(c *config.Config) { c.S3.AutoCreateBuckets = false }})
	admin := env.Admin(t)
	s3c := s3.New(s3.Options{
		Region: "us-east-1", BaseEndpoint: aws.String(env.S3.Endpoint), UsePathStyle: true,
		Credentials: credentials.NewStaticCredentialsProvider(env.S3.AccessKey, env.S3.SecretKey, ""),
	})
	if _, err := s3c.DeleteBucket(context.Background(), &s3.DeleteBucketInput{Bucket: aws.String(env.Config.S3.BucketPrefix + "cache")}); err != nil {
		t.Fatalf("delete cache bucket: %v", err)
	}
	body := map[string]any{"name": "no-bucket", "format": "maven", "type": "proxy", "proxy": map[string]any{"upstream_url": "https://example.com/"}}
	expectError(t, admin, http.MethodPost, "/api/v1/repositories", body, http.StatusBadRequest, apperr.Invalid)
	if status := admin.JSON(http.MethodPost, "/api/v1/repositories", map[string]any{"name": "hosted-two", "format": "maven", "type": "hosted"}, nil); status != http.StatusCreated {
		t.Fatalf("create with existing bucket: %d", status)
	}
}

func TestMavenUploadFromPortal(t *testing.T) {
	env, _ := newEnv(t)
	admin := env.Admin(t)
	res := uploadJar(t, admin, "maven-releases", "com.acme", "widget", "1.0.0", "jar-bytes")
	paths := []string{}
	for _, a := range res.Assets {
		paths = append(paths, a.Path)
	}
	if res.Repository != "maven-releases" || strings.Join(paths, ",") != "com/acme/widget/1.0.0/widget-1.0.0.jar,com/acme/widget/1.0.0/widget-1.0.0.pom" {
		t.Fatalf("upload result = %+v", res)
	}
	if res.Assets[0].SHA256 != sha256Hex("jar-bytes") || res.Assets[0].UploadedBy != "admin" || !strings.HasSuffix(res.Assets[0].DownloadURL, "/repository/maven-releases/"+paths[0]) {
		t.Fatalf("asset = %+v", res.Assets[0])
	}
	if status, body := env.Client(t).Get("/repository/maven-releases/" + paths[0]); status != http.StatusOK || string(body) != "jar-bytes" {
		t.Fatalf("download: %d %s", status, body)
	}
	viaGroup := uploadJar(t, admin, "maven-public", "com.acme", "gadget", "2.0", "g")
	if viaGroup.Repository != "maven-releases" {
		t.Fatalf("group upload target = %s", viaGroup.Repository)
	}
	multi := append(coords("com.acme", "bundle", "1.0"),
		field("classifiers", ""), field("extensions", "jar"),
		field("classifiers", "sources"), field("extensions", ""),
		field("classifiers", "dist"),
		file("bundle.jar", "main"), file("bundle-sources.jar", "src"), file("bundle.tar.gz", "tgz"), file("bundle.pom", "<project/>"))
	status, mres, eb := upload(t, admin, "maven-releases", multi...)
	if status != http.StatusCreated || len(mres.Assets) != 4 {
		t.Fatalf("multi upload: %d %+v %+v", status, mres, eb)
	}
	if mres.Assets[1].Path != "com/acme/bundle/1.0/bundle-1.0-sources.jar" || mres.Assets[2].Path != "com/acme/bundle/1.0/bundle-1.0-dist.tar.gz" || mres.Assets[3].Path != "com/acme/bundle/1.0/bundle-1.0.pom" {
		t.Fatalf("multi paths = %+v", mres.Assets)
	}
	status, _, eb = upload(t, admin, "maven-releases", append(coords("com.acme", "widget", "1.0.0"), file("widget.jar", "again"))...)
	if status != http.StatusConflict || eb.Code != string(apperr.Conflict) || eb.Reason != string(apperr.VersionExists) ||
		eb.Details["version"] != "1.0.0" || eb.Details["repository"] != "maven-releases" {
		t.Fatalf("redeploy: %d %+v", status, eb)
	}
	status, _, eb = upload(t, admin, "maven-releases", append(coords("com.acme", "w", "1.0-SNAPSHOT"), file("w.jar", "x"))...)
	if status != http.StatusBadRequest || eb.Reason != string(apperr.SnapshotUpload) || eb.Details["version"] != "1.0-SNAPSHOT" {
		t.Fatalf("snapshot upload: %d %+v", status, eb)
	}
	type failure struct {
		repo   string
		parts  []part
		status int
	}
	failures := map[string]failure{
		"snapshot version":  {"maven-releases", append(coords("com.acme", "w", "1.0-SNAPSHOT"), file("w.jar", "x")), http.StatusBadRequest},
		"missing files":     {"maven-releases", coords("com.acme", "w", "1.0"), http.StatusBadRequest},
		"files before meta": {"maven-releases", append([]part{file("w.jar", "x")}, coords("com.acme", "w", "1.0")...), http.StatusBadRequest},
		"wrong file field":  {"maven-releases", append(coords("com.acme", "w", "1.0"), part{name: "attachment", filename: "w.jar", content: "x"}), http.StatusBadRequest},
		"no extension":      {"maven-releases", append(coords("com.acme", "w", "1.0"), file("README", "x")), http.StatusBadRequest},
		"duplicate files":   {"maven-releases", append(coords("com.acme", "w", "1.1"), file("a.jar", "x"), file("b.jar", "y")), http.StatusBadRequest},
		"huge field":        {"maven-releases", append(coords("com.acme", "w", "1.0"), field("packaging", strings.Repeat("p", 5000))), http.StatusBadRequest},
		"bad coordinates":   {"maven-releases", append(coords("com acme", "w", "1.0"), file("w.jar", "x")), http.StatusBadRequest},
		"proxy target":      {"maven-central", append(coords("com.acme", "w", "1.0"), file("w.jar", "x")), http.StatusMethodNotAllowed},
		"unknown repo":      {"nowhere", append(coords("com.acme", "w", "1.0"), file("w.jar", "x")), http.StatusNotFound},
	}
	for name, f := range failures {
		status, _, eb := upload(t, admin, f.repo, f.parts...)
		if status != f.status {
			t.Errorf("%s: status %d %+v", name, status, eb)
		}
	}
	status, data, _ := admin.Do(http.MethodPost, "/api/v1/repositories/maven-releases/upload", []byte("{}"), http.Header{"Content-Type": {"application/json"}})
	if status != http.StatusBadRequest {
		t.Fatalf("non multipart: %d %s", status, data)
	}
	status, data, _ = admin.Do(http.MethodPost, "/api/v1/repositories/maven-releases/upload", []byte("--xyz\r\nbroken"), http.Header{"Content-Type": {"multipart/form-data; boundary=xyz"}})
	if status != http.StatusBadRequest {
		t.Fatalf("malformed multipart: %d %s", status, data)
	}
	anonStatus, _, anonErr := upload(t, env.Client(t), "maven-releases", append(coords("com.acme", "w", "3.0"), file("w.jar", "x"))...)
	if anonStatus != http.StatusUnauthorized || anonErr.Code != string(apperr.Unauthenticated) {
		t.Fatalf("anonymous upload: %d %+v", anonStatus, anonErr)
	}
	user, _ := newUser(t, env, admin, "plain")
	userStatus, _, userErr := upload(t, user, "maven-releases", append(coords("com.acme", "w", "3.0"), file("w.jar", "x"))...)
	if userStatus != http.StatusForbidden || userErr.Code != string(apperr.Forbidden) {
		t.Fatalf("user upload: %d %+v", userStatus, userErr)
	}
	var audit struct {
		Items []struct {
			Action string `json:"action"`
			Result string `json:"result"`
		} `json:"items"`
	}
	admin.JSON(http.MethodGet, "/api/v1/audit?limit=200", nil, &audit)
	results := map[string]bool{}
	for _, e := range audit.Items {
		if e.Action == "upload" {
			results[e.Result] = true
		}
	}
	if !results["success"] || !results["failure"] {
		t.Fatalf("upload audit = %v", results)
	}
}

func TestBrowseHostedRepositoryWithPagination(t *testing.T) {
	env, _ := newEnv(t)
	admin := env.Admin(t)
	uploadJar(t, admin, "maven-releases", "com.acme", "alpha", "1.0", "a")
	uploadJar(t, admin, "maven-releases", "com.acme", "beta", "1.0", "b")
	uploadJar(t, admin, "maven-releases", "com.acme", "gamma", "1.0", "c")
	anon := env.Client(t)
	var root browsePage
	if status := anon.JSON(http.MethodGet, "/api/v1/repositories/maven-releases/browse", nil, &root); status != http.StatusOK {
		t.Fatalf("browse root: %d", status)
	}
	if len(root.Items) != 1 || root.Items[0].Name != "com" || !root.Items[0].IsDir {
		t.Fatalf("root = %+v", root)
	}
	var first browsePage
	if status := anon.JSON(http.MethodGet, "/api/v1/repositories/maven-releases/browse?path=com/acme/&limit=2", nil, &first); status != http.StatusOK {
		t.Fatalf("browse page 1: %d", status)
	}
	if len(first.Items) != 2 || first.NextCursor == "" || first.Items[0].Name != "alpha" {
		t.Fatalf("page 1 = %+v", first)
	}
	var second browsePage
	if status := anon.JSON(http.MethodGet, "/api/v1/repositories/maven-releases/browse?path=com/acme&limit=2&cursor="+first.NextCursor, nil, &second); status != http.StatusOK {
		t.Fatalf("browse page 2: %d", status)
	}
	if len(second.Items) != 1 || second.Items[0].Name != "gamma" || second.NextCursor != "" {
		t.Fatalf("page 2 = %+v", second)
	}
	var files browsePage
	if status := anon.JSON(http.MethodGet, "/api/v1/repositories/maven-releases/browse?path=com/acme/alpha/1.0", nil, &files); status != http.StatusOK {
		t.Fatalf("browse files: %d", status)
	}
	if len(files.Items) != 2 || files.Items[0].IsDir || files.Items[0].Asset == nil || files.Items[0].Asset.Path != "com/acme/alpha/1.0/alpha-1.0.jar" {
		t.Fatalf("files = %+v", files)
	}
	expectError(t, anon, http.MethodGet, "/api/v1/repositories/maven-releases/browse?path=../etc", nil, http.StatusBadRequest, apperr.Invalid)
	expectError(t, anon, http.MethodGet, "/api/v1/repositories/maven-public/browse", nil, http.StatusBadRequest, apperr.Invalid)
	expectError(t, anon, http.MethodGet, "/api/v1/repositories/nothing/browse", nil, http.StatusNotFound, apperr.NotFound)
}

func TestBrowseProxyRepositoryShowsCachedEntries(t *testing.T) {
	env, up := newUpstreamEnv(t)
	up.PutWithSHA1("org/demo/lib/1.0/lib-1.0.jar", []byte("cached-jar"))
	up.PutWithSHA1("org/demo/lib/1.0/lib-1.0.pom", []byte("<project/>"))
	c := env.Client(t)
	for _, p := range []string{"org/demo/lib/1.0/lib-1.0.jar", "org/demo/lib/1.0/lib-1.0.pom"} {
		if status, body := c.Get("/repository/maven-central/" + p); status != http.StatusOK {
			t.Fatalf("fetch %s through proxy: %d %s", p, status, body)
		}
	}
	if status, _ := c.Get("/repository/maven-central/org/demo/missing/1.0/missing-1.0.jar"); status != http.StatusNotFound {
		t.Fatalf("missing artifact: %d", status)
	}
	var root browsePage
	if status := c.JSON(http.MethodGet, "/api/v1/repositories/maven-central/browse", nil, &root); status != http.StatusOK {
		t.Fatalf("browse proxy root: %d", status)
	}
	if len(root.Items) != 1 || root.Items[0].Name != "org" || !root.Items[0].IsDir || root.Items[0].Path != "org" {
		t.Fatalf("proxy root = %+v", root)
	}
	var leaf browsePage
	if status := c.JSON(http.MethodGet, "/api/v1/repositories/maven-central/browse?path=org/demo/lib/1.0", nil, &leaf); status != http.StatusOK {
		t.Fatalf("browse proxy leaf: %d", status)
	}
	found := false
	for _, e := range leaf.Items {
		if e.Name == "lib-1.0.jar" && e.Asset != nil && e.Asset.SHA256 == sha256Hex("cached-jar") && e.Path == "org/demo/lib/1.0/lib-1.0.jar" {
			found = true
		}
	}
	if !found {
		t.Fatalf("proxy leaf = %+v", leaf)
	}
}

func TestLegacyRepositoryConfigIsReadAndRewritten(t *testing.T) {
	env, _ := newEnv(t)
	admin := env.Admin(t)
	ctx := context.Background()
	query, selectQuery := "UPDATE repository SET config = ? WHERE name = ?", "SELECT config FROM repository WHERE name = ?"
	if testkit.Driver() == sqlstore.Postgres {
		query, selectQuery = "UPDATE repository SET config = $1 WHERE name = $2", "SELECT config FROM repository WHERE name = $1"
	}
	set := func(name, config string) {
		t.Helper()
		if _, err := env.App.Store.DB().ExecContext(ctx, query, config, name); err != nil {
			t.Fatalf("seed legacy config of %s: %v", name, err)
		}
	}
	set("maven-snapshots", `{"visibility":"public","write_policy":"allow_redeploy","version_policy":"snapshot"}`)
	set("go-proxy", `{"visibility":"public","proxy":{"upstream_url":"http://127.0.0.1:1/","mode":"online","sumdb_name":"sum.example.org","sumdb_url":"http://127.0.0.1:1/sumdb/"}}`)
	env.App.Repos.Invalidate()
	var snaps, goProxy repoView
	if status := admin.JSON(http.MethodGet, "/api/v1/repositories/maven-snapshots", nil, &snaps); status != http.StatusOK || snaps.versionPolicy() != "snapshot" {
		t.Fatalf("legacy maven settings = %d %+v", status, snaps.Settings)
	}
	if status := admin.JSON(http.MethodGet, "/api/v1/repositories/go-proxy", nil, &goProxy); status != http.StatusOK || goProxy.Settings == nil || goProxy.Settings.Go == nil ||
		goProxy.Settings.Go.SumDBName != "sum.example.org" || goProxy.Settings.Go.SumDBURL != "http://127.0.0.1:1/sumdb/" {
		t.Fatalf("legacy go settings = %d %+v", status, goProxy.Settings)
	}
	if status := admin.JSON(http.MethodPut, "/api/v1/repositories/maven-snapshots", map[string]any{"visibility": "hidden"}, &snaps); status != http.StatusOK || snaps.versionPolicy() != "snapshot" {
		t.Fatalf("update legacy repository = %d %+v", status, snaps)
	}
	var raw string
	if err := env.App.Store.DB().QueryRowContext(ctx, selectQuery, "maven-snapshots").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var stored map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		t.Fatal(err)
	}
	if _, legacy := stored["version_policy"]; legacy || !strings.Contains(string(stored["settings"]), "snapshot") {
		t.Fatalf("rewritten config = %s", raw)
	}
	var updated repoView
	if status := admin.JSON(http.MethodPut, "/api/v1/repositories/go-proxy", map[string]any{"settings": map[string]any{"go": map[string]any{"sumdb_url": ""}}}, &updated); status != http.StatusOK ||
		updated.Settings == nil || updated.Settings.Go.SumDBName != "sum.example.org" || updated.Settings.Go.SumDBURL != "" {
		t.Fatalf("partial go settings update = %d %+v", status, updated.Settings)
	}
}
