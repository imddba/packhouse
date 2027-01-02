package maven

import (
	"encoding/json"
	"testing"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
)

func TestNamespaceRules(t *testing.T) {
	t.Parallel()
	a := &Adapter{}
	for in, want := range map[string]string{" com.company ": "com.company", "io.github.some-user": "io.github.some-user", "com": "com"} {
		if got, err := a.NormalizeNamespacePrefix(in); err != nil || got != want {
			t.Errorf("NormalizeNamespacePrefix(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "com..company", "com.company.", "com/company", ".com"} {
		if _, err := a.NormalizeNamespacePrefix(in); !apperr.Is(err, apperr.Invalid) {
			t.Errorf("NormalizeNamespacePrefix(%q) error = %v", in, err)
		}
	}
	for in, want := range map[string]string{"com.company": "com/company/", "com": "com/", "": ""} {
		if got := a.NamespacePathPrefix(in); got != want {
			t.Errorf("NamespacePathPrefix(%q) = %q, want %q", in, got, want)
		}
	}
	if a.CompareVersions("1.10", "1.9") <= 0 || a.Format() != model.FormatMaven {
		t.Error("versions")
	}
}

func TestSettings(t *testing.T) {
	t.Parallel()
	a := &Adapter{}
	got, err := a.NormalizeSettings(model.TypeHosted, nil, nil)
	if err != nil || string(got) != `{"version_policy":"mixed"}` {
		t.Fatalf("default = %s %v", got, err)
	}
	got, err = a.NormalizeSettings(model.TypeHosted, got, json.RawMessage(`{"version_policy":"snapshot"}`))
	if err != nil || string(got) != `{"version_policy":"snapshot"}` || a.DefaultWritePolicy(got) != model.WriteAllowRedeploy {
		t.Fatalf("snapshot = %s %v", got, err)
	}
	got, err = a.NormalizeSettings(model.TypeHosted, got, json.RawMessage(`{}`))
	if err != nil || string(got) != `{"version_policy":"snapshot"}` {
		t.Fatalf("keep = %s %v", got, err)
	}
	if got, err := a.NormalizeSettings(model.TypeHosted, got, json.RawMessage(`null`)); err != nil || string(got) != `{"version_policy":"snapshot"}` {
		t.Fatalf("null = %s %v", got, err)
	}
	for _, in := range []string{`{"version_policy":"nightly"}`, `{"bogus":1}`, `[`} {
		if _, err := a.NormalizeSettings(model.TypeHosted, nil, json.RawMessage(in)); !apperr.Is(err, apperr.Invalid) {
			t.Errorf("%s error = %v", in, err)
		}
	}
	if got, err := a.NormalizeSettings(model.TypeProxy, nil, json.RawMessage(`{"version_policy":"release"}`)); got != nil || err != nil {
		t.Fatalf("proxy = %s %v", got, err)
	}
	if a.DefaultWritePolicy(nil) != "" || a.DefaultWritePolicy(Settings{VersionPolicy: VersionRelease}.Raw()) != "" {
		t.Error("release repositories keep the generic default")
	}
	if string(a.LegacySettings(json.RawMessage(`{"visibility":"public","version_policy":"release"}`))) != `{"version_policy":"release"}` {
		t.Error("legacy version policy")
	}
	if a.LegacySettings(json.RawMessage(`{"visibility":"public"}`)) != nil || a.LegacySettings(json.RawMessage(`[`)) != nil {
		t.Error("legacy without version policy")
	}
}

func TestDefaultsAndNexus(t *testing.T) {
	t.Parallel()
	a := &Adapter{}
	d := a.DefaultRepositories(map[string]string{})
	if len(d.Members) != 3 || d.Members[2].Config.Proxy.UpstreamURL != DefaultUpstream || d.Group.Config.Group.WriteMember != "maven-releases" {
		t.Fatalf("defaults = %+v", d)
	}
	if RepoSettings(d.Members[0]).VersionPolicy != VersionRelease || RepoSettings(d.Members[1]).VersionPolicy != VersionSnapshot {
		t.Fatalf("default policies = %s %s", d.Members[0].Config.Settings, d.Members[1].Config.Settings)
	}
	if d := a.DefaultRepositories(map[string]string{"upstream": "http://u/"}); d.Members[2].Config.Proxy.UpstreamURL != "http://u/" {
		t.Fatal("upstream param")
	}
	if len(a.NexusFormats()) != 1 || a.NexusFormats()[0] != "maven2" {
		t.Fatal("nexus formats")
	}
	for in, want := range map[string]string{
		`{"maven":{"versionPolicy":"RELEASE"}}`:  `{"version_policy":"release"}`,
		`{"maven":{"versionPolicy":"SNAPSHOT"}}`: `{"version_policy":"snapshot"}`,
		`{"maven":{"versionPolicy":"MIXED"}}`:    `{"version_policy":"mixed"}`,
		`{}`:                                     `{"version_policy":"mixed"}`,
	} {
		if got := a.NexusSettings(json.RawMessage(in)); string(got) != want {
			t.Errorf("NexusSettings(%s) = %s", in, got)
		}
	}
}

func TestPackagePath(t *testing.T) {
	t.Parallel()
	a := &Adapter{}
	for name, want := range map[string]string{"com.acme:lib": "com/acme/lib/", "org.example.deep:core-api": "org/example/deep/core-api/", "nocolon": "nocolon/"} {
		if got := a.PackagePath(model.Package{Name: name}); got != want {
			t.Errorf("PackagePath(%q) = %q, want %q", name, got, want)
		}
	}
}
