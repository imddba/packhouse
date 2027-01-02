//go:build integration

package api_test

import (
	"archive/zip"
	"bytes"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/testkit/apptest"
)

const searchPOM = `<?xml version="1.0" encoding="UTF-8"?>
<project>
  <modelVersion>4.0.0</modelVersion>
  <groupId>com.acme</groupId>
  <artifactId>search</artifactId>
  <version>VERSION</version>
  <description>Search core</description>
  <url>https://docs.example.com/search</url>
  <licenses><license><name>Apache-2.0</name></license></licenses>
  <scm><url>https://git.example.com/acme/search</url></scm>
  <properties><dep.version>1.2.3</dep.version></properties>
  <dependencies>
    <dependency><groupId>org.dep</groupId><artifactId>core</artifactId><version>${dep.version}</version></dependency>
    <dependency><groupId>junit</groupId><artifactId>junit</artifactId><version>4.13</version><scope>test</scope></dependency>
  </dependencies>
</project>`

func searchNames(t *testing.T, c *apptest.Client, query url.Values) []string {
	t.Helper()
	var names []string
	cursor := ""
	for range 10 {
		q := url.Values{}
		for k, v := range query {
			q[k] = v
		}
		q.Set("limit", "1")
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var page componentPage
		if status := c.JSON(http.MethodGet, "/api/v1/components?"+q.Encode(), nil, &page); status != http.StatusOK {
			t.Fatalf("search %v: %d", query, status)
		}
		for _, it := range page.Items {
			names = append(names, it.Name)
		}
		if cursor = page.NextCursor; cursor == "" {
			break
		}
	}
	return names
}

func TestComponentRankingFiltersAndDetails(t *testing.T) {
	env, clk := newEnv(t)
	admin := env.Admin(t)
	for _, v := range []string{"2.0", "2.1-RC1"} {
		pom := strings.ReplaceAll(searchPOM, "VERSION", v)
		status, _, eb := upload(t, admin, "maven-releases", append(coords("com.acme", "search", v), file("search.jar", "jar"+v), file("search.pom", pom))...)
		if status != http.StatusCreated {
			t.Fatalf("upload search %s: %d %+v", v, status, eb)
		}
		clk.Advance(time.Minute)
	}
	uploadJar(t, admin, "maven-releases", "com.acme", "search-lib", "1.0", "lib")
	clk.Advance(time.Minute)
	uploadJar(t, admin, "maven-releases", "org.other", "research-kit", "1.0", "kit")
	anon := env.Client(t)

	for _, tc := range []struct {
		query url.Values
		want  string
	}{
		{url.Values{"q": {"search"}}, "com.acme:search,com.acme:search-lib,org.other:research-kit"},
		{url.Values{}, "org.other:research-kit,com.acme:search-lib,com.acme:search"},
		{url.Values{"q": {"g:com.acme"}}, "com.acme:search-lib,com.acme:search"},
		{url.Values{"q": {"a:search"}}, "com.acme:search"},
		{url.Values{"q": {"g:org.other kit"}}, "org.other:research-kit"},
		{url.Values{"repository": {"maven-public"}, "q": {"search"}}, "com.acme:search,com.acme:search-lib,org.other:research-kit"},
		{url.Values{"repository": {"maven-central"}}, ""},
		{url.Values{"repository": {"no-such-repo"}}, ""},
		{url.Values{"format": {"npm"}}, ""},
		{url.Values{"format": {"maven"}, "q": {"acme"}}, "com.acme:search-lib,com.acme:search"},
		{url.Values{"sort": {"downloads"}, "q": {"search"}}, "org.other:research-kit,com.acme:search-lib,com.acme:search"},
	} {
		if got := strings.Join(searchNames(t, anon, tc.query), ","); got != tc.want {
			t.Errorf("search %v = %s, want %s", tc.query, got, tc.want)
		}
	}
	expectError(t, anon, http.MethodGet, "/api/v1/components?sort=size", nil, http.StatusBadRequest, apperr.Invalid)
	expectError(t, anon, http.MethodGet, "/api/v1/components?sort=downloads&cursor=cjEyMw", nil, http.StatusBadRequest, apperr.Invalid)

	var page componentPage
	if status := anon.JSON(http.MethodGet, "/api/v1/components?q=a:search", nil, &page); status != http.StatusOK || len(page.Items) != 1 {
		t.Fatalf("search = %d %+v", status, page)
	}
	if page.Items[0].LatestVersion != "2.0" || page.Items[0].Description != "Search core" {
		t.Fatalf("search summary = %+v", page.Items[0])
	}
	base := "/api/v1/components/" + strconv.FormatInt(page.Items[0].ID, 10)
	var detail componentDetail
	if status := anon.JSON(http.MethodGet, base, nil, &detail); status != http.StatusOK {
		t.Fatalf("detail: %d", status)
	}
	d := detail.Details
	if detail.LatestVersion != "2.0" || detail.Description != "Search core" || d == nil || d.License != "Apache-2.0" ||
		d.Homepage != "https://docs.example.com/search" || d.RepositoryURL != "https://git.example.com/acme/search" || d.ReadmeHTML != "" {
		t.Fatalf("detail = %+v %+v", detail, d)
	}
	if len(d.Dependencies) != 2 || d.Dependencies[0].Name != "org.dep:core" || d.Dependencies[0].Version != "1.2.3" || d.Dependencies[1].Scope != "test" {
		t.Fatalf("dependencies = %+v", d.Dependencies)
	}
	var versions versionPage
	if status := anon.JSON(http.MethodGet, base+"/versions", nil, &versions); status != http.StatusOK || len(versions.Items) != 2 {
		t.Fatalf("versions: %d %+v", status, versions)
	}
	if v := versions.Items[0]; v.Version != "2.1-RC1" || !v.Prerelease || versions.Items[1].Prerelease || len(v.Tags) != 0 {
		t.Fatalf("versions = %+v", versions.Items)
	}
	var ver versionDetail
	if status := admin.JSON(http.MethodGet, base+"/versions/2.1-RC1", nil, &ver); status != http.StatusOK || !ver.CanDelete || ver.Details.Description != "Search core" || ver.FileCount != 2 {
		t.Fatalf("version detail: %d %+v", status, ver)
	}
}

