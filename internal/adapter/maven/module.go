package maven

import (
	"encoding/json"
	"regexp"
	"strings"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/format"
	"example.com/packhouse/internal/model"
)

const DefaultUpstream = "https://repo1.maven.org/maven2/"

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
)

var BootstrapParams = []format.Param{
	{Format: model.FormatMaven, Name: "upstream", Flag: "maven-upstream", Usage: "upstream URL for maven-central"},
}

var namespacePattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]*(\.[A-Za-z0-9_][A-Za-z0-9_-]*)*$`)

func (a *Adapter) NormalizeNamespacePrefix(prefix string) (string, error) {
	prefix = strings.TrimSpace(prefix)
	if !namespacePattern.MatchString(prefix) {
		return "", apperr.New(apperr.Invalid, "prefix must be a groupId prefix such as com.company")
	}
	return prefix, nil
}

func (a *Adapter) NamespacePathPrefix(prefix string) string {
	if prefix == "" {
		return ""
	}
	return strings.ReplaceAll(strings.Trim(prefix, "."), ".", "/") + "/"
}

func (a *Adapter) PackagePath(pkg model.Package) string {
	group, artifact, ok := strings.Cut(pkg.Name, ":")
	if !ok {
		return a.NamespacePathPrefix(pkg.Name)
	}
	return a.NamespacePathPrefix(group) + artifact + "/"
}

func (a *Adapter) CompareVersions(x, y string) int {
	return CompareVersions(x, y)
}

func (a *Adapter) ReleaseType(version string) model.ReleaseType {
	return ReleaseType(version)
}

func (a *Adapter) DefaultRepositories(params map[string]string) format.DefaultRepositories {
	upstream := params["upstream"]
	if upstream == "" {
		upstream = DefaultUpstream
	}
	hosted := func(name string, wp model.WritePolicy, vp VersionPolicy) model.Repository {
		return model.Repository{
			Name: name, Format: model.FormatMaven, Type: model.TypeHosted,
			Config: model.RepoConfig{Visibility: model.VisibilityPublic, WritePolicy: wp, Settings: Settings{VersionPolicy: vp}.Raw()},
		}
	}
	return format.DefaultRepositories{
		Members: []model.Repository{
			hosted("maven-releases", model.WriteDenyRedeploy, VersionRelease),
			hosted("maven-snapshots", model.WriteAllowRedeploy, VersionSnapshot),
			{
				Name: "maven-central", Format: model.FormatMaven, Type: model.TypeProxy,
				Config: model.RepoConfig{Visibility: model.VisibilityPublic, Proxy: &model.ProxyConfig{UpstreamURL: upstream, Mode: model.ProxyOnline}},
			},
		},
		Group: model.Repository{
			Name: "maven-public", Format: model.FormatMaven, Type: model.TypeGroup,
			Config: model.RepoConfig{Visibility: model.VisibilityPublic, Group: &model.GroupConfig{WriteMember: "maven-releases"}},
		},
	}
}

func (a *Adapter) NexusFormats() []string {
	return []string{"maven2"}
}

func (a *Adapter) NexusSettings(repository json.RawMessage) json.RawMessage {
	var src struct {
		Maven *struct {
			VersionPolicy string `json:"versionPolicy"`
		} `json:"maven"`
	}
	s := Settings{VersionPolicy: VersionMixed}
	if json.Unmarshal(repository, &src) == nil && src.Maven != nil {
		switch strings.ToUpper(src.Maven.VersionPolicy) {
		case "RELEASE":
			s.VersionPolicy = VersionRelease
		case "SNAPSHOT":
			s.VersionPolicy = VersionSnapshot
		}
	}
	return s.Raw()
}
