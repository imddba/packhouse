package engine

import "example.com/packhouse/internal/model"

type (
	Format          = model.Format
	RepoType        = model.RepoType
	WritePolicy     = model.WritePolicy
	Visibility      = model.Visibility
	ProxyMode       = model.ProxyMode
	UpstreamAuth    = model.UpstreamAuth
	ProxyConfig     = model.ProxyConfig
	GroupConfig     = model.GroupConfig
	RepoConfig      = model.RepoConfig
	Repository      = model.Repository
	Member          = model.Member
	AssetStatus     = model.AssetStatus
	Checksums       = model.Checksums
	Asset           = model.Asset
	VersionStatus   = model.VersionStatus
	Package         = model.Package
	Version         = model.Version
	VersionUpdate   = model.VersionUpdate
	Coordinates     = model.Coordinates
	DirEntry        = model.DirEntry
	PackageSummary  = model.PackageSummary
	VersionDetails  = model.VersionDetails
	VersionSummary  = model.VersionSummary
	Dependency      = model.Dependency
	Retraction      = model.Retraction
	RepositoryStats = model.RepositoryStats
	SearchSort      = model.SearchSort
	Page[T any]     = model.Page[T]
	ProxyEntry      = model.ProxyEntry
	Action          = model.Action
	Principal       = model.Principal
	CommitAsset     = model.CommitAsset
	DownloadCount   = model.DownloadCount
	SearchQuery     = model.SearchQuery
	ObjectInfo      = model.ObjectInfo
	ByteRange       = model.ByteRange
	Namespace       = model.Namespace
	NamespaceStatus = model.NamespaceStatus
	NamespaceFilter = model.NamespaceFilter
	Event           = model.Event
	EventAsset      = model.EventAsset
	EventType       = model.EventType
	RecycleBinQuery = model.RecycleBinQuery
	RecycleBinEntry = model.RecycleBinEntry
)

const (
	NamespacePending     = model.NamespacePending
	NamespaceApproved    = model.NamespaceApproved
	TypeHosted           = model.TypeHosted
	TypeProxy            = model.TypeProxy
	TypeGroup            = model.TypeGroup
	WriteDenyRedeploy    = model.WriteDenyRedeploy
	WriteAllowRedeploy   = model.WriteAllowRedeploy
	WriteReadOnly        = model.WriteReadOnly
	VisibilityPublic     = model.VisibilityPublic
	VisibilityHidden     = model.VisibilityHidden
	VisibilityPrivate    = model.VisibilityPrivate
	ProxyOnline          = model.ProxyOnline
	ProxyCacheOnly       = model.ProxyCacheOnly
	AssetPending         = model.AssetPending
	AssetVisible         = model.AssetVisible
	AssetDeleted         = model.AssetDeleted
	AssetPurging         = model.AssetPurging
	VersionNormal        = model.VersionNormal
	VersionYanked        = model.VersionYanked
	VersionDeprecated    = model.VersionDeprecated
	VersionPurged        = model.VersionPurged
	ActionRead           = model.ActionRead
	ActionWrite          = model.ActionWrite
	ActionDelete         = model.ActionDelete
	ActionAdmin          = model.ActionAdmin
	EventAssetPublished  = model.EventAssetPublished
	EventAssetDeleted    = model.EventAssetDeleted
	EventAssetRestored   = model.EventAssetRestored
	EventAssetPurged     = model.EventAssetPurged
	EventVersionPurged   = model.EventVersionPurged
	EventVersionDeleted  = model.EventVersionDeleted
	EventVersionRestored = model.EventVersionRestored
	SortRelevance        = model.SortRelevance
	SortDownloads        = model.SortDownloads
)

func Anonymous() Principal {
	return model.Anonymous()
}
