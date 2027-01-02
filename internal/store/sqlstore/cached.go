package sqlstore

import (
	"context"
	"time"

	"gorm.io/gorm"

	"example.com/packhouse/internal/model"
)

const cachedVisible = `EXISTS (SELECT %s1 FROM cached_file c JOIN proxy_entry e ON e.repository_id = c.repository_id AND e.id = c.entry_id
	WHERE c.%s = %s AND e.fetched_at IS NOT NULL AND e.negative = false)`

func (s *Store) RecordCachedFile(ctx context.Context, f model.CachedFile) (int64, bool, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var versionID int64
	linked := false
	err := s.transaction(ctx, func(tx *gorm.DB) error {
		versionID, linked = 0, false
		var existing []int64
		if err := tx.Table("cached_file").Where("repository_id = ? AND entry_id = ?", f.RepositoryID, f.EntryID).Pluck("version_id", &existing).Error; err != nil {
			return err
		}
		if len(existing) > 0 {
			versionID = existing[0]
			return nil
		}
		var cached []int64
		if err := tx.Table("proxy_entry").Where("repository_id = ? AND id = ? AND fetched_at IS NOT NULL AND negative = ?", f.RepositoryID, f.EntryID, false).
			Pluck("id", &cached).Error; err != nil || len(cached) == 0 {
			return err
		}
		pkgID, verID, err := upsertCoordinates(tx, s.driver, f.RepositoryID, f.Coordinates, f.Actor, f.At)
		if err != nil {
			return err
		}
		if err := tx.Exec(`INSERT INTO cached_file (repository_id, entry_id, package_id, version_id) VALUES (?, ?, ?, ?)`,
			f.RepositoryID, f.EntryID, pkgID, verID).Error; err != nil {
			return err
		}
		versionID, linked = verID, true
		return nil
	})
	return versionID, linked, translate(err, "cached file")
}

type cachedLink struct {
	VersionID int64
	PackageID int64
}

func pruneCached(tx *gorm.DB, links []cachedLink, now time.Time) error {
	if len(links) == 0 {
		return nil
	}
	versionIDs := make([]int64, 0, len(links))
	packageIDs := make([]int64, 0, len(links))
	for _, l := range links {
		versionIDs = append(versionIDs, l.VersionID)
		packageIDs = append(packageIDs, l.PackageID)
	}
	if err := tx.Exec(`DELETE FROM version WHERE id IN ? AND NOT EXISTS (SELECT 1 FROM cached_file c WHERE c.version_id = version.id)
		AND NOT EXISTS (SELECT 1 FROM asset a WHERE a.version_id = version.id)`, versionIDs).Error; err != nil {
		return err
	}
	if err := tx.Exec(`UPDATE package SET revision = revision + 1, updated_at = ? WHERE id IN ?`, now, packageIDs).Error; err != nil {
		return err
	}
	return tx.Exec(`DELETE FROM package WHERE id IN ? AND NOT EXISTS (SELECT 1 FROM version v WHERE v.package_id = package.id)
		AND NOT EXISTS (SELECT 1 FROM asset a WHERE a.package_id = package.id)`, packageIDs).Error
}

func (s *Store) PruneUncachedVersions(ctx context.Context, packageIDs []int64, now time.Time) (int64, error) {
	if len(packageIDs) == 0 {
		return 0, nil
	}
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var removed int64
	err := s.transaction(ctx, func(tx *gorm.DB) error {
		var links []cachedLink
		err := tx.Raw(`SELECT v.id AS version_id, v.package_id FROM version v WHERE v.package_id IN ?
			AND NOT EXISTS (SELECT 1 FROM cached_file c WHERE c.version_id = v.id)
			AND NOT EXISTS (SELECT 1 FROM asset a WHERE a.version_id = v.id)`, packageIDs).Scan(&links).Error
		if err != nil {
			return err
		}
		removed = int64(len(links))
		return pruneCached(tx, links, now)
	})
	return removed, translate(err, "cached file")
}

func (s *Store) ListCachedVersionFiles(ctx context.Context, versionID int64, limit int) ([]model.Asset, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var rows []proxyRow
	err := s.db.WithContext(ctx).Table("proxy_entry e").Select("e.*").
		Joins("JOIN cached_file c ON c.repository_id = e.repository_id AND c.entry_id = e.id").
		Where("c.version_id = ? AND e.fetched_at IS NOT NULL AND e.negative = ?", versionID, false).
		Order(s.driver.byteOrder("e.path")).Limit(limit).Find(&rows).Error
	if err != nil {
		return nil, translate(err, "cached file")
	}
	out := make([]model.Asset, 0, len(rows))
	for _, r := range rows {
		e := r.toEngine()
		out = append(out, model.Asset{
			RepositoryID: e.RepositoryID, ID: e.ID, Path: e.Path, Size: e.Size, ContentType: e.ContentType,
			Checksums: model.Checksums{SHA256: e.SHA256, SHA1: e.SHA1}, Status: model.AssetVisible, PackageID: nil, VersionID: &versionID,
			DownloadCount: e.Downloads, LastDownloadedAt: e.LastDownload, CreatedAt: e.FetchedAt, UpdatedAt: e.FetchedAt,
		})
	}
	return out, nil
}

func (s *Store) InvalidateLatest(ctx context.Context, packageIDs []int64) error {
	if len(packageIDs) == 0 {
		return nil
	}
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	return translate(s.db.WithContext(ctx).Exec(`DELETE FROM package_latest WHERE package_id IN ?`, packageIDs).Error, "package")
}
