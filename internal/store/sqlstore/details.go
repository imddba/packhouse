package sqlstore

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"example.com/packhouse/internal/model"
)

const (
	statsAssetBatch   = 10000
	statsPackageBatch = 2000
	maxKeyword        = 64
)

type versionDetailsRow struct {
	VersionID       int64 `gorm:"primaryKey"`
	Description     string
	License         string
	Homepage        string
	RepositoryURL   string
	ReadmeHTML      string
	ReadmeTruncated bool
	Extra           []byte
	UpdatedAt       time.Time
}

func (versionDetailsRow) TableName() string { return "version_details" }

type detailsExtra struct {
	Dependencies []model.Dependency `json:"dependencies,omitempty"`
	Keywords     []string           `json:"keywords,omitempty"`
	Authors      []string           `json:"authors,omitempty"`
	Deprecated   string             `json:"deprecated,omitempty"`
	Retractions  []model.Retraction `json:"retractions,omitempty"`
}

func (s *Store) SaveVersionDetails(ctx context.Context, versionID int64, d model.VersionDetails, now time.Time) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	extra, err := json.Marshal(detailsExtra{Dependencies: d.Dependencies, Keywords: d.Keywords, Authors: d.Authors, Deprecated: d.Deprecated, Retractions: d.Retractions})
	if err != nil {
		return translate(err, "version details")
	}
	cols := `(version_id, description, license, homepage, repository_url, readme_html, readme_truncated, extra, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`
	stmt := s.driver.pick(
		`INSERT INTO version_details `+cols+` ON CONFLICT (version_id) DO UPDATE SET
			description = EXCLUDED.description, license = EXCLUDED.license, homepage = EXCLUDED.homepage,
			repository_url = EXCLUDED.repository_url, readme_html = EXCLUDED.readme_html,
			readme_truncated = EXCLUDED.readme_truncated, extra = EXCLUDED.extra, updated_at = EXCLUDED.updated_at`,
		`INSERT INTO version_details `+cols+` AS excluded ON DUPLICATE KEY UPDATE
			description = excluded.description, license = excluded.license, homepage = excluded.homepage,
			repository_url = excluded.repository_url, readme_html = excluded.readme_html,
			readme_truncated = excluded.readme_truncated, extra = excluded.extra, updated_at = excluded.updated_at`)
	err = s.transaction(ctx, func(tx *gorm.DB) error {
		if err := tx.Exec(stmt, versionID, d.Description, d.License, d.Homepage, d.RepositoryURL, d.ReadmeHTML, d.ReadmeTruncated, extra, now).Error; err != nil {
			return err
		}
		return saveKeywords(tx, versionID, d.Keywords)
	})
	return translate(err, "version details")
}

