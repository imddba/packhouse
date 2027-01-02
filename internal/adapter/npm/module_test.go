package npm

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/model"
)

func TestModuleBasics(t *testing.T) {
	t.Parallel()
	a := New(Options{BaseURL: "http://ph/"})
	if a.Format() != model.FormatNpm || !a.SameNameShieldDefault() || a.NexusFormats()[0] != "npm" || len(BootstrapParams) != 1 {
		t.Error("module identity")
	}
	if got := a.repoURL(model.Repository{Name: "npm-group"}); got != "http://ph/repository/npm-group/" {
		t.Errorf("repoURL = %s", got)
	}
	if a.ReleaseType("1.0.0-rc.1") != model.ReleasePrerelease || a.ReleaseType("1.0.0") != model.ReleaseStable {
		t.Error("release type")
	}
	if a.CompareVersions("1.10.0", "1.9.0") <= 0 {
		t.Error("versions")
	}
}

func TestExtractToken(t *testing.T) {
	t.Parallel()
	a := &Adapter{}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	if a.ExtractToken(r) != "" {
		t.Error("no credentials")
	}
	r.Header.Set("Authorization", "Bearer  secret ")
	if got := a.ExtractToken(r); got != "secret" {
		t.Errorf("bearer = %q", got)
	}
	r.Header.Del("Authorization")
	r.SetBasicAuth("ci", "pw")
	if got := a.ExtractToken(r); got != "pw" {
		t.Errorf("basic = %q", got)
	}
}

func TestNamespaceRules(t *testing.T) {
	t.Parallel()
	a := &Adapter{}
	for in, want := range map[string]string{" @Company ": "@company", "@team/": "@team", "@a.b-c_d~e": "@a.b-c_d~e"} {
		if got, err := a.NormalizeNamespacePrefix(in); err != nil || got != want {
			t.Errorf("NormalizeNamespacePrefix(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "company", "@", "@-x", "@a/b", "@a b", "@" + string(make([]byte, 120))} {
		if _, err := a.NormalizeNamespacePrefix(in); !apperr.Is(err, apperr.Invalid) {
			t.Errorf("NormalizeNamespacePrefix(%q) = %v", in, err)
		}
	}
	if got := a.NamespacePathPrefix("@Company"); got != "@company/" {
		t.Errorf("NamespacePathPrefix = %s", got)
	}
}

func TestDefaultRepositories(t *testing.T) {
	t.Parallel()
	a := &Adapter{}
	defs := a.DefaultRepositories(map[string]string{})
	if len(defs.Members) != 2 || defs.Members[1].Config.Proxy.UpstreamURL != DefaultUpstream || defs.Group.Config.Group.WriteMember != "npm-hosted" {
		t.Fatalf("defaults = %+v", defs)
	}
	if defs.Members[0].Config.WritePolicy != model.WriteDenyRedeploy {
		t.Error("npm-hosted denies redeploys")
	}
	custom := a.DefaultRepositories(map[string]string{"upstream": "https://registry.npmmirror.com"})
	if custom.Members[1].Config.Proxy.UpstreamURL != "https://registry.npmmirror.com" {
		t.Errorf("custom upstream = %+v", custom.Members[1].Config.Proxy)
	}
}

func TestSearchText(t *testing.T) {
	t.Parallel()
	for in, want := range map[string][2]string{
		"greeter":                           {"greeter", ""},
		"scope:Company ui":                  {"ui", "@company"},
		"scope:@team keywords:x author:y z": {"z", "@team"},
		"":                                  {"", ""},
	} {
		text, scope := searchText(in)
		if text != want[0] || scope != want[1] {
			t.Errorf("searchText(%q) = %q %q", in, text, scope)
		}
	}
}

func TestParseRange(t *testing.T) {
	t.Parallel()
	if r := parseRange("bytes=5-"); r == nil || r.Start != 5 || r.End != -1 {
		t.Errorf("open range = %+v", r)
	}
	if r := parseRange("bytes=1-3"); r == nil || r.Start != 1 || r.End != 3 {
		t.Errorf("range = %+v", r)
	}
	for _, h := range []string{"", "bytes=-5", "bytes=1-2,4-5", "bytes=x-", "bytes=3-1", "bytes=1-x", "items=1-2", "bytes=-1-"} {
		if r := parseRange(h); r != nil {
			t.Errorf("parseRange(%q) = %+v", h, r)
		}
	}
}

func TestRetag(t *testing.T) {
	t.Parallel()
	m := packageMeta{DistTags: map[string]string{"latest": "2.0.0", "beta": "2.0.0", "old": "1.0.0"}}
	in := &incoming{hasTags: true, tags: map[string]string{"next": "1.5.0-rc.1", "ghost": "2.0.0"}}
	if !retag(&m, in, []string{"2.0.0"}, []string{"1.0.0", "1.5.0-rc.1"}) {
		t.Fatal("retag reported no change")
	}
	want := map[string]string{"latest": "1.5.0-rc.1", "old": "1.0.0", "next": "1.5.0-rc.1"}
	if len(m.DistTags) != len(want) {
		t.Fatalf("tags = %v", m.DistTags)
	}
	for k, v := range want {
		if m.DistTags[k] != v {
			t.Errorf("tags = %v", m.DistTags)
		}
	}
	empty := packageMeta{DistTags: map[string]string{"latest": "1.0.0"}}
	if !retag(&empty, &incoming{}, []string{"1.0.0"}, nil) || len(empty.DistTags) != 0 {
		t.Errorf("tags after removing everything = %v", empty.DistTags)
	}
	same := packageMeta{DistTags: map[string]string{"latest": "1.0.0"}}
	if retag(&same, &incoming{hasTags: true, tags: map[string]string{"latest": "1.0.0"}}, nil, []string{"1.0.0"}) {
		t.Error("unchanged tags report a change")
	}
}

func TestIncomingFields(t *testing.T) {
	t.Parallel()
	in := &incoming{}
	for key, raw := range map[string]string{"users": `{}`, "maintainers": `[]`, "dist-tags": `{"latest":"1.0.0"}`, "other": `1`} {
		if err := in.field(key, json.RawMessage(raw)); err != nil {
			t.Fatalf("field %s: %v", key, err)
		}
	}
	if !in.users || !in.maintainers || !in.hasTags || in.tags["latest"] != "1.0.0" {
		t.Errorf("incoming = %+v", in)
	}
	if err := in.field("name", json.RawMessage(`"a"`)); err != nil {
		t.Fatal(err)
	}
	for key, raw := range map[string]string{"name": `"b"`, "_id": `1`, "versions": `[]`} {
		if err := in.field(key, json.RawMessage(raw)); !apperr.Is(err, apperr.Invalid) {
			t.Errorf("field %s=%s error = %v", key, raw, err)
		}
	}
}

func TestDenied(t *testing.T) {
	t.Parallel()
	if !apperr.Is(denied(engine.Principal{Anonymous: true}), apperr.Unauthenticated) || !apperr.Is(denied(engine.Principal{}), apperr.Forbidden) {
		t.Error("denied")
	}
	if tarballLimit(engine.Repository{Config: model.RepoConfig{MaxFileSize: 7}}) != 7 || tarballLimit(engine.Repository{}) != engine.DefaultMaxFileSize {
		t.Error("tarballLimit")
	}
}

func TestPackagePath(t *testing.T) {
	t.Parallel()
	a := &Adapter{}
	for _, name := range []string{"@acme/lib", "left-pad"} {
		if got := a.PackagePath(model.Package{Name: name}); got != name {
			t.Errorf("PackagePath(%q) = %q", name, got)
		}
	}
}
