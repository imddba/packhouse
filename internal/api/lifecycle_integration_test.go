//go:build integration

package api_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/testkit"
	"example.com/packhouse/internal/testkit/apptest"
)

const widget = "widget"

func uploadNpm(t *testing.T, c *apptest.Client, repo, name, version, tag string) {
	t.Helper()
	parts := []part{}
	if tag != "" {
		parts = append(parts, field("tag", tag))
	}
	parts = append(parts, part{name: "tarball", filename: name + "-" + version + ".tgz", content: string(testkit.NpmTarball(t, name, version, nil))})
	if status, _, eb := upload(t, c, repo, parts...); status != http.StatusCreated {
		t.Fatalf("upload %s@%s: %d %+v", name, version, status, eb)
	}
}

func componentID(t *testing.T, c *apptest.Client, name string) string {
	t.Helper()
	var page componentPage
	if status := c.JSON(http.MethodGet, "/api/v1/components?q="+name, nil, &page); status != http.StatusOK {
		t.Fatalf("search %s: %d", name, status)
	}
	for _, it := range page.Items {
		if it.Name == name {
			return "/api/v1/components/" + strconv.FormatInt(it.ID, 10)
		}
	}
	t.Fatalf("%s not found in %+v", name, page.Items)
	return ""
}

func versionTags(t *testing.T, c *apptest.Client, base string) map[string][]string {
	t.Helper()
	var page versionPage
	if status := c.JSON(http.MethodGet, base+"/versions", nil, &page); status != http.StatusOK {
		t.Fatalf("versions: %d", status)
	}
	out := map[string][]string{}
	for _, v := range page.Items {
		out[v.Version] = v.Tags
	}
	return out
}

func expectTags(t *testing.T, c *apptest.Client, base string, want map[string]string) {
	t.Helper()
	var detail componentDetail
	if status := c.JSON(http.MethodGet, base, nil, &detail); status != http.StatusOK {
		t.Fatalf("component: %d", status)
	}
	if !maps.Equal(detail.Tags, want) || detail.LatestVersion != want["latest"] {
		t.Fatalf("tags = %v latest %s, want %v", detail.Tags, detail.LatestVersion, want)
	}
	var page componentPage
	if status := c.JSON(http.MethodGet, "/api/v1/components?q="+detail.Name, nil, &page); status != http.StatusOK || len(page.Items) != 1 || page.Items[0].LatestVersion != want["latest"] {
		t.Fatalf("search latest = %d %+v, want %s", status, page.Items, want["latest"])
	}
	byVersion := versionTags(t, c, base)
	for version, tags := range byVersion {
		var expected []string
		for tag, v := range want {
			if v == version {
				expected = append(expected, tag)
			}
		}
		slices.Sort(expected)
		if strings.Join(tags, ",") != strings.Join(expected, ",") {
			t.Fatalf("tags of %s = %v, want %v (all %v)", version, tags, expected, byVersion)
		}
	}
}

func npmDo(t *testing.T, c *apptest.Client, method, path string, body any) int {
	t.Helper()
	var raw []byte
	if body != nil {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			t.Fatal(err)
		}
	}
	status, data, _ := c.Do(method, "/repository/npm-hosted/"+path, raw, http.Header{"Content-Type": {"application/json"}})
	if status >= 300 {
		t.Logf("%s %s: %d %s", method, path, status, data)
	}
	return status
}

