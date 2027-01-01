//go:build integration

package api_test

import (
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
	if page.Items[0].LatestVersion != "2.1-RC1" {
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
