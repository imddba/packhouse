package gomod

import (
	"encoding/json"
	"strings"
	"unicode"

	"golang.org/x/mod/semver"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/format"
	"example.com/packhouse/internal/model"
)

var (
	_ format.Protocol     = (*Adapter)(nil)
	_ format.Importer     = (*Adapter)(nil)
	_ format.Namespaces   = (*Adapter)(nil)
	_ format.Versions     = (*Adapter)(nil)
	_ format.Settings     = (*Adapter)(nil)
	_ format.PortalUpload = (*Adapter)(nil)
	_ format.Defaults     = (*Adapter)(nil)
	_ format.NexusFormats = (*Adapter)(nil)
	_ format.Details      = (*Adapter)(nil)
	_ format.BundledFiles = (*Adapter)(nil)
)

var BootstrapParams = []format.Param{
	{Format: model.FormatGo, Name: "upstream", Flag: "go-upstream", Usage: "upstream GOPROXY URL for go-proxy (default " + DefaultUpstream + ")"},
	{Format: model.FormatGo, Name: "sumdb_url", Flag: "go-sumdb-url", Usage: "checksum database URL for go-proxy (default " + DefaultSumDBURL + ")"},
}

func (a *Adapter) NormalizeNamespacePrefix(prefix string) (string, error) {
	prefix = strings.TrimSpace(prefix)
	if !validPrefix(prefix) {
		return "", apperr.New(apperr.Invalid, "prefix must be a module path prefix such as git.example.com/")
	}
	return prefix, nil
}

func validPrefix(p string) bool {
	if p == "" || strings.HasPrefix(p, "/") || strings.HasPrefix(p, ".") || strings.ContainsAny(p, `\@`) {
		return false
	}
	for _, r := range p {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	for _, seg := range strings.Split(strings.TrimSuffix(p, "/"), "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

func (a *Adapter) PackagePath(pkg model.Package) string {
	return a.NamespacePathPrefix(pkg.Name) + "/@v/"
}

func (a *Adapter) NamespacePathPrefix(prefix string) string {
	var b strings.Builder
	for _, r := range prefix {
		if 'A' <= r && r <= 'Z' {
			b.WriteByte('!')
			b.WriteRune(r + 'a' - 'A')
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func (a *Adapter) CompareVersions(x, y string) int {
	return semver.Compare(x, y)
}

func (a *Adapter) ReleaseType(version string) model.ReleaseType {
	if semver.Prerelease(version) != "" {
		return model.ReleasePrerelease
	}
	return model.ReleaseStable
}

func (a *Adapter) DefaultRepositories(params map[string]string) format.DefaultRepositories {
	upstream := params["upstream"]
	if upstream == "" {
		upstream = DefaultUpstream
	}
	return format.DefaultRepositories{
		Members: []model.Repository{
			{
				Name: "go-hosted", Format: model.FormatGo, Type: model.TypeHosted,
				Config: model.RepoConfig{Visibility: model.VisibilityPublic, WritePolicy: model.WriteDenyRedeploy},
			},
			{
				Name: "go-proxy", Format: model.FormatGo, Type: model.TypeProxy,
				Config: model.RepoConfig{
					Visibility: model.VisibilityPublic, Proxy: &model.ProxyConfig{UpstreamURL: upstream, Mode: model.ProxyOnline},
					Settings: Settings{SumDBURL: params["sumdb_url"]}.Raw(),
				},
			},
		},
		Group: model.Repository{
			Name: "go-group", Format: model.FormatGo, Type: model.TypeGroup,
			Config: model.RepoConfig{Visibility: model.VisibilityPublic, Group: &model.GroupConfig{WriteMember: "go-hosted"}},
		},
	}
}

func (a *Adapter) NexusFormats() []string {
	return []string{"go"}
}

func (a *Adapter) NexusSettings(json.RawMessage) json.RawMessage {
	return nil
}
