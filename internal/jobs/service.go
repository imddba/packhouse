package jobs

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/format"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
)

const (
	JobRecycle        = "recycle"
	JobPendingUploads = "pending_uploads"
	JobCleanup        = "cleanup_policies"
	JobAuditLog       = "audit_partitions"
	JobMetadataExport = "metadata_export"
	JobReindex        = "reindex"
	JobOrphanScan     = "orphan_scan"
	JobScrub          = "data_scrub"
	JobRepoStats      = "repository_stats"
	JobLatestVersions = "latest_versions"
	JobCleanupPreview = "cleanup_preview"
	systemActor       = "system"
)

type Store interface {
	LeaseStore
	RestoreStore
	GetRepository(ctx context.Context, name string) (model.Repository, error)
	GetRepositoryByID(ctx context.Context, id int64) (model.Repository, error)
	ListRepositories(ctx context.Context) ([]model.Repository, error)
	FindAsset(ctx context.Context, repoID int64, path string) (model.Asset, error)
	FindPackage(ctx context.Context, repoID int64, name string) (model.Package, error)
	FindVersion(ctx context.Context, packageID int64, version string) (model.Version, error)
	RemovePurgedAsset(ctx context.Context, repoID, id int64) error
	UpdatePackageMetadata(ctx context.Context, packageID, revision int64, metadata []byte, now time.Time) (model.Package, error)
	HideProxyEntry(ctx context.Context, repoID int64, path string, at time.Time) (model.ProxyEntry, error)
	DeleteProxyEntry(ctx context.Context, repoID int64, path string) error

	ClaimExpiredAssets(ctx context.Context, deletedBefore, staleBefore time.Time, limit int, now time.Time) ([]model.Asset, error)
	CountExpiredAssets(ctx context.Context, deletedBefore time.Time) (int64, error)
	PruneEmptyVersions(ctx context.Context, versionIDs []int64, now time.Time) (int64, error)
	ListStalePending(ctx context.Context, before time.Time, limit int) ([]model.Asset, error)
	RemovePendingAsset(ctx context.Context, repoID, id int64, before time.Time) (bool, error)

	CreateCleanupPolicy(ctx context.Context, p model.CleanupPolicy) (model.CleanupPolicy, error)
	GetCleanupPolicy(ctx context.Context, id int64) (model.CleanupPolicy, error)
	ListCleanupPolicies(ctx context.Context, repoID int64) ([]model.CleanupPolicy, error)
	UpdateCleanupPolicy(ctx context.Context, p model.CleanupPolicy, now time.Time) (model.CleanupPolicy, error)
	SetCleanupPolicyEnabled(ctx context.Context, id int64, enabled bool, now time.Time) (model.CleanupPolicy, error)
	MarkCleanupPreviewed(ctx context.Context, id int64, at time.Time) error
	MarkCleanupPreviewedIf(ctx context.Context, id int64, updatedAt, at time.Time) (bool, error)
	RequestCleanupPreview(ctx context.Context, policyID int64, by string, at time.Time) (model.CleanupPreviewRun, error)
	GetCleanupPreview(ctx context.Context, policyID int64) (model.CleanupPreviewRun, error)
	NextCleanupPreview(ctx context.Context) (model.CleanupPreviewRun, error)
	StartCleanupPreview(ctx context.Context, policyID, generation int64, rulesHash string, at time.Time) (bool, error)
	UpdateCleanupPreviewProgress(ctx context.Context, policyID, generation, total, bytes int64, at time.Time) error
	FinishCleanupPreview(ctx context.Context, r model.CleanupPreviewRun, at time.Time) (bool, error)
	RecordCleanupRun(ctx context.Context, r model.CleanupRun) error
	DeleteCleanupPolicy(ctx context.Context, id int64) error
	ListPackagesAfter(ctx context.Context, repoID, afterID int64, limit int) ([]model.Package, error)
	ListVersionStats(ctx context.Context, packageIDs []int64) ([]model.VersionStat, error)
	ListStaleLatest(ctx context.Context, afterID int64, limit int) ([]model.PackageSummary, error)
	ListVersionKeys(ctx context.Context, packageID int64) ([]model.Version, error)
	SetLatestVersion(ctx context.Context, packageID, revision int64, version string) error
	MarkVersionAssetsDeleted(ctx context.Context, versionID int64, at time.Time, by string) ([]model.Asset, error)
	ListProxyEntriesAfter(ctx context.Context, repoID, afterID int64, limit int) ([]model.ProxyEntry, error)
	ListProxyEntriesByDownload(ctx context.Context, repoID int64, after model.DownloadCursor, limit int) ([]model.ProxyEntry, error)
	ProxyCacheSize(ctx context.Context, repoID int64) (int64, error)
	RecordCachedFile(ctx context.Context, f model.CachedFile) (int64, bool, error)
	PruneUncachedVersions(ctx context.Context, packageIDs []int64, now time.Time) (int64, error)
	InvalidateLatest(ctx context.Context, packageIDs []int64) error
	GetVersion(ctx context.Context, id int64) (model.Version, error)

	EnsureAuditPartitions(ctx context.Context, months []time.Time) ([]string, error)
	DropAuditPartitions(ctx context.Context, before time.Time) ([]string, error)
	PruneAuditLog(ctx context.Context, before time.Time, limit int) (int64, error)

	ListSettings(ctx context.Context) (map[string]json.RawMessage, error)
	ListUsers(ctx context.Context, query, cursor string, limit int) (model.Page[model.User], error)
	ListGroupNames(ctx context.Context) ([]string, error)
	ListTokensAfter(ctx context.Context, afterID int64, limit int) ([]model.Token, error)
	ListGrants(ctx context.Context) ([]model.Grant, error)
	ListNamespaces(ctx context.Context, f model.NamespaceFilter) ([]model.Namespace, error)
	ListWebhooks(ctx context.Context) ([]model.Webhook, error)
	ExportPackages(ctx context.Context, repoID, afterID int64, limit int) ([]model.ExportPackage, error)
	RestoreVersion(ctx context.Context, r model.VersionRestore) error

	ExistingAssetPaths(ctx context.Context, repoID int64, paths []string) (map[string]bool, error)
	ExistingProxyPaths(ctx context.Context, repoID int64, paths []string) (map[string]bool, error)
	ListAssetsForScrub(ctx context.Context, after model.AssetCursor, limit int) ([]model.Asset, error)
}

