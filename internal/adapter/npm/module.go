package npm

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"
	"strings"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/format"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
)

const DefaultUpstream = "https://registry.npmjs.org"

var (
	_ format.Protocol     = (*Adapter)(nil)
	_ format.Importer     = (*Adapter)(nil)
	_ format.Namespaces   = (*Adapter)(nil)
	_ format.Versions     = (*Adapter)(nil)
	_ format.Settings     = (*Adapter)(nil)
	_ format.PortalUpload = (*Adapter)(nil)
	_ format.Defaults     = (*Adapter)(nil)
	_ format.NexusFormats = (*Adapter)(nil)
	_ format.GroupRules   = (*Adapter)(nil)
	_ format.Details      = (*Adapter)(nil)
	_ format.Deprecations = (*Adapter)(nil)
)

var BootstrapParams = []format.Param{
	{Format: model.FormatNpm, Name: "upstream", Flag: "npm-upstream", Usage: "upstream registry URL for npm-proxy (default " + DefaultUpstream + ")"},
}

type Options struct {
	Engine  *engine.Engine
	Repos   *engine.RepoCache
	Authz   engine.Authorizer
	Logger  *slog.Logger
	Metrics *obs.Metrics
	BaseURL string
}

type Adapter struct {
	eng     *engine.Engine
	repos   *engine.RepoCache
	authz   engine.Authorizer
	log     *slog.Logger
	metrics *obs.Metrics
	base    string
}

func New(o Options) *Adapter {
	return &Adapter{eng: o.Engine, repos: o.Repos, authz: o.Authz, log: o.Logger, metrics: o.Metrics, base: strings.TrimSuffix(o.BaseURL, "/")}
}

func (a *Adapter) Format() model.Format {
	return model.FormatNpm
}

func (a *Adapter) ExtractToken(r *http.Request) string {
	if v, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		return strings.TrimSpace(v)
	}
	if _, pass, ok := r.BasicAuth(); ok {
		return pass
	}
	return ""
}

func (a *Adapter) repoURL(repo model.Repository) string {
	return a.base + "/repository/" + repo.Name + "/"
}

var namespacePattern = regexp.MustCompile(`^@[a-z0-9][a-z0-9._~-]*$`)

func (a *Adapter) NormalizeNamespacePrefix(prefix string) (string, error) {
	p := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(prefix), "/"))
	if !namespacePattern.MatchString(p) || len(p) > 100 {
		return "", apperr.New(apperr.Invalid, "prefix must be an npm scope such as @company")
	}
	return p, nil
}

func (a *Adapter) NamespacePathPrefix(prefix string) string {
	return strings.ToLower(prefix) + "/"
}

func (a *Adapter) PackagePath(pkg model.Package) string {
	return pkg.Name
}

func (a *Adapter) CompareVersions(x, y string) int {
	return CompareVersions(x, y)
}

func (a *Adapter) ReleaseType(version string) model.ReleaseType {
	if Prerelease(version) {
		return model.ReleasePrerelease
	}
	return model.ReleaseStable
}

func (a *Adapter) SameNameShieldDefault() bool {
	return true
}

func (a *Adapter) DefaultRepositories(params map[string]string) format.DefaultRepositories {
	upstream := params["upstream"]
	if upstream == "" {
		upstream = DefaultUpstream
	}
	return format.DefaultRepositories{
		Members: []model.Repository{
			{
				Name: "npm-hosted", Format: model.FormatNpm, Type: model.TypeHosted,
				Config: model.RepoConfig{Visibility: model.VisibilityPublic, WritePolicy: model.WriteDenyRedeploy},
			},
			{
				Name: "npm-proxy", Format: model.FormatNpm, Type: model.TypeProxy,
				Config: model.RepoConfig{Visibility: model.VisibilityPublic, Proxy: &model.ProxyConfig{UpstreamURL: upstream, Mode: model.ProxyOnline}},
			},
		},
		Group: model.Repository{
			Name: "npm-group", Format: model.FormatNpm, Type: model.TypeGroup,
			Config: model.RepoConfig{Visibility: model.VisibilityPublic, Group: &model.GroupConfig{WriteMember: "npm-hosted"}},
		},
	}
}

func (a *Adapter) NexusFormats() []string {
	return []string{"npm"}
}

func (a *Adapter) NexusSettings(json.RawMessage) json.RawMessage {
	return nil
}
