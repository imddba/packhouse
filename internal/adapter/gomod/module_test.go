package gomod

import (
	"encoding/json"
	"testing"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
)

func TestNamespaceRules(t *testing.T) {
	t.Parallel()
	a := &Adapter{}
	for _, in := range []string{"git.example.com/", "github.com/Company/tools"} {
		if got, err := a.NormalizeNamespacePrefix(" " + in + " "); err != nil || got != in {
			t.Errorf("NormalizeNamespacePrefix(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "/abs", ".hidden", "a//b", "a/../b", "a b", "a\tb", "mod@v1", `a\b`} {
		if _, err := a.NormalizeNamespacePrefix(in); !apperr.Is(err, apperr.Invalid) {
			t.Errorf("NormalizeNamespacePrefix(%q) error = %v", in, err)
		}
	}
	for in, want := range map[string]string{"git.example.com/": "git.example.com/", "github.com/Company": "github.com/!company"} {
		if got := a.NamespacePathPrefix(in); got != want {
			t.Errorf("NamespacePathPrefix(%q) = %q, want %q", in, got, want)
		}
	}
	if a.ReleaseType("v0.0.0-20240101000000-abcdefabcdef") != model.ReleasePrerelease || a.ReleaseType("v1.2.0") != model.ReleaseStable {
		t.Error("release type")
	}
	if a.CompareVersions("v1.10.0", "v1.9.0") <= 0 {
		t.Error("versions")
	}
}

func TestSettings(t *testing.T) {
	t.Parallel()
	a := &Adapter{}
	if got, err := a.NormalizeSettings(model.TypeProxy, nil, nil); got != nil || err != nil {
		t.Fatalf("empty = %s %v", got, err)
	}
	got, err := a.NormalizeSettings(model.TypeProxy, nil, json.RawMessage(`{"sumdb_name":" sum.example.org ","sumdb_url":"https://s/"}`))
	if err != nil || string(got) != `{"sumdb_name":"sum.example.org","sumdb_url":"https://s/"}` {
		t.Fatalf("set = %s %v", got, err)
	}
	got, err = a.NormalizeSettings(model.TypeProxy, got, json.RawMessage(`{"sumdb_url":""}`))
	if err != nil || string(got) != `{"sumdb_name":"sum.example.org"}` {
		t.Fatalf("partial = %s %v", got, err)
	}
	for _, in := range []string{`{"sumdb_url":"ftp://x"}`, `{"sumdb_name":"a/b"}`, `{"bogus":1}`} {
		if _, err := a.NormalizeSettings(model.TypeProxy, nil, json.RawMessage(in)); !apperr.Is(err, apperr.Invalid) {
			t.Errorf("%s error = %v", in, err)
		}
	}
	if got, err := a.NormalizeSettings(model.TypeHosted, nil, json.RawMessage(`{"sumdb_name":"x"}`)); got != nil || err != nil {
		t.Fatalf("hosted = %s %v", got, err)
	}
	if a.DefaultWritePolicy(nil) != "" {
		t.Error("go has no write policy opinion")
	}
	legacy := `{"proxy":{"upstream_url":"u","sumdb_name":"n","sumdb_url":"http://s"}}`
	if got := a.LegacySettings(json.RawMessage(legacy)); string(got) != `{"sumdb_name":"n","sumdb_url":"http://s"}` {
		t.Errorf("legacy = %s", got)
	}
	if a.LegacySettings(json.RawMessage(`{"proxy":{"upstream_url":"u"}}`)) != nil || a.LegacySettings(json.RawMessage(`{}`)) != nil {
		t.Error("legacy without sumdb")
	}
}

func TestDefaultsAndNexus(t *testing.T) {
	t.Parallel()
	a := &Adapter{}
	d := a.DefaultRepositories(map[string]string{"sumdb_url": "http://s/"})
	if len(d.Members) != 2 || d.Members[1].Config.Proxy.UpstreamURL != DefaultUpstream || RepoSettings(d.Members[1]).SumDBURL != "http://s/" || d.Group.Config.Group.WriteMember != "go-hosted" {
		t.Fatalf("defaults = %+v", d)
	}
	if d := a.DefaultRepositories(map[string]string{"upstream": "http://u/"}); d.Members[1].Config.Proxy.UpstreamURL != "http://u/" || d.Members[1].Config.Settings != nil {
		t.Fatal("upstream param")
	}
	if len(a.NexusFormats()) != 1 || a.NexusFormats()[0] != "go" || a.NexusSettings(json.RawMessage(`{}`)) != nil {
		t.Fatal("nexus")
	}
}

func TestPackagePath(t *testing.T) {
	t.Parallel()
	a := &Adapter{}
	for name, want := range map[string]string{"git.example.com/team/lib": "git.example.com/team/lib/@v/", "github.com/Azure/sdk": "github.com/!azure/sdk/@v/"} {
		if got := a.PackagePath(model.Package{Name: name}); got != want {
			t.Errorf("PackagePath(%q) = %q, want %q", name, got, want)
		}
	}
}