func keywordKeys(keywords []string) []string {
	var out []string
	for _, k := range keywords {
		k = strings.ToLower(strings.TrimSpace(k))
		if k != "" && len([]rune(k)) <= maxKeyword && !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	return out
}

func saveKeywords(tx *gorm.DB, versionID int64, keywords []string) error {
	if err := tx.Exec(`DELETE FROM version_keyword WHERE version_id = ?`, versionID).Error; err != nil {
		return err
	}
	keys := keywordKeys(keywords)
	if len(keys) == 0 {
		return nil
	}
	var packageID []int64
	if err := tx.Table("version").Where("id = ?", versionID).Pluck("package_id", &packageID).Error; err != nil || len(packageID) == 0 {
		return err
	}
	values := make([]string, 0, len(keys))
	args := make([]any, 0, 3*len(keys))
	for _, k := range keys {
		values = append(values, "(?, ?, ?)")
		args = append(args, versionID, k, packageID[0])
	}
	return tx.Exec(`INSERT INTO version_keyword (version_id, keyword, package_id) VALUES `+strings.Join(values, ", "), args...).Error
}

func (s *Store) GetVersionDetails(ctx context.Context, versionID int64) (model.VersionDetails, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var rows []versionDetailsRow
	if err := s.db.WithContext(ctx).Where("version_id = ?", versionID).Limit(1).Find(&rows).Error; err != nil {
		return model.VersionDetails{}, translate(err, "version details")
	}
	if len(rows) == 0 {
		return model.VersionDetails{}, nil
	}
	r := rows[0]
	var extra detailsExtra
	if len(r.Extra) > 0 {
		_ = json.Unmarshal(r.Extra, &extra)
	}
	return model.VersionDetails{
		Description: r.Description, License: r.License, Homepage: r.Homepage, RepositoryURL: r.RepositoryURL,
		ReadmeHTML: r.ReadmeHTML, ReadmeTruncated: r.ReadmeTruncated,
		Dependencies: extra.Dependencies, Keywords: extra.Keywords, Authors: extra.Authors, Deprecated: extra.Deprecated, Retractions: extra.Retractions,
	}, nil
}

func (s *Store) ListVersionKeys(ctx context.Context, packageID int64) ([]model.Version, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var rows []versionRow
	err := s.db.WithContext(ctx).Raw(`SELECT v.id, v.package_id, v.version, v.status, v.published_by, v.published_at FROM version v
		WHERE v.package_id = ? AND v.status <> 'purged'
		AND (EXISTS (SELECT 1 FROM asset a WHERE a.version_id = v.id AND a.status = 'visible') OR `+fmt.Sprintf(cachedVisible, "", "version_id", "v.id")+`)`, packageID).Scan(&rows).Error
	if err != nil {
		return nil, translate(err, "version")
	}
	out := make([]model.Version, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.toEngine())
	}
	return out, nil
}

func (s *Store) VersionSummaries(ctx context.Context, ids []int64) ([]model.VersionSummary, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	type row struct {
		ID            int64
		PackageID     int64
		Version       string
		Status        string
		Metadata      []byte
		PublishedBy   string
		PublishedAt   time.Time
		FileCount     int
		TotalSize     int64
		DownloadCount int64
	}
	var rows []row
	err := s.db.WithContext(ctx).Raw(`SELECT v.id, v.package_id, v.version, v.status, v.metadata, v.published_by, v.published_at,
			COALESCE(a.file_count, cf.file_count, 0) AS file_count, COALESCE(a.total_size, cf.total_size, 0) AS total_size,
			COALESCE(a.download_count, cf.download_count, 0) AS download_count
		FROM version v LEFT JOIN (
			SELECT version_id, count(*) AS file_count, sum(size) AS total_size, sum(download_count) AS download_count
			FROM asset WHERE version_id IN ? AND status = 'visible' GROUP BY version_id
		) a ON a.version_id = v.id LEFT JOIN (
			SELECT c.version_id, count(*) AS file_count, sum(e.size) AS total_size, sum(e.download_count) AS download_count
			FROM cached_file c JOIN proxy_entry e ON e.repository_id = c.repository_id AND e.id = c.entry_id
			WHERE c.version_id IN ? AND e.fetched_at IS NOT NULL AND e.negative = false GROUP BY c.version_id
		) cf ON cf.version_id = v.id
		WHERE v.id IN ?`, ids, ids, ids).Scan(&rows).Error
	if err != nil {
		return nil, translate(err, "version")
	}
	out := make([]model.VersionSummary, 0, len(rows))
	for _, r := range rows {
		v := versionRow{ID: r.ID, PackageID: r.PackageID, Version: r.Version, Status: r.Status, Metadata: r.Metadata, PublishedBy: r.PublishedBy, PublishedAt: r.PublishedAt}
		out = append(out, model.VersionSummary{Version: v.toEngine(), FileCount: r.FileCount, TotalSize: r.TotalSize, DownloadCount: r.DownloadCount})
	}
	return out, nil
}

func (s *Store) ListVersionFiles(ctx context.Context, versionID int64, limit int) ([]model.Asset, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var rows []assetRow
	err := s.db.WithContext(ctx).Where("version_id = ? AND status = ?", versionID, string(model.AssetVisible)).
		Order(s.driver.byteOrder("path")).Limit(limit).Find(&rows).Error
	if err != nil {
		return nil, translate(err, "file")
	}
	if len(rows) == 0 {
		return s.ListCachedVersionFiles(ctx, versionID, limit)
	}
	out := make([]model.Asset, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.toEngine())
	}
	return out, nil
}

