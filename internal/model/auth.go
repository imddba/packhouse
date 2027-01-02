package model

import "time"

const (
	SourceLocal = "local"
	SourceOIDC  = "oidc"

	StatusActive   = "active"
	StatusDisabled = "disabled"

	SubjectGroup = "group"
	SubjectUser  = "user"
)

type User struct {
	ID                 int64
	Username           string
	Source             string
	DisplayName        string
	Email              string
	PasswordHash       string
	MustChangePassword bool
	Status             string
	FailedLogins       int
	LockedUntil        *time.Time
	LastLoginAt        *time.Time
	Groups             []string
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

type Session struct {
	IDHash     []byte
	UserID     int64
	RemoteAddr string
	UserAgent  string
	LastSeenAt time.Time
	ExpiresAt  time.Time
	CreatedAt  time.Time
}

type Token struct {
	ID            int64
	Name          string
	Hash          []byte
	DisplayPrefix string
	OwnerUserID   *int64
	OwnerGroup    string
	Scopes        []Action
	Repositories  []string
	ExpiresAt     time.Time
	LastUsedAt    *time.Time
	RevokedAt     *time.Time
	CreatedBy     string
	CreatedAt     time.Time
}

type Grant struct {
	ID               int64
	SubjectType      string
	Subject          string
	Repository       string
	RepositoryFormat string
	PathPrefix       string
	Action           Action
	CreatedAt        time.Time
}

type AuditQuery struct {
	Actor      string
	Action     string
	Repository string
	Result     string
	Since      time.Time
	Until      time.Time
	Cursor     string
	Limit      int
}

type AuditEntry struct {
	OccurredAt time.Time
	Actor      string
	RemoteAddr string
	Action     string
	Repository string
	Path       string
	Result     string
	Details    map[string]any
}