type Blobs interface {
	engine.Blobs
	List(ctx context.Context, bucket, prefix, startAfter string, limit int) (model.ObjectPage, error)
}

type Auditor interface {
	Audit(ctx context.Context, e model.AuditEntry)
}

type Settings struct {
	RecycleRetention  time.Duration
	PendingMaxAge     time.Duration
	ProxyDefaultDays  int
	AuditRetention    time.Duration
	AuditMonthsAhead  int
	ExportRetention   time.Duration
	OrphanMinAge      time.Duration
	OrphanReportLimit int
	ScrubSampleSize   int
	MetadataBucket    string
	Version           string
	PreviewLimit      int
}

func (c Settings) withDefaults() Settings {
	if c.RecycleRetention <= 0 {
		c.RecycleRetention = 7 * 24 * time.Hour
	}
	if c.PendingMaxAge <= 0 {
		c.PendingMaxAge = 24 * time.Hour
	}
	if c.AuditRetention <= 0 {
		c.AuditRetention = 365 * 24 * time.Hour
	}
	if c.AuditMonthsAhead <= 0 {
		c.AuditMonthsAhead = 2
	}
	if c.ExportRetention <= 0 {
		c.ExportRetention = 30 * 24 * time.Hour
	}
	if c.OrphanMinAge <= 0 {
		c.OrphanMinAge = 24 * time.Hour
	}
	if c.OrphanReportLimit <= 0 {
		c.OrphanReportLimit = 10000
	}
	if c.ScrubSampleSize <= 0 {
		c.ScrubSampleSize = 1000
	}
	if c.PreviewLimit <= 0 {
		c.PreviewLimit = 500
	}
	return c
}

