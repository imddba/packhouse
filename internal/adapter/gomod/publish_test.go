package gomod

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/testkit"
)

const testModule = "git.example.com/team/lib"

func TestCheckModuleVersion(t *testing.T) {
	t.Parallel()
	ok := [][2]string{
		{testModule, "v1.0.0"},
		{testModule, "v0.0.0-20260101000000-abcdefabcdef"},
		{testModule + "/v2", "v2.3.0"},
		{"github.com/old/lib", "v2.0.0+incompatible"},
		{"gopkg.in/yaml.v3", "v3.0.1"},
	}
	for _, c := range ok {
		if err := CheckModuleVersion(c[0], c[1]); err != nil {
			t.Errorf("CheckModuleVersion(%s, %s): %v", c[0], c[1], err)
		}
	}
	bad := [][2]string{
		{testModule, ""},
		{testModule, "1.0.0"},
		{testModule, "v1.0"},
		{testModule, "v1.0.0+build"},
		{testModule, "v2.0.0"},
		{testModule + "/v2", "v1.0.0"},
		{"nodot/lib", "v1.0.0"},
		{testModule + "/v2", "v2.0.0+incompatible"},
		{testModule, "v1.0.0+incompatible"},
	}
	for _, c := range bad {
		if err := CheckModuleVersion(c[0], c[1]); !apperr.Is(err, apperr.Invalid) {
			t.Errorf("CheckModuleVersion(%s, %s) = %v, want invalid", c[0], c[1], err)
		}
	}
}

func TestCheckModFile(t *testing.T) {
	t.Parallel()
	if err := CheckModFile(testModule, []byte("module "+testModule+"\n\ngo 1.21\n")); err != nil {
		t.Fatalf("valid go.mod: %v", err)
	}
	if err := CheckModFile(testModule, SynthesizedMod(testModule)); err != nil {
		t.Fatalf("synthesized go.mod: %v", err)
	}
	cases := map[string][]byte{
		"syntax":    []byte("module (\n"),
		"no module": []byte("go 1.21\n"),
		"mismatch":  []byte("module git.example.com/other\n"),
	}
	for name, data := range cases {
		if err := CheckModFile(testModule, data); !apperr.Is(err, apperr.Invalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := CheckModFile(testModule, bytes.Repeat([]byte("x"), maxModFile+1)); !apperr.Is(err, apperr.TooLarge) {
		t.Errorf("oversized go.mod: %v", err)
	}
	if got := string(SynthesizedMod("git.example.com/with space")); got != "module \"git.example.com/with space\"\n" {
		t.Errorf("SynthesizedMod quoting = %q", got)
	}
}

func writeZip(t *testing.T, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "m.zip")
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestInspectZip(t *testing.T) {
	t.Parallel()
	prefix := testModule + "@v1.0.0/"
	gomod := "module " + testModule + "\n"
	withMod := writeZip(t, testkit.GoModuleZip(t, prefix, map[string]string{"go.mod": gomod, "lib.go": "package lib\n"}))
	data, has, err := InspectZip(testModule, "v1.0.0", withMod)
	if err != nil || !has || string(data) != gomod {
		t.Fatalf("zip with go.mod = %q %v %v", data, has, err)
	}
	noMod := writeZip(t, testkit.GoModuleZip(t, prefix, map[string]string{"lib.go": "package lib\n"}))
	if data, has, err := InspectZip(testModule, "v1.0.0", noMod); err != nil || has || data != nil {
		t.Fatalf("zip without go.mod = %q %v %v", data, has, err)
	}
	incompatible := writeZip(t, testkit.GoModuleZip(t, "github.com/old/lib@v2.0.0+incompatible/", map[string]string{"go.mod": "module github.com/old/lib\n"}))
	bad := map[string]string{
		"wrong prefix":    writeZip(t, testkit.GoModuleZip(t, testModule+"@v1.0.1/", map[string]string{"lib.go": "package lib\n"})),
		"module mismatch": writeZip(t, testkit.GoModuleZip(t, prefix, map[string]string{"go.mod": "module git.example.com/other\n"})),
		"not a zip":       writeZip(t, []byte("definitely not a zip")),
		"nested go.mod":   writeZip(t, testkit.GoModuleZip(t, prefix, map[string]string{"sub/go.mod": "module x\n"})),
	}
	for name, file := range bad {
		if _, _, err := InspectZip(testModule, "v1.0.0", file); !apperr.Is(err, apperr.Invalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, _, err := InspectZip("github.com/old/lib", "v2.0.0+incompatible", incompatible); !apperr.Is(err, apperr.Invalid) {
		t.Errorf("+incompatible with go.mod: %v", err)
	}
	if _, _, err := InspectZip(testModule, "v1.0.0", filepath.Join(t.TempDir(), "missing.zip")); !apperr.Is(err, apperr.Invalid) {
		t.Errorf("missing file: %v", err)
	}
}

func TestSpoolEnforcesLimit(t *testing.T) {
	t.Parallel()
	f, err := spool(strings.NewReader("12345"), 5)
	if err != nil {
		t.Fatalf("spool within limit: %v", err)
	}
	discard(f)
	if _, err := os.Stat(f.Name()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("discard left %s behind", f.Name())
	}
	if _, err := spool(strings.NewReader("123456"), 5); !apperr.Is(err, apperr.TooLarge) {
		t.Errorf("oversized body: %v", err)
	}
	if _, err := spool(iotest.ErrReader(errors.New("boom")), 5); !apperr.Is(err, apperr.Invalid) {
		t.Errorf("failing body: %v", err)
	}
}

func TestZipLimitHonoursRepositoryMaximum(t *testing.T) {
	t.Parallel()
	if got := zipLimit(engine.Repository{}); got != 500<<20 {
		t.Errorf("default limit = %d", got)
	}
	if got := zipLimit(engine.Repository{Config: engine.RepoConfig{MaxFileSize: 1024}}); got != 1024 {
		t.Errorf("repository limit = %d", got)
	}
	if got := zipLimit(engine.Repository{Config: engine.RepoConfig{MaxFileSize: 1 << 40}}); got != 500<<20 {
		t.Errorf("limit above protocol maximum = %d", got)
	}
}
