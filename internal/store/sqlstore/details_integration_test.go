//go:build integration

package sqlstore_test

import (
	"strings"
	"testing"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/testkit"
)

func TestSearchRankingSortAndFilters(t *testing.T) {
	t.Parallel()
	st, clk := newStore(t)
	ctx := t.Context()
	repo := hostedRepo(t, st, "ranked")
	other := hostedRepo(t, st, "other")
	at := func() time.Time { clk.Advance(time.Minute); return clk.Now() }
	lib := publish(t, st, repo.ID, "com/acme/search-lib/1.0/search-lib-1.0.jar", coords("com.acme:search-lib", "1.0"), model.Checksums{}, at())
	exact := publish(t, st, repo.ID, "com/acme/search/1.0/search-1.0.jar", coords("com.acme:search", "1.0"), model.Checksums{}, at())
	research := publish(t, st, repo.ID, "org/x/research/1.0/research-1.0.jar", coords("org.x:research", "1.0"), model.Checksums{}, at())
	publish(t, st, other.ID, "@scope/search/-/search-1.0.tgz", &model.Coordinates{Package: "@scope/search", Namespace: "@scope", Version: "1.0"}, model.Checksums{}, at())

	names := func(p model.Page[model.PackageSummary]) string {
		out := []string{}
		for _, s := range p.Items {
			out = append(out, s.Name)
		}
		return strings.Join(out, ",")
	}
	all := func(q model.SearchQuery) string {
		var out []string
		for range 10 {
			q.Limit = 1
			p, err := st.SearchPackages(ctx, q)
			testkit.NoErr(t, err, "search %+v", q)
			if n := names(p); n != "" {
				out = append(out, n)
			}
			if p.NextCursor == "" {
				break
			}
			q.Cursor = p.NextCursor
		}
		return strings.Join(out, ",")
	}
	for _, c := range []struct {
		name string
		q    model.SearchQuery
		want string
	}{
		{"ranked", model.SearchQuery{Text: "Search"}, "@scope/search,com.acme:search,com.acme:search-lib,org.x:research"},
		{"single character", model.SearchQuery{Text: "h"}, "@scope/search,org.x:research,com.acme:search,com.acme:search-lib"},
		{"punctuation only", model.SearchQuery{Text: ":s"}, "com.acme:search,com.acme:search-lib"},
		{"namespace", model.SearchQuery{Namespace: "com.acme"}, "com.acme:search,com.acme:search-lib"},
		{"name", model.SearchQuery{Name: "search"}, "@scope/search,com.acme:search"},
		{"namespace and name", model.SearchQuery{Namespace: "@scope", Name: "search"}, "@scope/search"},
		{"repository", model.SearchQuery{Text: "search", Repositories: []int64{repo.ID}}, "com.acme:search,com.acme:search-lib,org.x:research"},
		{"no match", model.SearchQuery{Text: "zzz"}, ""},
	} {
		if got := all(c.q); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}

	testkit.NoErr(t, st.RecordDownloads(ctx, []model.DownloadCount{
		{RepositoryID: repo.ID, AssetID: lib.ID, Count: 5, At: clk.Now()},
		{RepositoryID: repo.ID, AssetID: research.ID, Count: 2, At: clk.Now()},
	}), "record downloads")
	if got := all(model.SearchQuery{Text: "search", Sort: model.SortDownloads}); got != "com.acme:search-lib,org.x:research,@scope/search,com.acme:search" {
		t.Errorf("by downloads: %q", got)
	}
	page, err := st.SearchPackages(ctx, model.SearchQuery{Name: "search-lib"})
	testkit.NoErr(t, err, "search-lib")
	if s := page.Items[0]; s.DownloadCount != 5 || s.LastDownloadedAt == nil || !s.LastDownloadedAt.Equal(clk.Now()) {
		t.Fatalf("download totals: %+v", s)
	}
	pkg, err := st.GetPackage(ctx, *lib.PackageID)
	testkit.NoErr(t, err, "package")
	if pkg.DownloadCount != 5 || pkg.LastDownloadedAt == nil {
		t.Fatalf("package totals: %+v", pkg)
	}

	for _, c := range []struct {
		cursor string
		sort   model.SearchSort
	}{{"ZHwxfDI", model.SortRelevance}, {"cnwxfDJ8Mw", model.SortDownloads}, {"cnx4fDF8Mg", model.SortRelevance}, {"!!", model.SortRelevance}} {
		_, err := st.SearchPackages(ctx, model.SearchQuery{Cursor: c.cursor, Sort: c.sort})
		wantCode(t, err, apperr.Invalid)
	}

	testkit.NoErr(t, st.SaveVersionDetails(ctx, *exact.VersionID, model.VersionDetails{Description: "Exact match"}, clk.Now()), "details")
	summary, err := st.GetPackageSummary(ctx, *exact.PackageID)
	testkit.NoErr(t, err, "summary")
	testkit.NoErr(t, st.SetLatestVersion(ctx, summary.ID, summary.Revision, "1.0"), "latest version")
	summary, err = st.GetPackageSummary(ctx, *exact.PackageID)
	testkit.NoErr(t, err, "summary")
	if summary.Description != "Exact match" || summary.LatestVersion != "1.0" || summary.RepositoryName != "ranked" || summary.VersionCount != 1 {
		t.Fatalf("summary: %+v", summary)
	}
	_, err = st.GetPackageSummary(ctx, 999999)
	wantCode(t, err, apperr.NotFound)
}

