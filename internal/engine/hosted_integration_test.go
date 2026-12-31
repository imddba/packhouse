//go:build integration

package engine_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/testkit"
)

func TestHostedRepository(t *testing.T) {
	t.Parallel()
	h := newHarness(t)

	t.Run("put commits a visible asset with checksums and coordinates", func(t *testing.T) {
		repo := h.hosted(engine.WriteDenyRedeploy, nil)
		body := []byte("jar-content")
		a := must(h.eng.Put(h.ctx, engine.PutRequest{
			Repo: repo, Path: "/com/example/lib/1.0/lib-1.0.jar", Body: bytes.NewReader(body), ContentType: "application/java-archive",
			Actor: "alice", Coordinates: &engine.Coordinates{Package: "com.example:lib", Namespace: "com.example", Version: "1.0"},
		}))(t)
		if a.Status != engine.AssetVisible || a.Size != int64(len(body)) || a.Checksums != engine.SumBytes(body) {
			t.Fatalf("asset = %+v", a)
		}
		if a.UploadedBy != "alice" || a.ContentType != "application/java-archive" || a.PackageID == nil || a.VersionID == nil {
			t.Fatalf("asset metadata = %+v", a)
		}
		found := must(h.eng.FindVisibleAsset(h.ctx, repo, "com/example/lib/1.0/lib-1.0.jar"))(t)
		if found.ID != a.ID {
			t.Fatalf("found %d, want %d", found.ID, a.ID)
		}
		c := must(h.eng.OpenHosted(h.ctx, repo, "com/example/lib/1.0/lib-1.0.jar", nil))(t)
		if got := readContent(t, c); got != string(body) || c.Source != repo.Name || c.Asset.ID != a.ID {
			t.Fatalf("content %q source %q", got, c.Source)
		}
		part := must(h.eng.Open(h.ctx, repo, nil, "com/example/lib/1.0/lib-1.0.jar", engine.OpenOptions{Range: &engine.ByteRange{Start: 4, End: 6}}))(t)
		if got := readContent(t, part); got != "con" {
			t.Fatalf("range = %q", got)
		}
		if _, err := h.eng.OpenHosted(h.ctx, repo, "missing.jar", nil); !apperr.Is(err, apperr.NotFound) {
			t.Fatalf("missing error = %v", err)
		}
	})

	t.Run("deny redeploy rejects overwrite unless mutable", func(t *testing.T) {
		repo := h.hosted(engine.WriteDenyRedeploy, nil)
		first := h.put(repo, "g/a/1/a-1.pom", []byte("v1"))
		_, err := h.eng.Put(h.ctx, engine.PutRequest{Repo: repo, Path: "g/a/1/a-1.pom", Body: strings.NewReader("v2")})
		if !apperr.Is(err, apperr.Conflict) {
			t.Fatalf("redeploy error = %v, want conflict", err)
		}
		again := must(h.eng.Put(h.ctx, engine.PutRequest{Repo: repo, Path: "g/a/1/a-1.pom", Body: strings.NewReader("v3"), Mutable: true, Actor: "bob"}))(t)
		if again.ID != first.ID || again.Checksums != engine.SumBytes([]byte("v3")) || again.ContentType != "application/java-archive" || again.UploadedBy != "bob" {
			t.Fatalf("mutable overwrite = %+v", again)
		}
		c := must(h.eng.OpenHosted(h.ctx, repo, "g/a/1/a-1.pom", nil))(t)
		if got := readContent(t, c); got != "v3" {
			t.Fatalf("content = %q", got)
		}
	})

	t.Run("allow redeploy replaces content and content type", func(t *testing.T) {
		repo := h.hosted(engine.WriteAllowRedeploy, nil)
		h.put(repo, "g/b/1/b-1.jar", []byte("old"))
		a := must(h.eng.Put(h.ctx, engine.PutRequest{Repo: repo, Path: "g/b/1/b-1.jar", Body: strings.NewReader("newer"), ContentType: "application/zip"}))(t)
		if a.Size != 5 || a.ContentType != "application/zip" {
			t.Fatalf("asset = %+v", a)
		}
	})

	t.Run("checksum mismatch discards the upload", func(t *testing.T) {
		repo := h.hosted(engine.WriteDenyRedeploy, nil)
		_, err := h.eng.Put(h.ctx, engine.PutRequest{Repo: repo, Path: "g/c/1/c-1.jar", Body: strings.NewReader("data"), Expected: engine.Checksums{SHA1: strings.Repeat("0", 40)}})
		if !apperr.Is(err, apperr.ChecksumMismatch) {
			t.Fatalf("error = %v, want checksum mismatch", err)
		}
		if _, err := h.raw.FindAsset(h.ctx, repo.ID, "g/c/1/c-1.jar"); !apperr.Is(err, apperr.NotFound) {
			t.Fatalf("pending row survived: %v", err)
		}
		if _, err := h.blobs.Head(h.ctx, repo.Bucket, repo.ObjectKey("g/c/1/c-1.jar")); !apperr.Is(err, apperr.NotFound) {
			t.Fatalf("object survived: %v", err)
		}
		want := engine.SumBytes([]byte("data"))
		a := must(h.eng.Put(h.ctx, engine.PutRequest{Repo: repo, Path: "g/c/1/c-1.jar", Body: strings.NewReader("data"), Expected: engine.Checksums{SHA1: strings.ToUpper(want.SHA1), MD5: want.MD5}}))(t)
		if a.Checksums != want {
			t.Fatalf("checksums = %+v", a.Checksums)
		}
		_, err = h.eng.Put(h.ctx, engine.PutRequest{Repo: repo, Path: "g/c/1/c-1.jar", Body: strings.NewReader("other"), Mutable: true, Expected: engine.Checksums{SHA256: "bad"}})
		if !apperr.Is(err, apperr.ChecksumMismatch) {
			t.Fatalf("overwrite mismatch error = %v", err)
		}
		kept := must(h.eng.OpenHosted(h.ctx, repo, "g/c/1/c-1.jar", nil))(t)
		if got := readContent(t, kept); got != "data" {
			t.Fatalf("overwrite mismatch destroyed the original: %q", got)
		}
		replaced := engine.SumBytes([]byte("fresh"))
		a = must(h.eng.Put(h.ctx, engine.PutRequest{Repo: repo, Path: "g/c/1/c-1.jar", Body: strings.NewReader("fresh"), Mutable: true, Expected: engine.Checksums{SHA256: replaced.SHA256}}))(t)
		if a.Checksums != replaced {
			t.Fatalf("staged overwrite checksums = %+v", a.Checksums)
		}
		if got := readContent(t, must(h.eng.OpenHosted(h.ctx, repo, "g/c/1/c-1.jar", nil))(t)); got != "fresh" {
			t.Fatalf("staged overwrite content = %q", got)
		}
		h.blobs.fail("Copy", apperr.New(apperr.Unavailable, "copy down"))
		_, err = h.eng.Put(h.ctx, engine.PutRequest{Repo: repo, Path: "g/c/1/c-1.jar", Body: strings.NewReader("again"), Mutable: true, Expected: engine.Checksums{SHA256: engine.SumBytes([]byte("again")).SHA256}})
		h.blobs.fail("Copy", nil)
		if !apperr.Is(err, apperr.Unavailable) {
			t.Fatalf("copy failure error = %v", err)
		}
	})

	t.Run("size limit rejects oversized uploads", func(t *testing.T) {
		repo := h.hosted(engine.WriteAllowRedeploy, func(c *engine.RepoConfig) { c.MaxFileSize = 4 })
		_, err := h.eng.Put(h.ctx, engine.PutRequest{Repo: repo, Path: "big.bin", Body: bytes.NewReader(make([]byte, 10))})
		if !apperr.Is(err, apperr.TooLarge) {
			t.Fatalf("error = %v, want too large", err)
		}
		if _, err := h.raw.FindAsset(h.ctx, repo.ID, "big.bin"); !apperr.Is(err, apperr.NotFound) {
			t.Fatalf("pending row survived: %v", err)
		}
		h.put(repo, "big.bin", []byte("tiny"))
		_, err = h.eng.Put(h.ctx, engine.PutRequest{Repo: repo, Path: "big.bin", Body: bytes.NewReader(make([]byte, 10))})
		if !apperr.Is(err, apperr.TooLarge) {
			t.Fatalf("overwrite error = %v, want too large", err)
		}
	})

	t.Run("allowed names gate coordinates", func(t *testing.T) {
		repo := h.hosted(engine.WriteDenyRedeploy, func(c *engine.RepoConfig) { c.AllowedNames = []string{"com.acme:*"} })
		_, err := h.eng.Put(h.ctx, engine.PutRequest{Repo: repo, Path: "org/x/1/x-1.jar", Body: strings.NewReader("x"), Coordinates: &engine.Coordinates{Package: "org.x:x", Version: "1"}})
		if !apperr.Is(err, apperr.Forbidden) {
			t.Fatalf("error = %v, want forbidden", err)
		}
		must(h.eng.Put(h.ctx, engine.PutRequest{Repo: repo, Path: "com/acme/y/1/y-1.jar", Body: strings.NewReader("y"), Coordinates: &engine.Coordinates{Package: "com.acme:y", Version: "1"}}))(t)
	})

	t.Run("delete restore and republish", func(t *testing.T) {
		repo := h.hosted(engine.WriteDenyRedeploy, nil)
		a := h.put(repo, "g/d/1/d-1.jar", []byte("first"))
		deleted := must(h.eng.DeleteAsset(h.ctx, repo, "g/d/1/d-1.jar", "tester"))(t)
		if deleted.ID != a.ID {
			t.Fatalf("deleted %d, want %d", deleted.ID, a.ID)
		}
		if _, err := h.eng.FindVisibleAsset(h.ctx, repo, "g/d/1/d-1.jar"); !apperr.Is(err, apperr.NotFound) {
			t.Fatalf("deleted asset still visible: %v", err)
		}
		if _, err := h.eng.DeleteAsset(h.ctx, repo, "g/d/1/d-1.jar", "tester"); !apperr.Is(err, apperr.NotFound) {
			t.Fatalf("second delete error = %v", err)
		}
		testkit.NoErr(t, h.eng.RestoreAsset(h.ctx, repo, a.ID, "tester"), "restore")
		c := must(h.eng.OpenHosted(h.ctx, repo, "g/d/1/d-1.jar", nil))(t)
		if got := readContent(t, c); got != "first" {
			t.Fatalf("restored content = %q", got)
		}
		if err := h.eng.RestoreAsset(h.ctx, repo, a.ID, "tester"); !apperr.Is(err, apperr.NotFound) {
			t.Fatalf("restore of visible asset error = %v", err)
		}
		must(h.eng.DeleteAsset(h.ctx, repo, "g/d/1/d-1.jar", "tester"))(t)
		again := h.put(repo, "g/d/1/d-1.jar", []byte("second"))
		if again.ID == a.ID || again.Checksums != engine.SumBytes([]byte("second")) {
			t.Fatalf("republished asset = %+v", again)
		}
	})

	t.Run("pending upload blocks concurrent writers", func(t *testing.T) {
		repo := h.hosted(engine.WriteAllowRedeploy, nil)
		must(h.raw.InsertPendingAsset(h.ctx, engine.Asset{RepositoryID: repo.ID, Path: "busy.jar", Status: engine.AssetPending, CreatedAt: h.clk.Now(), UpdatedAt: h.clk.Now()}))(t)
		if _, err := h.eng.Put(h.ctx, engine.PutRequest{Repo: repo, Path: "busy.jar", Body: strings.NewReader("x")}); !apperr.Is(err, apperr.Conflict) {
			t.Fatalf("error = %v, want conflict", err)
		}
		if _, err := h.eng.FindVisibleAsset(h.ctx, repo, "busy.jar"); !apperr.Is(err, apperr.NotFound) {
			t.Fatalf("pending asset visible: %v", err)
		}
	})

	t.Run("downloads are recorded and flushed", func(t *testing.T) {
		repo := h.hosted(engine.WriteDenyRedeploy, nil)
		a := h.put(repo, "dl.jar", []byte("dl"))
		for range 3 {
			readContent(t, must(h.eng.OpenHosted(h.ctx, repo, "dl.jar", nil))(t))
		}
		testkit.NoErr(t, h.eng.Downloads().Flush(h.ctx, h.eng.Store()), "flush")
		got := must(h.raw.GetAsset(h.ctx, repo.ID, a.ID))(t)
		if got.DownloadCount != 3 || got.LastDownloadedAt == nil || !got.LastDownloadedAt.Equal(h.eng.Clock().Now()) {
			t.Fatalf("download stats = %d %v", got.DownloadCount, got.LastDownloadedAt)
		}
	})
}

