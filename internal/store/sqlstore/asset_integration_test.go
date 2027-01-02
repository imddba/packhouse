//go:build integration

package sqlstore_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/store/sqlstore"
	"example.com/packhouse/internal/testkit"
)

func sha(c byte, n int) string {
	return strings.Repeat(string(c), n)
}

func pending(t *testing.T, st *sqlstore.Store, repoID int64, path string, at time.Time) model.Asset {
	t.Helper()
	a, err := st.InsertPendingAsset(t.Context(), model.Asset{
		RepositoryID: repoID, Path: path, ContentType: "application/java-archive", UploadedBy: "alice", CreatedAt: at, UpdatedAt: at,
	})
	testkit.NoErr(t, err, "insert pending %s", path)
	return a
}

func dirsOf(path string) []string {
	parts := strings.Split(path, "/")
	out := make([]string, 0, len(parts)-1)
	for i := 1; i < len(parts); i++ {
		out = append(out, strings.Join(parts[:i], "/"))
	}
	return out
}

func publish(t *testing.T, st *sqlstore.Store, repoID int64, path string, co *model.Coordinates, sums model.Checksums, at time.Time) model.Asset {
	t.Helper()
	a := pending(t, st, repoID, path, at)
	a.Size = int64(len(path))
	a.Checksums = sums
	out, err := st.CommitAsset(t.Context(), model.CommitAsset{Asset: a, Coordinates: co, Directories: dirsOf(path), Now: at})
	testkit.NoErr(t, err, "commit %s", path)
	return out
}

func coords(pkg, version string) *model.Coordinates {
	ns, _, _ := strings.Cut(pkg, ":")
	return &model.Coordinates{Package: pkg, Namespace: ns, Version: version}
}

