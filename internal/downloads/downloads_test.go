package downloads

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCatalogListsTheRunningBinaryAndReleaseFiles(t *testing.T) {
	dir := t.TempDir()
	self := filepath.Join(t.TempDir(), "packhouse")
	write(t, self, "self")
	write(t, filepath.Join(dir, "packhouse-darwin-arm64"), "darwin")
	write(t, filepath.Join(dir, "packhouse-windows-amd64.exe"), "windows")
	write(t, filepath.Join(dir, SelfName()), "stale copy")
	write(t, filepath.Join(dir, "packhouse-linux-amd64.exe"), "wrong suffix")
	write(t, filepath.Join(dir, "README.md"), "ignored")
	if err := os.Mkdir(filepath.Join(dir, "packhouse-linux-arm64"), 0o700); err != nil {
		t.Fatal(err)
	}
	c := New(dir, self)
	files := c.List()
	names := map[string]File{}
	for _, f := range files {
		names[f.Name] = f
	}
	if len(files) != 3 {
		t.Fatalf("files = %+v", files)
	}
	if f := names["packhouse-darwin-arm64"]; f.OS != "darwin" || f.Arch != "arm64" || f.Size != 6 {
		t.Fatalf("darwin = %+v", f)
	}
	if f := names["packhouse-windows-amd64.exe"]; f.OS != "windows" || f.Arch != "amd64" {
		t.Fatalf("windows = %+v", f)
	}
	r, f, err := c.Open(SelfName())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	body, _ := io.ReadAll(r)
	if string(body) != "self" || f.Size != 4 {
		t.Fatalf("self = %q %+v", body, f)
	}
	if _, _, err := c.Open("packhouse-linux-amd64.exe"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
	if _, _, err := c.Open("../packhouse"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestCatalogWithoutDirectoryOrBinary(t *testing.T) {
	if files := New("", "").List(); len(files) != 0 {
		t.Fatalf("files = %+v", files)
	}
	if files := New(filepath.Join(t.TempDir(), "missing"), filepath.Join(t.TempDir(), "missing")).List(); len(files) != 0 {
		t.Fatalf("files = %+v", files)
	}
	var c *Catalog
	if files := c.List(); files != nil {
		t.Fatalf("files = %+v", files)
	}
	if Name("windows", "arm64") != "packhouse-windows-arm64.exe" {
		t.Fatal(Name("windows", "arm64"))
	}
}
