package gomod

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"

	"example.com/packhouse/internal/format"
	"example.com/packhouse/internal/model"
)

func testZip(t *testing.T, files map[string]string) *zip.Reader {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	return zr
}

const detailsMod = `// Deprecated: use example.com/lib/v2
module example.com/lib

go 1.22

require (
	example.com/dep v1.2.0
	example.com/ind v0.1.0 // indirect
)

retract (
	v1.0.1 // published by mistake
	[v1.1.0, v1.1.3]
)
`

func TestZipDetails(t *testing.T) {
	t.Parallel()
	root := "example.com/lib@v1.2.0/"
	zr := testZip(t, map[string]string{
		root + "README":          "plain readme",
		root + "README.md":       "# Lib\n\n[rel](docs/x.md) <script>x</script>",
		root + "docs/README.md":  "nested",
		root + "LICENSE":         "Permission is hereby granted, free of charge, to any person",
		root + "COPYING":         "GNU General Public License version 3",
		"other@v1.0.0/README.md": "other",
		root + "go.mod":          detailsMod,
	})
	d, err := ZipDetails(zr, "example.com/lib", "v1.2.0", []byte(detailsMod), 0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(d.ReadmeHTML, `<h1 id="readme-lib">Lib</h1>`) || strings.Contains(d.ReadmeHTML, "script") || strings.Contains(d.ReadmeHTML, "href") || d.License != "MIT" {
		t.Fatalf("details = %+v", d)
	}
	if d.Deprecated != "use example.com/lib/v2" || len(d.Dependencies) != 2 || d.Dependencies[1] != (model.Dependency{Name: "example.com/ind", Version: "v0.1.0", Scope: "indirect"}) {
		t.Fatalf("go.mod details = %+v", d)
	}
	if len(d.Retractions) != 2 || d.Retractions[0] != (model.Retraction{Low: "v1.0.1", High: "v1.0.1", Rationale: "published by mistake"}) {
		t.Fatalf("retractions = %+v", d.Retractions)
	}
	if empty := ModDetails([]byte("not a go.mod {")); empty.Dependencies != nil {
		t.Fatalf("invalid go.mod = %+v", empty)
	}
}

func TestZipDetailsLinksFilesOfTheModule(t *testing.T) {
	t.Parallel()
	root := "example.com/lib@v1.2.0/"
	zr := testZip(t, map[string]string{
		root + "README.md":     "[guide](docs/guide.md) [gone](docs/gone.md) ![logo](img/logo.png) ![notes](docs/guide.md) [dir](docs/)",
		root + "docs/guide.md": "guide",
		root + "img/logo.png":  "png",
		root + "docs/":         "",
	})
	d, err := ZipDetails(zr, "example.com/lib", "v1.2.0", nil, 42)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`href="/api/v1/components/42/versions/v1.2.0/files?path=docs%2Fguide.md"`,
		`src="/api/v1/components/42/versions/v1.2.0/files?path=img%2Flogo.png"`,
		"gone", "notes", "dir",
	} {
		if !strings.Contains(d.ReadmeHTML, want) {
			t.Errorf("README lacks %q:\n%s", want, d.ReadmeHTML)
		}
	}
	if strings.Count(d.ReadmeHTML, "/api/v1/") != 2 {
		t.Errorf("only existing files may be linked, images only to images:\n%s", d.ReadmeHTML)
	}
}

func TestPackageSynopsis(t *testing.T) {
	t.Parallel()
	root := "example.com/lib@v1.2.0/"
	cases := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"doc.go wins over other files", map[string]string{
			root + "a.go":   "// Package lib is from a.go.\npackage lib\n",
			root + "doc.go": "// Copyright 2027 Example.\n\n// Package lib parses widgets. It is fast.\npackage lib\n",
		}, "Package lib parses widgets."},
		{"first file with a doc comment", map[string]string{
			root + "a.go":           "package lib\n",
			root + "b.go":           "// Package lib builds things\n// for you.\npackage lib\n\nfunc broken( {",
			root + "b_test.go":      "// Package lib is a test.\npackage lib\n",
			root + "sub/doc.go":     "// Package sub is nested.\npackage sub\n",
			"other@v1.0.0/doc.go":   "// Package other is elsewhere.\npackage other\n",
			root + "ignored_gen.go": "//go:build ignore\n\n// Package main generates code.\npackage main\n",
		}, "Package lib builds things for you."},
		{"build ignored files are skipped", map[string]string{
			root + "gen.go": "//go:build ignore\n\n// Package main generates code.\npackage main\n",
		}, ""},
		{"no doc comment", map[string]string{root + "lib.go": "package lib\n", root + "README.md": "# Lib"}, ""},
		{"documentation package is skipped", map[string]string{root + "doc.go": "// Package documentation is not code.\npackage documentation\n"}, ""},
		{"copyright notices are not synopses", map[string]string{root + "doc.go": "// Copyright 2027 Example.\npackage lib\n"}, ""},
		{"not go source", map[string]string{root + "doc.go": "this is not go"}, ""},
	}
	for _, tc := range cases {
		if got := PackageSynopsis(testZip(t, tc.files), root); got != tc.want {
			t.Errorf("%s: synopsis = %q, want %q", tc.name, got, tc.want)
		}
	}
	d, err := ZipDetails(testZip(t, cases[0].files), "example.com/lib", "v1.2.0", nil, 0)
	if err != nil || d.Description != "Package lib parses widgets." {
		t.Fatalf("details = %+v, %v", d, err)
	}
}

func TestDetectLicense(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]string{
		"Apache License\n Version 2.0, January 2004":                                "Apache-2.0",
		"Redistribution and use in source and binary forms ... Neither the name of": "BSD-3-Clause",
		"Redistribution and use in source and binary forms, with or without":        "BSD-2-Clause",
		"Mozilla Public License Version 2.0":                                        "MPL-2.0",
		"GNU LESSER GENERAL PUBLIC LICENSE Version 3":                               "LGPL-3.0",
		"GNU GENERAL PUBLIC LICENSE\nVersion 2, June 1991":                          "GPL-2.0",
		"Permission to use, copy, modify, and/or distribute this software for any":  "ISC",
		"All rights reserved.":                                                      "",
	} {
		if got := DetectLicense([]byte(text)); got != want {
			t.Errorf("DetectLicense(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestGoDetailsCapability(t *testing.T) {
	t.Parallel()
	a := &Adapter{}
	if a.ReleaseType("v1.2.0-rc.1") != model.ReleasePrerelease || a.ReleaseType("v1.2.0") != model.ReleaseStable || a.ReleaseType("v0.0.0-20240101000000-abcdefabcdef") != model.ReleasePrerelease {
		t.Error("ReleaseType")
	}
	if v := a.PackageView(model.Package{}); v.Tags != nil || v.LatestVersion != "" {
		t.Errorf("package view = %+v", v)
	}
	latest := ModDetails([]byte(detailsMod))
	for version, want := range map[string]*format.Notice{
		"v1.0.1": {Kind: format.NoticeRetracted, Message: "published by mistake"},
		"v1.1.2": {Kind: format.NoticeRetracted},
		"v1.1.4": nil,
		"v1.0.0": nil,
	} {
		got := a.VersionNotice(model.Version{Version: version}, latest)
		if (got == nil) != (want == nil) || (got != nil && *got != *want) {
			t.Errorf("VersionNotice(%s) = %+v, want %+v", version, got, want)
		}
	}
	if _, err := zipFileDetails("/nonexistent.zip", "m", "v1.0.0", nil, 0); err == nil {
		t.Error("missing zip accepted")
	}
}
