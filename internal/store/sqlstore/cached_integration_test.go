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

func TestCachedFilesIndexProxyPackages(t *testing.T) {
	t.Parallel()
	st, clk := newStore(t)
	ctx := t.Context()
	hosted := hostedRepo(t, st, "hosted")
	proxy := hostedRepo(t, st, "remote")
	entry := func(path string, negative bool) model.ProxyEntry {
		t.Helper()
		e, err := st.SaveProxyEntry(ctx, model.ProxyEntry{RepositoryID: proxy.ID, Path: path, Negative: negative, Size: 3, SHA256: sha('c', 64), FetchedAt: clk.Now()})
		testkit.NoErr(t, err, "save %s", path)
		return e
	}
	record := func(e model.ProxyEntry, version string) (int64, bool) {
		t.Helper()
		clk.Advance(time.Minute)
		id, linked, err := st.RecordCachedFile(ctx, model.CachedFile{
			RepositoryID: proxy.ID, EntryID: e.ID, Coordinates: *coords("org.x:cached", version), Actor: "proxy-cache", At: clk.Now(),
		})
		testkit.NoErr(t, err, "record %s", e.Path)
		return id, linked
	}
	search := func(repos ...int64) string {
		t.Helper()
		p, err := st.SearchPackages(ctx, model.SearchQuery{Text: "cached", Repositories: repos, Proxies: []int64{proxy.ID}})
		testkit.NoErr(t, err, "search")
		out := []string{}
		for _, s := range p.Items {
			out = append(out, s.Name)
		}
		return strings.Join(out, ",")
	}

	one := entry("org/x/cached/1.0/cached-1.0.jar", false)
	two := entry("org/x/cached/2.0/cached-2.0.jar", false)
	missing := entry("org/x/cached/3.0/cached-3.0.jar", true)
	v1, linked := record(one, "1.0")
	if v1 == 0 || !linked {
		t.Fatalf("first record: %d %v", v1, linked)
	}
	if again, linked := record(one, "1.0"); again != v1 || linked {
		t.Fatalf("second record: %d %v", again, linked)
	}
	if id, linked := record(missing, "3.0"); id != 0 || linked {
		t.Fatalf("negative entry: %d %v", id, linked)
	}
	v2, _ := record(two, "2.0")
	publish(t, st, hosted.ID, "org/x/cached/1.0/cached-1.0.jar", coords("org.x:cached", "1.0"), model.Checksums{}, clk.Now())

	if got := search(hosted.ID, proxy.ID); got != "org.x:cached,org.x:cached" {
		t.Fatalf("search both: %q", got)
	}
	p, err := st.SearchPackages(ctx, model.SearchQuery{Text: "cached", Repositories: []int64{hosted.ID, proxy.ID}, Proxies: []int64{proxy.ID}})
	testkit.NoErr(t, err, "search order")
	if p.Items[0].RepositoryID != hosted.ID || p.Items[1].RepositoryID != proxy.ID {
		t.Fatalf("hosted must come first: %+v", p.Items)
	}
	browse, err := st.SearchPackages(ctx, model.SearchQuery{Repositories: []int64{proxy.ID, hosted.ID}, Proxies: []int64{proxy.ID}, Limit: 1})
	testkit.NoErr(t, err, "browse")
	if len(browse.Items) != 1 || browse.Items[0].RepositoryID != hosted.ID || browse.NextCursor == "" {
		t.Fatalf("browse first page: %+v", browse)
	}
	browse, err = st.SearchPackages(ctx, model.SearchQuery{Repositories: []int64{proxy.ID, hosted.ID}, Proxies: []int64{proxy.ID}, Limit: 1, Cursor: browse.NextCursor})
	testkit.NoErr(t, err, "browse next")
	if len(browse.Items) != 1 || browse.Items[0].RepositoryID != proxy.ID || browse.NextCursor != "" {
		t.Fatalf("browse second page: %+v", browse)
	}
	if got := search(hosted.ID); got != "org.x:cached" {
		t.Fatalf("search hosted only: %q", got)
	}
	unindexed, err := st.SearchPackages(ctx, model.SearchQuery{Text: "cached", Repositories: []int64{proxy.ID}})
	testkit.NoErr(t, err, "search without proxies")
	if len(unindexed.Items) != 0 {
		t.Fatalf("cached packages need the proxy scope: %+v", unindexed.Items)
	}

	pkg, err := st.FindPackage(ctx, proxy.ID, "org.x:cached")
	testkit.NoErr(t, err, "find package")
	versions, err := st.ListVersionKeys(ctx, pkg.ID)
	testkit.NoErr(t, err, "versions")
	if len(versions) != 2 {
		t.Fatalf("versions: %+v", versions)
	}
	files, err := st.ListVersionFiles(ctx, v1, 10)
	testkit.NoErr(t, err, "files")
	if len(files) != 1 || files[0].Path != one.Path || files[0].Checksums.SHA256 != sha('c', 64) {
		t.Fatalf("files: %+v", files)
	}

	testkit.NoErr(t, st.RecordProxyDownloads(ctx, []model.DownloadCount{{RepositoryID: proxy.ID, AssetID: one.ID, Count: 3, At: clk.Now()}}), "downloads")
	sum, err := st.GetPackageSummary(ctx, pkg.ID)
	testkit.NoErr(t, err, "summary")
	if sum.DownloadCount != 3 || sum.VersionCount != 2 {
		t.Fatalf("summary: %+v", sum)
	}

	testkit.NoErr(t, st.DeleteProxyEntry(ctx, proxy.ID, two.Path), "delete two")
	if _, err := st.GetVersion(ctx, v2); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("version of a purged file: %v", err)
	}

	_, err = st.HideProxyEntry(ctx, proxy.ID, one.Path, clk.Now())
	testkit.NoErr(t, err, "hide one")
	if got := search(proxy.ID); got != "" {
		t.Fatalf("hidden entry still searchable: %q", got)
	}
	testkit.NoErr(t, st.DeleteProxyEntry(ctx, proxy.ID, one.Path), "delete one")
	if _, err := st.GetPackageSummary(ctx, pkg.ID); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("package without cached files: %v", err)
	}
}

