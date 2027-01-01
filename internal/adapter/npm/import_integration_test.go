//go:build integration

package npm_test

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/format"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/testkit"
)

func portalUpload(t *testing.T, f *fixture, repo string, tgz []byte, tag string, extra ...string) reply {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for i := 0; i+1 < len(extra); i += 2 {
		_ = w.WriteField(extra[i], extra[i+1])
	}
	if tag != "" {
		_ = w.WriteField("tag", tag)
	}
	if tgz != nil {
		fw, err := w.CreateFormFile("tarball", "upload.tgz")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = fw.Write(tgz)
	}
	_ = w.Close()
	status, data, header := f.admin.Do(http.MethodPost, "/api/v1/repositories/"+repo+"/upload", buf.Bytes(), http.Header{"Content-Type": {w.FormDataContentType()}})
	return reply{status: status, body: data, header: header}
}

func TestPortalUpload(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	tgz := tarball(t, lib, "1.0.0", nil)
	expectStatus(t, "upload", portalUpload(t, f, "npm-group", tgz, ""), http.StatusCreated)
	expectStatus(t, "upload with tag", portalUpload(t, f, "npm-hosted", tarball(t, lib, "2.0.0-beta.1", nil), "beta"), http.StatusCreated)
	doc := f.anon.document("npm-hosted", lib)
	if doc.Tags["latest"] != "1.0.0" || doc.Tags["beta"] != "2.0.0-beta.1" || doc.Versions["1.0.0"].Dist.Integrity != integrity(tgz) {
		t.Fatalf("document after portal uploads = %+v", doc)
	}
	expectStatus(t, "upload again", portalUpload(t, f, "npm-hosted", tgz, ""), http.StatusConflict)
	expectStatus(t, "invalid tag", portalUpload(t, f, "npm-hosted", tgz, "1.0.0"), http.StatusBadRequest)
	expectStatus(t, "tag too long", portalUpload(t, f, "npm-hosted", tgz, strings.Repeat("t", 300)), http.StatusBadRequest)
	expectStatus(t, "no tarball", portalUpload(t, f, "npm-hosted", nil, "beta"), http.StatusBadRequest)
	expectStatus(t, "unknown field", portalUpload(t, f, "npm-hosted", tgz, "", "bogus", "x"), http.StatusBadRequest)
	expectStatus(t, "not a tarball", portalUpload(t, f, "npm-hosted", []byte("nope"), ""), http.StatusBadRequest)
	expectStatus(t, "upload to proxy", portalUpload(t, f, "npm-proxy", tgz, ""), http.StatusMethodNotAllowed)
	m, ok := f.env.App.Formats.Module(model.FormatNpm)
	if !ok {
		t.Fatal("npm is not registered")
	}
	up := m.(format.PortalUpload)
	maven, err := f.env.App.Repos.Get(context.Background(), "maven-releases")
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	fw, _ := w.CreateFormFile("tarball", "x.tgz")
	_, _ = fw.Write(tgz)
	_ = w.Close()
	if _, err := up.PortalUpload(context.Background(), maven, model.Principal{}, multipart.NewReader(&buf, w.Boundary())); !apperr.Is(err, apperr.Invalid) {
		t.Fatalf("upload to a maven repository = %v", err)
	}
	if _, err := up.PortalUpload(context.Background(), maven, model.Principal{}, multipart.NewReader(strings.NewReader("garbage"), "b")); !apperr.Is(err, apperr.Invalid) {
		t.Fatalf("malformed form = %v", err)
	}
}