func TestPathPrefixGrantLimitsComponentsSearchAndBrowse(t *testing.T) {
	env, _ := newEnv(t)
	admin := env.Admin(t)
	if status := admin.JSON(http.MethodPost, "/api/v1/repositories", map[string]any{"name": "team-private", "format": "maven", "type": "hosted", "visibility": "private"}, nil); status != http.StatusCreated {
		t.Fatalf("create repo: %d", status)
	}
	uploadJar(t, admin, "team-private", "com.acme", "lib", "1.0", "mine")
	uploadJar(t, admin, "team-private", "org.other", "secret", "1.0", "theirs")
	user, _ := newUser(t, env, admin, "dev1", "devs")
	if status := admin.JSON(http.MethodPost, "/api/v1/grants", map[string]any{"subject_type": "group", "subject": "devs", "repository": "team-private", "path_prefix": "com/acme/", "action": "read"}, nil); status != http.StatusCreated {
		t.Fatalf("create grant: %d", status)
	}

	if got := strings.Join(searchNames(t, user, url.Values{"repository": {"team-private"}}), ","); got != "com.acme:lib" {
		t.Fatalf("search as prefix user = %q", got)
	}
	if got := strings.Join(searchNames(t, admin, url.Values{"repository": {"team-private"}}), ","); got != "org.other:secret,com.acme:lib" {
		t.Fatalf("search as admin = %q", got)
	}
	var all componentPage
	if status := admin.JSON(http.MethodGet, "/api/v1/components?repository=team-private", nil, &all); status != http.StatusOK || len(all.Items) != 2 {
		t.Fatalf("admin search: %d %+v", status, all)
	}
	for _, it := range all.Items {
		base := "/api/v1/components/" + strconv.FormatInt(it.ID, 10)
		if it.Name == "com.acme:lib" {
			var d componentDetail
			if status := user.JSON(http.MethodGet, base, nil, &d); status != http.StatusOK || d.CanDelete {
				t.Fatalf("own component: %d %+v", status, d)
			}
			continue
		}
		expectError(t, user, http.MethodGet, base, nil, http.StatusNotFound, apperr.NotFound)
		expectError(t, user, http.MethodGet, base+"/versions", nil, http.StatusNotFound, apperr.NotFound)
		expectError(t, user, http.MethodGet, base+"/versions/1.0", nil, http.StatusNotFound, apperr.NotFound)
	}

	browse := func(dir string) []string {
		var page browsePage
		if status := user.JSON(http.MethodGet, "/api/v1/repositories/team-private/browse?path="+url.QueryEscape(dir), nil, &page); status != http.StatusOK {
			t.Fatalf("browse %q: %d", dir, status)
		}
		var names []string
		for _, e := range page.Items {
			names = append(names, e.Name)
		}
		return names
	}
	if got := strings.Join(browse(""), ","); got != "com" {
		t.Fatalf("browse root = %q", got)
	}
	if got := strings.Join(browse("org/other/secret/1.0"), ","); got != "" {
		t.Fatalf("browse outside prefix = %q", got)
	}
	if got := browse("com/acme/lib/1.0"); len(got) == 0 {
		t.Fatal("browse inside prefix is empty")
	}
}

