//go:build integration

package engine_test

import (
	"bytes"
	"errors"
	"slices"
	"testing"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/testkit"
)

func (h *harness) putVersion(repo engine.Repository, pkg, version string, files map[string]string) {
	h.t.Helper()
	for path, body := range files {
		must(h.eng.Put(h.ctx, engine.PutRequest{
			Repo: repo, Path: path, Body: bytes.NewReader([]byte(body)), Actor: "alice",
			Coordinates: &engine.Coordinates{Package: pkg, Version: version},
		}))(h.t)
	}
}

func (h *harness) objectExists(repo engine.Repository, path string) bool {
	h.t.Helper()
	_, err := h.blobs.Head(h.ctx, repo.Bucket, repo.ObjectKey(path))
	if err != nil && !apperr.Is(err, apperr.NotFound) {
		h.t.Fatalf("head %s: %v", path, err)
	}
	return err == nil
}

func wantErrCode(t *testing.T, err error, code apperr.Code) {
	t.Helper()
	if !apperr.Is(err, code) {
		t.Fatalf("want %s, got %v", code, err)
	}
}

func TestPurgeAssetRemovesObjectAndRow(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	repo := h.hosted(engine.WriteDenyRedeploy, nil)
	h.putVersion(repo, "com.acme:lib", "1.0", map[string]string{"com/acme/lib/1.0/lib-1.0.jar": "jar", "com/acme/lib/1.0/lib-1.0.pom": "pom"})
	pkg := must(h.raw.FindPackage(h.ctx, repo.ID, "com.acme:lib"))(t)

	res := must(h.eng.PurgeAsset(h.ctx, engine.PurgeRequest{Repo: repo, Path: "/com/acme/lib/1.0/lib-1.0.jar", Actor: "admin", Reason: "leaked key"}))(t)
	if len(res.Assets) != 1 || res.Assets[0].Path != "com/acme/lib/1.0/lib-1.0.jar" || res.Assets[0].SHA256 != engine.SumBytes([]byte("jar")).SHA256 ||
		res.Package != "com.acme:lib" || res.Version != "1.0" || res.VersionPurged {
		t.Fatalf("result = %+v", res)
	}
	if h.objectExists(repo, "com/acme/lib/1.0/lib-1.0.jar") || !h.objectExists(repo, "com/acme/lib/1.0/lib-1.0.pom") {
		t.Fatal("purge removed the wrong objects")
	}
	_, err := h.raw.FindAsset(h.ctx, repo.ID, "com/acme/lib/1.0/lib-1.0.jar")
	wantErrCode(t, err, apperr.NotFound)
	if after := must(h.raw.GetPackage(h.ctx, pkg.ID))(t); after.Revision <= pkg.Revision {
		t.Fatalf("revision not bumped: %d -> %d", pkg.Revision, after.Revision)
	}
	ev := h.events.ofType(engine.EventAssetPurged)
	if len(ev) != 1 || ev[0].Reason != "leaked key" || ev[0].Actor != "admin" || ev[0].Package != "com.acme:lib" || ev[0].Repository != repo.Name || ev[0].ID == "" {
		t.Fatalf("events = %+v", ev)
	}
	_, err = h.eng.PurgeAsset(h.ctx, engine.PurgeRequest{Repo: repo, Path: "com/acme/lib/1.0/lib-1.0.jar", Reason: "again"})
	wantErrCode(t, err, apperr.NotFound)

	again := must(h.eng.Put(h.ctx, engine.PutRequest{Repo: repo, Path: "com/acme/lib/1.0/lib-1.0.jar", Body: bytes.NewReader([]byte("fixed")), Coordinates: &engine.Coordinates{Package: "com.acme:lib", Version: "1.0"}}))(t)
	if again.Status != engine.AssetVisible {
		t.Fatalf("single file purge must not block the version: %+v", again)
	}
}

