package sqlstore

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
)

type userRow struct {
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
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

func (userRow) TableName() string { return "user_account" }

func (r userRow) toAuth(groups []string) model.User {
	return model.User{
		ID: r.ID, Username: r.Username, Source: r.Source, DisplayName: r.DisplayName, Email: r.Email,
		PasswordHash: r.PasswordHash, MustChangePassword: r.MustChangePassword, Status: r.Status,
		FailedLogins: r.FailedLogins, LockedUntil: r.LockedUntil, LastLoginAt: r.LastLoginAt,
		Groups: groups, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

type userGroupRow struct {
	UserID    int64
	GroupName string
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (userGroupRow) TableName() string { return "user_group" }

type sessionRow struct {
	ID         []byte
	UserID     int64
	RemoteAddr string
	UserAgent  string
	LastSeenAt time.Time
	ExpiresAt  time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

func (sessionRow) TableName() string { return "session" }

type tokenRow struct {
	ID            int64
	Name          string
	Hash          []byte
	DisplayPrefix string
	OwnerUserID   *int64
	OwnerGroup    string
	Scopes        string
	Repositories  []byte
	ExpiresAt     time.Time
	LastUsedAt    *time.Time
	RevokedAt     *time.Time
	CreatedBy     string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

func (tokenRow) TableName() string { return "token" }

func (r tokenRow) toAuth() model.Token {
	var repos []string
	_ = json.Unmarshal(r.Repositories, &repos)
	var scopes []model.Action
	for _, s := range strings.Split(r.Scopes, ",") {
		if s != "" {
			scopes = append(scopes, model.Action(s))
		}
	}
	return model.Token{
		ID: r.ID, Name: r.Name, Hash: r.Hash, DisplayPrefix: r.DisplayPrefix, OwnerUserID: r.OwnerUserID,
		OwnerGroup: r.OwnerGroup, Scopes: scopes, Repositories: repos, ExpiresAt: r.ExpiresAt,
		LastUsedAt: r.LastUsedAt, RevokedAt: r.RevokedAt, CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt,
	}
}

type grantRow struct {
	ID               int64
	SubjectType      string
	Subject          string
	Repository       string
	RepositoryFormat string
	PathPrefix       string
	Action           string
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

func (grantRow) TableName() string { return "access_grant" }

type auditRow struct {
	ID         int64 `gorm:"primaryKey;autoIncrement"`
	OccurredAt time.Time
	Actor      string
	RemoteAddr string
	Action     string
	Repository string
	Path       string
	Result     string
	Details    []byte
}

func (auditRow) TableName() string { return "audit_log" }

func (s *Store) groupsOf(ctx context.Context, db *gorm.DB, ids []int64) (map[int64][]string, error) {
	out := map[int64][]string{}
	if len(ids) == 0 {
		return out, nil
	}
	var rows []userGroupRow
	if err := db.WithContext(ctx).Where("user_id IN ?", ids).Order("group_name").Find(&rows).Error; err != nil {
		return nil, translate(err, "user groups")
	}
	for _, r := range rows {
		out[r.UserID] = append(out[r.UserID], r.GroupName)
	}
	return out, nil
}

func (s *Store) getUser(ctx context.Context, where string, arg any) (model.User, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var row userRow
	if err := s.db.WithContext(ctx).Where(where, arg).Take(&row).Error; err != nil {
		return model.User{}, translate(err, "user")
	}
	groups, err := s.groupsOf(ctx, s.db, []int64{row.ID})
	if err != nil {
		return model.User{}, err
	}
	return row.toAuth(groups[row.ID]), nil
}

func (s *Store) CreateUser(ctx context.Context, u model.User) (model.User, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	row := userRow{
		Username: u.Username, Source: u.Source, DisplayName: u.DisplayName, Email: u.Email, PasswordHash: u.PasswordHash,
		MustChangePassword: u.MustChangePassword, Status: u.Status, CreatedAt: u.CreatedAt, UpdatedAt: u.UpdatedAt,
	}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return model.User{}, translate(err, "user")
	}
	return row.toAuth(nil), nil
}

func (s *Store) GetUser(ctx context.Context, id int64) (model.User, error) {
	return s.getUser(ctx, "id = ?", id)
}

func (s *Store) GetUserByName(ctx context.Context, username string) (model.User, error) {
	return s.getUser(ctx, "username = ?", username)
}

func (s *Store) ListUsers(ctx context.Context, query, cursor string, limit int) (model.Page[model.User], error) {
	limit = clampLimit(limit, 50, 200)
	after, err := decodeCursor(cursor)
	if err != nil {
		return model.Page[model.User]{}, err
	}
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	db := s.db.WithContext(ctx).Where("username > ?", after)
	if query != "" {
		db = db.Where(`lower(username) LIKE ?`+likeEscape, likeContains(strings.ToLower(query)))
	}
	var rows []userRow
	if err := db.Order("username").Limit(limit + 1).Find(&rows).Error; err != nil {
		return model.Page[model.User]{}, translate(err, "user")
	}
	page := model.Page[model.User]{}
	if len(rows) > limit {
		page.NextCursor = encodeCursor(rows[limit-1].Username)
		rows = rows[:limit]
	}
	ids := make([]int64, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	groups, err := s.groupsOf(ctx, s.db, ids)
	if err != nil {
		return model.Page[model.User]{}, err
	}
	for _, r := range rows {
		page.Items = append(page.Items, r.toAuth(groups[r.ID]))
	}
	return page, nil
}

func (s *Store) UpdateUser(ctx context.Context, u model.User) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	res := s.db.WithContext(ctx).Model(&userRow{}).Where("id = ?", u.ID).Updates(map[string]any{
		"display_name": u.DisplayName, "email": u.Email, "password_hash": u.PasswordHash,
		"must_change_password": u.MustChangePassword, "status": u.Status, "failed_logins": u.FailedLogins,
		"locked_until": u.LockedUntil, "last_login_at": u.LastLoginAt, "updated_at": u.UpdatedAt,
	})
	if res.Error != nil {
		return translate(res.Error, "user")
	}
	if res.RowsAffected == 0 {
		return apperr.New(apperr.NotFound, "user not found")
	}
	return nil
}

func (s *Store) RecordLoginFailure(ctx context.Context, userID int64, threshold int, lockUntil, now time.Time) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	res := s.db.WithContext(ctx).Exec(`UPDATE user_account SET
		locked_until = CASE WHEN failed_logins + 1 >= ? THEN ? ELSE locked_until END,
		failed_logins = CASE WHEN failed_logins + 1 >= ? THEN 0 ELSE failed_logins + 1 END,
		updated_at = ?
		WHERE id = ?`, threshold, lockUntil, threshold, now, userID)
	if res.Error != nil {
		return translate(res.Error, "user")
	}
	if res.RowsAffected == 0 {
		return apperr.New(apperr.NotFound, "user not found")
	}
	return nil
}

func (s *Store) RecordLoginSuccess(ctx context.Context, userID int64, passwordHash string, now time.Time) (bool, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	res := s.db.WithContext(ctx).Exec(`UPDATE user_account SET failed_logins = 0, locked_until = NULL, last_login_at = ?, updated_at = ?
		WHERE id = ? AND status = ? AND password_hash = ? AND (locked_until IS NULL OR locked_until <= ?)`,
		now, now, userID, model.StatusActive, passwordHash, now)
	if res.Error != nil {
		return false, translate(res.Error, "user")
	}
	return res.RowsAffected > 0, nil
}

func (s *Store) SetUserGroups(ctx context.Context, userID int64, groups []string) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	now := s.now()
	return s.transaction(ctx, func(tx *gorm.DB) error {
		if err := tx.Where("user_id = ?", userID).Delete(&userGroupRow{}).Error; err != nil {
			return translate(err, "user groups")
		}
		if len(groups) == 0 {
			return nil
		}
		rows := make([]userGroupRow, 0, len(groups))
		for _, g := range groups {
			rows = append(rows, userGroupRow{UserID: userID, GroupName: g, CreatedAt: now, UpdatedAt: now})
		}
		return translate(tx.Create(&rows).Error, "user groups")
	})
}

func (s *Store) AddUserGroup(ctx context.Context, userID int64, group string) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var n int64
	if err := s.db.WithContext(ctx).Model(&userGroupRow{}).Where("user_id = ? AND group_name = ?", userID, group).Count(&n).Error; err != nil {
		return translate(err, "user groups")
	}
	if n > 0 {
		return nil
	}
	now := s.now()
	err := s.db.WithContext(ctx).Create(&userGroupRow{UserID: userID, GroupName: group, CreatedAt: now, UpdatedAt: now}).Error
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return nil
	}
	return translate(err, "user groups")
}

func (s *Store) RemoveUserGroup(ctx context.Context, userID int64, group string) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	return translate(s.db.WithContext(ctx).Where("user_id = ? AND group_name = ?", userID, group).Delete(&userGroupRow{}).Error, "user groups")
}

func (s *Store) ListGroupMembers(ctx context.Context, group string, limit int) ([]model.User, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var rows []userRow
	err := s.db.WithContext(ctx).
		Joins("JOIN user_group ON user_group.user_id = user_account.id").
		Where("user_group.group_name = ?", group).
		Order("user_account.username").Limit(limit).Find(&rows).Error
	if err != nil {
		return nil, translate(err, "users")
	}
	out := make([]model.User, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.toAuth(nil))
	}
	return out, nil
}