func moduleZip(t *testing.T, root string, files map[string]string) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(root + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func TestGoReadmeServesReferencedFilesFromTheModuleZip(t *testing.T) {
	env, _ := newEnv(t)
	admin := env.Admin(t)
	const mod, version = "example.com/docs", "v1.0.0"
	zipBody := moduleZip(t, mod+"@"+version+"/", map[string]string{
		"go.mod":        "module " + mod + "\n",
		"README.md":     "# Docs\n\n[guide](docs/guide.md) [tool](bin/tool.exe) ![logo](img/logo.svg) ![big](big.png)\n",
		"docs/guide.md": "# Guide\n",
		"bin/tool.exe":  "MZ",
		"img/logo.svg":  `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`,
		"big.png":       strings.Repeat("0", 17<<20),
	})
	status, _, eb := upload(t, admin, "go-hosted", field("module", mod), field("version", version), part{name: "zip", filename: "docs.zip", content: zipBody})
	if status != http.StatusCreated {
		t.Fatalf("upload module: %d %+v", status, eb)
	}
	var page componentPage
	if status := admin.JSON(http.MethodGet, "/api/v1/components?q="+url.QueryEscape(mod), nil, &page); status != http.StatusOK || len(page.Items) != 1 {
		t.Fatalf("search = %d %+v", status, page)
	}
	base := "/api/v1/components/" + strconv.FormatInt(page.Items[0].ID, 10) + "/versions/" + version
	var ver versionDetail
	if status := admin.JSON(http.MethodGet, base, nil, &ver); status != http.StatusOK {
		t.Fatalf("version detail: %d", status)
	}
	for _, want := range []string{base + "/files?path=docs%2Fguide.md", base + "/files?path=img%2Flogo.svg", base + "/files?path=bin%2Ftool.exe"} {
		if !strings.Contains(ver.Details.ReadmeHTML, `"`+want+`"`) {
			t.Fatalf("README lacks %s:\n%s", want, ver.Details.ReadmeHTML)
		}
	}

	status, body, hdr := admin.Do(http.MethodGet, base+"/files?path=docs%2Fguide.md", nil, nil)
	if status != http.StatusOK || string(body) != "# Guide\n" || hdr.Get("Content-Type") != "text/plain; charset=utf-8" || hdr.Get("Content-Disposition") != "" {
		t.Fatalf("guide = %d %q %v", status, body, hdr)
	}
	status, body, hdr = admin.Do(http.MethodGet, base+"/files?path=img%2Flogo.svg", nil, nil)
	if status != http.StatusOK || !strings.Contains(string(body), "<svg") || hdr.Get("Content-Type") != "image/svg+xml" ||
		!strings.HasPrefix(hdr.Get("Content-Security-Policy"), "sandbox;") || hdr.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("logo = %d %v", status, hdr)
	}
	status, _, hdr = admin.Do(http.MethodGet, base+"/files?path=bin%2Ftool.exe", nil, nil)
	if status != http.StatusOK || hdr.Get("Content-Type") != "application/octet-stream" || hdr.Get("Content-Disposition") != `attachment; filename=tool.exe` {
		t.Fatalf("tool = %d %v", status, hdr)
	}
	expectError(t, admin, http.MethodGet, base+"/files?path=big.png", nil, http.StatusRequestEntityTooLarge, apperr.TooLarge)
	expectError(t, admin, http.MethodGet, base+"/files?path=docs%2Fnone.md", nil, http.StatusNotFound, apperr.NotFound)
	expectError(t, admin, http.MethodGet, base+"/files?path=..%2Fother%40v1.0.0%2Fgo.mod", nil, http.StatusBadRequest, apperr.Invalid)
	expectError(t, admin, http.MethodGet, "/api/v1/components/"+strconv.FormatInt(page.Items[0].ID, 10)+"/versions/v9.9.9/files?path=go.mod", nil, http.StatusNotFound, apperr.NotFound)

	jar := uploadJar(t, admin, "maven-releases", "com.acme", "files", "1.0", "jar")
	if status := admin.JSON(http.MethodGet, "/api/v1/components?q=a:files", nil, &page); status != http.StatusOK || len(page.Items) != 1 {
		t.Fatalf("maven search = %d %+v %+v", status, page, jar)
	}
	expectError(t, admin, http.MethodGet, "/api/v1/components/"+strconv.FormatInt(page.Items[0].ID, 10)+"/versions/1.0/files?path=files-1.0.jar", nil, http.StatusNotFound, apperr.NotFound)
}