func TestAssetPendingCommitAndLookup(t *testing.T) {
	t.Parallel()
	st, clk := newStore(t)
	ctx := t.Context()
	repo := hostedRepo(t, st, "releases")
	now := clk.Now()

	path := "org/example/lib/1.0/lib-1.0.jar"
	p := pending(t, st, repo.ID, path, now)
	if p.ID == 0 || p.Status != model.AssetPending || p.Path != path || p.UploadedBy != "alice" {
		t.Fatalf("pending: %+v", p)
	}
	_, err := st.InsertPendingAsset(ctx, model.Asset{RepositoryID: repo.ID, Path: path, CreatedAt: now, UpdatedAt: now})
	wantCode(t, err, apperr.Conflict)

	found, err := st.FindAsset(ctx, repo.ID, path)
	testkit.NoErr(t, err, "find pending")
	if found.ID != p.ID || found.Status != model.AssetPending {
		t.Fatalf("found: %+v", found)
	}
	_, err = st.FindAsset(ctx, repo.ID, "missing")
	wantCode(t, err, apperr.NotFound)
	_, err = st.GetAsset(ctx, repo.ID, 999999)
	wantCode(t, err, apperr.NotFound)

	clk.Advance(time.Minute)
	p.Size = 42
	p.Checksums = model.Checksums{SHA256: sha('a', 64), SHA1: sha('b', 40), MD5: sha('c', 32), SHA512: sha('d', 128)}
	p.UploadedBy = "bob"
	meta := json.RawMessage(`{"packaging":"jar"}`)
	committed, err := st.CommitAsset(ctx, model.CommitAsset{
		Asset:       p,
		Coordinates: &model.Coordinates{Package: "org.example:lib", Namespace: "org.example", Version: "1.0", Metadata: meta},
		Directories: dirsOf(path), Now: clk.Now(),
	})
	testkit.NoErr(t, err, "commit")
	if committed.Status != model.AssetVisible || committed.Size != 42 || committed.Checksums != p.Checksums || committed.UploadedBy != "bob" {
		t.Fatalf("committed: %+v", committed)
	}
	if committed.PackageID == nil || committed.VersionID == nil || !committed.UpdatedAt.Equal(clk.Now()) || committed.DeletedAt != nil {
		t.Fatalf("committed refs: %+v", committed)
	}

	pkg, err := st.FindPackage(ctx, repo.ID, "org.example:lib")
	testkit.NoErr(t, err, "find package")
	if pkg.ID != *committed.PackageID || pkg.Revision != 1 || pkg.Namespace != "org.example" {
		t.Fatalf("package: %+v", pkg)
	}
	again, err := st.GetPackage(ctx, pkg.ID)
	testkit.NoErr(t, err, "get package")
	if again.Name != "org.example:lib" {
		t.Fatalf("get package: %+v", again)
	}
	_, err = st.FindPackage(ctx, repo.ID, "nope")
	wantCode(t, err, apperr.NotFound)
	_, err = st.GetPackage(ctx, 999999)
	wantCode(t, err, apperr.NotFound)

	pom := publish(t, st, repo.ID, "org/example/lib/1.0/lib-1.0.pom", coords("org.example:lib", "1.0"), model.Checksums{}, clk.Now())
	if *pom.VersionID != *committed.VersionID {
		t.Fatalf("same version expected: %d %d", *pom.VersionID, *committed.VersionID)
	}
	pkg, err = st.GetPackage(ctx, pkg.ID)
	testkit.NoErr(t, err, "get package")
	if pkg.Revision != 2 {
		t.Fatalf("revision: %d", pkg.Revision)
	}

	versions, err := st.ListVersions(ctx, pkg.ID)
	testkit.NoErr(t, err, "list versions")
	if len(versions) != 1 || versions[0].Version != "1.0" || versions[0].Status != model.VersionNormal || versions[0].PublishedBy != "bob" {
		t.Fatalf("versions: %+v", versions)
	}
	var gotMeta map[string]string
	if err := json.Unmarshal(versions[0].Metadata, &gotMeta); err != nil || gotMeta["packaging"] != "jar" {
		t.Fatalf("metadata: %s %v", versions[0].Metadata, err)
	}
	assets, err := st.ListVersionAssets(ctx, *committed.VersionID)
	testkit.NoErr(t, err, "list version assets")
	if len(assets) != 2 || assets[0].Path != path || assets[1].Path != pom.Path {
		t.Fatalf("version assets: %+v", assets)
	}

	under, err := st.ListAssetsUnder(ctx, repo.ID, "org/example/lib/1.0", 1)
	testkit.NoErr(t, err, "list under")
	if len(under) != 1 || under[0].Path != path {
		t.Fatalf("under: %+v", under)
	}
	none, err := st.ListAssetsUnder(ctx, repo.ID, "org/example", 10)
	testkit.NoErr(t, err, "list under parent")
	if len(none) != 0 {
		t.Fatalf("no direct files expected: %+v", none)
	}
}

func TestCommitAssetFailures(t *testing.T) {
	t.Parallel()
	st, clk := newStore(t)
	ctx := t.Context()
	repo := hostedRepo(t, st, "releases")
	now := clk.Now()

	gone := pending(t, st, repo.ID, "a/gone.jar", now)
	testkit.NoErr(t, st.RemoveAssetRow(ctx, repo.ID, gone.ID), "remove")
	testkit.NoErr(t, st.RemoveAssetRow(ctx, repo.ID, gone.ID), "remove again")
	_, err := st.CommitAsset(ctx, model.CommitAsset{Asset: gone, Now: now})
	wantCode(t, err, apperr.Conflict)

	cases := []struct {
		name string
		co   *model.Coordinates
		dirs []string
	}{
		{"package name too long", coords(strings.Repeat("p", 600), "1.0"), nil},
		{"version too long", coords("g:a", strings.Repeat("9", 300)), nil},
		{"directory name too long", nil, []string{strings.Repeat("d", 600)}},
	}
	for i, c := range cases {
		a := pending(t, st, repo.ID, "fail/"+string(rune('a'+i))+".jar", now)
		_, err := st.CommitAsset(ctx, model.CommitAsset{Asset: a, Coordinates: c.co, Directories: c.dirs, Now: now})
		if err == nil {
			t.Fatalf("%s: expected error", c.name)
		}
		still, err := st.GetAsset(ctx, repo.ID, a.ID)
		testkit.NoErr(t, err, "%s: get", c.name)
		if still.Status != model.AssetPending {
			t.Fatalf("%s: rollback expected, got %s", c.name, still.Status)
		}
	}
}

