package model

import (
	"net/url"
	"strconv"
	"strings"
	"time"
)

type MigrationState string

const (
	MigrationLocal       MigrationState = "local"
	MigrationDualRead    MigrationState = "dual_read"
	MigrationPassthrough MigrationState = "passthrough"
)

func ValidMigrationState(s MigrationState) bool {
	switch s {
	case MigrationLocal, MigrationDualRead, MigrationPassthrough:
		return true
	}
	return false
}

type NexusSource struct {
	URL        string `json:"url"`
	Repository string `json:"repository,omitempty"`
	Username   string `json:"username,omitempty"`
	Password   string `json:"password,omitempty"`
}

func (n *NexusSource) RepositoryURL(fallback string) string {
	if n == nil || n.URL == "" {
		return ""
	}
	name := n.Repository
	if name == "" {
		name = fallback
	}
	return strings.TrimSuffix(n.URL, "/") + "/repository/" + url.PathEscape(name) + "/"
}

func (n *NexusSource) Auth() UpstreamAuth {
	if n == nil || n.Username == "" {
		return UpstreamAuth{}
	}
	return UpstreamAuth{Type: "basic", Username: n.Username, Password: n.Password}
}

type MigrationMode string

const (
	MigrationImport MigrationMode = "import"
	MigrationAssess MigrationMode = "assess"
)

type MigrationJobStatus string

const (
	JobQueued    MigrationJobStatus = "queued"
	JobRunning   MigrationJobStatus = "running"
	JobCancelled MigrationJobStatus = "cancelled"
	JobSucceeded MigrationJobStatus = "succeeded"
	JobFailed    MigrationJobStatus = "failed"
)

type MigrationAction string

const (
	ActionImportFiles MigrationAction = "import"
	ActionConfigure   MigrationAction = "configure"
	ActionSkipRepo    MigrationAction = "skip"
)

type ConflictPolicy string

const (
	ConflictSkip      ConflictPolicy = "skip"
	ConflictOverwrite ConflictPolicy = "overwrite"
)

type MigrationCounters struct {
	Listed      int64 `json:"listed"`
	Imported    int64 `json:"imported"`
	Skipped     int64 `json:"skipped"`
	Failed      int64 `json:"failed"`
	Derived     int64 `json:"derived"`
	OutOfWindow int64 `json:"out_of_window"`
	Bytes       int64 `json:"bytes"`
}

func (c *MigrationCounters) Add(o MigrationCounters) {
	c.Listed += o.Listed
	c.Imported += o.Imported
	c.Skipped += o.Skipped
	c.Failed += o.Failed
	c.Derived += o.Derived
	c.OutOfWindow += o.OutOfWindow
	c.Bytes += o.Bytes
}

type MigrationRepo struct {
	Source       string            `json:"source"`
	SourceType   string            `json:"source_type"`
	SourceFormat string            `json:"source_format"`
	Format       Format            `json:"format,omitempty"`
	Target       string            `json:"target"`
	Action       MigrationAction   `json:"action"`
	Message      string            `json:"message,omitempty"`
	Done         bool              `json:"done"`
	Counters     MigrationCounters `json:"counters"`
}

type MigrationOptions struct {
	Conflict       ConflictPolicy `json:"conflict"`
	BytesPerSecond int64          `json:"bytes_per_second,omitempty"`
	FilesPerSecond int            `json:"files_per_second,omitempty"`
	Since          *time.Time     `json:"since,omitempty"`
	Until          *time.Time     `json:"until,omitempty"`
}

func (o MigrationOptions) InWindow(t time.Time) bool {
	if t.IsZero() {
		return true
	}
	if o.Since != nil && t.Before(*o.Since) {
		return false
	}
	if o.Until != nil && !t.Before(*o.Until) {
		return false
	}
	return true
}

type MigrationJob struct {
	ID         int64
	Name       string
	Mode       MigrationMode
	Status     MigrationJobStatus
	NexusURL   string
	Username   string
	Password   string
	Options    MigrationOptions
	Repos      []MigrationRepo
	Index      int
	Token      string
	Error      string
	LeaseOwner string
	LeaseUntil *time.Time
	CreatedBy  string
	CreatedAt  time.Time
	StartedAt  *time.Time
	FinishedAt *time.Time
	UpdatedAt  time.Time
}

func (j MigrationJob) Totals() MigrationCounters {
	var t MigrationCounters
	for _, r := range j.Repos {
		t.Add(r.Counters)
	}
	return t
}

func (j MigrationJob) Actor() string {
	return "nexus-migration:" + strconv.FormatInt(j.ID, 10)
}

type MigrationItemStatus string

const (
	ItemImported MigrationItemStatus = "imported"
	ItemSkipped  MigrationItemStatus = "skipped"
	ItemFailed   MigrationItemStatus = "failed"
)

type ChecksumResult string

const (
	ChecksumMatch       ChecksumResult = "match"
	ChecksumMismatch    ChecksumResult = "mismatch"
	ChecksumUnavailable ChecksumResult = "unavailable"
	ChecksumNotChecked  ChecksumResult = "not_checked"
)

type MigrationItem struct {
	JobID      int64
	ID         int64
	Repository string
	Target     string
	Path       string
	Status     MigrationItemStatus
	Reason     string
	Size       int64
	SHA1       string
	SHA256     string
	Checksum   ChecksumResult
	CreatedAt  time.Time
}

type MigrationProgress struct {
	JobID      int64
	Owner      string
	Repos      []MigrationRepo
	Index      int
	Token      string
	Items      []MigrationItem
	At         time.Time
	LeaseUntil time.Time
}
