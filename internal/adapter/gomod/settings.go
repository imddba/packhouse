package gomod

import (
	"bytes"
	"encoding/json"
	"strings"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
)

type Settings struct {
	SumDBName string `json:"sumdb_name,omitempty"`
	SumDBURL  string `json:"sumdb_url,omitempty"`
}

type settingsInput struct {
	SumDBName *string `json:"sumdb_name"`
	SumDBURL  *string `json:"sumdb_url"`
}

func RepoSettings(repo model.Repository) Settings {
	var s Settings
	if len(repo.Config.Settings) > 0 {
		_ = json.Unmarshal(repo.Config.Settings, &s)
	}
	return s
}

func (s Settings) Raw() json.RawMessage {
	if s == (Settings{}) {
		return nil
	}
	b, _ := json.Marshal(s)
	return b
}

func (a *Adapter) NormalizeSettings(t model.RepoType, current, in json.RawMessage) (json.RawMessage, error) {
	if t != model.TypeProxy {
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
			return nil, apperr.Wrap(apperr.Invalid, "invalid go settings: "+err.Error(), err)
		}
		if patch.SumDBName != nil {
			s.SumDBName = strings.TrimSpace(*patch.SumDBName)
		}
		if patch.SumDBURL != nil {
			s.SumDBURL = strings.TrimSpace(*patch.SumDBURL)
		}
	}
	if s.SumDBURL != "" && !strings.HasPrefix(s.SumDBURL, "http://") && !strings.HasPrefix(s.SumDBURL, "https://") {
		return nil, apperr.New(apperr.Invalid, "sumdb_url must be an http or https URL")
	}
	if strings.ContainsAny(s.SumDBName, "/ ") {
		return nil, apperr.New(apperr.Invalid, "sumdb_name must be a host name such as sum.golang.org")
	}
	return s.Raw(), nil
}

func (a *Adapter) LegacySettings(config json.RawMessage) json.RawMessage {
	var legacy struct {
		Proxy *Settings `json:"proxy"`
	}
	if json.Unmarshal(config, &legacy) != nil || legacy.Proxy == nil {
		return nil
	}
	return legacy.Proxy.Raw()
}

func (a *Adapter) DefaultWritePolicy(json.RawMessage) model.WritePolicy {
	return ""
}
