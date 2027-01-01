package maven

import (
	"bytes"
	"encoding/json"
	"strings"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
)

type VersionPolicy string

const (
	VersionRelease  VersionPolicy = "release"
	VersionSnapshot VersionPolicy = "snapshot"
	VersionMixed    VersionPolicy = "mixed"
)

type Settings struct {
	VersionPolicy VersionPolicy `json:"version_policy,omitempty"`
}

type settingsInput struct {
	VersionPolicy *VersionPolicy `json:"version_policy"`
}

func RepoSettings(repo model.Repository) Settings {
	var s Settings
	if len(repo.Config.Settings) > 0 {
		_ = json.Unmarshal(repo.Config.Settings, &s)
	}
	return s
}

func (s Settings) Raw() json.RawMessage {
	b, _ := json.Marshal(s)
	return b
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
			return nil, apperr.Wrap(apperr.Invalid, "invalid maven settings: "+err.Error(), err)
		}
		if patch.VersionPolicy != nil {
			s.VersionPolicy = VersionPolicy(strings.TrimSpace(string(*patch.VersionPolicy)))
		}
	}
	if s.VersionPolicy == "" {
		s.VersionPolicy = VersionMixed
	}
	switch s.VersionPolicy {
	case VersionRelease, VersionSnapshot, VersionMixed:
	default:
		return nil, apperr.New(apperr.Invalid, "version_policy is invalid")
	}
	return s.Raw(), nil
}

func (a *Adapter) LegacySettings(config json.RawMessage) json.RawMessage {
	var legacy struct {
		VersionPolicy VersionPolicy `json:"version_policy"`
	}
	if json.Unmarshal(config, &legacy) != nil || legacy.VersionPolicy == "" {
		return nil
	}
	return Settings{VersionPolicy: legacy.VersionPolicy}.Raw()
}

func (a *Adapter) DefaultWritePolicy(settings json.RawMessage) model.WritePolicy {
	var s Settings
	if len(settings) > 0 && json.Unmarshal(settings, &s) == nil && s.VersionPolicy == VersionSnapshot {
		return model.WriteAllowRedeploy
	}
	return ""
}
