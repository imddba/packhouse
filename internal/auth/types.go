package auth

import (
	"context"
	"time"

	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/model"
)

type (
	User       = model.User
	Session    = model.Session
	Token      = model.Token
	Grant      = model.Grant
	AuditEntry = model.AuditEntry
)

const (
	SourceLocal    = model.SourceLocal
	SourceOIDC     = model.SourceOIDC
	StatusActive   = model.StatusActive
	StatusDisabled = model.StatusDisabled
	SubjectGroup   = model.SubjectGroup
	SubjectUser    = model.SubjectUser
)

type Store interface {
	CreateUser(ctx context.Context, u User) (User, error)
	GetUser(ctx context.Context, id int64) (User, error)
	GetUserByName(ctx context.Context, username string) (User, error)
	ListUsers(ctx context.Context, query, cursor string, limit int) (engine.Page[User], error)
	UpdateUser(ctx context.Context, u User) error
	RecordLoginFailure(ctx context.Context, userID int64, threshold int, lockUntil, now time.Time) error
	RecordLoginSuccess(ctx context.Context, userID int64, passwordHash string, now time.Time) (bool, error)
	SetUserGroups(ctx context.Context, userID int64, groups []string) error
	ListGroupNames(ctx context.Context) ([]string, error)
	AddUserGroup(ctx context.Context, userID int64, group string) error
	RemoveUserGroup(ctx context.Context, userID int64, group string) error
	ListGroupMembers(ctx context.Context, group string, limit int) ([]User, error)
	CountGroupMembers(ctx context.Context) (map[string]int64, error)
	CreateSession(ctx context.Context, s Session) error
	GetSession(ctx context.Context, idHash []byte) (Session, error)
	TouchSession(ctx context.Context, idHash []byte, lastSeen, expires time.Time) error
	DeleteSession(ctx context.Context, idHash []byte) error
	DeleteUserSessions(ctx context.Context, userID int64, keep []byte) error
	CreateToken(ctx context.Context, t Token) (Token, error)
	FindTokenByHash(ctx context.Context, hash []byte) (Token, error)
	GetToken(ctx context.Context, id int64) (Token, error)
	ListTokens(ctx context.Context, userID int64, groups []string) ([]Token, error)
	RevokeToken(ctx context.Context, id int64, at time.Time) error
	TouchToken(ctx context.Context, id int64, at time.Time) error
	ListGrants(ctx context.Context) ([]Grant, error)
	CreateGrant(ctx context.Context, g Grant) (Grant, error)
	DeleteGrant(ctx context.Context, id int64) error
	InsertAudit(ctx context.Context, e AuditEntry) error
	GetSetting(ctx context.Context, key string) ([]byte, error)
	PutSetting(ctx context.Context, key string, value []byte) error
	CountActiveGroupMembers(ctx context.Context, group string, sources []string) (int64, error)
}
