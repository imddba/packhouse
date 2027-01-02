package model

import (
	"encoding/json"
	"strings"
	"time"
)

type Format string

const (
	FormatMaven Format = "maven"
	FormatGo    Format = "go"
	FormatNpm   Format = "npm"
)

func Formats() []Format {
	return []Format{FormatMaven, FormatGo, FormatNpm}
}

type RepoType string

const (
	TypeHosted RepoType = "hosted"
	TypeProxy  RepoType = "proxy"
	TypeGroup  RepoType = "group"
)

type WritePolicy string

const (
	WriteDenyRedeploy  WritePolicy = "deny_redeploy"
	WriteAllowRedeploy WritePolicy = "allow_redeploy"
	WriteReadOnly      WritePolicy = "read_only"
)

type Visibility string

const (
	VisibilityPublic  Visibility = "public"
	VisibilityHidden  Visibility = "hidden"
	VisibilityPrivate Visibility = "private"
)

type ProxyMode string

const (
	ProxyOnline    ProxyMode = "online"
	ProxyCacheOnly ProxyMode = "cache_only"
)

type UpstreamAuth struct {
	Type     string `json:"type,omitempty"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	Token    string `json:"token,omitempty"`
	Header   string `json:"header,omitempty"`
	Value    string `json:"value,omitempty"`
}

type ProxyConfig struct {
	UpstreamURL           string       `json:"upstream_url"`
	Auth                  UpstreamAuth `json:"auth"`
	Mode                  ProxyMode    `json:"mode"`
	MetadataTTLSeconds    int          `json:"metadata_ttl_seconds"`
	NegativeTTLSeconds    int          `json:"negative_ttl_seconds"`
	StaleGraceSeconds     int          `json:"stale_grace_seconds"`
	ConnectTimeoutSeconds int          `json:"connect_timeout_seconds"`
	ReadTimeoutSeconds    int          `json:"read_timeout_seconds"`
	MaxConcurrency        int          `json:"max_concurrency"`
	HTTPProxy             string       `json:"http_proxy,omitempty"`
	DenyPaths             []string     `json:"deny_paths,omitempty"`
}

func (c *ProxyConfig) Denies(path string) (string, bool) {
	if c == nil {
		return "", false
	}
	for _, d := range c.DenyPaths {
		if d == path || (strings.HasSuffix(d, "/") && strings.HasPrefix(path, d)) {
			return d, true
		}
	}
	return "", false
}

type GroupConfig struct {
	WriteMember      string   `json:"write_member,omitempty"`
	SameNameShield   *bool    `json:"same_name_shield,omitempty"`
	ShieldExceptions []string `json:"same_name_shield_exceptions,omitempty"`
}

func (c *GroupConfig) ShieldEnabled(formatDefault bool) bool {
	if c == nil || c.SameNameShield == nil {
		return formatDefault
	}
	return *c.SameNameShield
}

type RepoConfig struct {
	Description  string          `json:"description,omitempty"`
	WritePolicy  WritePolicy     `json:"write_policy,omitempty"`
	Visibility   Visibility      `json:"visibility"`
	AllowedNames []string        `json:"allowed_names,omitempty"`
	MaxFileSize  int64           `json:"max_file_size,omitempty"`
	NameCheck    *bool           `json:"upstream_name_check,omitempty"`
	Proxy        *ProxyConfig    `json:"proxy,omitempty"`
	Group        *GroupConfig    `json:"group,omitempty"`
	Nexus        *NexusSource    `json:"nexus,omitempty"`
	Settings     json.RawMessage `json:"settings,omitempty"`
}

func (c RepoConfig) UpstreamNameCheck() bool {
	return c.NameCheck == nil || *c.NameCheck
}

type Repository struct {
	ID        int64
	Name      string
	Format    Format
	Type      RepoType
	Config    RepoConfig
	Bucket    string
	Members   []Member
	Migration MigrationState
	CreatedAt time.Time
	UpdatedAt time.Time
}

type Member struct {
	RepositoryID int64
	Name         string
	Type         RepoType
	Priority     int
}

func (r Repository) MigrationState() MigrationState {
	if r.Migration == "" {
		return MigrationLocal
	}
	return r.Migration
}

func (r Repository) NexusURL() string {
	return r.Config.Nexus.RepositoryURL(r.Name)
}

func (r Repository) ObjectKey(path string) string {
	return r.Name + "/" + path
}

type AssetStatus string

const (
	AssetPending AssetStatus = "pending"
	AssetVisible AssetStatus = "visible"
	AssetDeleted AssetStatus = "deleted"
	AssetPurging AssetStatus = "purging"
)

type Checksums struct {
	SHA256 string
	SHA1   string
	MD5    string
	SHA512 string
}

type Asset struct {
	RepositoryID     int64
	ID               int64
	Path             string
	Size             int64
	Checksums        Checksums
	ContentType      string
	PackageID        *int64
	VersionID        *int64
	Status           AssetStatus
	UploadedBy       string
	DeletedAt        *time.Time
	DeletedBy        string
	LastDownloadedAt *time.Time
	DownloadCount    int64
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

type VersionStatus string

const (
	VersionNormal     VersionStatus = "normal"
	VersionYanked     VersionStatus = "yanked"
	VersionDeprecated VersionStatus = "deprecated"
	VersionPurged     VersionStatus = "purged"
)

type Package struct {
	ID               int64
	RepositoryID     int64
	Name             string
	Namespace        string
	Revision         int64
	Metadata         json.RawMessage
	DownloadCount    int64
	LastDownloadedAt *time.Time
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

type Version struct {
	ID          int64
	PackageID   int64
	Version     string
	Status      VersionStatus
	Metadata    json.RawMessage
	PublishedBy string
	PublishedAt time.Time
}

type Dependency struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	Scope   string `json:"scope,omitempty"`
}

type Retraction struct {
	Low       string `json:"low"`
	High      string `json:"high"`
	Rationale string `json:"rationale,omitempty"`
}

type VersionDetails struct {
	Description     string
	License         string
	Homepage        string
	RepositoryURL   string
	ReadmeHTML      string
	ReadmeTruncated bool
	Dependencies    []Dependency
	Keywords        []string
	Authors         []string
	Deprecated      string
	Retractions     []Retraction
}

type VersionSummary struct {
	Version
	FileCount     int
	TotalSize     int64
	DownloadCount int64
}

type VersionUpdate struct {
	ID          int64
	Status      VersionStatus
	Metadata    json.RawMessage
	PublishedAt *time.Time
	Now         time.Time
}

type Coordinates struct {
	Package   string
	Namespace string
	Version   string
	Metadata  json.RawMessage
}

type DirEntry struct {
	Name  string
	Path  string
	IsDir bool
	Asset *Asset
}

type PackageSummary struct {
	Package
	RepositoryName string
	Format         Format
	LatestVersion  string
	LatestCurrent  bool
	Description    string
	VersionCount   int
	UpdatedAt      time.Time
}

type RepositoryStats struct {
	RepositoryID int64
	Packages     int64
	Files        int64
	Bytes        int64
	ComputedAt   time.Time
}

type RecycleBinQuery struct {
	Repositories []int64
	Package      string
	PackageID    int64
	Cursor       string
	Limit        int
}

type RecycleBinEntry struct {
	Asset
	Package string
	Version string
}

type Page[T any] struct {
	Items      []T
	NextCursor string
}

type ProxyEntry struct {
	RepositoryID int64
	ID           int64
	Path         string
	Mutable      bool
	ETag         string
	LastModified string
	ContentType  string
	Size         int64
	SHA256       string
	SHA1         string
	Negative     bool
	FetchedAt    time.Time
	ExpiresAt    time.Time
	LeaseOwner   string
	LeaseUntil   *time.Time
	CreatedAt    time.Time
	LastDownload *time.Time
	Downloads    int64
}

func (c Checksums) Mismatch(expected Checksums) string {
	pairs := []struct{ name, want, got string }{
		{"sha256", expected.SHA256, c.SHA256},
		{"sha1", expected.SHA1, c.SHA1},
		{"md5", expected.MD5, c.MD5},
		{"sha512", expected.SHA512, c.SHA512},
	}
	for _, p := range pairs {
		if p.want != "" && !equalFoldHex(p.want, p.got) {
			return p.name
		}
	}
	return ""
}

func equalFoldHex(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if 'A' <= ca && ca <= 'F' {
			ca += 'a' - 'A'
		}
		if 'A' <= cb && cb <= 'F' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}