func TestPruneUncachedVersionsAndInvalidateLatest(t *testing.T) {
	t.Parallel()
	st, clk := newStore(t)
	ctx := t.Context()
	proxy := hostedRepo(t, st, "remote")
	e, err := st.SaveProxyEntry(ctx, model.ProxyEntry{RepositoryID: proxy.ID, Path: "org/x/lone/1.0/lone-1.0.jar", FetchedAt: clk.Now()})
	testkit.NoErr(t, err, "save")
	keep, err := st.SaveProxyEntry(ctx, model.ProxyEntry{RepositoryID: proxy.ID, Path: "org/x/lone/2.0/lone-2.0.jar", FetchedAt: clk.Now()})
	testkit.NoErr(t, err, "save keep")
	for _, c := range []struct {
		entry   model.ProxyEntry
		version string
	}{{e, "1.0"}, {keep, "2.0"}} {
		_, _, err := st.RecordCachedFile(ctx, model.CachedFile{RepositoryID: proxy.ID, EntryID: c.entry.ID, Coordinates: *coords("org.x:lone", c.version), Actor: "proxy-cache", At: clk.Now()})
		testkit.NoErr(t, err, "record %s", c.version)
	}
	pkg, err := st.FindPackage(ctx, proxy.ID, "org.x:lone")
	testkit.NoErr(t, err, "find")
	execSQL(t, st, "DELETE FROM cached_file WHERE repository_id = $1 AND entry_id = $2", proxy.ID, e.ID)

	removed, err := st.PruneUncachedVersions(ctx, []int64{pkg.ID}, clk.Now())
	testkit.NoErr(t, err, "prune")
	if removed != 1 {
		t.Fatalf("removed %d versions, want 1", removed)
	}
	if removed, err := st.PruneUncachedVersions(ctx, nil, clk.Now()); err != nil || removed != 0 {
		t.Fatalf("prune nothing: %d %v", removed, err)
	}
	versions, err := st.ListVersionKeys(ctx, pkg.ID)
	testkit.NoErr(t, err, "versions")
	if len(versions) != 1 || versions[0].Version != "2.0" {
		t.Fatalf("versions: %+v", versions)
	}

	pkg, err = st.FindPackage(ctx, proxy.ID, "org.x:lone")
	testkit.NoErr(t, err, "find again")
	testkit.NoErr(t, st.SetLatestVersion(ctx, pkg.ID, pkg.Revision, "2.0"), "latest")
	testkit.NoErr(t, st.InvalidateLatest(ctx, []int64{pkg.ID}), "invalidate")
	testkit.NoErr(t, st.InvalidateLatest(ctx, nil), "invalidate nothing")
	sum, err := st.GetPackageSummary(ctx, pkg.ID)
	testkit.NoErr(t, err, "summary")
	if sum.LatestVersion != "" {
		t.Fatalf("latest survived invalidation: %+v", sum)
	}
}