type Options struct {
	Store    Store
	Blobs    Blobs
	Engine   *engine.Engine
	Formats  *format.Registry
	Clock    clock.Clock
	Logger   *slog.Logger
	Audit    Auditor
	Runner   *Runner
	Metrics  *obs.Metrics
	Settings Settings
}

type Service struct {
	store   Store
	blobs   Blobs
	eng     *engine.Engine
	formats *format.Registry
	clock   clock.Clock
	log     *slog.Logger
	audit   Auditor
	runner  *Runner
	metrics *obs.Metrics
	cfg     Settings
}

func NewService(o Options) *Service {
	return &Service{
		store: o.Store, blobs: o.Blobs, eng: o.Engine, formats: o.Formats, clock: o.Clock, log: o.Logger, audit: o.Audit, runner: o.Runner,
		metrics: o.Metrics, cfg: o.Settings.withDefaults(),
	}
}

func (s *Service) Settings() Settings {
	return s.cfg
}

func (s *Service) Runner() *Runner {
	return s.runner
}

type Schedules struct {
	Recycle     Schedule
	Daily       Schedule
	Weekly      Schedule
	Export      bool
	OrphanScan  bool
	Scrub       bool
	AuditLog    bool
	CleanupJobs bool
	Stats       Schedule
}

func (s *Service) Jobs(sc Schedules) []Job {
	out := []Job{
		{Name: JobRecycle, Schedule: sc.Recycle, Run: s.Recycle},
		{Name: JobPendingUploads, Schedule: sc.Recycle, Run: s.PendingUploads},
		{Name: JobReindex, Run: s.Reindex},
		{Name: JobRepoStats, Schedule: sc.Stats, Run: s.RepositoryStats},
		{Name: JobLatestVersions, Schedule: sc.Stats, Run: s.LatestVersions},
		{Name: JobCleanupPreview, Run: s.CleanupPreviews},
	}
	if sc.CleanupJobs {
		out = append(out, Job{Name: JobCleanup, Schedule: sc.Daily, Run: s.CleanupPolicies})
	}
	if sc.AuditLog {
		out = append(out, Job{Name: JobAuditLog, Schedule: sc.Daily, Run: s.AuditPartitions})
	}
	if sc.Export {
		out = append(out, Job{Name: JobMetadataExport, Schedule: sc.Daily, Run: s.ExportMetadata})
	}
	if sc.OrphanScan {
		out = append(out, Job{Name: JobOrphanScan, Schedule: sc.Weekly, Run: s.OrphanScan})
	}
	if sc.Scrub {
		out = append(out, Job{Name: JobScrub, Schedule: sc.Weekly, Run: s.Scrub})
	}
	return out
}

type repoCache struct {
	store Store
	byID  map[int64]*model.Repository
}

func newRepoCache(st Store) *repoCache {
	return &repoCache{store: st, byID: map[int64]*model.Repository{}}
}

func (c *repoCache) get(ctx context.Context, id int64) (*model.Repository, error) {
	if r, ok := c.byID[id]; ok {
		if r == nil {
			return nil, apperr.New(apperr.NotFound, "repository not found")
		}
		return r, nil
	}
	r, err := c.store.GetRepositoryByID(ctx, id)
	if apperr.Is(err, apperr.NotFound) {
		c.byID[id] = nil
		return nil, err
	}
	if err != nil {
		return nil, err
	}
	c.byID[id] = &r
	return &r, nil
}

func (s *Service) auditSystem(ctx context.Context, action, repo string, details map[string]any) {
	if s.audit == nil {
		return
	}
	s.audit.Audit(ctx, model.AuditEntry{Actor: systemActor, Action: action, Repository: repo, Result: "success", Details: details})
}

func (s *Service) RepositoryStats(ctx context.Context, _ *Run) error {
	return s.eng.SummarizeRepositories(ctx)
}