func (s *Store) CountGroupMembers(ctx context.Context) (map[string]int64, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var rows []struct {
		GroupName string
		Members   int64
	}
	err := s.db.WithContext(ctx).Raw(`SELECT group_name, COUNT(*) AS members FROM user_group GROUP BY group_name`).Scan(&rows).Error
	if err != nil {
		return nil, translate(err, "groups")
	}
	out := make(map[string]int64, len(rows))
	for _, r := range rows {
		out[r.GroupName] = r.Members
	}
	return out, nil
}

func (s *Store) ListGroupNames(ctx context.Context) ([]string, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var names []string
	err := s.db.WithContext(ctx).Raw(`SELECT name FROM local_group UNION SELECT DISTINCT group_name FROM user_group ORDER BY 1`).Scan(&names).Error
	return names, translate(err, "groups")
}

func (s *Store) CreateSession(ctx context.Context, sess model.Session) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	row := sessionRow{
		ID: sess.IDHash, UserID: sess.UserID, RemoteAddr: sess.RemoteAddr, UserAgent: sess.UserAgent,
		LastSeenAt: sess.LastSeenAt, ExpiresAt: sess.ExpiresAt, CreatedAt: sess.CreatedAt, UpdatedAt: sess.CreatedAt,
	}
	return translate(s.db.WithContext(ctx).Create(&row).Error, "session")
}

