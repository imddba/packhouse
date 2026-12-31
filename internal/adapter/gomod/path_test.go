package gomod

import (
	"testing"
)

func TestParseRecognisesGoproxyPaths(t *testing.T) {
	t.Parallel()
	cases := []struct {
		raw       string
		kind      Kind
		module    string
		version   string
		canonical bool
	}{
		{"git.example.com/demo/!greeter/@v/list", KindList, "git.example.com/demo/Greeter", "", false},
		{"git.example.com/demo/lib/@latest", KindLatest, "git.example.com/demo/lib", "", false},
		{"git.example.com/demo/lib/@v/v1.2.3.info", KindInfo, "git.example.com/demo/lib", "v1.2.3", true},
		{"git.example.com/demo/lib/@v/master.info", KindInfo, "git.example.com/demo/lib", "master", false},
		{"git.example.com/demo/lib/@v/v1.0.0-!r!c1.mod", KindMod, "git.example.com/demo/lib", "v1.0.0-RC1", true},
		{"git.example.com/demo/lib/v2/@v/v2.0.0.zip", KindZip, "git.example.com/demo/lib/v2", "v2.0.0", true},
		{"github.com/old/lib/@v/v2.1.0+incompatible.zip", KindZip, "github.com/old/lib", "v2.1.0+incompatible", true},
	}
	for _, c := range cases {
		p, err := Parse(c.raw)
		if err != nil {
			t.Fatalf("Parse(%q): %v", c.raw, err)
		}
		if p.Kind != c.kind || p.Module != c.module || p.Version != c.version || p.Canonical() != c.canonical || p.Raw != c.raw {
			t.Errorf("Parse(%q) = %+v", c.raw, p)
		}
	}
}

func TestParseRejectsMalformedPaths(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		"",
		"git.example.com/demo",
		"nodot/lib/@v/list",
		"git.example.com/Upper/@v/list",
		"git.example.com/demo/@v/x/v1.0.0.zip",
		"git.example.com/demo/@v/v1.0.0.txt",
		"git.example.com/demo/@v/v1.0.zip",
		"git.example.com/demo/@v/master.mod",
		"git.example.com/demo/@v/V1.0.0.info",
		"git.example.com/demo/@v/.info",
		"!!/@latest",
		"sumdb/sum.golang.org",
		"sumdb//latest",
		"sumdb/sum.golang.org/other",
		"sumdb/sum.golang.org/lookup/",
		"sumdb/sum.golang.org/tile/",
	} {
		if p, err := Parse(raw); err == nil {
			t.Errorf("Parse(%q) = %+v, want error", raw, p)
		}
	}
}

func TestParseSumDBPaths(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"sumdb/sum.golang.org/supported":                       "",
		"sumdb/sum.golang.org/latest":                          "",
		"sumdb/sum.golang.org/tile/8/0/x001/234.p/5":           "",
		"sumdb/sum.golang.org/lookup/github.com/!azure/x@v1.0": "github.com/Azure/x",
		"sumdb/sum.golang.org/lookup/github.com/no-version":    "",
		"sumdb/sum.golang.org/lookup/bad!/x@v1.0.0":            "",
	}
	for raw, lookup := range cases {
		p, err := Parse(raw)
		if err != nil {
			t.Fatalf("Parse(%q): %v", raw, err)
		}
		if p.Kind != KindSumDB || p.SumDBName != "sum.golang.org" || p.LookupModule() != lookup {
			t.Errorf("Parse(%q) = %+v lookup %q", raw, p, p.LookupModule())
		}
	}
}

func TestFilePathEscapesModuleAndVersion(t *testing.T) {
	t.Parallel()
	got, err := FilePath("git.example.com/Team/Lib", "v1.0.0-RC1", ".zip")
	if err != nil || got != "git.example.com/!team/!lib/@v/v1.0.0-!r!c1.zip" {
		t.Fatalf("FilePath = %q, %v", got, err)
	}
	if _, err := FilePath("nodot", "v1.0.0", ".mod"); err == nil {
		t.Error("invalid module path must fail")
	}
	if _, err := FilePath("git.example.com/a", "v1/0", ".mod"); err == nil {
		t.Error("invalid version must fail")
	}
}
