package format

import (
	"encoding/json"
	"strings"
	"testing"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
)

type bare struct{ f model.Format }

func (b bare) Format() model.Format { return b.f }

type withNexus struct {
	bare
	names []string
}

func (w withNexus) NexusFormats() []string { return w.names }

func (w withNexus) NexusSettings(json.RawMessage) json.RawMessage { return nil }

type withNamespaces struct{ bare }

func (withNamespaces) NormalizeNamespacePrefix(p string) (string, error) {
	return strings.ToLower(p), nil
}

func (withNamespaces) NamespacePathPrefix(p string) string { return p + "/" }

type withShield struct{ bare }

func (withShield) SameNameShieldDefault() bool { return true }

type withSettings struct{ bare }

func (withSettings) NormalizeSettings(model.RepoType, json.RawMessage, json.RawMessage) (json.RawMessage, error) {
	return nil, nil
}

func (withSettings) LegacySettings(config json.RawMessage) json.RawMessage { return config }

func (withSettings) DefaultWritePolicy(json.RawMessage) model.WritePolicy { return "" }

func TestRegistryRejectsDuplicates(t *testing.T) {
	t.Parallel()
	if _, err := NewRegistry(bare{"a"}, bare{"a"}); err == nil {
		t.Fatal("duplicate format accepted")
	}
	if _, err := NewRegistry(bare{""}); err == nil {
		t.Fatal("empty format accepted")
	}
	if _, err := NewRegistry(withNexus{bare{"a"}, []string{"x"}}, withNexus{bare{"b"}, []string{"x"}}); err == nil {
		t.Fatal("duplicate nexus format accepted")
	}
}

func TestRegistryLookups(t *testing.T) {
	t.Parallel()
	r, err := NewRegistry(withNexus{bare{"a"}, []string{"a1", "a2"}}, withNamespaces{bare{"b"}}, withSettings{bare{"c"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Formats(); len(got) != 3 || got[0] != "a" || got[2] != "c" || len(r.Modules()) != 3 {
		t.Fatalf("formats = %v", got)
	}
	if m, ok := r.NexusModule("a2"); !ok || m.Format() != "a" {
		t.Fatal("nexus lookup")
	}
	if _, ok := r.NexusModule("zz"); ok {
		t.Fatal("unknown nexus format")
	}
	if _, ok := Capability[Namespaces](r, "a"); ok {
		t.Fatal("a has no namespaces")
	}
	if _, ok := Capability[Namespaces](r, "zz"); ok {
		t.Fatal("unknown format")
	}
	if p, err := r.NormalizeNamespacePrefix("b", "Com"); err != nil || p != "com" || r.NamespacePathPrefix("b", "com") != "com/" {
		t.Fatalf("namespaces = %q %v", p, err)
	}
	if _, err := r.NormalizeNamespacePrefix("a", "x"); !apperr.Is(err, apperr.Invalid) {
		t.Fatalf("unsupported namespaces = %v", err)
	}
	if r.NamespacePathPrefix("a", "x") != "" || r.NamespacePathPrefix("b", "") != "" {
		t.Fatal("path prefix without support")
	}
	if string(r.LegacySettings("c", json.RawMessage(`{}`))) != `{}` || r.LegacySettings("a", json.RawMessage(`{}`)) != nil {
		t.Fatal("legacy settings")
	}
	if r.SameNameShieldDefault("a") || r.SameNameShieldDefault("zz") {
		t.Fatal("formats without group rules keep the shield off")
	}
	shielded, err := NewRegistry(withShield{bare{"s"}})
	if err != nil || !shielded.SameNameShieldDefault("s") {
		t.Fatalf("shield default = %v", err)
	}
	var nilRegistry *Registry
	if _, ok := nilRegistry.Module("a"); ok {
		t.Fatal("nil registry")
	}
	if _, ok := nilRegistry.NexusModule("a1"); ok {
		t.Fatal("nil registry nexus")
	}
}

func TestCheckReportsGaps(t *testing.T) {
	t.Parallel()
	r, err := NewRegistry(bare{"a"}, bare{"extra"})
	if err != nil {
		t.Fatal(err)
	}
	err = r.Check([]model.Format{"a", "missing"})
	if err == nil {
		t.Fatal("incomplete registry accepted")
	}
	for _, want := range []string{"missing has no registered module", "does not implement Protocol", "does not implement Defaults", "extra is registered but not listed"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
	if (Param{Format: "go", Name: "upstream"}).Key() != "go.upstream" {
		t.Error("param key")
	}
}
