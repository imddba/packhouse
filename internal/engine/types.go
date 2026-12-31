package engine

import "example.com/packhouse/internal/model"

type (
	Format          = model.Format
	RepoType        = model.RepoType
	WritePolicy     = model.WritePolicy
	VersionPolicy   = model.VersionPolicy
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
	Coordinates     = model.Coordinates
	DirEntry        = model.DirEntry
	PackageSummary  = model.PackageSummary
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
)

const (
	FormatMaven         = model.FormatMaven
	FormatGo            = model.FormatGo
	NamespacePending    = model.NamespacePending
	NamespaceApproved   = model.NamespaceApproved
	TypeHosted          = model.TypeHosted
	TypeProxy           = model.TypeProxy
	TypeGroup           = model.TypeGroup
	WriteDenyRedeploy   = model.WriteDenyRedeploy
	WriteAllowRedeploy  = model.WriteAllowRedeploy
	WriteReadOnly       = model.WriteReadOnly
	VersionRelease      = model.VersionRelease
	VersionSnapshot     = model.VersionSnapshot
	VersionMixed        = model.VersionMixed
	VisibilityPublic    = model.VisibilityPublic
	VisibilityHidden    = model.VisibilityHidden
	VisibilityPrivate   = model.VisibilityPrivate
	ProxyOnline         = model.ProxyOnline
	ProxyCacheOnly      = model.ProxyCacheOnly
	AssetPending        = model.AssetPending
	AssetVisible        = model.AssetVisible
	AssetDeleted        = model.AssetDeleted
	AssetPurging        = model.AssetPurging
	VersionNormal       = model.VersionNormal
	VersionYanked       = model.VersionYanked
	VersionDeprecated   = model.VersionDeprecated
	VersionPurged       = model.VersionPurged
	ActionRead          = model.ActionRead
	ActionWrite         = model.ActionWrite
	ActionDelete        = model.ActionDelete
	ActionAdmin         = model.ActionAdmin
	EventAssetPublished = model.EventAssetPublished
	EventAssetDeleted   = model.EventAssetDeleted
	EventAssetRestored  = model.EventAssetRestored
	EventAssetPurged    = model.EventAssetPurged
	EventVersionPurged  = model.EventVersionPurged
)

func Anonymous() Principal {
	return model.Anonymous()
}
