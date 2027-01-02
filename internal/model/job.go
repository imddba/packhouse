package model

import (
	"encoding/json"
	"time"
)

type JobResult string

const (
	JobResultSucceeded JobResult = "succeeded"
	JobResultFailed    JobResult = "failed"
	JobResultStopped   JobResult = "stopped"
)

type JobLease struct {
	Name           string
	Owner          string
	LeaseUntil     *time.Time
	RequestedAt    *time.Time
	LastStartedAt  *time.Time
	LastFinishedAt *time.Time
	LastResult     JobResult
	LastError      string
	LastItems      int64
	LastDurationMS int64
	LastSummary    map[string]int64
	LastReport     string
	State          string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

func (l JobLease) Running(now time.Time) bool {
	return l.Owner != "" && l.LeaseUntil != nil && l.LeaseUntil.After(now)
}

func (l JobLease) Started() time.Time {
	if l.LastStartedAt != nil {
		return *l.LastStartedAt
	}
	return l.CreatedAt
}

type JobAcquire struct {
	Name      string
	Owner     string
	Now       time.Time
	Until     time.Time
	DueBefore time.Time
	Force     bool
	Eager     bool
}

type JobFinish struct {
	Name     string
	Owner    string
	At       time.Time
	Result   JobResult
	Error    string
	Items    int64
	Duration time.Duration
	Summary  map[string]int64
	Report   string
	State    string
}

type ReleaseType string

const (
	ReleaseStable     ReleaseType = ""
	ReleaseSnapshot   ReleaseType = "snapshot"
	ReleasePrerelease ReleaseType = "prerelease"
)

type CleanupRules struct {
	OlderThanDays     int         `json:"older_than_days,omitempty"`
	NotDownloadedDays int         `json:"not_downloaded_days,omitempty"`
	KeepLatest        int         `json:"keep_latest,omitempty"`
	ReleaseType       ReleaseType `json:"release_type,omitempty"`
	MaxCacheBytes     int64       `json:"max_cache_bytes,omitempty"`
	MinKeep           int         `json:"min_keep,omitempty"`
	ExcludeVersions   []string    `json:"exclude_versions,omitempty"`
}

type CleanupPreviewStatus string

const (
	PreviewQueued    CleanupPreviewStatus = "queued"
	PreviewRunning   CleanupPreviewStatus = "running"
	PreviewSucceeded CleanupPreviewStatus = "succeeded"
	PreviewFailed    CleanupPreviewStatus = "failed"
)

type CleanupCandidate struct {
	Package        string     `json:"package,omitempty"`
	Version        string     `json:"version,omitempty"`
	Path           string     `json:"path,omitempty"`
	Files          int        `json:"files"`
	Size           int64      `json:"size"`
	Since          time.Time  `json:"since"`
	LastDownloaded *time.Time `json:"last_downloaded,omitempty"`
}

type CleanupPreviewRun struct {
	PolicyID    int64
	Generation  int64
	Status      CleanupPreviewStatus
	RulesHash   string
	RequestedBy string
	RequestedAt time.Time
	StartedAt   *time.Time
	FinishedAt  *time.Time
	Total       int64
	Bytes       int64
	Truncated   bool
	Items       []CleanupCandidate
	Error       string
}

func (r CleanupPreviewRun) Pending() bool {
	return r.Status == PreviewQueued || r.Status == PreviewRunning
}

type CleanupPolicy struct {
	ID             int64
	RepositoryID   int64
	Repository     string
	Name           string
	Enabled        bool
	Rules          CleanupRules
	CreatedBy      string
	PreviewedAt    *time.Time
	LastRunAt      *time.Time
	LastRunDeleted int64
	LastRunBytes   int64
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

type CleanupRun struct {
	PolicyID int64
	At       time.Time
	Deleted  int64
	Bytes    int64
}

type VersionStat struct {
	VersionID      int64
	PackageID      int64
	Package        string
	Version        string
	Status         VersionStatus
	PublishedAt    time.Time
	LastDownloaded *time.Time
	Assets         int
	Size           int64
}

type ExportPackage struct {
	ID       int64
	Name     string
	Metadata json.RawMessage
	Versions []Version
}

type DownloadCursor struct {
	At *time.Time
	ID int64
}

type AssetCursor struct {
	RepositoryID int64 `json:"repository_id"`
	ID           int64 `json:"id"`
}

type VersionRestore struct {
	PackageID   int64
	Version     string
	Status      VersionStatus
	Metadata    json.RawMessage
	PublishedBy string
	PublishedAt time.Time
	Now         time.Time
}