func TestAssetDeleteRestoreAndDownloads(t *testing.T) {
	t.Parallel()
	st, clk := newStore(t)
	ctx := t.Context()
	repo := hostedRepo(t, st, "releases")

	a := publish(t, st, repo.ID, "g/a/1/a-1.jar", coords("g:a", "1"), model.Checksums{}, clk.Now())
	plain := publish(t, st, repo.ID, "notes.txt", nil, model.Checksums{}, clk.Now())

	wantCode(t, st.RestoreAsset(ctx, repo.ID, a.ID, clk.Now()), apperr.NotFound)

	clk.Advance(time.Hour)
	deletedAt := clk.Now()
	testkit.NoErr(t, st.MarkAssetDeleted(ctx, repo.ID, a.ID, deletedAt, "tester"), "delete")
	wantCode(t, st.MarkAssetDeleted(ctx, repo.ID, a.ID, deletedAt, "tester"), apperr.NotFound)
	got, err := st.GetAsset(ctx, repo.ID, a.ID)
	testkit.NoErr(t, err, "get deleted")
	if got.Status != model.AssetDeleted || got.DeletedAt == nil || !got.DeletedAt.Equal(deletedAt) {
		t.Fatalf("deleted: %+v", got)
	}
	pkg, err := st.GetPackage(ctx, *a.PackageID)
	testkit.NoErr(t, err, "package")
	if pkg.Revision != 2 {
		t.Fatalf("revision after delete: %d", pkg.Revision)
	}
	versions, err := st.ListVersions(ctx, pkg.ID)
	testkit.NoErr(t, err, "versions")
	if len(versions) != 0 {
		t.Fatalf("deleted version must be hidden: %+v", versions)
	}

	clk.Advance(time.Hour)
	testkit.NoErr(t, st.RestoreAsset(ctx, repo.ID, a.ID, clk.Now()), "restore")
	got, err = st.GetAsset(ctx, repo.ID, a.ID)
	testkit.NoErr(t, err, "get restored")
	if got.Status != model.AssetVisible || got.DeletedAt != nil {
		t.Fatalf("restored: %+v", got)
	}
	testkit.NoErr(t, st.MarkAssetDeleted(ctx, repo.ID, plain.ID, clk.Now(), "tester"), "delete plain")

	first := clk.Now()
	testkit.NoErr(t, st.RecordDownloads(ctx, []model.DownloadCount{
		{RepositoryID: repo.ID, AssetID: a.ID, Count: 3, At: first},
		{RepositoryID: repo.ID, AssetID: 999999, Count: 1, At: first},
	}), "record first")
	got, _ = st.GetAsset(ctx, repo.ID, a.ID)
	if got.DownloadCount != 3 || got.LastDownloadedAt == nil || !got.LastDownloadedAt.Equal(first) {
		t.Fatalf("first downloads: %+v", got)
	}

	clk.Advance(time.Hour)
	testkit.NoErr(t, st.RecordDownloads(ctx, []model.DownloadCount{{RepositoryID: repo.ID, AssetID: a.ID, Count: 2, At: clk.Now()}}), "record within a day")
	got, _ = st.GetAsset(ctx, repo.ID, a.ID)
	if got.DownloadCount != 5 || !got.LastDownloadedAt.Equal(first) {
		t.Fatalf("within a day: %+v", got)
	}

	clk.Advance(48 * time.Hour)
	testkit.NoErr(t, st.RecordDownloads(ctx, []model.DownloadCount{{RepositoryID: repo.ID, AssetID: a.ID, Count: 1, At: clk.Now()}}), "record later")
	got, _ = st.GetAsset(ctx, repo.ID, a.ID)
	if got.DownloadCount != 6 || !got.LastDownloadedAt.Equal(clk.Now()) {
		t.Fatalf("later: %+v", got)
	}
	testkit.NoErr(t, st.RecordDownloads(ctx, nil), "record nothing")
}

