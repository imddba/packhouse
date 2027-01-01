package npm

import (
	"encoding/json"
	"testing"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
)

func TestNormalizeSettings(t *testing.T) {
	t.Parallel()
	a := &Adapter{}
	if got, err := a.NormalizeSettings(model.TypeProxy, nil, json.RawMessage(`{"allow_unscoped":false}`)); got != nil || err != nil {
		t.Fatalf("proxy settings = %s %v", got, err)
	}
	if got, err := a.NormalizeSettings(model.TypeHosted, nil, nil); got != nil || err != nil {
		t.Fatalf("defaults = %s %v", got, err)
	}
	got, err := a.NormalizeSettings(model.TypeHosted, nil, json.RawMessage(`{"allowed_scopes":[" @Company ","@company","","@team/"],"allow_unscoped":false}`))
	if err != nil || string(got) != `{"allowed_scopes":["@company","@team"],"allow_unscoped":false}` {
		t.Fatalf("set = %s %v", got, err)
	}
	got, err = a.NormalizeSettings(model.TypeHosted, got, json.RawMessage(`{"allow_unscoped":true}`))
	if err != nil || string(got) != `{"allowed_scopes":["@company","@team"]}` {
		t.Fatalf("patch = %s %v", got, err)
	}
	got, err = a.NormalizeSettings(model.TypeHosted, got, json.RawMessage(`null`))
	if err != nil || string(got) != `{"allowed_scopes":["@company","@team"]}` {
		t.Fatalf("null keeps settings = %s %v", got, err)
	}
	got, err = a.NormalizeSettings(model.TypeHosted, got, json.RawMessage(`{"allowed_scopes":[]}`))
	if err != nil || got != nil {
		t.Fatalf("cleared = %s %v", got, err)
	}
	for _, in := range []string{`{"allowed_scopes":["company"]}`, `{"bogus":true}`, `{"allow_unscoped":"no"}`} {
		if _, err := a.NormalizeSettings(model.TypeHosted, nil, json.RawMessage(in)); !apperr.Is(err, apperr.Invalid) {
			t.Errorf("%s error = %v", in, err)
		}
	}
	if a.LegacySettings(json.RawMessage(`{}`)) != nil || a.DefaultWritePolicy(nil) != "" || a.NexusSettings(nil) != nil {
		t.Error("npm has no legacy settings or write policy opinion")
	}
}

func TestSettingsAllows(t *testing.T) {
	t.Parallel()
	off := false
	s := Settings{AllowedScopes: []string{"@company"}, AllowUnscoped: &off}
	for _, n := range []Name{{Full: "@company/ui", Scope: "@company", Base: "ui"}, {Full: "@Company/UI", Scope: "@Company", Base: "UI"}} {
		if err := s.Allows(n); err != nil {
			t.Errorf("Allows(%s) = %v", n.Full, err)
		}
	}
	for _, n := range []Name{{Full: "left-pad", Base: "left-pad"}, {Full: "@other/x", Scope: "@other", Base: "x"}} {
		if err := s.Allows(n); !apperr.Is(err, apperr.Forbidden) {
			t.Errorf("Allows(%s) = %v", n.Full, err)
		}
	}
	if err := (Settings{}).Allows(Name{Full: "x", Base: "x"}); err != nil {
		t.Errorf("defaults accept everything: %v", err)
	}
	repo := model.Repository{Config: model.RepoConfig{Settings: json.RawMessage(`{"allow_unscoped":false}`)}}
	if RepoSettings(repo).Unscoped() || !RepoSettings(model.Repository{}).Unscoped() {
		t.Error("RepoSettings")
	}
}
