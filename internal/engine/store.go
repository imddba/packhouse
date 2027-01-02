package engine

import (
	"context"
	"io"
	"time"
)

type RepositoryStore interface {
	GetRepository(ctx context.Context, name string) (Repository, error)
	GetRepositoryByID(ctx context.Context, id int64) (Repository, error)
	ListRepositories(ctx context.Context) ([]Repository, error)
	CreateRepository(ctx context.Context, r Repository) (Repository, error)
	UpdateRepository(ctx context.Context, r Repository) (Repository, error)
	DeleteRepository(ctx context.Context, id int64) error
}

type AssetStore interface {
	FindAsset(ctx context.Context, repoID int64, path string) (Asset, error)
	GetAsset(ctx context.Context, repoID, id int64) (Asset, error)
	InsertPendingAsset(ctx context.Context, a Asset) (Asset, error)
	CommitAsset(ctx context.Context, c CommitAsset) (Asset, error)
	RemoveAssetRow(ctx context.Context, repoID, id int64) error
	MarkAssetDeleted(ctx context.Context, repoID, id int64, at time.Time, by string) error
	RestoreAsset(ctx context.Context, repoID, id int64, at time.Time) error
	MarkVersionAssetsDeleted(ctx context.Context, versionID int64, at time.Time, by string) ([]Asset, error)
	RestoreVersionAssets(ctx context.Context, versionID int64, at time.Time) ([]Asset, error)
	ListRecycleBin(ctx context.Context, q RecycleBinQuery) (Page[RecycleBinEntry], error)
	MarkAssetPurging(ctx context.Context, repoID, id int64, at time.Time) (Asset, error)
	MarkVersionPurged(ctx context.Context, versionID int64, at time.Time) ([]Asset, error)
	RemovePurgedAsset(ctx context.Context, repoID, id int64) error
	RecordDownloads(ctx context.Context, counts []DownloadCount) error
}

type PackageStore interface {
	FindPackage(ctx context.Context, repoID int64, name string) (Package, error)
	GetPackage(ctx context.Context, id int64) (Package, error)
	FindVersion(ctx context.Context, packageID int64, version string) (Version, error)
	GetVersion(ctx context.Context, id int64) (Version, error)
	ListVersions(ctx context.Context, packageID int64) ([]Version, error)
	ListVersionAssets(ctx context.Context, versionID int64) ([]Asset, error)
	ListAssetsUnder(ctx context.Context, repoID int64, dirPath string, limit int) ([]Asset, error)
	SearchPackages(ctx context.Context, q SearchQuery) (Page[PackageSummary], error)
	ListDirectory(ctx context.Context, repoID int64, dirPath, cursor string, limit int) (Page[DirEntry], error)
	UpdateVersion(ctx context.Context, u VersionUpdate) (Version, error)
	UpdatePackageMetadata(ctx context.Context, packageID, revision int64, metadata []byte, now time.Time) (Package, error)
	GetPackageSummary(ctx context.Context, id int64) (PackageSummary, error)
	SetLatestVersion(ctx context.Context, packageID, revision int64, version string) error
	ListVersionKeys(ctx context.Context, packageID int64) ([]Version, error)
	VersionSummaries(ctx context.Context, ids []int64) ([]VersionSummary, error)
	ListVersionFiles(ctx context.Context, versionID int64, limit int) ([]Asset, error)
	SaveVersionDetails(ctx context.Context, versionID int64, d VersionDetails, now time.Time) error
	GetVersionDetails(ctx context.Context, versionID int64) (VersionDetails, error)
}

type StatsStore interface {
	ComputeRepositoryStats(ctx context.Context, repoID int64, now time.Time) (RepositoryStats, error)
	ListRepositoryStats(ctx context.Context) (map[int64]RepositoryStats, error)
}

type ProxyStore interface {
	FindProxyEntry(ctx context.Context, repoID int64, path string) (ProxyEntry, error)
	SaveProxyEntry(ctx context.Context, e ProxyEntry) (ProxyEntry, error)
	AcquireFetchLease(ctx context.Context, repoID int64, path, owner string, now, until time.Time) (bool, error)
	ReleaseFetchLease(ctx context.Context, repoID int64, path, owner string) error
	ListProxyEntries(ctx context.Context, repoID int64, dirPath, cursor string, limit int) (Page[ProxyEntry], error)
	HideProxyEntry(ctx context.Context, repoID int64, path string, at time.Time) (ProxyEntry, error)
	DeleteProxyEntry(ctx context.Context, repoID int64, path string) error
	RecordProxyDownloads(ctx context.Context, counts []DownloadCount) error
}

type GroupJoinStore interface {
	CreateRepositoryInGroups(ctx context.Context, r Repository, groupIDs []int64) (Repository, error)
}

type Store interface {
	RepositoryStore
	GroupJoinStore
	AssetStore
	PackageStore
	ProxyStore
	StatsStore
}

type EventSink interface {
	Notify(ctx context.Context, e Event)
}

type Blobs interface {
	Put(ctx context.Context, bucket, key string, body io.Reader, contentType string) error
	Get(ctx context.Context, bucket, key string, rng *ByteRange) (io.ReadCloser, ObjectInfo, error)
	Head(ctx context.Context, bucket, key string) (ObjectInfo, error)
	Delete(ctx context.Context, bucket, key string) error
	Copy(ctx context.Context, bucket, from, to string) error
	CheckBucket(ctx context.Context, bucket string) error
	CreateBucket(ctx context.Context, bucket string) error
}