func TestImport(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	m, _ := f.env.App.Formats.Module(model.FormatNpm)
	imp := m.(format.Importer)
	hosted, err := f.env.App.Repos.Get(ctx, "npm-hosted")
	if err != nil {
		t.Fatal(err)
	}
	proxy, err := f.env.App.Repos.Get(ctx, "npm-proxy")
	if err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]engine.ImportKind{
		lib:                               engine.ImportFile,
		tarballPath(lib, "1.0.0"):         engine.ImportFile,
		"-/package/" + lib + "/dist-tags": engine.ImportUnsupported,
		"-/nope":                          engine.ImportUnsupported,
		lib + "/1.0.0":                    engine.ImportUnsupported,
	} {
		if got := imp.ImportKind(p); got != want {
			t.Errorf("ImportKind(%s) = %s, want %s", p, got, want)
		}
	}
	v1, v2 := tarball(t, lib, "1.0.0", nil), tarball(t, lib, "2.0.0", nil)
	nexusDoc := []byte(`{"name":"` + lib + `","dist-tags":{"latest":"1.0.0","beta":"2.0.0","ghost":"9.9.9"},` +
		`"versions":{"1.0.0":{"name":"` + lib + `","version":"1.0.0","deprecated":"too old"},"2.0.0":{"name":"` + lib + `","version":"2.0.0"}},` +
		`"time":{"1.0.0":"2019-03-04T05:06:07.000Z","2.0.0":"not a time"}}`)
	req := func(p string, body []byte) engine.ImportRequest {
		return engine.ImportRequest{Repo: hosted, Path: p, Body: bytes.NewReader(body), Actor: "nexus-import"}
	}
	if _, err := imp.Import(ctx, req(lib, nexusDoc)); !apperr.Is(err, apperr.Conflict) {
		t.Fatalf("document before any version = %v", err)
	}
	if _, err := imp.Import(ctx, req(tarballPath(lib, "1.0.0"), v1)); err != nil {
		t.Fatal(err)
	}
	res, err := imp.Import(ctx, req(lib, nexusDoc))
	if err != nil || !res.Derived {
		t.Fatalf("document import = %+v %v", res, err)
	}
	if _, err := imp.Import(ctx, req(tarballPath(lib, "2.0.0"), v2)); err != nil {
		t.Fatal(err)
	}
	doc := f.anon.document("npm-hosted", lib)
	if doc.Tags["latest"] != "1.0.0" || doc.Tags["beta"] != "2.0.0" || doc.Time["1.0.0"] != "2019-03-04T05:06:07.000Z" || doc.Versions["1.0.0"].Deprecated != "too old" {
		t.Fatalf("imported document = %+v", doc)
	}
	if doc.Versions["1.0.0"].NpmUser != nil {
		t.Fatal("imports keep the original manifest")
	}
	if _, err := imp.Import(ctx, req(lib, []byte("{"))); !apperr.Is(err, apperr.Invalid) {
		t.Fatalf("malformed document = %v", err)
	}
	if _, err := imp.Import(ctx, req("-/package/"+lib+"/dist-tags", nil)); !apperr.Is(err, apperr.Invalid) {
		t.Fatalf("unsupported path = %v", err)
	}
	if _, err := imp.Import(ctx, req("-/nope", nil)); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("invalid path = %v", err)
	}
	if _, err := imp.Import(ctx, engine.ImportRequest{Repo: proxy, Path: lib, Body: bytes.NewReader(nexusDoc)}); !apperr.Is(err, apperr.Invalid) {
		t.Fatalf("import into a proxy = %v", err)
	}
	if _, err := imp.Import(ctx, req(tarballPath(lib, "3.0.0"), v2)); !apperr.Is(err, apperr.Invalid) {
		t.Fatalf("tarball under the wrong path = %v", err)
	}
}

func TestNexusPassthroughAndDualRead(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	nexus := testkit.NewNexus(t)
	nexus.AddRepository(testkit.NexusRepo{Name: "npm-internal", Format: "npm", Type: "hosted"})
	old := tarball(t, "@legacy/tool", "0.9.0", nil)
	nexus.Put("npm-internal", "@legacy/tool", upstreamDocument(t, nexus.URL+"/repository/npm-internal/", "@legacy/tool", map[string][]byte{"0.9.0": old}, map[string]string{"latest": "0.9.0"}), testkit.Epoch)
	nexus.Put("npm-internal", tarballPath("@legacy/tool", "0.9.0"), old, testkit.Epoch)
	nexus.Put("npm-internal", "broken", []byte("nope"), testkit.Epoch)
	source := map[string]any{"url": nexus.URL, "repository": "npm-internal"}
	if status := f.admin.JSON(http.MethodPut, "/api/v1/repositories/npm-hosted/migration", map[string]any{"state": "passthrough", "nexus": source}, nil); status != http.StatusOK {
		t.Fatalf("passthrough: %d", status)
	}
	doc := f.anon.document("npm-group", "@legacy/tool")
	if doc.Tags["latest"] != "0.9.0" || doc.Versions["0.9.0"].Dist.Tarball != f.env.URL+"/repository/npm-group/"+tarballPath("@legacy/tool", "0.9.0") {
		t.Fatalf("passthrough document = %+v", doc)
	}
	if got := f.anon.mustGet("npm-hosted/" + tarballPath("@legacy/tool", "0.9.0")); !bytes.Equal(got.body, old) {
		t.Fatal("passthrough tarball")
	}
	expectStatus(t, "malformed nexus document", f.anon.get("npm-group/broken"), http.StatusBadGateway)
	if status := f.admin.JSON(http.MethodPut, "/api/v1/repositories/npm-hosted/migration", map[string]any{"state": "dual_read", "nexus": source}, nil); status != http.StatusOK {
		t.Fatalf("dual read: %d", status)
	}
	f.dev.publish("npm-hosted", "@legacy/new", "1.0.0", nil)
	if doc := f.anon.document("npm-hosted", "@legacy/new"); doc.Tags["latest"] != "1.0.0" {
		t.Fatalf("local document in dual read = %+v", doc)
	}
	if doc := f.anon.document("npm-hosted", "@legacy/tool"); doc.Tags["latest"] != "0.9.0" {
		t.Fatalf("nexus document in dual read = %+v", doc)
	}
}
