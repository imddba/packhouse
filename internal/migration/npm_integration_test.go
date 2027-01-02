//go:build integration

package migration_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"example.com/packhouse/internal/testkit"
)

func npmTarball(t *testing.T, name, version string) []byte {
	t.Helper()
	pkg, err := json.Marshal(map[string]any{"name": name, "version": version, "main": "index.js"})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "package/package.json", Mode: 0o644, Size: int64(len(pkg)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(pkg); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestMigrationImportsNpmDocumentListedBeforeItsTarballs(t *testing.T) {
	e := newEnv(t)
	e.nexus.AddRepository(testkit.NexusRepo{Name: "nx-npm", Format: "npm", Type: "hosted"})
	at := testkit.Epoch.Add(-24 * time.Hour)
	const name = "@acme/first"
	doc := []byte(`{"name":"` + name + `","dist-tags":{"latest":"1.0.0","next":"2.0.0"},` +
		`"versions":{"1.0.0":{"name":"` + name + `","version":"1.0.0"},"2.0.0":{"name":"` + name + `","version":"2.0.0","deprecated":"use 3"}},` +
		`"time":{"1.0.0":"2020-01-02T03:04:05.000Z","2.0.0":"2021-01-02T03:04:05.000Z"}}`)
	e.nexus.Put("nx-npm", name, doc, at)
	e.nexus.Put("nx-npm", name+"/-/first-2.0.0.tgz", npmTarball(t, name, "2.0.0"), at)
	e.nexus.Put("nx-npm", name+"/-/first-1.0.0.tgz", npmTarball(t, name, "1.0.0"), at)

	j := e.createJob(map[string]any{"repositories": []map[string]any{{"source": "nx-npm", "target": "npm-hosted", "create": false}}})
	e.runJobs()
	j = e.job(j.ID)
	if j.Status != "succeeded" || j.Totals.Failed != 0 || j.Totals.Listed != 3 || j.Totals.Imported != 2 || j.Totals.Derived != 1 {
		t.Fatalf("job = %+v items %+v", j, e.items(j.ID, ""))
	}
	var packument struct {
		Tags     map[string]string `json:"dist-tags"`
		Time     map[string]string `json:"time"`
		Versions map[string]struct {
			Deprecated string `json:"deprecated"`
		} `json:"versions"`
	}
	if status := e.Client(t).JSON(http.MethodGet, "/repository/npm-hosted/@acme%2ffirst", nil, &packument); status != http.StatusOK {
		t.Fatalf("packument: %d", status)
	}
	if packument.Tags["next"] != "2.0.0" || packument.Versions["2.0.0"].Deprecated != "use 3" || packument.Time["1.0.0"] != "2020-01-02T03:04:05.000Z" {
		t.Fatalf("packument = %+v", packument)
	}
}
