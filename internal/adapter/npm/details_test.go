package npm

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"strings"
	"testing"

	"example.com/packhouse/internal/format"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/pkgmeta"
)

func testTarball(t *testing.T, files map[string]string, order ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, name := range order {
		body := files[name]
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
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

func rawManifest(t *testing.T, m map[string]any) map[string]json.RawMessage {
	t.Helper()
	b, _ := json.Marshal(m)
	var out map[string]json.RawMessage
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestManifestDetails(t *testing.T) {
	t.Parallel()
	m := rawManifest(t, map[string]any{
		"description": "UI kit", "homepage": "https://ui.example.com", "license": "MIT",
		"repository":           map[string]string{"type": "git", "url": "git+https://git.example.com/acme/mono.git", "directory": "packages/ui"},
		"dependencies":         map[string]string{"zod": "^4", "clsx": "^2"},
		"peerDependencies":     map[string]string{"react": ">=18"},
		"optionalDependencies": map[string]string{"fsevents": "*"},
		"devDependencies":      map[string]string{"vitest": "*"},
		"readme":               "# From manifest",
	})
	d := ManifestDetails(m, []byte("See [docs](docs/a.md)<script>alert(1)</script>"))
	if d.Description != "UI kit" || d.Homepage != "https://ui.example.com" || d.License != "MIT" || d.RepositoryURL != "https://git.example.com/acme/mono" {
		t.Fatalf("details = %+v", d)
	}
	if !strings.Contains(d.ReadmeHTML, `href="https://git.example.com/acme/mono/blob/HEAD/packages/ui/docs/a.md"`) || strings.Contains(d.ReadmeHTML, "script") {
		t.Fatalf("readme = %s", d.ReadmeHTML)
	}
	want := []model.Dependency{{Name: "clsx", Version: "^2"}, {Name: "zod", Version: "^4"}, {Name: "react", Version: ">=18", Scope: "peer"}, {Name: "fsevents", Version: "*", Scope: "optional"}}
	if len(d.Dependencies) != len(want) {
		t.Fatalf("dependencies = %+v", d.Dependencies)
	}
	for i := range want {
		if d.Dependencies[i] != want[i] {
			t.Fatalf("dependencies = %+v", d.Dependencies)
		}
	}
	fallback := ManifestDetails(m, nil)
	if !strings.Contains(fallback.ReadmeHTML, "From manifest") {
		t.Fatalf("manifest readme = %s", fallback.ReadmeHTML)
	}
	missing := ManifestDetails(rawManifest(t, map[string]any{"readme": missingReadme}), nil)
	if missing.ReadmeHTML != "" {
		t.Fatalf("placeholder readme = %s", missing.ReadmeHTML)
	}
	for raw, want := range map[string]string{
		`{"type":"ISC"}`:                     "ISC",
		`[{"type":"MIT"},{"type":"Apache"}]`: "(MIT OR Apache)",
		`[{"type":"MIT"}]`:                   "MIT",
		`42`:                                 "",
	} {
		if got := licenseName(json.RawMessage(raw)); got != want {
			t.Errorf("licenseName(%s) = %q", raw, got)
		}
	}
	legacy := ManifestDetails(rawManifest(t, map[string]any{"licenses": []map[string]string{{"type": "BSD"}}, "repository": "github:acme/x"}), nil)
	if legacy.License != "BSD" || legacy.RepositoryURL != "https://github.com/acme/x" {
		t.Fatalf("legacy = %+v", legacy)
	}
	if repo, _ := repositoryOf(json.RawMessage(`42`)); repo != "" {
		t.Fatalf("repository of number = %q", repo)
	}
}

func TestManifestKeywordsAndAuthors(t *testing.T) {
	t.Parallel()
	d := ManifestDetails(rawManifest(t, map[string]any{
		"keywords": []string{"http", "client"}, "author": "Ann Lee <ann@example.com> (https://ann.example.com)",
		"maintainers": []map[string]string{{"name": "bob"}},
	}), nil)
	if len(d.Keywords) != 2 || d.Keywords[1] != "client" || len(d.Authors) != 1 || d.Authors[0] != "Ann Lee <ann@example.com>" {
		t.Fatalf("details = %+v", d)
	}
	d = ManifestDetails(rawManifest(t, map[string]any{
		"keywords":    "http, client  retry",
		"maintainers": []any{map[string]string{"name": "bob", "email": "bob@example.com"}, map[string]string{"email": "cy@example.com"}, "dee", 42},
	}), nil)
	if strings.Join(d.Keywords, "|") != "http|client|retry" || strings.Join(d.Authors, "|") != "bob <bob@example.com>|cy@example.com|dee" {
		t.Fatalf("details = %+v", d)
	}
	d = ManifestDetails(rawManifest(t, map[string]any{"keywords": 42, "author": map[string]string{"name": "Eve"}}), nil)
	if d.Keywords != nil || len(d.Authors) != 1 || d.Authors[0] != "Eve" {
		t.Fatalf("details = %+v", d)
	}
}

func TestTarballReadme(t *testing.T) {
	t.Parallel()
	files := map[string]string{"package/README": "plain", "package/readme.md": "markdown", "package/docs/README.md": "nested", "package/package.json": "{}"}
	got, err := tarballReadme(bytes.NewReader(testTarball(t, files, "package/docs/README.md", "package/README", "package/package.json", "package/readme.md")))
	if err != nil || string(got) != "markdown" {
		t.Fatalf("readme = %q %v", got, err)
	}
	got, err = tarballReadme(bytes.NewReader(testTarball(t, files, "package/README", "package/package.json")))
	if err != nil || string(got) != "plain" {
		t.Fatalf("plain readme = %q %v", got, err)
	}
	got, err = tarballReadme(bytes.NewReader(testTarball(t, files, "package/package.json")))
	if err != nil || got != nil {
		t.Fatalf("no readme = %q %v", got, err)
	}
	big := map[string]string{"package/README.md": strings.Repeat("x", pkgmeta.MaxReadme+10)}
	got, err = tarballReadme(bytes.NewReader(testTarball(t, big, "package/README.md")))
	if err != nil || len(got) != pkgmeta.MaxReadme+1 {
		t.Fatalf("big readme = %d %v", len(got), err)
	}
	if _, err := tarballReadme(strings.NewReader("not gzip")); err == nil {
		t.Fatal("invalid tarball accepted")
	}
}

func TestNpmDetailsCapability(t *testing.T) {
	t.Parallel()
	a := &Adapter{}
	if a.ReleaseType("2.0.0-beta.1") != model.ReleasePrerelease || a.ReleaseType("2.0.0") != model.ReleaseStable {
		t.Error("ReleaseType")
	}
	view := a.PackageView(model.Package{Metadata: json.RawMessage(`{"dist-tags":{"latest":"1.0.0","next":"2.0.0-beta.1"}}`)})
	if view.LatestVersion != "1.0.0" || view.Tags["next"] != "2.0.0-beta.1" {
		t.Errorf("package view = %+v", view)
	}
	for _, c := range []struct {
		v    model.Version
		want *format.Notice
	}{
		{model.Version{Metadata: json.RawMessage(`{"deprecated":"use v2"}`), Status: model.VersionDeprecated}, &format.Notice{Kind: format.NoticeDeprecated, Message: "use v2"}},
		{model.Version{Metadata: json.RawMessage(`{}`), Status: model.VersionDeprecated}, &format.Notice{Kind: format.NoticeDeprecated, Message: deprecatedDefault}},
		{model.Version{Metadata: json.RawMessage(`{"deprecated":""}`), Status: model.VersionNormal}, nil},
		{model.Version{Metadata: json.RawMessage(`{}`), Status: model.VersionNormal}, nil},
	} {
		got := a.VersionNotice(c.v, model.VersionDetails{})
		if (got == nil) != (c.want == nil) || (got != nil && *got != *c.want) {
			t.Errorf("VersionNotice(%s) = %+v, want %+v", c.v.Metadata, got, c.want)
		}
	}
}