func TestHostedRepositoryFailures(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	boom := errors.New("boom")

	t.Run("store lookup failure", func(t *testing.T) {
		repo := h.hosted(engine.WriteDenyRedeploy, nil)
		h.store.fail("FindAsset", boom)
		defer h.store.fail("FindAsset", nil)
		if _, err := h.eng.Put(h.ctx, engine.PutRequest{Repo: repo, Path: "a.jar", Body: strings.NewReader("a")}); !errors.Is(err, boom) {
			t.Fatalf("error = %v", err)
		}
	})

	t.Run("pending insert failure", func(t *testing.T) {
		repo := h.hosted(engine.WriteDenyRedeploy, nil)
		h.store.fail("InsertPendingAsset", boom)
		defer h.store.fail("InsertPendingAsset", nil)
		if _, err := h.eng.Put(h.ctx, engine.PutRequest{Repo: repo, Path: "a.jar", Body: strings.NewReader("a")}); !errors.Is(err, boom) {
			t.Fatalf("error = %v", err)
		}
	})

	t.Run("storage write failures are classified", func(t *testing.T) {
		repo := h.hosted(engine.WriteDenyRedeploy, nil)
		h.blobs.fail("Put", boom)
		h.store.fail("RemoveAssetRow", boom)
		h.blobs.fail("Delete", boom)
		_, err := h.eng.Put(h.ctx, engine.PutRequest{Repo: repo, Path: "a.jar", Body: strings.NewReader("a")})
		if !apperr.Is(err, apperr.Unavailable) || !errors.Is(err, boom) {
			t.Fatalf("plain error = %v, want unavailable", err)
		}
		h.store.fail("RemoveAssetRow", nil)
		h.blobs.fail("Put", apperr.New(apperr.Forbidden, "bucket policy"))
		_, err = h.eng.Put(h.ctx, engine.PutRequest{Repo: repo, Path: "b.jar", Body: strings.NewReader("b")})
		if !apperr.Is(err, apperr.Forbidden) {
			t.Fatalf("typed error = %v, want forbidden", err)
		}
		h.blobs.fail("Put", nil)
		_, err = h.eng.Put(h.ctx, engine.PutRequest{Repo: repo, Path: "c.jar", Body: strings.NewReader("c"), Expected: engine.Checksums{MD5: "00"}})
		if !apperr.Is(err, apperr.ChecksumMismatch) {
			t.Fatalf("mismatch error = %v", err)
		}
		h.blobs.fail("Delete", nil)
		if _, err := h.eng.Put(h.ctx, engine.PutRequest{Repo: repo, Path: "a.jar", Body: strings.NewReader("a")}); !apperr.Is(err, apperr.Conflict) {
			t.Fatalf("orphaned pending row error = %v, want conflict", err)
		}
		h.put(repo, "d.jar", []byte("recovered"))
	})

	t.Run("overwrite storage failure keeps the asset", func(t *testing.T) {
		repo := h.hosted(engine.WriteAllowRedeploy, nil)
		a := h.put(repo, "keep.jar", []byte("keep"))
		h.blobs.fail("Put", boom)
		_, err := h.eng.Put(h.ctx, engine.PutRequest{Repo: repo, Path: "keep.jar", Body: strings.NewReader("new")})
		h.blobs.fail("Put", nil)
		if !apperr.Is(err, apperr.Unavailable) {
			t.Fatalf("error = %v", err)
		}
		got := must(h.eng.FindVisibleAsset(h.ctx, repo, "keep.jar"))(t)
		if got.Checksums != a.Checksums {
			t.Fatal("failed overwrite changed the asset")
		}
	})

	t.Run("commit failure", func(t *testing.T) {
		repo := h.hosted(engine.WriteDenyRedeploy, nil)
		h.store.fail("CommitAsset", boom)
		_, err := h.eng.Put(h.ctx, engine.PutRequest{Repo: repo, Path: "a.jar", Body: strings.NewReader("a")})
		h.store.fail("CommitAsset", nil)
		if !errors.Is(err, boom) {
			t.Fatalf("error = %v", err)
		}
	})

	t.Run("removing a deleted row before republish fails", func(t *testing.T) {
		repo := h.hosted(engine.WriteDenyRedeploy, nil)
		h.put(repo, "a.jar", []byte("a"))
		must(h.eng.DeleteAsset(h.ctx, repo, "a.jar", "tester"))(t)
		h.store.fail("RemoveAssetRow", boom)
		_, err := h.eng.Put(h.ctx, engine.PutRequest{Repo: repo, Path: "a.jar", Body: strings.NewReader("b")})
		h.store.fail("RemoveAssetRow", nil)
		if !errors.Is(err, boom) {
			t.Fatalf("error = %v", err)
		}
	})

	t.Run("delete and read failures", func(t *testing.T) {
		repo := h.hosted(engine.WriteDenyRedeploy, nil)
		h.put(repo, "a.jar", []byte("a"))
		h.store.fail("MarkAssetDeleted", boom)
		_, err := h.eng.DeleteAsset(h.ctx, repo, "a.jar", "tester")
		h.store.fail("MarkAssetDeleted", nil)
		if !errors.Is(err, boom) {
			t.Fatalf("delete error = %v", err)
		}
		h.blobs.fail("Get", boom)
		_, err = h.eng.OpenHosted(h.ctx, repo, "a.jar", nil)
		h.blobs.fail("Get", nil)
		if !errors.Is(err, boom) {
			t.Fatalf("read error = %v", err)
		}
	})
}