func (s *Store) GetSession(ctx context.Context, idHash []byte) (model.Session, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var row sessionRow
	if err := s.db.WithContext(ctx).Where("id = ?", idHash).Take(&row).Error; err != nil {
		return model.Session{}, translate(err, "session")
	}
	return model.Session{
		IDHash: row.ID, UserID: row.UserID, RemoteAddr: row.RemoteAddr, UserAgent: row.UserAgent,
		LastSeenAt: row.LastSeenAt, ExpiresAt: row.ExpiresAt, CreatedAt: row.CreatedAt,
	}, nil
}

func (s *Store) TouchSession(ctx context.Context, idHash []byte, lastSeen, expires time.Time) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	return translate(s.db.WithContext(ctx).Model(&sessionRow{}).Where("id = ?", idHash).
		Updates(map[string]any{"last_seen_at": lastSeen, "expires_at": expires, "updated_at": lastSeen}).Error, "session")
}

func (s *Store) DeleteSession(ctx context.Context, idHash []byte) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	return translate(s.db.WithContext(ctx).Where("id = ?", idHash).Delete(&sessionRow{}).Error, "session")
}

func (s *Store) DeleteUserSessions(ctx context.Context, userID int64, keep []byte) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	q := s.db.WithContext(ctx).Where("user_id = ?", userID)
	if len(keep) > 0 {
		q = q.Where("id <> ?", keep)
	}
	return translate(q.Delete(&sessionRow{}).Error, "session")
}