func TestSearchByKeyword(t *testing.T) {
	t.Parallel()
	st, clk := newStore(t)
	ctx := t.Context()
	repo := hostedRepo(t, st, "keywords")
	at := func() time.Time { clk.Advance(time.Minute); return clk.Now() }
	named := publish(t, st, repo.ID, "org/x/logging-core/1.0/logging-core-1.0.jar", coords("org.x:logging-core", "1.0"), model.Checksums{}, at())
	tagged := publish(t, st, repo.ID, "org/x/slf/1.0/slf-1.0.jar", coords("org.x:slf", "1.0"), model.Checksums{}, at())
	older := publish(t, st, repo.ID, "org/x/journal/1.0/journal-1.0.jar", coords("org.x:journal", "1.0"), model.Checksums{}, at())
	newer := publish(t, st, repo.ID, "org/x/journal/2.0/journal-2.0.jar", coords("org.x:journal", "2.0"), model.Checksums{}, at())
	hidden := publish(t, st, repo.ID, "org/x/gone/1.0/gone-1.0.jar", coords("org.x:gone", "1.0"), model.Checksums{}, at())
	save := func(a model.Asset, keywords ...string) {
		t.Helper()
		testkit.NoErr(t, st.SaveVersionDetails(ctx, *a.VersionID, model.VersionDetails{Keywords: keywords}, clk.Now()), "details")
	}
	save(named, "logging")
	save(tagged, "Logging", "LOGGING", "facade", strings.Repeat("k", 65))
	save(older, "logging")
	save(newer, "journal")
	save(hidden, "logging")
	_, err := st.MarkVersionAssetsDeleted(ctx, *hidden.VersionID, clk.Now(), "test")
	testkit.NoErr(t, err, "delete")
	search := func(q model.SearchQuery) string {
		p, err := st.SearchPackages(ctx, q)
		testkit.NoErr(t, err, "search %+v", q)
		out := []string{}
		for _, s := range p.Items {
			out = append(out, s.Name)
		}
		return strings.Join(out, ",")
	}
	for _, c := range []struct {
		name string
		q    model.SearchQuery
		want string
	}{
		{"name matches before keywords, newest first", model.SearchQuery{Text: "Logging"}, "org.x:logging-core,org.x:journal,org.x:slf"},
		{"keyword only", model.SearchQuery{Text: "facade"}, "org.x:slf"},
		{"keyword and name filter", model.SearchQuery{Text: "logging", Name: "slf"}, "org.x:slf"},
		{"keyword and repository", model.SearchQuery{Text: "logging", Repositories: []int64{repo.ID + 1000}}, ""},
		{"keywords match whole", model.SearchQuery{Text: "faca"}, ""},
		{"too long for a keyword", model.SearchQuery{Text: strings.Repeat("k", 65)}, ""},
	} {
		if got := search(c.q); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
	p, err := st.SearchPackages(ctx, model.SearchQuery{Text: "logging", Limit: 2})
	testkit.NoErr(t, err, "first page")
	rest, err := st.SearchPackages(ctx, model.SearchQuery{Text: "logging", Limit: 2, Cursor: p.NextCursor})
	testkit.NoErr(t, err, "next page")
	if len(p.Items) != 2 || len(rest.Items) != 1 || rest.Items[0].Name != "org.x:slf" || rest.NextCursor != "" {
		t.Fatalf("pages = %+v / %+v", p.Items, rest.Items)
	}
	save(tagged)
	if got := search(model.SearchQuery{Text: "facade"}); got != "" {
		t.Errorf("replaced keywords still match: %q", got)
	}
}

func TestVersionDetailsAndSummaries(t *testing.T) {
	t.Parallel()
	st, clk := newStore(t)
	ctx := t.Context()
	repo := hostedRepo(t, st, "details")
	jar := publish(t, st, repo.ID, "g/a/1.0/a-1.0.jar", coords("g:a", "1.0"), model.Checksums{}, clk.Now())
	pom := publish(t, st, repo.ID, "g/a/1.0/a-1.0.pom", coords("g:a", "1.0"), model.Checksums{}, clk.Now())
	clk.Advance(time.Minute)
	v2 := publish(t, st, repo.ID, "g/a/2.0/a-2.0.jar", coords("g:a", "2.0"), model.Checksums{}, clk.Now())
	purged := publish(t, st, repo.ID, "g/a/3.0/a-3.0.jar", coords("g:a", "3.0"), model.Checksums{}, clk.Now())
	_, err := st.MarkVersionPurged(ctx, *purged.VersionID, clk.Now())
	testkit.NoErr(t, err, "purge")
	testkit.NoErr(t, st.RecordDownloads(ctx, []model.DownloadCount{{RepositoryID: repo.ID, AssetID: jar.ID, Count: 3, At: clk.Now()}}), "downloads")

	empty, err := st.GetVersionDetails(ctx, *jar.VersionID)
	testkit.NoErr(t, err, "missing details")
	if empty.Description != "" || empty.Dependencies != nil {
		t.Fatalf("missing details: %+v", empty)
	}
	want := model.VersionDetails{
		Description: "A library", License: "MIT", Homepage: "https://example.com", RepositoryURL: "https://git.example.com/g/a",
		ReadmeHTML: "<p>hi</p>", ReadmeTruncated: true, Deprecated: "use b",
		Dependencies: []model.Dependency{{Name: "g:b", Version: "1.0", Scope: "test"}},
		Retractions:  []model.Retraction{{Low: "v1.0.0", High: "v1.0.1", Rationale: "broken"}},
	}
	testkit.NoErr(t, st.SaveVersionDetails(ctx, *jar.VersionID, model.VersionDetails{Description: "old"}, clk.Now()), "save")
	testkit.NoErr(t, st.SaveVersionDetails(ctx, *jar.VersionID, want, clk.Now()), "overwrite")
	got, err := st.GetVersionDetails(ctx, *jar.VersionID)
	testkit.NoErr(t, err, "get details")
	if got.Description != want.Description || got.License != want.License || got.Homepage != want.Homepage || got.RepositoryURL != want.RepositoryURL ||
		got.ReadmeHTML != want.ReadmeHTML || !got.ReadmeTruncated || got.Deprecated != "use b" || len(got.Dependencies) != 1 ||
		got.Dependencies[0] != want.Dependencies[0] || len(got.Retractions) != 1 || got.Retractions[0] != want.Retractions[0] {
		t.Fatalf("details = %+v", got)
	}

	keys, err := st.ListVersionKeys(ctx, *jar.PackageID)
	testkit.NoErr(t, err, "keys")
	if len(keys) != 2 || keys[0].Metadata != nil {
		t.Fatalf("keys = %+v", keys)
	}
	sums, err := st.VersionSummaries(ctx, []int64{*jar.VersionID, *v2.VersionID})
	testkit.NoErr(t, err, "summaries")
	byVersion := map[string]model.VersionSummary{}
	for _, s := range sums {
		byVersion[s.Version.Version] = s
	}
	if s := byVersion["1.0"]; s.FileCount != 2 || s.TotalSize != jar.Size+pom.Size || s.DownloadCount != 3 || s.PublishedBy == "" && s.Status != model.VersionNormal {
		t.Fatalf("summary 1.0 = %+v", s)
	}
	if s := byVersion["2.0"]; s.FileCount != 1 || s.DownloadCount != 0 {
		t.Fatalf("summary 2.0 = %+v", s)
	}
	if none, err := st.VersionSummaries(ctx, nil); err != nil || none != nil {
		t.Fatalf("empty summaries = %v %v", none, err)
	}
	files, err := st.ListVersionFiles(ctx, *jar.VersionID, 1)
	testkit.NoErr(t, err, "files")
	if len(files) != 1 || files[0].Path != jar.Path {
		t.Fatalf("files = %+v", files)
	}
}

func TestRepositoryStats(t *testing.T) {
	t.Parallel()
	st, clk := newStore(t)
	ctx := t.Context()
	repo := hostedRepo(t, st, "stats")
	empty := hostedRepo(t, st, "empty")
	a := publish(t, st, repo.ID, "g/a/1.0/a-1.0.jar", coords("g:a", "1.0"), model.Checksums{}, clk.Now())
	publish(t, st, repo.ID, "g/a/1.0/a-1.0.pom", coords("g:a", "1.0"), model.Checksums{}, clk.Now())
	b := publish(t, st, repo.ID, "g/b/1.0/b-1.0.jar", coords("g:b", "1.0"), model.Checksums{}, clk.Now())
	gone := publish(t, st, repo.ID, "g/c/1.0/c-1.0.jar", coords("g:c", "1.0"), model.Checksums{}, clk.Now())
	testkit.NoErr(t, st.MarkAssetDeleted(ctx, repo.ID, gone.ID, clk.Now(), "tester"), "delete")
	stats, err := st.ComputeRepositoryStats(ctx, repo.ID, clk.Now())
	testkit.NoErr(t, err, "compute")
	if stats.Packages != 2 || stats.Files != 3 || stats.Bytes != a.Size+b.Size+int64(len("g/a/1.0/a-1.0.pom")) {
		t.Fatalf("stats = %+v", stats)
	}
	clk.Advance(time.Hour)
	_, err = st.ComputeRepositoryStats(ctx, empty.ID, clk.Now())
	testkit.NoErr(t, err, "compute empty")
	_, err = st.ComputeRepositoryStats(ctx, repo.ID, clk.Now())
	testkit.NoErr(t, err, "recompute")
	all, err := st.ListRepositoryStats(ctx)
	testkit.NoErr(t, err, "list")
	if len(all) != 2 || all[repo.ID].Files != 3 || !all[repo.ID].ComputedAt.Equal(clk.Now()) || all[empty.ID].Packages != 0 {
		t.Fatalf("all stats = %+v", all)
	}
}
