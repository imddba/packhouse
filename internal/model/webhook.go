package model

import (
	"path"
	"slices"
	"time"
)

type EventType string

const (
	EventAssetPublished      EventType = "asset.published"
	EventAssetDeleted        EventType = "asset.deleted"
	EventAssetRestored       EventType = "asset.restored"
	EventAssetPurged         EventType = "asset.purged"
	EventVersionPurged       EventType = "version.purged"
	EventVersionDeleted      EventType = "version.deleted"
	EventVersionRestored     EventType = "version.restored"
	EventVersionDeprecated   EventType = "version.deprecated"
	EventVersionUndeprecated EventType = "version.undeprecated"
	EventPing                EventType = "ping"
)

var EventTypes = []EventType{
	EventAssetPublished, EventAssetDeleted, EventAssetRestored, EventAssetPurged, EventVersionPurged,
	EventVersionDeleted, EventVersionRestored, EventVersionDeprecated, EventVersionUndeprecated,
}

func ValidEventType(t EventType) bool {
	return slices.Contains(EventTypes, t)
}

type EventAsset struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256,omitempty"`
	Size   int64  `json:"size,omitempty"`
}

type Event struct {
	ID             string       `json:"id"`
	Type           EventType    `json:"type"`
	OccurredAt     time.Time    `json:"occurred_at"`
	Repository     string       `json:"repository,omitempty"`
	RepositoryType RepoType     `json:"repository_type,omitempty"`
	Format         Format       `json:"format,omitempty"`
	Package        string       `json:"package,omitempty"`
	Version        string       `json:"version,omitempty"`
	Actor          string       `json:"actor,omitempty"`
	Reason         string       `json:"reason,omitempty"`
	Assets         []EventAsset `json:"assets,omitempty"`
}

type Webhook struct {
	ID             int64
	Name           string
	URL            string
	Secret         string
	Events         []EventType
	Repository     string
	PackagePattern string
	Enabled        bool
	CreatedBy      string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

func (w Webhook) Matches(e Event) bool {
	if !w.Enabled || !slices.Contains(w.Events, e.Type) {
		return false
	}
	if w.Repository != "" && w.Repository != e.Repository {
		return false
	}
	if w.PackagePattern == "" {
		return true
	}
	ok, err := path.Match(w.PackagePattern, e.Package)
	return err == nil && ok
}

type DeliveryStatus string

const (
	DeliveryPending   DeliveryStatus = "pending"
	DeliverySucceeded DeliveryStatus = "succeeded"
	DeliveryFailed    DeliveryStatus = "failed"
)

type Delivery struct {
	ID             int64
	WebhookID      int64
	EventID        string
	EventType      EventType
	Payload        []byte
	Status         DeliveryStatus
	Attempts       int
	NextAttemptAt  time.Time
	LeaseOwner     string
	LeaseUntil     *time.Time
	LastStatusCode int
	LastError      string
	CompletedAt    *time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

type DeliveryResult struct {
	ID            int64
	Owner         string
	Status        DeliveryStatus
	Attempts      int
	NextAttemptAt time.Time
	StatusCode    int
	Error         string
	At            time.Time
}