func (s *Store) CreateToken(ctx context.Context, t model.Token) (model.Token, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	repos := t.Repositories
	if repos == nil {
		repos = []string{}
	}
	rj, err := json.Marshal(repos)
	if err != nil {
		return model.Token{}, apperr.Wrap(apperr.Invalid, "encode repositories", err)
	}
	scopes := make([]string, 0, len(t.Scopes))
	for _, sc := range t.Scopes {
		scopes = append(scopes, string(sc))
	}
	row := tokenRow{
		Name: t.Name, Hash: t.Hash, DisplayPrefix: t.DisplayPrefix, OwnerUserID: t.OwnerUserID, OwnerGroup: t.OwnerGroup,
		Scopes: strings.Join(scopes, ","), Repositories: rj, ExpiresAt: t.ExpiresAt, CreatedBy: t.CreatedBy, CreatedAt: t.CreatedAt, UpdatedAt: t.CreatedAt,
	}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return model.Token{}, translate(err, "token")
	}
	return row.toAuth(), nil
}

func (s *Store) FindTokenByHash(ctx context.Context, hash []byte) (model.Token, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var row tokenRow
	if err := s.db.WithContext(ctx).Where("hash = ?", hash).Take(&row).Error; err != nil {
		return model.Token{}, translate(err, "token")
	}
	return row.toAuth(), nil
}

func (s *Store) GetToken(ctx context.Context, id int64) (model.Token, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var row tokenRow
	if err := s.db.WithContext(ctx).Where("id = ?", id).Take(&row).Error; err != nil {
		return model.Token{}, translate(err, "token")
	}
	return row.toAuth(), nil
}

func (s *Store) ListTokens(ctx context.Context, userID int64, groups []string) ([]model.Token, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	db := s.db.WithContext(ctx).Where("revoked_at IS NULL")
	if len(groups) > 0 {
		db = db.Where("owner_user_id = ? OR owner_group IN ?", userID, groups)
	} else {
		db = db.Where("owner_user_id = ?", userID)
	}
	var rows []tokenRow
	if err := db.Order("created_at DESC").Find(&rows).Error; err != nil {
		return nil, translate(err, "token")
	}
	out := make([]model.Token, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.toAuth())
	}
	return out, nil
}

func (s *Store) RevokeToken(ctx context.Context, id int64, at time.Time) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	res := s.db.WithContext(ctx).Model(&tokenRow{}).Where("id = ? AND revoked_at IS NULL", id).Updates(map[string]any{"revoked_at": at, "updated_at": at})
	if res.Error != nil {
		return translate(res.Error, "token")
	}
	if res.RowsAffected == 0 {
		return apperr.New(apperr.NotFound, "token not found")
	}
	return nil
}

func (s *Store) TouchToken(ctx context.Context, id int64, at time.Time) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	return translate(s.db.WithContext(ctx).Model(&tokenRow{}).Where("id = ?", id).Update("last_used_at", at).Error, "token")
}

func (s *Store) ListGrants(ctx context.Context) ([]model.Grant, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var rows []grantRow
	if err := s.db.WithContext(ctx).Order("id").Find(&rows).Error; err != nil {
		return nil, translate(err, "grant")
	}
	out := make([]model.Grant, 0, len(rows))
	for _, r := range rows {
		out = append(out, model.Grant{
			ID: r.ID, SubjectType: r.SubjectType, Subject: r.Subject, Repository: r.Repository,
			RepositoryFormat: r.RepositoryFormat, PathPrefix: r.PathPrefix, Action: model.Action(r.Action), CreatedAt: r.CreatedAt,
		})
	}
	return out, nil
}

