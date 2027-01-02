package testkit

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"testing"
)

func NpmTarball(t testing.TB, name, version string, extra map[string]any) []byte {
	t.Helper()
	manifest := map[string]any{"name": name, "version": version, "description": "package " + name, "main": "index.js"}
	for k, v := range extra {
		manifest[k] = v
	}
	pkg, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("encode package.json: %v", err)
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range []struct {
		name string
		body []byte
	}{
		{"package/package.json", pkg},
		{"package/index.js", []byte("module.exports = \"" + name + "@" + version + "\"\n")},
	} {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Mode: 0o644, Size: int64(len(f.body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatalf("tar header %s: %v", f.name, err)
		}
		if _, err := tw.Write(f.body); err != nil {
			t.Fatalf("tar write %s: %v", f.name, err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
	return buf.Bytes()
}