func TestPurgeAssetInRecycleBinAndValidation(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	repo := h.hosted(engine.WriteDenyRedeploy, nil)
	h.put(repo, "a/b.jar", []byte("bin"))
	must(h.eng.DeleteAsset(h.ctx, repo, "a/b.jar", "alice"))(t)
	if len(h.events.ofType(engine.EventAssetDeleted)) != 1 {
		t.Fatalf("delete event missing: %+v", h.events.events)
	}
	res := must(h.eng.PurgeAsset(h.ctx, engine.PurgeRequest{Repo: repo, Path: "a/b.jar", Reason: "r"}))(t)
	if len(res.Assets) != 1 || h.objectExists(repo, "a/b.jar") {
		t.Fatalf("recycle bin purge: %+v", res)
	}

	proxy := h.proxy("http://127.0.0.1:1/", nil)
	_, err := h.eng.PurgeAsset(h.ctx, engine.PurgeRequest{Repo: proxy, Path: "a/b.jar"})
	wantErrCode(t, err, apperr.Invalid)
	_, err = h.eng.PurgeVersion(h.ctx, engine.PurgeRequest{Repo: proxy, Package: "p", Version: "1"})
	wantErrCode(t, err, apperr.Invalid)
	_, err = h.eng.PurgeCache(h.ctx, engine.PurgeRequest{Repo: repo, Path: "a/b.jar"})
	wantErrCode(t, err, apperr.Invalid)
	_, err = h.eng.PurgeAsset(h.ctx, engine.PurgeRequest{Repo: repo, Path: "a/"})
	wantErrCode(t, err, apperr.Invalid)
	_, err = h.eng.PurgeAsset(h.ctx, engine.PurgeRequest{Repo: repo, Path: "a/../b"})
	wantErrCode(t, err, apperr.Invalid)
	_, err = h.eng.PurgeVersion(h.ctx, engine.PurgeRequest{Repo: repo, Package: "p"})
	wantErrCode(t, err, apperr.Invalid)
	_, err = h.eng.PurgeVersion(h.ctx, engine.PurgeRequest{Repo: repo, Package: "missing", Version: "1"})
	wantErrCode(t, err, apperr.NotFound)

	pending := must(h.raw.InsertPendingAsset(h.ctx, engine.Asset{RepositoryID: repo.ID, Path: "a/pending.jar", CreatedAt: h.clk.Now(), UpdatedAt: h.clk.Now()}))(t)
	_, err = h.eng.PurgeAsset(h.ctx, engine.PurgeRequest{Repo: repo, Path: pending.Path, Reason: "r"})
	wantErrCode(t, err, apperr.Conflict)
}

func TestPurgeAssetRetriesAfterStorageFailure(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	repo := h.hosted(engine.WriteAllowRedeploy, nil)
	h.put(repo, "x/secret.jar", []byte("secret"))
	h.blobs.fail("Delete", errors.New("s3 down"))
	_, err := h.eng.PurgeAsset(h.ctx, engine.PurgeRequest{Repo: repo, Path: "x/secret.jar", Reason: "r"})
	wantErrCode(t, err, apperr.Unavailable)
	a := must(h.raw.FindAsset(h.ctx, repo.ID, "x/secret.jar"))(t)
	if a.Status != engine.AssetPurging {
		t.Fatalf("status after failed purge = %s", a.Status)
	}
	_, err = h.eng.OpenHosted(h.ctx, repo, "x/secret.jar", nil)
	wantErrCode(t, err, apperr.NotFound)
	_, err = h.eng.Put(h.ctx, engine.PutRequest{Repo: repo, Path: "x/secret.jar", Body: bytes.NewReader([]byte("new"))})
	wantErrCode(t, err, apperr.Conflict)
	if !h.objectExists(repo, "x/secret.jar") {
		t.Fatal("object vanished although delete failed")
	}
	if len(h.events.ofType(engine.EventAssetPurged)) != 0 {
		t.Fatal("event emitted for a failed purge")
	}
	h.blobs.fail("Delete", nil)
	res := must(h.eng.PurgeAsset(h.ctx, engine.PurgeRequest{Repo: repo, Path: "x/secret.jar", Reason: "r"}))(t)
	if len(res.Assets) != 1 || h.objectExists(repo, "x/secret.jar") {
		t.Fatalf("retry did not finish: %+v", res)
	}
	_, err = h.raw.FindAsset(h.ctx, repo.ID, "x/secret.jar")
	wantErrCode(t, err, apperr.NotFound)
}