func TestNpmDistTagsShowOnTheComponentPage(t *testing.T) {
	env, clk := newEnv(t)
	admin := env.Admin(t)
	for _, v := range []struct{ version, tag string }{{"1.0.0", ""}, {"1.1.0", ""}, {"2.0.0-beta.1", "beta"}} {
		uploadNpm(t, admin, "npm-hosted", widget, v.version, v.tag)
		clk.Advance(time.Minute)
	}
	anon := env.Client(t)
	base := componentID(t, anon, widget)
	expectTags(t, anon, base, map[string]string{"latest": "1.1.0", "beta": "2.0.0-beta.1"})

	npm := env.TokenClient(t, admin.CreateToken("npm", []string{"read", "write", "delete"}, nil))
	if status := npmDo(t, npm, http.MethodPut, "-/package/"+widget+"/dist-tags/stable", "1.0.0"); status != http.StatusCreated {
		t.Fatalf("dist-tag add: %d", status)
	}
	expectTags(t, anon, base, map[string]string{"latest": "1.1.0", "beta": "2.0.0-beta.1", "stable": "1.0.0"})
	if status := npmDo(t, npm, http.MethodDelete, "-/package/"+widget+"/dist-tags/stable", nil); status != http.StatusOK {
		t.Fatalf("dist-tag rm: %d", status)
	}
	expectTags(t, anon, base, map[string]string{"latest": "1.1.0", "beta": "2.0.0-beta.1"})
	if status := npmDo(t, npm, http.MethodPut, "-/package/"+widget+"/dist-tags/latest", "1.0.0"); status != http.StatusCreated {
		t.Fatalf("move latest: %d", status)
	}
	expectTags(t, anon, base, map[string]string{"latest": "1.0.0", "beta": "2.0.0-beta.1"})
	if status := npmDo(t, npm, http.MethodPut, "-/package/"+widget+"/dist-tags/latest", "1.1.0"); status != http.StatusCreated {
		t.Fatalf("move latest back: %d", status)
	}

	remaining := map[string]any{}
	for _, v := range []string{"1.0.0", "2.0.0-beta.1"} {
		remaining[v] = map[string]any{"name": widget, "version": v}
	}
	doc := map[string]any{"_id": widget, "name": widget, "_rev": "1-x", "versions": remaining, "dist-tags": map[string]string{"beta": "2.0.0-beta.1"}}
	if status := npmDo(t, npm, http.MethodPut, widget+"/-rev/1-x", doc); status != http.StatusOK {
		t.Fatalf("unpublish: %d", status)
	}
	expectTags(t, anon, base, map[string]string{"latest": "2.0.0-beta.1", "beta": "2.0.0-beta.1"})
}

type recycleEntry struct {
	ID          int64     `json:"id"`
	Repository  string    `json:"repository"`
	Path        string    `json:"path"`
	ComponentID *int64    `json:"component_id"`
	Package     string    `json:"package"`
	Version     string    `json:"version"`
	DeletedBy   string    `json:"deleted_by"`
	DeletedAt   time.Time `json:"deleted_at"`
	ExpiresAt   time.Time `json:"expires_at"`
	CanPurge    bool      `json:"can_purge"`
}

type recyclePage struct {
	Items      []recycleEntry `json:"items"`
	NextCursor string         `json:"next_cursor"`
}

func recycleBin(t *testing.T, c *apptest.Client, query string) []recycleEntry {
	t.Helper()
	var out []recycleEntry
	cursor := ""
	for range 20 {
		q := query + "&limit=1"
		if cursor != "" {
			q += "&cursor=" + cursor
		}
		var page recyclePage
		if status := c.JSON(http.MethodGet, "/api/v1/recycle-bin?"+q, nil, &page); status != http.StatusOK {
			t.Fatalf("recycle bin %s: %d", query, status)
		}
		out = append(out, page.Items...)
		if cursor = page.NextCursor; cursor == "" {
			break
		}
	}
	return out
}

type versionNotice struct {
	Version string `json:"version"`
	Notice  *struct {
		Kind    string `json:"kind"`
		Message string `json:"message"`
	} `json:"notice"`
}

func notices(t *testing.T, c *apptest.Client, base string) map[string]string {
	t.Helper()
	var page struct {
		Items []versionNotice `json:"items"`
	}
	if status := c.JSON(http.MethodGet, base+"/versions", nil, &page); status != http.StatusOK {
		t.Fatalf("versions: %d", status)
	}
	out := map[string]string{}
	for _, v := range page.Items {
		out[v.Version] = ""
		if v.Notice != nil {
			out[v.Version] = v.Notice.Kind + ": " + v.Notice.Message
		}
	}
	return out
}