func TestListDirectoryMergesDirectoriesAndFiles(t *testing.T) {
	t.Parallel()
	st, clk := newStore(t)
	ctx := t.Context()
	repo := hostedRepo(t, st, "releases")
	now := clk.Now()

	for _, p := range []string{"b.txt", "d/x.jar", "a/y.jar", "c.txt", "e/f/z.jar", "aa.txt"} {
		publish(t, st, repo.ID, p, nil, model.Checksums{}, now)
	}
	hidden := publish(t, st, repo.ID, "zz.txt", nil, model.Checksums{}, now)
	testkit.NoErr(t, st.MarkAssetDeleted(ctx, repo.ID, hidden.ID, now, "tester"), "delete")
	pending(t, st, repo.ID, "pending.txt", now)

	var names []string
	var dirFlags []bool
	cursor := ""
	pages := 0
	for {
		page, err := st.ListDirectory(ctx, repo.ID, "", cursor, 2)
		testkit.NoErr(t, err, "list page %d", pages)
		pages++
		for _, e := range page.Items {
			names = append(names, e.Name)
			dirFlags = append(dirFlags, e.IsDir)
			if e.IsDir == (e.Asset != nil) {
				t.Fatalf("entry %+v: dir and asset must be exclusive", e)
			}
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	want := []string{"a", "aa.txt", "b.txt", "c.txt", "d", "e"}
	wantDirs := []bool{true, false, false, false, true, true}
	if strings.Join(names, ",") != strings.Join(want, ",") || pages != 3 {
		t.Fatalf("names %v over %d pages", names, pages)
	}
	for i := range wantDirs {
		if dirFlags[i] != wantDirs[i] {
			t.Fatalf("entry %s dir=%v", names[i], dirFlags[i])
		}
	}

	nested, err := st.ListDirectory(ctx, repo.ID, "e", "", 0)
	testkit.NoErr(t, err, "nested")
	if len(nested.Items) != 1 || nested.Items[0].Path != "e/f" || !nested.Items[0].IsDir || nested.NextCursor != "" {
		t.Fatalf("nested: %+v", nested)
	}
	leaf, err := st.ListDirectory(ctx, repo.ID, "e/f", "", 10)
	testkit.NoErr(t, err, "leaf")
	if len(leaf.Items) != 1 || leaf.Items[0].Asset == nil || leaf.Items[0].Asset.Path != "e/f/z.jar" {
		t.Fatalf("leaf: %+v", leaf)
	}

	_, err = st.ListDirectory(ctx, repo.ID, "", "%%%", 10)
	wantCode(t, err, apperr.Invalid)
}

func TestSearchPackages(t *testing.T) {
	t.Parallel()
	st, clk := newStore(t)
	ctx := t.Context()
	releases := hostedRepo(t, st, "releases")
	snapshots := hostedRepo(t, st, "snapshots")

	sumA := model.Checksums{SHA256: sha('a', 64), SHA1: sha('1', 40)}
	publish(t, st, releases.ID, "org/alpha/1.0/alpha-1.0.jar", coords("org:Alpha_Lib", "1.0"), sumA, clk.Now())
	clk.Advance(time.Minute)
	publish(t, st, releases.ID, "org/alpha/2.0/alpha-2.0.jar", coords("org:Alpha_Lib", "2.0"), model.Checksums{}, clk.Now())
	clk.Advance(time.Minute)
	publish(t, st, releases.ID, "org/beta/1.0/beta-1.0.jar", coords("org:beta", "1.0"), model.Checksums{SHA256: sha('b', 64), SHA1: sha('2', 40)}, clk.Now())
	clk.Advance(time.Minute)
	publish(t, st, snapshots.ID, "org/alphax/1.0/alphax-1.0.jar", coords("org:alphaXlib", "1.0"), model.Checksums{}, clk.Now())
	clk.Advance(time.Minute)
	gone := publish(t, st, releases.ID, "org/gone/1.0/gone-1.0.jar", coords("org:gone", "1.0"), model.Checksums{}, clk.Now())
	testkit.NoErr(t, st.MarkAssetDeleted(ctx, releases.ID, gone.ID, clk.Now(), "tester"), "delete gone")

	names := func(p model.Page[model.PackageSummary]) string {
		out := []string{}
		for _, s := range p.Items {
			out = append(out, s.Name)
		}
		return strings.Join(out, ",")
	}

	cases := []struct {
		name string
		q    model.SearchQuery
		want string
	}{
		{"all visible", model.SearchQuery{}, "org:alphaXlib,org:beta,org:Alpha_Lib"},
		{"text is case insensitive", model.SearchQuery{Text: "ALPHA"}, "org:alphaXlib,org:Alpha_Lib"},
		{"underscore is literal", model.SearchQuery{Text: "alpha_"}, "org:Alpha_Lib"},
		{"percent is literal", model.SearchQuery{Text: "%"}, ""},
		{"by sha256", model.SearchQuery{Checksum: sha('a', 64)}, "org:Alpha_Lib"},
		{"by sha1", model.SearchQuery{Checksum: sha('2', 40)}, "org:beta"},
		{"unknown checksum", model.SearchQuery{Checksum: sha('f', 64)}, ""},
		{"restricted to repository", model.SearchQuery{Repositories: []int64{snapshots.ID}}, "org:alphaXlib"},
		{"no allowed repositories", model.SearchQuery{Repositories: []int64{}}, ""},
		{"deleted package hidden", model.SearchQuery{Text: "gone"}, ""},
	}
	for _, c := range cases {
		page, err := st.SearchPackages(ctx, c.q)
		testkit.NoErr(t, err, "%s", c.name)
		if got := names(page); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}

	page, err := st.SearchPackages(ctx, model.SearchQuery{Text: "alpha_lib"})
	testkit.NoErr(t, err, "summary")
	s := page.Items[0]
	if s.RepositoryName != "releases" || s.Format != model.FormatMaven || s.VersionCount != 2 || s.LatestVersion != "" || s.LatestCurrent || s.Namespace != "org" {
		t.Fatalf("summary: %+v", s)
	}
	testkit.NoErr(t, st.SetLatestVersion(ctx, s.ID, s.Revision-1, "1.0"), "set latest version of an older revision")
	testkit.NoErr(t, st.SetLatestVersion(ctx, s.ID, s.Revision, "2.0"), "set latest version")
	page, err = st.SearchPackages(ctx, model.SearchQuery{Text: "alpha_lib"})
	testkit.NoErr(t, err, "summary with latest version")
	if got := page.Items[0]; got.LatestVersion != "2.0" || !got.LatestCurrent {
		t.Fatalf("summary with latest version: %+v", got)
	}
	execSQL(t, st, `UPDATE version SET status = 'purged' WHERE package_id = $1`, s.ID)
	execSQL(t, st, `UPDATE package SET revision = revision + 1 WHERE id = $1`, s.ID)
	page, err = st.SearchPackages(ctx, model.SearchQuery{Text: "alpha_lib"})
	testkit.NoErr(t, err, "purged summary")
	if page.Items[0].LatestCurrent || page.Items[0].VersionCount != 0 {
		t.Fatalf("purged summary: %+v", page.Items[0])
	}
	stale, err := st.ListStaleLatest(ctx, 0, 100)
	testkit.NoErr(t, err, "stale latest versions")
	if !slices.ContainsFunc(stale, func(p model.PackageSummary) bool { return p.ID == s.ID && p.Format == model.FormatMaven }) {
		t.Fatalf("stale latest versions = %+v", stale)
	}

	var all []string
	cursor := ""
	for range 5 {
		p, err := st.SearchPackages(ctx, model.SearchQuery{Cursor: cursor, Limit: 1})
		testkit.NoErr(t, err, "page")
		all = append(all, names(p))
		if p.NextCursor == "" {
			break
		}
		cursor = p.NextCursor
	}
	if strings.Join(all, "|") != "org:alphaXlib|org:beta|org:Alpha_Lib" {
		t.Fatalf("pages: %v", all)
	}

	_, err = st.SearchPackages(ctx, model.SearchQuery{Cursor: "%%%"})
	wantCode(t, err, apperr.Invalid)
	_, err = st.SearchPackages(ctx, model.SearchQuery{Cursor: "bm90LWEtbnVtYmVy"})
	wantCode(t, err, apperr.Invalid)
}
