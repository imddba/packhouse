package format

import (
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"

	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/model"
)

type Module interface {
	Format() model.Format
}

type Protocol interface {
	Module
	ExtractToken(r *http.Request) string
	ServeRepository(w http.ResponseWriter, r *http.Request, repo model.Repository, path string, who model.Principal)
}

type Importer = engine.Importer

type Namespaces interface {
	Module
	NormalizeNamespacePrefix(prefix string) (string, error)
	NamespacePathPrefix(prefix string) string
}

type Versions interface {
	Module
	CompareVersions(a, b string) int
	ReleaseType(version string) model.ReleaseType
}

type UploadResult struct {
	Target model.Repository
	Assets []model.Asset
}

type PortalUpload interface {
	Module
	PortalUpload(ctx context.Context, repo model.Repository, who model.Principal, form *multipart.Reader) (UploadResult, error)
}

type Settings interface {
	Module
	NormalizeSettings(t model.RepoType, current, in json.RawMessage) (json.RawMessage, error)
	LegacySettings(config json.RawMessage) json.RawMessage
	DefaultWritePolicy(settings json.RawMessage) model.WritePolicy
}

type DefaultRepositories struct {
	Members []model.Repository
	Group   model.Repository
}

type Defaults interface {
	Module
	DefaultRepositories(params map[string]string) DefaultRepositories
}

type NexusFormats interface {
	Module
	NexusFormats() []string
	NexusSettings(repository json.RawMessage) json.RawMessage
}

type PackageView struct {
	LatestVersion string
	Tags          map[string]string
	LatestTag     bool
}

type NoticeKind string

const (
	NoticeDeprecated NoticeKind = "deprecated"
	NoticeRetracted  NoticeKind = "retracted"
)

type Notice struct {
	Kind    NoticeKind
	Message string
}

type Details interface {
	Module
	PackagePath(pkg model.Package) string
	PackageView(pkg model.Package) PackageView
	VersionNotice(v model.Version, latest model.VersionDetails) *Notice
	RefreshDetails(ctx context.Context, repo model.Repository, v model.Version) error
}

type Deprecations interface {
	Module
	SetDeprecation(ctx context.Context, repo model.Repository, pkg model.Package, v model.Version, message, actor string) error
}

type BundledFile struct {
	Body io.ReadCloser
	Size int64
}

type BundledFiles interface {
	Module
	OpenBundledFile(ctx context.Context, repo model.Repository, pkg model.Package, v model.Version, name string) (BundledFile, error)
}

type CacheIndex interface {
	Module
	CachedCoordinates(path string) (model.Coordinates, bool)
}

type GroupRules interface {
	Module
	SameNameShieldDefault() bool
}

type Param struct {
	Format model.Format
	Name   string
	Flag   string
	Usage  string
}

func (p Param) Key() string {
	return string(p.Format) + "." + p.Name
}
