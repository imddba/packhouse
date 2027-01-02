//go:build integration

package engine_test

import (
	"testing"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
)

func TestDeleteAndRestoreVersion(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	repo := h.hosted(engine.WriteDenyRedeploy, nil)
	h.putVersion(repo, "g:a", "1.0", map[string]string{"g/a/1.0/a-1.0.jar": "jar", "g/a/1.0/a-1.0.pom": "pom"})
	pkg := must(h.raw.FindPackage(h.ctx, repo.ID, "g:a"))(t)
	ver := must(h.raw.FindVersion(h.ctx, pkg.ID, "1.0"))(t)
	ref := engine.VersionRef{Repo: repo, Package: pkg, Version: ver, Actor: "bob"}

	deleted := must(h.eng.DeleteVersion(h.ctx, ref))(t)
	if len(deleted) != 2 {
		t.Fatalf("deleted = %+v", deleted)
	}
	if _, err := h.eng.FindVisibleAsset(h.ctx, repo, "g/a/1.0/a-1.0.jar"); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("deleted file still visible: %v", err)
	}
	bin := must(h.raw.ListRecycleBin(h.ctx, engine.RecycleBinQuery{PackageID: pkg.ID}))(t)
	if len(bin.Items) != 2 || bin.Items[0].DeletedBy != "bob" || bin.Items[0].DeletedAt == nil {
		t.Fatalf("recycle bin = %+v", bin.Items)
	}
	_, err := h.eng.DeleteVersion(h.ctx, ref)
	wantErrCode(t, err, apperr.NotFound)

	restored := must(h.eng.RestoreVersion(h.ctx, ref))(t)
	if len(restored) != 2 {
		t.Fatalf("restored = %+v", restored)
	}
	must(h.eng.FindVisibleAsset(h.ctx, repo, "g/a/1.0/a-1.0.pom"))(t)
	_, err = h.eng.RestoreVersion(h.ctx, ref)
	wantErrCode(t, err, apperr.NotFound)
	if d, r := h.events.ofType(engine.EventVersionDeleted), h.events.ofType(engine.EventVersionRestored); len(d) != 1 || len(r) != 1 ||
		d[0].Actor != "bob" || d[0].Package != "g:a" || d[0].Version != "1.0" || len(d[0].Assets) != 2 {
		t.Fatalf("events = %+v %+v", d, r)
	}

	purged := ref
	purged.Version.Status = engine.VersionPurged
	_, err = h.eng.DeleteVersion(h.ctx, purged)
	wantErrCode(t, err, apperr.NotFound)
	_, err = h.eng.RestoreVersion(h.ctx, purged)
	wantErrCode(t, err, apperr.Conflict)
	proxy := ref
	proxy.Repo.Type = engine.TypeProxy
	_, err = h.eng.DeleteVersion(h.ctx, proxy)
	wantErrCode(t, err, apperr.Invalid)
	_, err = h.eng.RestoreVersion(h.ctx, proxy)
	wantErrCode(t, err, apperr.Invalid)
}