func (s *Store) CreateGrant(ctx context.Context, g model.Grant) (model.Grant, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	row := grantRow{
		SubjectType: g.SubjectType, Subject: g.Subject, Repository: g.Repository, RepositoryFormat: g.RepositoryFormat,
		PathPrefix: g.PathPrefix, Action: string(g.Action), CreatedAt: g.CreatedAt, UpdatedAt: g.CreatedAt,
	}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return model.Grant{}, translate(err, "grant")
	}
	g.ID = row.ID
	return g, nil
}

func (s *Store) DeleteGrant(ctx context.Context, id int64) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	res := s.db.WithContext(ctx).Where("id = ?", id).Delete(&grantRow{})
	if res.Error != nil {
		return translate(res.Error, "grant")
	}
	if res.RowsAffected == 0 {
		return apperr.New(apperr.NotFound, "grant not found")
	}
	return nil
}

func (s *Store) InsertAudit(ctx context.Context, e model.AuditEntry) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	details := e.Details
	if details == nil {
		details = map[string]any{}
	}
	dj, err := json.Marshal(details)
	if err != nil {
		return apperr.Wrap(apperr.Invalid, "encode audit details", err)
	}
	row := auditRow{
		OccurredAt: e.OccurredAt, Actor: e.Actor, RemoteAddr: e.RemoteAddr, Action: e.Action, Repository: e.Repository,
		Path: e.Path, Result: e.Result, Details: dj,
	}
	return translate(s.db.WithContext(ctx).Create(&row).Error, "audit entry")
}

func auditCursor(cursor string) (time.Time, int64, error) {
	raw, err := decodeCursor(cursor)
	if err != nil || raw == "" {
		return time.Time{}, 0, err
	}
	at, id, ok := strings.Cut(raw, ":")
	nanos, err1 := strconv.ParseInt(at, 10, 64)
	before, err2 := strconv.ParseInt(id, 10, 64)
	if !ok || err1 != nil || err2 != nil {
		return time.Time{}, 0, apperr.New(apperr.Invalid, "invalid cursor")
	}
	return time.Unix(0, nanos).UTC(), before, nil
}

func (s *Store) ListAudit(ctx context.Context, q model.AuditQuery) (model.Page[model.AuditEntry], error) {
	limit := clampLimit(q.Limit, 50, 1000)
	at, before, err := auditCursor(q.Cursor)
	if err != nil {
		return model.Page[model.AuditEntry]{}, err
	}
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	db := s.db.WithContext(ctx)
	for _, f := range []struct{ col, v string }{{"actor", q.Actor}, {"action", q.Action}, {"repository", q.Repository}, {"result", q.Result}} {
		if f.v != "" {
			db = db.Where(f.col+" = ?", f.v)
		}
	}
	if !q.Since.IsZero() {
		db = db.Where("occurred_at >= ?", q.Since.UTC())
	}
	if !q.Until.IsZero() {
		db = db.Where("occurred_at < ?", q.Until.UTC())
	}
	if before > 0 {
		db = db.Where("occurred_at <= ? AND (occurred_at < ? OR id < ?)", at, at, before)
	}
	var rows []auditRow
	if err := db.Order("occurred_at DESC, id DESC").Limit(limit + 1).Find(&rows).Error; err != nil {
		return model.Page[model.AuditEntry]{}, translate(err, "audit entry")
	}
	page := model.Page[model.AuditEntry]{}
	for i, r := range rows {
		if i == limit {
			last := rows[limit-1]
			page.NextCursor = encodeCursor(strconv.FormatInt(last.OccurredAt.UnixNano(), 10) + ":" + strconv.FormatInt(last.ID, 10))
			break
		}
		var d map[string]any
		_ = json.Unmarshal(r.Details, &d)
		page.Items = append(page.Items, model.AuditEntry{
			OccurredAt: r.OccurredAt, Actor: r.Actor, RemoteAddr: r.RemoteAddr,
			Action: r.Action, Repository: r.Repository, Path: r.Path, Result: r.Result, Details: d,
		})
	}
	return page, nil
}