func TestDeleteRestoreAndDeprecateVersions(t *testing.T) {
	env, clk := newEnv(t)
	admin := env.Admin(t)
	rcv := newHookReceiver(t)
	hook := map[string]any{"name": "lifecycle", "url": rcv.server.URL, "events": []string{"version.deleted", "version.restored", "version.deprecated", "version.undeprecated"}}
	if status := admin.JSON(http.MethodPost, "/api/v1/webhooks", hook, nil); status != http.StatusCreated {
		t.Fatalf("create webhook: %d", status)
	}
	for _, v := range []struct{ version, tag string }{{"1.0.0", ""}, {"1.1.0", ""}, {"2.0.0-beta.1", "beta"}} {
		uploadNpm(t, admin, "npm-hosted", widget, v.version, v.tag)
		clk.Advance(time.Minute)
	}
	uploadJar(t, admin, "maven-releases", "com.acme", "lib", "1.0", "jar")
	anon := env.Client(t)
	base := componentID(t, anon, widget)
	jarBase := componentID(t, anon, "com.acme:lib")

	writer, _ := newUser(t, env, admin, "writer")
	deleter, _ := newUser(t, env, admin, "deleter")
	for user, action := range map[string]string{"writer": "write", "deleter": "delete"} {
		grant := map[string]string{"subject_type": "user", "subject": user, "repository": "npm-hosted", "action": action}
		if status := admin.JSON(http.MethodPost, "/api/v1/grants", grant, nil); status != http.StatusCreated {
			t.Fatalf("grant %s: %d", user, status)
		}
	}
	for user, want := range map[*apptest.Client]bool{writer: false, deleter: true, admin: true, anon: false} {
		var repo repoView
		if status := user.JSON(http.MethodGet, "/api/v1/repositories/npm-hosted", nil, &repo); status != http.StatusOK || repo.CanDelete == nil || *repo.CanDelete != want {
			t.Fatalf("repository can_delete = %d %v, want %v", status, repo.CanDelete, want)
		}
	}
	var detail struct {
		CanDelete    bool `json:"can_delete"`
		CanDeprecate bool `json:"can_deprecate"`
	}
	for _, tc := range []struct {
		client            *apptest.Client
		base              string
		delete, deprecate bool
	}{{anon, base, false, false}, {writer, base, false, true}, {deleter, base, true, false}, {admin, base, true, true}, {admin, jarBase, true, false}} {
		if status := tc.client.JSON(http.MethodGet, tc.base, nil, &detail); status != http.StatusOK || detail.CanDelete != tc.delete || detail.CanDeprecate != tc.deprecate {
			t.Fatalf("permissions on %s = %d %+v, want delete %v deprecate %v", tc.base, status, detail, tc.delete, tc.deprecate)
		}
	}

	expectError(t, anon, http.MethodDelete, base+"/versions/1.1.0", nil, http.StatusUnauthorized, apperr.Unauthenticated)
	expectError(t, writer, http.MethodDelete, base+"/versions/1.1.0", nil, http.StatusForbidden, apperr.Forbidden)
	writeOnly := env.TokenClient(t, admin.CreateToken("write-only", []string{"read", "write"}, nil))
	expectError(t, writeOnly, http.MethodDelete, base+"/versions/1.1.0", nil, http.StatusForbidden, apperr.Forbidden)
	expectError(t, deleter, http.MethodDelete, base+"/versions/9.9.9", nil, http.StatusNotFound, apperr.NotFound)
	expectError(t, deleter, http.MethodDelete, "/api/v1/components/999999/versions/1.0.0", nil, http.StatusNotFound, apperr.NotFound)

	if status, body, _ := deleter.Do(http.MethodDelete, base+"/versions/1.1.0", nil, nil); status != http.StatusNoContent {
		t.Fatalf("delete version: %d %s", status, body)
	}
	expectError(t, deleter, http.MethodDelete, base+"/versions/1.1.0", nil, http.StatusNotFound, apperr.NotFound)
	expectTags(t, anon, base, map[string]string{"latest": "1.0.0", "beta": "2.0.0-beta.1"})
	if status, body := anon.Get("/repository/npm-hosted/" + widget); status != http.StatusOK || strings.Contains(string(body), `"1.1.0"`) {
		t.Fatalf("packument after delete: %d %s", status, body)
	}
	if status, _ := anon.Get("/repository/npm-hosted/" + widget + "/-/" + widget + "-1.1.0.tgz"); status != http.StatusNotFound {
		t.Fatalf("deleted tarball served: %d", status)
	}

	entries := recycleBin(t, deleter, "component="+strings.TrimPrefix(base, "/api/v1/components/"))
	if len(entries) != 1 {
		t.Fatalf("recycle bin = %+v", entries)
	}
	e := entries[0]
	if e.Repository != "npm-hosted" || e.Package != widget || e.Version != "1.1.0" || e.DeletedBy != "deleter" || e.CanPurge ||
		!e.DeletedAt.Equal(clk.Now()) || !e.ExpiresAt.Equal(clk.Now().Add(7*24*time.Hour)) || e.ComponentID == nil || !strings.HasSuffix(e.Path, ".tgz") {
		t.Fatalf("recycle bin entry = %+v", e)
	}
	if got := recycleBin(t, admin, "package=WIDG"); len(got) != 1 || !got[0].CanPurge {
		t.Fatalf("recycle bin by package for the admin = %+v", got)
	}
	if got := recycleBin(t, admin, "repository=maven-releases"); len(got) != 0 {
		t.Fatalf("recycle bin of another repository = %+v", got)
	}
	if got := recycleBin(t, writer, "repository=npm-hosted"); len(got) != 0 {
		t.Fatalf("recycle bin without delete permission = %+v", got)
	}
	expectError(t, anon, http.MethodGet, "/api/v1/recycle-bin", nil, http.StatusUnauthorized, apperr.Unauthenticated)
	expectError(t, admin, http.MethodGet, "/api/v1/recycle-bin?cursor=!!", nil, http.StatusBadRequest, apperr.Invalid)

	if status, body, _ := admin.Do(http.MethodPut, "/repository/npm-hosted/"+widget+"/-/"+widget+"-1.1.0.tgz", testkit.NpmTarball(t, widget, "1.1.0", nil), nil); status != http.StatusConflict {
		t.Fatalf("republish deleted version: %d %s", status, body)
	}
	expectError(t, writer, http.MethodPost, base+"/versions/1.1.0/restore", nil, http.StatusForbidden, apperr.Forbidden)
	clk.Advance(time.Minute)
	if status, body, _ := deleter.Do(http.MethodPost, base+"/versions/1.1.0/restore", nil, nil); status != http.StatusNoContent {
		t.Fatalf("restore version: %d %s", status, body)
	}
	expectError(t, deleter, http.MethodPost, base+"/versions/1.1.0/restore", nil, http.StatusNotFound, apperr.NotFound)
	expectTags(t, anon, base, map[string]string{"latest": "1.1.0", "beta": "2.0.0-beta.1"})
	if got := recycleBin(t, admin, "package=widget"); len(got) != 0 {
		t.Fatalf("recycle bin after restore = %+v", got)
	}

	expectError(t, writer, http.MethodPut, base+"/versions/1.0.0/deprecation", map[string]string{"message": "  "}, http.StatusBadRequest, apperr.Invalid)
	expectError(t, writer, http.MethodPut, base+"/versions/1.0.0/deprecation", map[string]string{"message": strings.Repeat("x", 1001)}, http.StatusBadRequest, apperr.Invalid)
	expectError(t, admin, http.MethodPut, jarBase+"/versions/1.0/deprecation", map[string]string{"message": "old"}, http.StatusBadRequest, apperr.Invalid)
	readOnly, _ := newUser(t, env, admin, "reader")
	expectError(t, readOnly, http.MethodPut, base+"/versions/1.0.0/deprecation", map[string]string{"message": "old"}, http.StatusForbidden, apperr.Forbidden)
	if status := writer.JSON(http.MethodPut, base+"/versions/1.0.0/deprecation", map[string]string{"message": "use 1.1.0"}, nil); status != http.StatusNoContent {
		t.Fatalf("deprecate: %d", status)
	}
	if status := writer.JSON(http.MethodPut, base+"/versions/1.0.0/deprecation", map[string]string{"message": "use 1.1.0"}, nil); status != http.StatusNoContent {
		t.Fatalf("deprecate again: %d", status)
	}
	if got := notices(t, anon, base); got["1.0.0"] != "deprecated: use 1.1.0" || got["1.1.0"] != "" {
		t.Fatalf("notices = %v", got)
	}
	if status, body := anon.Get("/repository/npm-hosted/" + widget); status != http.StatusOK || !strings.Contains(string(body), `"deprecated":"use 1.1.0"`) {
		t.Fatalf("packument after deprecate: %d %s", status, body)
	}
	if status, body, _ := writer.Do(http.MethodDelete, base+"/versions/1.0.0/deprecation", nil, nil); status != http.StatusNoContent {
		t.Fatalf("undeprecate: %d %s", status, body)
	}
	if got := notices(t, anon, base); got["1.0.0"] != "" {
		t.Fatalf("notices after undeprecate = %v", got)
	}

	var audit auditView
	if status := admin.JSON(http.MethodGet, "/api/v1/audit?limit=200", nil, &audit); status != http.StatusOK {
		t.Fatalf("audit: %d", status)
	}
	actions := map[string]string{}
	for _, e := range audit.Items {
		if strings.HasPrefix(e.Action, "version_") {
			actions[e.Action] = e.Actor + " " + e.Path
		}
	}
	want := map[string]string{
		"version_delete": "deleter widget@1.1.0", "version_restore": "deleter widget@1.1.0",
		"version_deprecate": "writer widget@1.0.0", "version_undeprecate": "writer widget@1.0.0",
	}
	if !maps.Equal(actions, want) {
		t.Fatalf("audit = %v", actions)
	}
	for {
		n, err := env.App.Webhooks.DispatchOnce(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
	}
	types := rcv.types()
	slices.Sort(types)
	if got := strings.Join(types, ","); got != "version.deleted,version.deprecated,version.restored,version.undeprecated" {
		t.Fatalf("webhook events = %s", got)
	}
}