func (s *Store) ComputeRepositoryStats(ctx context.Context, repoID int64, now time.Time) (model.RepositoryStats, error) {
	stats := model.RepositoryStats{RepositoryID: repoID, ComputedAt: now}
	type batch struct {
		Last  *int64
		Count int64
		Bytes int64
	}
	for after := int64(0); ; {
		var b batch
		err := s.withTimeout(ctx, func(c context.Context) error {
			return s.db.WithContext(c).Raw(`SELECT max(t.id) AS last, count(*) AS count, COALESCE(sum(t.size), 0) AS bytes FROM (
				SELECT id, size FROM asset WHERE repository_id = ? AND status = 'visible' AND id > ? ORDER BY id LIMIT ?) t`,
				repoID, after, statsAssetBatch).Scan(&b).Error
		})
		if err != nil {
			return model.RepositoryStats{}, translate(err, "repository statistics")
		}
		if b.Last == nil {
			break
		}
		stats.Files += b.Count
		stats.Bytes += b.Bytes
		after = *b.Last
	}
	for after := int64(0); ; {
		var b batch
		err := s.withTimeout(ctx, func(c context.Context) error {
			return s.db.WithContext(c).Raw(`SELECT max(t.id) AS last, count(*) AS count FROM (
				SELECT p.id FROM package p WHERE p.repository_id = ? AND p.id > ?
				AND EXISTS (SELECT 1 FROM asset a WHERE a.package_id = p.id AND a.status = 'visible') ORDER BY p.id LIMIT ?) t`,
				repoID, after, statsPackageBatch).Scan(&b).Error
		})
		if err != nil {
			return model.RepositoryStats{}, translate(err, "repository statistics")
		}
		if b.Last == nil {
			break
		}
		stats.Packages += b.Count
		after = *b.Last
	}
	stmt := s.driver.pick(
		`INSERT INTO repository_stats (repository_id, package_count, file_count, total_size, computed_at) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (repository_id) DO UPDATE SET package_count = EXCLUDED.package_count, file_count = EXCLUDED.file_count,
			total_size = EXCLUDED.total_size, computed_at = EXCLUDED.computed_at`,
		`INSERT INTO repository_stats (repository_id, package_count, file_count, total_size, computed_at) VALUES (?, ?, ?, ?, ?) AS excluded
			ON DUPLICATE KEY UPDATE package_count = excluded.package_count, file_count = excluded.file_count,
			total_size = excluded.total_size, computed_at = excluded.computed_at`)
	err := s.withTimeout(ctx, func(c context.Context) error {
		return s.db.WithContext(c).Exec(stmt, repoID, stats.Packages, stats.Files, stats.Bytes, now).Error
	})
	if err != nil {
		return model.RepositoryStats{}, translate(err, "repository statistics")
	}
	return stats, nil
}

func (s *Store) ListRepositoryStats(ctx context.Context) (map[int64]model.RepositoryStats, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	type row struct {
		RepositoryID int64
		PackageCount int64
		FileCount    int64
		TotalSize    int64
		ComputedAt   time.Time
	}
	var rows []row
	if err := s.db.WithContext(ctx).Raw(`SELECT repository_id, package_count, file_count, total_size, computed_at FROM repository_stats`).Scan(&rows).Error; err != nil {
		return nil, translate(err, "repository statistics")
	}
	out := make(map[int64]model.RepositoryStats, len(rows))
	for _, r := range rows {
		out[r.RepositoryID] = model.RepositoryStats{RepositoryID: r.RepositoryID, Packages: r.PackageCount, Files: r.FileCount, Bytes: r.TotalSize, ComputedAt: r.ComputedAt}
	}
	return out, nil
}

func (s *Store) withTimeout(ctx context.Context, fn func(context.Context) error) error {
	c, cancel := s.ctx(ctx)
	defer cancel()
	return fn(c)
}