func TestPurgeVersionBlocksReuseInDenyRedeploy(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	repo := h.hosted(engine.WriteDenyRedeploy, nil)
	files := map[string]string{"g/a/1.0/a-1.0.jar": "jar", "g/a/1.0/a-1.0.pom": "pom", "g/a/1.0/a-1.0-sources.jar": "src"}
	h.putVersion(repo, "g:a", "1.0", files)
	h.putVersion(repo, "g:a", "2.0", map[string]string{"g/a/2.0/a-2.0.jar": "jar2"})
	must(h.eng.DeleteAsset(h.ctx, repo, "g/a/1.0/a-1.0-sources.jar", "alice"))(t)
	pkg := must(h.raw.FindPackage(h.ctx, repo.ID, "g:a"))(t)

	h.blobs.fail("Delete", errors.New("s3 down"))
	_, err := h.eng.PurgeVersion(h.ctx, engine.PurgeRequest{Repo: repo, Package: "g:a", Version: "1.0", Reason: "malware"})
	wantErrCode(t, err, apperr.Unavailable)
	if v := must(h.raw.FindVersion(h.ctx, pkg.ID, "1.0"))(t); v.Status != engine.VersionPurged {
		t.Fatalf("version status after failed purge = %s", v.Status)
	}
	versions := must(h.raw.ListVersions(h.ctx, pkg.ID))(t)
	if len(versions) != 1 || versions[0].Version != "2.0" {
		t.Fatalf("purged version still listed: %+v", versions)
	}
	h.blobs.fail("Delete", nil)

	res := must(h.eng.PurgeVersion(h.ctx, engine.PurgeRequest{Repo: repo, Package: "g:a", Version: "1.0", Actor: "admin", Reason: "malware"}))(t)
	paths := []string{}
	for _, a := range res.Assets {
		paths = append(paths, a.Path)
	}
	if !res.VersionPurged || !slices.Equal(paths, []string{"g/a/1.0/a-1.0-sources.jar", "g/a/1.0/a-1.0.jar", "g/a/1.0/a-1.0.pom"}) {
		t.Fatalf("result = %+v", res)
	}
	for path := range files {
		if h.objectExists(repo, path) {
			t.Fatalf("%s still in storage", path)
		}
	}
	if !h.objectExists(repo, "g/a/2.0/a-2.0.jar") {
		t.Fatal("other version touched")
	}
	ev := h.events.ofType(engine.EventVersionPurged)
	if len(ev) != 1 || ev[0].Version != "1.0" || ev[0].Package != "g:a" || len(ev[0].Assets) != 3 {
		t.Fatalf("version events = %+v", ev)
	}

	_, err = h.eng.Put(h.ctx, engine.PutRequest{Repo: repo, Path: "g/a/1.0/a-1.0.jar", Body: bytes.NewReader([]byte("new")), Coordinates: &engine.Coordinates{Package: "g:a", Version: "1.0"}})
	wantErrCode(t, err, apperr.Conflict)
	_, err = h.raw.FindAsset(h.ctx, repo.ID, "g/a/1.0/a-1.0.jar")
	wantErrCode(t, err, apperr.NotFound)

	again := must(h.eng.PurgeVersion(h.ctx, engine.PurgeRequest{Repo: repo, Package: "g:a", Version: "1.0", Reason: "again"}))(t)
	if len(again.Assets) != 0 || !again.VersionPurged {
		t.Fatalf("repeat purge = %+v", again)
	}
}

func TestPurgedVersionReusableWhereRedeployAllowed(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	repo := h.hosted(engine.WriteAllowRedeploy, nil)
	h.putVersion(repo, "g:s", "1.0-SNAPSHOT", map[string]string{"g/s/1.0-SNAPSHOT/s-1.0-SNAPSHOT.jar": "one"})
	must(h.eng.PurgeVersion(h.ctx, engine.PurgeRequest{Repo: repo, Package: "g:s", Version: "1.0-SNAPSHOT", Reason: "r"}))(t)
	h.putVersion(repo, "g:s", "1.0-SNAPSHOT", map[string]string{"g/s/1.0-SNAPSHOT/s-1.0-SNAPSHOT.jar": "two"})
	pkg := must(h.raw.FindPackage(h.ctx, repo.ID, "g:s"))(t)
	if v := must(h.raw.FindVersion(h.ctx, pkg.ID, "1.0-SNAPSHOT"))(t); v.Status != engine.VersionNormal {
		t.Fatalf("status after republish = %s", v.Status)
	}
	if got := len(must(h.raw.ListVersions(h.ctx, pkg.ID))(t)); got != 1 {
		t.Fatalf("versions = %d", got)
	}
}

func TestPurgeVersionGuardInsideCommit(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	repo := h.hosted(engine.WriteDenyRedeploy, nil)
	h.putVersion(repo, "g:r", "1", map[string]string{"g/r/1/r-1.jar": "one"})
	must(h.eng.PurgeVersion(h.ctx, engine.PurgeRequest{Repo: repo, Package: "g:r", Version: "1", Reason: "r"}))(t)
	pending := must(h.raw.InsertPendingAsset(h.ctx, engine.Asset{RepositoryID: repo.ID, Path: "g/r/1/r-1.jar", CreatedAt: h.clk.Now(), UpdatedAt: h.clk.Now()}))(t)
	_, err := h.raw.CommitAsset(h.ctx, engine.CommitAsset{Asset: pending, Coordinates: &engine.Coordinates{Package: "g:r", Version: "1"}, Now: h.clk.Now()})
	wantErrCode(t, err, apperr.Conflict)
	pending.Status = engine.AssetVisible
	committed := must(h.raw.CommitAsset(h.ctx, engine.CommitAsset{Asset: pending, Coordinates: &engine.Coordinates{Package: "g:r", Version: "1"}, ReusePurged: true, Now: h.clk.Now()}))(t)
	if committed.Status != engine.AssetVisible {
		t.Fatalf("committed = %+v", committed)
	}
}

