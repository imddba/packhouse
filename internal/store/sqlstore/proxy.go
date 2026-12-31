package sqlstore

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"

	"example.com/packhouse/internal/model"
)

type proxyRow struct {
	RepositoryID int64
	ID           int64 `gorm:"primaryKey;autoIncrement"`
	Path         string
	PathHash     []byte
	Mutable      bool
	ETag         string `gorm:"column:etag"`
	LastModified string
	ContentType  string
	Size         int64
	SHA256       string `gorm:"column:sha256"`
	SHA1         string `gorm:"column:sha1"`
	Negative     bool
	FetchedAt    *time.Time
	ExpiresAt    *time.Time
	LeaseOwner   string
	LeaseUntil   *time.Time
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

func (proxyRow) TableName() string { return "proxy_entry" }

func (r proxyRow) toEngine() model.ProxyEntry {
	e := model.ProxyEntry{
		RepositoryID: r.RepositoryID, ID: r.ID, Path: r.Path, Mutable: r.Mutable, ETag: r.ETag,
		LastModified: r.LastModified, ContentType: r.ContentType, Size: r.Size, SHA256: r.SHA256, SHA1: r.SHA1,
		Negative: r.Negative, LeaseOwner: r.LeaseOwner, LeaseUntil: r.LeaseUntil,
	}
	if r.FetchedAt != nil {
		e.FetchedAt = *r.FetchedAt
	}
	if r.ExpiresAt != nil {
		e.ExpiresAt = *r.ExpiresAt
	}
	return e
}

func (s *Store) FindProxyEntry(ctx context.Context, repoID int64, path string) (model.ProxyEntry, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var row proxyRow
	if err := s.db.WithContext(ctx).Where("repository_id = ? AND path_hash = ?", repoID, pathHash(path)).Take(&row).Error; err != nil {
		return model.ProxyEntry{}, translate(err, "cache entry")
	}
	return row.toEngine(), nil
}

func (s *Store) SaveProxyEntry(ctx context.Context, e model.ProxyEntry) (model.ProxyEntry, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	now := s.now()
	fetched, expires := nullTime(e.FetchedAt), nullTime(e.ExpiresAt)
	err := s.db.WithContext(ctx).Exec(`INSERT INTO proxy_entry (repository_id, path, path_hash, mutable, etag, last_modified, content_type, size, sha256, sha1, negative, fetched_at, expires_at, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) `+s.driver.pick(`ON CONFLICT (repository_id, path_hash) DO UPDATE SET`, `AS excluded ON DUPLICATE KEY UPDATE`)+`
			mutable = excluded.mutable, etag = excluded.etag,
			last_modified = excluded.last_modified, content_type = excluded.content_type, size = excluded.size,
			sha256 = excluded.sha256, sha1 = excluded.sha1, negative = excluded.negative,
			fetched_at = excluded.fetched_at, expires_at = excluded.expires_at, updated_at = excluded.updated_at`,
		e.RepositoryID, e.Path, pathHash(e.Path), e.Mutable, e.ETag, e.LastModified, e.ContentType, e.Size, e.SHA256, e.SHA1,
		e.Negative, fetched, expires, now, now).Error
	if err != nil {
		return model.ProxyEntry{}, translate(err, "cache entry")
	}
	return s.FindProxyEntry(ctx, e.RepositoryID, e.Path)
}

func (s *Store) AcquireFetchLease(ctx context.Context, repoID int64, path, owner string, now, until time.Time) (bool, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	res := s.db.WithContext(ctx).Exec(`UPDATE proxy_entry SET lease_owner = ?, lease_until = ?
		WHERE repository_id = ? AND path_hash = ? AND (lease_until IS NULL OR lease_until < ? OR lease_owner = ?)`,
		owner, until, repoID, pathHash(path), now, owner)
	if res.Error != nil {
		return false, translate(res.Error, "cache lease")
	}
	if res.RowsAffected > 0 {
		return true, nil
	}
	err := s.db.WithContext(ctx).Exec(`INSERT INTO proxy_entry (repository_id, path, path_hash, lease_owner, lease_until, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, repoID, path, pathHash(path), owner, until, now, now).Error
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return false, nil
	}
	if err != nil {
		return false, translate(err, "cache lease")
	}
	return true, nil
}

func (s *Store) ReleaseFetchLease(ctx context.Context, repoID int64, path, owner string) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	return translate(s.db.WithContext(ctx).Exec(`UPDATE proxy_entry SET lease_owner = '', lease_until = NULL
		WHERE repository_id = ? AND path_hash = ? AND lease_owner = ?`, repoID, pathHash(path), owner).Error, "cache lease")
}

func (s *Store) ListProxyEntries(ctx context.Context, repoID int64, dirPath, cursor string, limit int) (model.Page[model.ProxyEntry], error) {
	after, err := decodeCursor(cursor)
	if err != nil {
		return model.Page[model.ProxyEntry]{}, err
	}
	limit = clampLimit(limit, 100, 1000)
	prefix := ""
	if dirPath != "" {
		prefix = dirPath + "/"
	}
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var rows []proxyRow
	err = s.db.WithContext(ctx).Where(`repository_id = ? AND path LIKE ?`+likeEscape+` AND path > ? AND fetched_at IS NOT NULL`, repoID, likePrefix(prefix), after).
		Order("path").Limit(limit + 1).Find(&rows).Error
	if err != nil {
		return model.Page[model.ProxyEntry]{}, translate(err, "cache entry")
	}
	page := model.Page[model.ProxyEntry]{}
	for i, r := range rows {
		if i == limit {
			page.NextCursor = encodeCursor(rows[limit-1].Path)
			break
		}
		page.Items = append(page.Items, r.toEngine())
	}
	return page, nil
}

func (s *Store) HideProxyEntry(ctx context.Context, repoID int64, path string, at time.Time) (model.ProxyEntry, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var out model.ProxyEntry
	err := s.transaction(ctx, func(tx *gorm.DB) error {
		var row proxyRow
		if err := tx.Where("repository_id = ? AND path_hash = ?", repoID, pathHash(path)).Take(&row).Error; err != nil {
			return translate(err, "cache entry")
		}
		if err := tx.Model(&proxyRow{}).Where("repository_id = ? AND id = ?", repoID, row.ID).
			Updates(map[string]any{"fetched_at": nil, "expires_at": nil, "updated_at": at}).Error; err != nil {
			return translate(err, "cache entry")
		}
		out = row.toEngine()
		return nil
	})
	return out, err
}

func (s *Store) DeleteProxyEntry(ctx context.Context, repoID int64, path string) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	return translate(s.db.WithContext(ctx).Where("repository_id = ? AND path_hash = ?", repoID, pathHash(path)).Delete(&proxyRow{}).Error, "cache entry")
}
