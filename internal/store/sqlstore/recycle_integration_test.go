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

func TestRecycleBinListingAndVersionRestore(t *testing.T) {
	t.Parallel()
	st, clk := newStore(t)
	ctx := t.Context()
	repo := hostedRepo(t, st, "releases")
	other := hostedRepo(t, st, "other")
	jar := publish(t, st, repo.ID, "org/lib/1.0/lib-1.0.jar", coords("org:lib", "1.0"), model.Checksums{}, clk.Now())
	publish(t, st, repo.ID, "org/lib/1.0/lib-1.0.pom", coords("org:lib", "1.0"), model.Checksums{}, clk.Now())
	tool := publish(t, st, repo.ID, "org/tool/2.0/tool-2.0.jar", coords("org:tool", "2.0"), model.Checksums{}, clk.Now())
	loose := publish(t, st, other.ID, "notes.txt", nil, model.Checksums{}, clk.Now())

	clk.Advance(time.Minute)
	deleted, err := st.MarkVersionAssetsDeleted(ctx, *jar.VersionID, clk.Now(), "alice")
	testkit.NoErr(t, err, "delete version")
	if len(deleted) != 2 || deleted[0].Status != model.AssetDeleted {
		t.Fatalf("deleted = %+v", deleted)
	}
	clk.Advance(time.Minute)
	testkit.NoErr(t, st.MarkAssetDeleted(ctx, repo.ID, tool.ID, clk.Now(), "bob"), "delete tool")
	clk.Advance(time.Minute)
	testkit.NoErr(t, st.MarkAssetDeleted(ctx, other.ID, loose.ID, clk.Now(), "carol"), "delete loose file")

	list := func(q model.RecycleBinQuery) []model.RecycleBinEntry {
		t.Helper()
		var out []model.RecycleBinEntry
		for range 10 {
			q.Limit = 1
			page, err := st.ListRecycleBin(ctx, q)
			testkit.NoErr(t, err, "list recycle bin")
			out = append(out, page.Items...)
			if q.Cursor = page.NextCursor; q.Cursor == "" {
				break
			}
		}
		return out
	}
	describe := func(entries []model.RecycleBinEntry) string {
		parts := []string{}
		for _, e := range entries {
			parts = append(parts, e.Path+"|"+e.Package+"|"+e.Version+"|"+e.DeletedBy)
		}
		return strings.Join(parts, ",")
	}
	all := list(model.RecycleBinQuery{})
	if got := describe(all); got != "notes.txt|||carol,org/tool/2.0/tool-2.0.jar|org:tool|2.0|bob,org/lib/1.0/lib-1.0.pom|org:lib|1.0|alice,org/lib/1.0/lib-1.0.jar|org:lib|1.0|alice" {
		t.Fatalf("recycle bin = %s", got)
	}
	if all[0].DeletedAt == nil || !all[0].DeletedAt.Equal(clk.Now()) {
		t.Fatalf("deleted at = %v", all[0].DeletedAt)
	}
	for name, tc := range map[string]struct {
		q    model.RecycleBinQuery
		want int
	}{
		"repository":    {model.RecycleBinQuery{Repositories: []int64{other.ID}}, 1},
		"no repository": {model.RecycleBinQuery{Repositories: []int64{}}, 0},
		"package text":  {model.RecycleBinQuery{Package: "LIB"}, 2},
		"package id":    {model.RecycleBinQuery{PackageID: *tool.PackageID}, 1},
	} {
		if got := list(tc.q); len(got) != tc.want {
			t.Errorf("%s: %s", name, describe(got))
		}
	}
	_, err = st.ListRecycleBin(ctx, model.RecycleBinQuery{Cursor: "bm90LWEtY3Vyc29y"})
	wantCode(t, err, apperr.Invalid)

	restored, err := st.RestoreVersionAssets(ctx, *jar.VersionID, clk.Now())
	testkit.NoErr(t, err, "restore version")
	if len(restored) != 2 || restored[0].Status != model.AssetVisible {
		t.Fatalf("restored = %+v", restored)
	}
	back, err := st.GetAsset(ctx, repo.ID, jar.ID)
	testkit.NoErr(t, err, "get restored asset")
	if back.Status != model.AssetVisible || back.DeletedAt != nil || back.DeletedBy != "" {
		t.Fatalf("restored asset = %+v", back)
	}
	if again, err := st.RestoreVersionAssets(ctx, *jar.VersionID, clk.Now()); err != nil || len(again) != 0 {
		t.Fatalf("restore again = %+v %v", again, err)
	}
	testkit.NoErr(t, st.RestoreAsset(ctx, repo.ID, tool.ID, clk.Now()), "restore file")
	if got := describe(list(model.RecycleBinQuery{})); got != "notes.txt|||carol" {
		t.Fatalf("recycle bin after restores = %s", got)
	}
}