func TestPurgeCacheAndDenyRule(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	up := testkit.NewUpstream(t)
	up.Put("org/evil/1/evil-1.jar", []byte("evil"))
	up.Put("org/ok/1/ok-1.jar", []byte("ok"))
	proxy := h.proxy(up.URL, nil)
	if got := h.mustOpen(t, proxy, "org/ok/1/ok-1.jar", engine.ProxyOptions{}); got != "ok" {
		t.Fatalf("first fetch = %q", got)
	}
	res := must(h.eng.PurgeCache(h.ctx, engine.PurgeRequest{Repo: proxy, Path: "org/ok/1/ok-1.jar", Actor: "admin", Reason: "stale"}))(t)
	if len(res.Assets) != 1 || res.Assets[0].SHA256 != engine.SumBytes([]byte("ok")).SHA256 || res.Denied {
		t.Fatalf("result = %+v", res)
	}
	if h.objectExists(proxy, "org/ok/1/ok-1.jar") {
		t.Fatal("cached object still present")
	}
	_, err := h.raw.FindProxyEntry(h.ctx, proxy.ID, "org/ok/1/ok-1.jar")
	wantErrCode(t, err, apperr.NotFound)
	if got := h.mustOpen(t, proxy, "org/ok/1/ok-1.jar", engine.ProxyOptions{}); got != "ok" || up.Hits("org/ok/1/ok-1.jar") != 2 {
		t.Fatalf("refetch = %q hits %d", got, up.Hits("org/ok/1/ok-1.jar"))
	}
	_, err = h.eng.PurgeCache(h.ctx, engine.PurgeRequest{Repo: proxy, Path: "org/none.jar", Reason: "r"})
	wantErrCode(t, err, apperr.NotFound)

	h.mustOpen(t, proxy, "org/evil/1/evil-1.jar", engine.ProxyOptions{})
	h.blobs.fail("Delete", errors.New("s3 down"))
	_, err = h.eng.PurgeCache(h.ctx, engine.PurgeRequest{Repo: proxy, Path: "org/evil/1/evil-1.jar", Reason: "malware", Deny: true})
	wantErrCode(t, err, apperr.Unavailable)
	h.blobs.fail("Delete", nil)
	res = must(h.eng.PurgeCache(h.ctx, engine.PurgeRequest{Repo: proxy, Path: "org/evil/1/evil-1.jar", Reason: "malware", Deny: true}))(t)
	if !res.Denied || len(res.Assets) != 1 {
		t.Fatalf("deny result = %+v", res)
	}
	updated := must(h.raw.GetRepositoryByID(h.ctx, proxy.ID))(t)
	if !slices.Equal(updated.Config.Proxy.DenyPaths, []string{"org/evil/1/evil-1.jar"}) {
		t.Fatalf("deny paths = %v", updated.Config.Proxy.DenyPaths)
	}
	hits := up.Hits("org/evil/1/evil-1.jar")
	_, err = h.open(updated, "org/evil/1/evil-1.jar", engine.ProxyOptions{})
	wantErrCode(t, err, apperr.NotFound)
	if up.Hits("org/evil/1/evil-1.jar") != hits {
		t.Fatal("denied path reached the upstream")
	}
	res = must(h.eng.PurgeCache(h.ctx, engine.PurgeRequest{Repo: updated, Path: "org/never/1/never-1.jar", Reason: "pre-emptive", Deny: true}))(t)
	if !res.Denied || len(res.Assets) != 0 {
		t.Fatalf("pre-emptive deny = %+v", res)
	}
	again := must(h.raw.GetRepositoryByID(h.ctx, proxy.ID))(t)
	must(h.eng.PurgeCache(h.ctx, engine.PurgeRequest{Repo: again, Path: "org/never/1/never-1.jar", Reason: "twice", Deny: true}))(t)
	if final := must(h.raw.GetRepositoryByID(h.ctx, proxy.ID))(t); len(final.Config.Proxy.DenyPaths) != 2 {
		t.Fatalf("deny paths = %v", final.Config.Proxy.DenyPaths)
	}
	if got := len(h.events.ofType(engine.EventAssetPurged)); got != 4 {
		t.Fatalf("purge events = %d", got)
	}
}

func TestDenyPrefixBlocksWholeDirectory(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	up := testkit.NewUpstream(t)
	up.Put("org/bad/x.jar", []byte("x"))
	proxy := h.proxy(up.URL, func(pc *engine.ProxyConfig) { pc.DenyPaths = []string{"org/bad/"} })
	_, err := h.open(proxy, "org/bad/x.jar", engine.ProxyOptions{})
	wantErrCode(t, err, apperr.NotFound)
	if up.Hits("org/bad/x.jar") != 0 {
		t.Fatal("upstream contacted")
	}
}
