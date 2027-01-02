//go:build integration

package formattest

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/format"
	"example.com/packhouse/internal/store/sqlstore"
)

type cachedSummary struct {
	ID            int64  `json:"id"`
	Repository    string `json:"repository"`
	Name          string `json:"name"`
	LatestVersion string `json:"latest_version"`
	Cached        bool   `json:"cached"`
}

type cachedDetail struct {
	cachedSummary
	UpstreamURL  string `json:"upstream_url"`
	CanDelete    bool   `json:"can_delete"`
	CanDeprecate bool   `json:"can_deprecate"`
	VersionCount int    `json:"version_count"`
}

func (s *suite) search(t *testing.T, repo, q string) []cachedSummary {
	t.Helper()
	var page struct {
		Items []cachedSummary `json:"items"`
	}
	path := "/api/v1/components?q=" + url.QueryEscape(q)
	if repo != "" {
		path += "&repository=" + url.QueryEscape(repo)
	}
	if status := s.admin.JSON(http.MethodGet, path, nil, &page); status != http.StatusOK {
		t.Fatalf("search %s: status %d", path, status)
	}
	return page.Items
}

func (s *suite) cachedPackages(t *testing.T) {
	ctx := t.Context()
	if _, ok := s.module.(format.CacheIndex); !ok {
		t.Skipf("format %s does not index proxy caches", s.fx.Format())
	}
	p := s.fx.Package("cached", "remote", s.fx.Versions()[0])
	s.publish(t, p)
	files := s.fx.Publish(t, p)
	if up, ok := s.fx.(UpstreamFiles); ok {
		files = up.UpstreamFiles(t, p)
	}
	main := s.fx.Main(t, p)
	for _, f := range append(files, main) {
		s.upstream.PutWithSHA1(f.Path, f.Body)
	}
	fetched := []string{}
	for _, f := range append(files, main) {
		if slices.Contains(fetched, f.Path) {
			continue
		}
		if r := s.repo(t, http.MethodGet, s.proxy, f.Path, nil); r.status == http.StatusOK {
			fetched = append(fetched, f.Path)
		}
	}
	if len(fetched) == 0 || fetched[len(fetched)-1] != main.Path {
		t.Fatalf("proxy did not serve %s: fetched %v", main.Path, fetched)
	}
	name := s.fx.ComponentName(p)
	if items := s.search(t, s.proxy, name); len(items) != 0 {
		t.Fatalf("cached package is searchable before the fills are flushed: %+v", items)
	}
	res, err := s.env.App.Jobs.FlushCacheFills(ctx)
	if err != nil || res.Indexed == 0 || res.Failed != 0 {
		t.Fatalf("flush cache fills: %+v %v", res, err)
	}
	items := s.search(t, s.proxy, name)
	if len(items) != 1 || items[0].Name != name || !items[0].Cached || items[0].LatestVersion != p.Version {
		t.Fatalf("search in the proxy = %+v", items)
	}
	id := items[0].ID
	var extracted int
	if err := s.env.App.Store.DB().QueryRowContext(ctx, s.rebind("SELECT count(*) FROM version_details d JOIN version v ON v.id = d.version_id WHERE v.package_id = ?"), id).Scan(&extracted); err != nil || extracted != 1 {
		t.Fatalf("details of the cached version: %d rows, %v", extracted, err)
	}
	var detail cachedDetail
	if status := s.admin.JSON(http.MethodGet, "/api/v1/components/"+strconv.FormatInt(id, 10), nil, &detail); status != http.StatusOK {
		t.Fatalf("component %d: status %d", id, status)
	}
	if !detail.Cached || detail.UpstreamURL != s.upstream.URL || detail.CanDelete || detail.CanDeprecate || detail.VersionCount != 1 {
		t.Fatalf("cached component = %+v", detail)
	}
	var version struct {
		FileCount int `json:"file_count"`
		Assets    []struct {
			Path string `json:"path"`
		} `json:"assets"`
	}
	path := "/api/v1/components/" + strconv.FormatInt(id, 10) + "/versions/" + url.PathEscape(p.Version)
	if status := s.admin.JSON(http.MethodGet, path, nil, &version); status != http.StatusOK || version.FileCount == 0 {
		t.Fatalf("cached version: status %d %+v", status, version)
	}
	listed := false
	for _, a := range version.Assets {
		listed = listed || a.Path == main.Path
	}
	if !listed {
		t.Fatalf("cached version does not list %s: %+v", main.Path, version.Assets)
	}
	if again, err := s.env.App.Jobs.IndexCache(ctx, []engine.CacheFill{{RepositoryID: s.repoIDOf(t, s.proxy), EntryID: 0, Path: main.Path}}, true); err != nil || again.Indexed != 0 {
		t.Fatalf("indexing a missing entry: %+v %v", again, err)
	}

	all := s.search(t, "", name)
	if len(all) != 2 || all[0].Repository != s.hosted || all[1].Repository != s.proxy {
		t.Fatalf("global search should list the hosted package before the cached one: %+v", all)
	}
	grouped := s.search(t, s.group, name)
	shield := s.env.App.Formats.SameNameShieldDefault(s.fx.Format())
	switch {
	case shield && (len(grouped) != 1 || grouped[0].Repository != s.hosted):
		t.Fatalf("the group shields the cached package behind the hosted one: %+v", grouped)
	case !shield && (len(grouped) != 2 || grouped[0].Repository != s.hosted):
		t.Fatalf("the group lists the hosted package first: %+v", grouped)
	}

	repo, err := s.env.App.Store.GetRepository(ctx, s.proxy)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range fetched {
		if _, err := s.env.App.Engine.PurgeCache(ctx, engine.PurgeRequest{Repo: repo, Path: f, Actor: "contract"}); err != nil {
			t.Fatalf("purge %s: %v", f, err)
		}
	}
	if items := s.search(t, s.proxy, name); len(items) != 0 {
		t.Fatalf("purged package is still searchable: %+v", items)
	}
	if status, _ := s.admin.Get("/api/v1/components/" + strconv.FormatInt(id, 10)); status != http.StatusNotFound {
		t.Fatalf("purged cached component: status %d", status)
	}
}

func (s *suite) repoIDOf(t *testing.T, name string) int64 {
	t.Helper()
	repo, err := s.env.App.Store.GetRepository(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}
	return repo.ID
}

func (s *suite) rebind(query string) string {
	if s.env.App.Store.Driver() == sqlstore.Postgres {
		return strings.Replace(query, "?", "$1", 1)
	}
	return query
}
