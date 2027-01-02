package sqlstore

import (
	"context"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
)

func assetsOf(rows []assetRow) []model.Asset {
	out := make([]model.Asset, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.toEngine())
	}
	return out
}

func (s *Store) ClaimExpiredAssets(ctx context.Context, deletedBefore, staleBefore time.Time, limit int, now time.Time) ([]model.Asset, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var out []assetRow
	err := s.transaction(ctx, func(tx *gorm.DB) error {
		out = nil
		var stuck []assetRow
		if err := tx.Where("status = ? AND (deleted_at < ? OR updated_at < ?)", string(model.AssetPurging), deletedBefore, staleBefore).
			Order("deleted_at").Limit(limit).Find(&stuck).Error; err != nil {
			return translate(err, "file")
		}
		out = append(out, stuck...)
		if len(out) >= limit {
			return nil
		}
		var expired []assetRow
		if err := tx.Where("status = ? AND deleted_at < ?", string(model.AssetDeleted), deletedBefore).
			Order("deleted_at").Limit(limit - len(out)).Find(&expired).Error; err != nil {
			return translate(err, "file")
		}
		for _, r := range expired {
			res := tx.Model(&assetRow{}).Where("repository_id = ? AND id = ? AND status = ?", r.RepositoryID, r.ID, string(model.AssetDeleted)).
				Updates(map[string]any{"status": string(model.AssetPurging), "updated_at": now})
			if res.Error != nil {
				return translate(res.Error, "file")
			}
			if res.RowsAffected == 1 {
				r.Status = string(model.AssetPurging)
				out = append(out, r)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return assetsOf(out), nil
}

func (s *Store) CountExpiredAssets(ctx context.Context, deletedBefore time.Time) (int64, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var n int64
	err := s.db.WithContext(ctx).Model(&assetRow{}).Where("status = ? AND deleted_at < ?", string(model.AssetDeleted), deletedBefore).Count(&n).Error
	return n, translate(err, "file")
}

func (s *Store) PruneEmptyVersions(ctx context.Context, versionIDs []int64, now time.Time) (int64, error) {
	if len(versionIDs) == 0 {
		return 0, nil
	}
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var removed int64
	err := s.transaction(ctx, func(tx *gorm.DB) error {
		removed = 0
		var packageIDs []int64
		if err := tx.Model(&versionRow{}).Where("id IN ?", versionIDs).Distinct().Pluck("package_id", &packageIDs).Error; err != nil {
			return translate(err, "version")
		}
		res := tx.Exec(`DELETE FROM version WHERE id IN ? AND status <> ? AND NOT EXISTS (SELECT 1 FROM asset a WHERE a.version_id = version.id)`,
			versionIDs, string(model.VersionPurged))
		if res.Error != nil {
			return translate(res.Error, "version")
		}
		removed = res.RowsAffected
		if len(packageIDs) == 0 {
			return nil
		}
		if err := tx.Exec(`UPDATE package SET revision = revision + 1, updated_at = ? WHERE id IN ?`, now, packageIDs).Error; err != nil {
			return translate(err, "package")
		}
		err := tx.Exec(`DELETE FROM package WHERE id IN ? AND NOT EXISTS (SELECT 1 FROM version v WHERE v.package_id = package.id)
			AND NOT EXISTS (SELECT 1 FROM asset a WHERE a.package_id = package.id)`, packageIDs).Error
		return translate(err, "package")
	})
	return removed, err
}

func (s *Store) ListStalePending(ctx context.Context, before time.Time, limit int) ([]model.Asset, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var rows []assetRow
	if err := s.db.WithContext(ctx).Where("status = ? AND created_at < ?", string(model.AssetPending), before).
		Order("created_at").Limit(limit).Find(&rows).Error; err != nil {
		return nil, translate(err, "file")
	}
	return assetsOf(rows), nil
}

func (s *Store) RemovePendingAsset(ctx context.Context, repoID, id int64, before time.Time) (bool, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	res := s.db.WithContext(ctx).Where("repository_id = ? AND id = ? AND status = ? AND created_at < ?", repoID, id, string(model.AssetPending), before).Delete(&assetRow{})
	return res.RowsAffected == 1, translate(res.Error, "file")
}

func (s *Store) ListPackagesAfter(ctx context.Context, repoID, afterID int64, limit int) ([]model.Package, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var rows []packageRow
	if err := s.db.WithContext(ctx).Where("repository_id = ? AND id > ?", repoID, afterID).Order("id").Limit(limit).Find(&rows).Error; err != nil {
		return nil, translate(err, "package")
	}
	out := make([]model.Package, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.toEngine())
	}
	return out, nil
}

func (s *Store) ListVersionStats(ctx context.Context, packageIDs []int64) ([]model.VersionStat, error) {
	if len(packageIDs) == 0 {
		return nil, nil
	}
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	type statRow struct {
		VersionID      int64
		PackageID      int64
		Package        string
		Version        string
		Status         string
		PublishedAt    time.Time
		LastDownloaded *time.Time
		Assets         int
		Size           int64
	}
	var rows []statRow
	err := s.db.WithContext(ctx).Raw(`SELECT v.id AS version_id, v.package_id, p.name AS package, v.version, v.status, v.published_at,
			MAX(a.last_downloaded_at) AS last_downloaded, COUNT(a.id) AS assets, COALESCE(SUM(a.size), 0) AS size
		FROM version v JOIN package p ON p.id = v.package_id JOIN asset a ON a.version_id = v.id AND a.status = ?
		WHERE v.package_id IN ? GROUP BY v.id, v.package_id, p.name, v.version, v.status, v.published_at ORDER BY v.package_id, v.published_at DESC, v.id DESC`,
		string(model.AssetVisible), packageIDs).Scan(&rows).Error
	if err != nil {
		return nil, translate(err, "version")
	}
	out := make([]model.VersionStat, 0, len(rows))
	for _, r := range rows {
		out = append(out, model.VersionStat{
			VersionID: r.VersionID, PackageID: r.PackageID, Package: r.Package, Version: r.Version, Status: model.VersionStatus(r.Status),
			PublishedAt: r.PublishedAt, LastDownloaded: r.LastDownloaded, Assets: r.Assets, Size: r.Size,
		})
	}
	return out, nil
}

func (s *Store) MarkVersionAssetsDeleted(ctx context.Context, versionID int64, at time.Time, by string) ([]model.Asset, error) {
	return s.moveVersionAssets(ctx, versionID, model.AssetVisible, map[string]any{"status": string(model.AssetDeleted), "deleted_at": at, "updated_at": at}, by, at)
}

func (s *Store) RestoreVersionAssets(ctx context.Context, versionID int64, at time.Time) ([]model.Asset, error) {
	return s.moveVersionAssets(ctx, versionID, model.AssetDeleted, map[string]any{"status": string(model.AssetVisible), "deleted_at": nil, "updated_at": at}, "", at)
}

func (s *Store) moveVersionAssets(ctx context.Context, versionID int64, from model.AssetStatus, changes map[string]any, deletedBy string, at time.Time) ([]model.Asset, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var out []assetRow
	err := s.transaction(ctx, func(tx *gorm.DB) error {
		out = nil
		var rows []assetRow
		if err := tx.Where("version_id = ? AND status = ?", versionID, string(from)).Order("path").Find(&rows).Error; err != nil {
			return translate(err, "file")
		}
		packages := map[int64]bool{}
		for _, r := range rows {
			res := tx.Model(&assetRow{}).Where("repository_id = ? AND id = ? AND status = ?", r.RepositoryID, r.ID, string(from)).Updates(changes)
			if res.Error != nil {
				return translate(res.Error, "file")
			}
			if res.RowsAffected == 1 {
				if err := recordDeletion(tx, r.RepositoryID, r.ID, deletedBy); err != nil {
					return err
				}
				r.Status = changes["status"].(string)
				out = append(out, r)
				if r.PackageID != nil {
					packages[*r.PackageID] = true
				}
			}
		}
		for id := range packages {
			if err := tx.Exec(`UPDATE package SET revision = revision + 1, updated_at = ? WHERE id = ?`, at, id).Error; err != nil {
				return translate(err, "package")
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return assetsOf(out), nil
}

func (s *Store) ListRecycleBin(ctx context.Context, q model.RecycleBinQuery) (model.Page[model.RecycleBinEntry], error) {
	limit := clampLimit(q.Limit, 50, 200)
	var page model.Page[model.RecycleBinEntry]
	if q.Repositories != nil && len(q.Repositories) == 0 {
		return page, nil
	}
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	type row struct {
		RepositoryID int64
		ID           int64
		Path         string
		Size         int64
		PackageID    *int64
		VersionID    *int64
		DeletedBy    string
		DeletedAt    *time.Time
		Package      *string
		Version      *string
	}
	query := s.db.WithContext(ctx).Table("asset a").
		Select("a.repository_id, a.id, a.path, a.size, a.package_id, a.version_id, COALESCE(ad.deleted_by, '') AS deleted_by, a.deleted_at, p.name AS package, v.version AS version").
		Joins("LEFT JOIN asset_deletion ad ON ad.repository_id = a.repository_id AND ad.asset_id = a.id").
		Joins("LEFT JOIN package p ON p.id = a.package_id").
		Joins("LEFT JOIN version v ON v.id = a.version_id").
		Where("a.status = ?", string(model.AssetDeleted))
	if q.Repositories != nil {
		query = query.Where("a.repository_id IN ?", q.Repositories)
	}
	if q.PackageID != 0 {
		query = query.Where("a.package_id = ?", q.PackageID)
	}
	if text := strings.ToLower(strings.TrimSpace(q.Package)); text != "" {
		query = query.Where("p.name_lower LIKE ?"+likeEscape, likeContains(text))
	}
	if q.Cursor != "" {
		at, id, err := parseRecycleCursor(q.Cursor)
		if err != nil {
			return page, err
		}
		query = query.Where("a.deleted_at < ? OR (a.deleted_at = ? AND a.id < ?)", at, at, id)
	}
	var rows []row
	if err := query.Order("a.deleted_at DESC, a.id DESC").Limit(limit + 1).Scan(&rows).Error; err != nil {
		return page, translate(err, "file")
	}
	if len(rows) > limit {
		last := rows[limit-1]
		page.NextCursor = encodeCursor(strconv.FormatInt(last.DeletedAt.UnixMicro(), 10) + "|" + strconv.FormatInt(last.ID, 10))
		rows = rows[:limit]
	}
	for _, r := range rows {
		page.Items = append(page.Items, model.RecycleBinEntry{
			Asset: model.Asset{
				RepositoryID: r.RepositoryID, ID: r.ID, Path: r.Path, Size: r.Size, PackageID: r.PackageID, VersionID: r.VersionID,
				Status: model.AssetDeleted, DeletedBy: r.DeletedBy, DeletedAt: r.DeletedAt,
			},
			Package: deref(r.Package), Version: deref(r.Version),
		})
	}
	return page, nil
}

func parseRecycleCursor(raw string) (time.Time, int64, error) {
	invalid := apperr.New(apperr.Invalid, "invalid cursor")
	s, err := decodeCursor(raw)
	if err != nil {
		return time.Time{}, 0, err
	}
	at, id, ok := strings.Cut(s, "|")
	micros, err1 := strconv.ParseInt(at, 10, 64)
	n, err2 := strconv.ParseInt(id, 10, 64)
	if !ok || err1 != nil || err2 != nil {
		return time.Time{}, 0, invalid
	}
	return time.UnixMicro(micros).UTC(), n, nil
}

func (s *Store) ExistingAssetPaths(ctx context.Context, repoID int64, paths []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(paths) == 0 {
		return out, nil
	}
	hashes := make([][]byte, 0, len(paths))
	for _, p := range paths {
		hashes = append(hashes, pathHash(p))
	}
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var found []string
	if err := s.db.WithContext(ctx).Model(&assetRow{}).Where("repository_id = ? AND path_hash IN ?", repoID, hashes).Pluck("path", &found).Error; err != nil {
		return nil, translate(err, "file")
	}
	for _, p := range found {
		out[p] = true
	}
	return out, nil
}
