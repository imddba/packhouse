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
