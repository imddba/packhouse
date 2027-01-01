package npm

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
)

type tarEntry struct {
	name string
	body string
	kind byte
}

func buildTarball(t *testing.T, entries ...tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		kind := e.kind
		if kind == 0 {
			kind = tar.TypeReg
		}
		h := &tar.Header{Name: e.name, Mode: 0o644, Size: int64(len(e.body)), Typeflag: kind}
		if kind == tar.TypeDir {
			h.Size = 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if kind == tar.TypeReg {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestReadManifest(t *testing.T) {
	t.Parallel()
	good := buildTarball(t,
		tarEntry{name: "package/", kind: tar.TypeDir},
		tarEntry{name: "package/lib/package.json", body: `{"name":"nested"}`},
		tarEntry{name: "package/package.json", body: `{"name":"@s/n","version":"1.0.0"}`},
	)
	m, err := readManifest(bytes.NewReader(good))
	if err != nil || string(m["name"]) != `"@s/n"` {
		t.Fatalf("manifest = %v %v", m, err)
	}
	other := buildTarball(t, tarEntry{name: "./node-pkg/package.json", body: `{"name":"x","version":"2.0.0"}`})
	if m, err := readManifest(bytes.NewReader(other)); err != nil || string(m["version"]) != `"2.0.0"` {
		t.Fatalf("differently named root = %v %v", m, err)
	}
	for name, body := range map[string][]byte{
		"not gzip":        []byte("plain"),
		"missing":         buildTarball(t, tarEntry{name: "package/index.js", body: "x"}),
		"not an object":   buildTarball(t, tarEntry{name: "package/package.json", body: `[1]`}),
		"not json":        buildTarball(t, tarEntry{name: "package/package.json", body: `{`}),
		"malformed tar":   gzipped(t, []byte(strings.Repeat("x", 1024))),
		"root level file": buildTarball(t, tarEntry{name: "package.json", body: `{}`}),
	} {
		if _, err := readManifest(bytes.NewReader(body)); !apperr.Is(err, apperr.Invalid) {
			t.Errorf("%s: error = %v", name, err)
		}
	}
	padded := buildTarball(t,
		tarEntry{name: "package/index.js", body: strings.Repeat("x", 64<<10)},
		tarEntry{name: "package/package.json", body: `{"name":"x","version":"1.0.0"}`},
	)
	if _, err := readManifestWithin(bytes.NewReader(padded), 32<<10); !apperr.Is(err, apperr.TooLarge) {
		t.Errorf("decompression past the scan limit = %v", err)
	}
	if _, err := readManifestWithin(bytes.NewReader(padded), 128<<10); err != nil {
		t.Errorf("tarball within the scan limit = %v", err)
	}
	huge := buildTarball(t, tarEntry{name: "package/package.json", body: `{"a":"` + strings.Repeat("x", maxPackageJSON) + `"}`})
	if _, err := readManifest(bytes.NewReader(huge)); !apperr.Is(err, apperr.TooLarge) {
		t.Errorf("huge package.json = %v", err)
	}
}

func gzipped(t *testing.T, b []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	_, _ = gz.Write(b)
	_ = gz.Close()
	return buf.Bytes()
}

func TestManifestIdentity(t *testing.T) {
	t.Parallel()
	n, v, err := manifestIdentity(map[string]json.RawMessage{"name": json.RawMessage(`"@s/n"`), "version": json.RawMessage(`"1.0.0"`)})
	if err != nil || n.Full != "@s/n" || v != "1.0.0" {
		t.Fatalf("identity = %+v %s %v", n, v, err)
	}
	for _, m := range []map[string]json.RawMessage{
		{},
		{"name": json.RawMessage(`"x"`)},
		{"name": json.RawMessage(`1`), "version": json.RawMessage(`"1.0.0"`)},
		{"name": json.RawMessage(`"bad name"`), "version": json.RawMessage(`"1.0.0"`)},
	} {
		if _, _, err := manifestIdentity(m); !apperr.Is(err, apperr.Invalid) {
			t.Errorf("manifestIdentity(%v) = %v", m, err)
		}
	}
}

func TestSpool(t *testing.T) {
	t.Parallel()
	f, err := spool(strings.NewReader("12345"), 5)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(f)
	name := f.Name()
	discard(f)
	if string(b) != "12345" {
		t.Errorf("spooled = %q", b)
	}
	if _, err := os.Stat(name); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("spool file left behind: %v", err)
	}
	if _, err := spool(strings.NewReader("123456"), 5); !apperr.Is(err, apperr.TooLarge) {
		t.Errorf("over limit = %v", err)
	}
	if _, err := spool(failingReader{err: errors.New("reset")}, 5); !apperr.Is(err, apperr.Invalid) {
		t.Errorf("read error = %v", err)
	}
	if _, err := spool(failingReader{err: &http.MaxBytesError{Limit: 5}}, 5); !apperr.Is(err, apperr.TooLarge) {
		t.Errorf("max bytes = %v", err)
	}
	if _, err := spool(failingReader{err: apperr.New(apperr.TooLarge, "x")}, 5); !apperr.Is(err, apperr.TooLarge) {
		t.Errorf("app error = %v", err)
	}
}

func TestManifestJSON(t *testing.T) {
	t.Parallel()
	manifest := map[string]json.RawMessage{
		"name": json.RawMessage(`"x"`),
		"dist": json.RawMessage(`{"integrity":"old","shasum":"old","fileCount":3}`),
		"url":  json.RawMessage(`"a<b>"`),
	}
	sums := engine.SumBytes([]byte("tarball"))
	got := string(manifestJSON(manifest, "x/-/x-1.0.0.tgz", sums))
	for _, want := range []string{`"fileCount":3`, `"shasum":"` + sums.SHA1 + `"`, `"integrity":"sha512-`, `"tarball":"x/-/x-1.0.0.tgz"`, `"a<b>"`} {
		if !strings.Contains(got, want) {
			t.Errorf("manifest %s misses %s", got, want)
		}
	}
	if strings.Contains(got, "old") {
		t.Errorf("stale checksums kept: %s", got)
	}
	bare := string(manifestJSON(map[string]json.RawMessage{}, "p", engine.Checksums{}))
	if bare != `{"dist":{"tarball":"p"}}` {
		t.Errorf("bare manifest = %s", bare)
	}
	if !jsonEqual(json.RawMessage(`{"a":1,"b":2}`), json.RawMessage(`{"b":2, "a":1}`)) || jsonEqual(json.RawMessage(`{`), json.RawMessage(`{}`)) {
		t.Error("jsonEqual")
	}
}
