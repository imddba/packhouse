//go:build integration

package sqlstore_test

import (
	"encoding/json"
	"testing"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/testkit"
)

func TestUpdateVersionChangesStatusMetadataAndTime(t *testing.T) {
	t.Parallel()
	st, clk := newStore(t)
	ctx := t.Context()
	repo := hostedRepo(t, st, "npm-hosted")
	a := publish(t, st, repo.ID, "lib/-/lib-1.0.0.tgz", &model.Coordinates{Package: "lib", Version: "1.0.0", Metadata: json.RawMessage(`{"name":"lib"}`)}, model.Checksums{SHA256: sha('a', 64)}, clk.Now())
	pkg, err := st.GetPackage(ctx, *a.PackageID)
	testkit.NoErr(t, err, "get package")
	if string(pkg.Metadata) != "{}" {
		t.Fatalf("new package metadata = %s", pkg.Metadata)
	}
	clk.Advance(time.Minute)
	published := testkit.Epoch.Add(-24 * time.Hour)
	v, err := st.UpdateVersion(ctx, model.VersionUpdate{
		ID: *a.VersionID, Status: model.VersionDeprecated, Metadata: json.RawMessage(`{"name":"lib","deprecated":"old"}`), PublishedAt: &published, Now: clk.Now(),
	})
	testkit.NoErr(t, err, "update version")
	if v.Status != model.VersionDeprecated || !v.PublishedAt.Equal(published) {
		t.Fatalf("updated version = %+v", v)
	}
	stored, err := st.GetVersion(ctx, *a.VersionID)
	testkit.NoErr(t, err, "get version")
	var meta map[string]string
	if json.Unmarshal(stored.Metadata, &meta) != nil || meta["deprecated"] != "old" || stored.Status != model.VersionDeprecated || !stored.PublishedAt.Equal(published) {
		t.Fatalf("stored version = %+v %s", stored, stored.Metadata)
	}
	after, err := st.GetPackage(ctx, pkg.ID)
	testkit.NoErr(t, err, "get package")
	if after.Revision != pkg.Revision+1 {
		t.Fatalf("revision %d -> %d", pkg.Revision, after.Revision)
	}
	kept, err := st.UpdateVersion(ctx, model.VersionUpdate{ID: *a.VersionID, Now: clk.Now()})
	testkit.NoErr(t, err, "touch version")
	if kept.Status != model.VersionDeprecated {
		t.Fatalf("empty update changed the status: %+v", kept)
	}
	_, err = st.UpdateVersion(ctx, model.VersionUpdate{ID: *a.VersionID, Status: model.VersionPurged, Now: clk.Now()})
	wantCode(t, err, apperr.Invalid)
	_, err = st.UpdateVersion(ctx, model.VersionUpdate{ID: 999999, Now: clk.Now()})
	wantCode(t, err, apperr.NotFound)
	_, err = st.MarkVersionPurged(ctx, *a.VersionID, clk.Now())
	testkit.NoErr(t, err, "purge version")
	_, err = st.UpdateVersion(ctx, model.VersionUpdate{ID: *a.VersionID, Status: model.VersionNormal, Now: clk.Now()})
	wantCode(t, err, apperr.Conflict)
}

func TestUpdatePackageMetadataIsConditionalOnTheRevision(t *testing.T) {
	t.Parallel()
	st, clk := newStore(t)
	ctx := t.Context()
	repo := hostedRepo(t, st, "npm-hosted")
	a := publish(t, st, repo.ID, "lib/-/lib-1.0.0.tgz", &model.Coordinates{Package: "lib", Version: "1.0.0"}, model.Checksums{SHA256: sha('b', 64)}, clk.Now())
	pkg, err := st.GetPackage(ctx, *a.PackageID)
	testkit.NoErr(t, err, "get package")
	clk.Advance(time.Minute)
	updated, err := st.UpdatePackageMetadata(ctx, pkg.ID, pkg.Revision, []byte(`{"dist-tags":{"latest":"1.0.0"}}`), clk.Now())
	testkit.NoErr(t, err, "update metadata")
	var meta map[string]map[string]string
	if json.Unmarshal(updated.Metadata, &meta) != nil || meta["dist-tags"]["latest"] != "1.0.0" || updated.Revision != pkg.Revision+1 || !updated.UpdatedAt.Equal(clk.Now()) {
		t.Fatalf("updated package = %+v %s", updated, updated.Metadata)
	}
	_, err = st.UpdatePackageMetadata(ctx, pkg.ID, pkg.Revision, []byte(`{}`), clk.Now())
	wantCode(t, err, apperr.Conflict)
	_, err = st.UpdatePackageMetadata(ctx, 999999, 1, nil, clk.Now())
	wantCode(t, err, apperr.NotFound)
	cleared, err := st.UpdatePackageMetadata(ctx, pkg.ID, updated.Revision, nil, clk.Now())
	testkit.NoErr(t, err, "clear metadata")
	if string(cleared.Metadata) != "{}" {
		t.Fatalf("cleared metadata = %s", cleared.Metadata)
	}
	found, err := st.FindPackage(ctx, repo.ID, "lib")
	testkit.NoErr(t, err, "find package")
	if found.Revision != cleared.Revision {
		t.Fatalf("found revision %d, want %d", found.Revision, cleared.Revision)
	}
}
