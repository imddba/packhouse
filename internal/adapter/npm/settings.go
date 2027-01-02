package npm

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
)

type Settings struct {
	AllowedScopes []string `json:"allowed_scopes,omitempty"`
	AllowUnscoped *bool    `json:"allow_unscoped,omitempty"`
}

type settingsInput struct {
	AllowedScopes *[]string `json:"allowed_scopes"`
	AllowUnscoped *bool     `json:"allow_unscoped"`
}

func RepoSettings(repo model.Repository) Settings {
	var s Settings
	if len(repo.Config.Settings) > 0 {
		_ = json.Unmarshal(repo.Config.Settings, &s)
	}
	return s
}

func (s Settings) Unscoped() bool {
	return s.AllowUnscoped == nil || *s.AllowUnscoped
}

func (s Settings) Raw() json.RawMessage {
	if len(s.AllowedScopes) == 0 && s.Unscoped() {
		return nil
	}
	if s.Unscoped() {
		s.AllowUnscoped = nil
	}
	b, _ := json.Marshal(s)
	return b
}

func (s Settings) Allows(n Name) error {
	if n.Scope == "" {
		if !s.Unscoped() {
			return apperr.New(apperr.Forbidden, "this repository only accepts scoped packages such as @company/"+n.Base).
				WithReason(apperr.NameNotAllowed, map[string]any{"package": n.Full})
		}
		return nil
	}
	if len(s.AllowedScopes) > 0 && !slices.Contains(s.AllowedScopes, strings.ToLower(n.Scope)) {
		return apperr.New(apperr.Forbidden, "scope "+n.Scope+" is not allowed in this repository; allowed scopes: "+strings.Join(s.AllowedScopes, ", ")).
			WithReason(apperr.NameNotAllowed, map[string]any{"package": n.Full, "allowed": strings.Join(s.AllowedScopes, ", ")})
	}
	return nil
}

func (a *Adapter) NormalizeSettings(t model.RepoType, current, in json.RawMessage) (json.RawMessage, error) {
	if t != model.TypeHosted {
		return nil, nil
	}
	var s Settings
	if len(current) > 0 {
		_ = json.Unmarshal(current, &s)
	}
	if len(in) > 0 && !bytes.Equal(bytes.TrimSpace(in), []byte("null")) {
		var patch settingsInput
		dec := json.NewDecoder(bytes.NewReader(in))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&patch); err != nil {
			return nil, apperr.Wrap(apperr.Invalid, "invalid npm settings: "+err.Error(), err)
		}
		if patch.AllowedScopes != nil {
			s.AllowedScopes = *patch.AllowedScopes
		}
		if patch.AllowUnscoped != nil {
			v := *patch.AllowUnscoped
			s.AllowUnscoped = &v
		}
	}
	scopes := make([]string, 0, len(s.AllowedScopes))
	for _, raw := range s.AllowedScopes {
		scope, err := a.NormalizeNamespacePrefix(raw)
		if strings.TrimSpace(raw) == "" {
			continue
		}
		if err != nil {
			return nil, apperr.New(apperr.Invalid, "allowed_scopes entries must be npm scopes such as @company: "+raw)
		}
		if !slices.Contains(scopes, scope) {
			scopes = append(scopes, scope)
		}
	}
	s.AllowedScopes = scopes
	return s.Raw(), nil
}

func (a *Adapter) LegacySettings(json.RawMessage) json.RawMessage {
	return nil
}

func (a *Adapter) DefaultWritePolicy(json.RawMessage) model.WritePolicy {
	return ""
}
