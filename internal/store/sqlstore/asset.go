package sqlstore

import (
	"context"
	"encoding/json"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
)

type assetRow struct {
	RepositoryID     int64
	ID               int64 `gorm:"primaryKey;autoIncrement"`
	Path             string
	PathHash         []byte
	ParentHash       []byte
	Name             string
	Size             int64
	SHA256           string `gorm:"column:sha256"`
	SHA1             string `gorm:"column:sha1"`
	MD5              string `gorm:"column:md5"`
	SHA512           string `gorm:"column:sha512"`
	ContentType      string
	PackageID        *int64
	VersionID        *int64
	Status           string
	UploadedBy       string
	DeletedAt        *time.Time
	LastDownloadedAt *time.Time
	DownloadCount    int64
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

func (assetRow) TableName() string { return "asset" }

func (r assetRow) toEngine() model.Asset {
	return model.Asset{
		RepositoryID: r.RepositoryID, ID: r.ID, Path: r.Path, Size: r.Size,
		Checksums:   model.Checksums{SHA256: r.SHA256, SHA1: r.SHA1, MD5: r.MD5, SHA512: r.SHA512},
		ContentType: r.ContentType, PackageID: r.PackageID, VersionID: r.VersionID,
		Status: model.AssetStatus(r.Status), UploadedBy: r.UploadedBy, DeletedAt: r.DeletedAt,
		LastDownloadedAt: r.LastDownloadedAt, DownloadCount: r.DownloadCount,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

type packageRow struct {
	ID               int64
	RepositoryID     int64
	Name             string
	NameLower        string
	Namespace        string
	Revision         int64
	Metadata         []byte
	DownloadCount    int64
	LastDownloadedAt *time.Time
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

func (packageRow) TableName() string { return "package" }

func (r packageRow) toEngine() model.Package {
	return model.Package{
		ID: r.ID, RepositoryID: r.RepositoryID, Name: r.Name, Namespace: r.Namespace, Revision: r.Revision,
		Metadata: json.RawMessage(r.Metadata), DownloadCount: r.DownloadCount, LastDownloadedAt: r.LastDownloadedAt,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

type versionRow struct {
	ID          int64
	PackageID   int64
	Version     string
	Status      string
	Metadata    []byte
	PublishedBy string
	PublishedAt time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

func (versionRow) TableName() string { return "version" }

func (r versionRow) toEngine() model.Version {
	return model.Version{ID: r.ID, PackageID: r.PackageID, Version: r.Version, Status: model.VersionStatus(r.Status), Metadata: json.RawMessage(r.Metadata), PublishedBy: r.PublishedBy, PublishedAt: r.PublishedAt}
}

func (s *Store) FindAsset(ctx context.Context, repoID int64, path string) (model.Asset, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var row assetRow
	err := s.db.WithContext(ctx).Where("repository_id = ? AND path_hash = ?", repoID, pathHash(path)).Take(&row).Error
	if err != nil {
		return model.Asset{}, translate(err, "file")
	}
	return row.toEngine(), nil
}

func (s *Store) GetAsset(ctx context.Context, repoID, id int64) (model.Asset, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var row assetRow
	if err := s.db.WithContext(ctx).Where("repository_id = ? AND id = ?", repoID, id).Take(&row).Error; err != nil {
		return model.Asset{}, translate(err, "file")
	}
	return row.toEngine(), nil
}

func (s *Store) InsertPendingAsset(ctx context.Context, a model.Asset) (model.Asset, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	row := assetRow{
		RepositoryID: a.RepositoryID, Path: a.Path, PathHash: pathHash(a.Path), ParentHash: pathHash(parentOf(a.Path)),
		Name: baseOf(a.Path), Status: string(model.AssetPending), ContentType: a.ContentType, UploadedBy: a.UploadedBy,
		CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt,
	}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return model.Asset{}, translate(err, "file")
	}
	return row.toEngine(), nil
}

func (s *Store) CommitAsset(ctx context.Context, c model.CommitAsset) (model.Asset, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	a := c.Asset
	err := s.transaction(ctx, func(tx *gorm.DB) error {
		if c.Coordinates != nil {
			pkgID, verID, err := upsertCoordinates(tx, s.driver, a.RepositoryID, *c.Coordinates, a.UploadedBy, c.Now)
			if err != nil {
				return err
			}
			if err := reusePurgedVersion(tx, verID, c.ReusePurged, c.Now); err != nil {
				return err
			}
			a.PackageID, a.VersionID = &pkgID, &verID
		}
		res := tx.Model(&assetRow{}).Where("repository_id = ? AND id = ?", a.RepositoryID, a.ID).Updates(map[string]any{
			"status": string(model.AssetVisible), "size": a.Size,
			"sha256": a.Checksums.SHA256, "sha1": a.Checksums.SHA1, "md5": a.Checksums.MD5, "sha512": a.Checksums.SHA512,
			"content_type": a.ContentType, "uploaded_by": a.UploadedBy,
			"package_id": a.PackageID, "version_id": a.VersionID, "deleted_at": nil, "updated_at": c.Now,
		})
		if res.Error != nil {
			return translate(res.Error, "file")
		}
		if res.RowsAffected == 0 {
			return apperr.New(apperr.Conflict, "upload was abandoned before it could be committed")
		}
		return insertDirectories(tx, s.driver, a.RepositoryID, c.Directories, c.Now)
	})
	if err != nil {
		return model.Asset{}, err
	}
	return s.GetAsset(ctx, a.RepositoryID, a.ID)
}

func upsertCoordinates(tx *gorm.DB, d Driver, repoID int64, co model.Coordinates, actor string, now time.Time) (int64, int64, error) {
	pkgID, err := d.upsertReturningID(tx,
		`INSERT INTO package (repository_id, name, name_lower, namespace, revision, created_at, updated_at)
		VALUES (?, ?, lower(?), ?, 1, ?, ?)
		ON CONFLICT (repository_id, name) DO UPDATE SET revision = package.revision + 1, updated_at = EXCLUDED.updated_at
		RETURNING id`,
		`INSERT INTO package (repository_id, name, name_lower, namespace, revision, created_at, updated_at)
		VALUES (?, ?, lower(?), ?, 1, ?, ?) AS excluded
		ON DUPLICATE KEY UPDATE id = LAST_INSERT_ID(package.id), revision = package.revision + 1, updated_at = excluded.updated_at`,
		repoID, co.Package, co.Package, co.Namespace, now, now)
	if err != nil {
		return 0, 0, translate(err, "package")
	}
	meta := []byte(co.Metadata)
	if len(meta) == 0 {
		meta = []byte("{}")
	}
	verID, err := d.upsertReturningID(tx,
		`INSERT INTO version (package_id, version, status, metadata, published_by, published_at, created_at, updated_at)
		VALUES (?, ?, 'normal', ?, ?, ?, ?, ?)
		ON CONFLICT (package_id, version) DO UPDATE SET updated_at = EXCLUDED.updated_at
		RETURNING id`,
		`INSERT INTO version (package_id, version, status, metadata, published_by, published_at, created_at, updated_at)
		VALUES (?, ?, 'normal', ?, ?, ?, ?, ?) AS excluded
		ON DUPLICATE KEY UPDATE id = LAST_INSERT_ID(version.id), updated_at = excluded.updated_at`,
		pkgID, co.Version, meta, actor, now, now, now)
	if err != nil {
		return 0, 0, translate(err, "version")
	}
	return pkgID, verID, nil
}

func (s *Store) UpdateVersion(ctx context.Context, u model.VersionUpdate) (model.Version, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var out model.Version
	err := s.transaction(ctx, func(tx *gorm.DB) error {
		var row versionRow
		if err := tx.Where("id = ?", u.ID).Take(&row).Error; err != nil {
			return translate(err, "version")
		}
		if row.Status == string(model.VersionPurged) {
			return apperr.New(apperr.Conflict, "version "+row.Version+" was purged")
		}
		changes := map[string]any{"updated_at": u.Now}
		if u.Status != "" {
			if u.Status == model.VersionPurged {
				return apperr.New(apperr.Invalid, "versions are purged through the purge operation")
			}
			changes["status"], row.Status = string(u.Status), string(u.Status)
		}
		if u.Metadata != nil {
			changes["metadata"], row.Metadata = []byte(u.Metadata), []byte(u.Metadata)
		}
		if u.PublishedAt != nil {
			changes["published_at"], row.PublishedAt = u.PublishedAt.UTC(), u.PublishedAt.UTC()
		}
		if err := tx.Model(&versionRow{}).Where("id = ?", u.ID).Updates(changes).Error; err != nil {
			return translate(err, "version")
		}
		if err := tx.Exec(`UPDATE package SET revision = revision + 1, updated_at = ? WHERE id = ?`, u.Now, row.PackageID).Error; err != nil {
			return translate(err, "package")
		}
		out = row.toEngine()
		return nil
	})
	return out, err
}

func (s *Store) UpdatePackageMetadata(ctx context.Context, packageID, revision int64, metadata []byte, now time.Time) (model.Package, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	if len(metadata) == 0 {
		metadata = []byte("{}")
	}
	res := s.db.WithContext(ctx).Exec(`UPDATE package SET metadata = ?, revision = revision + 1, updated_at = ? WHERE id = ? AND revision = ?`,
		metadata, now, packageID, revision)
	if res.Error != nil {
		return model.Package{}, translate(res.Error, "package")
	}
	if res.RowsAffected == 0 {
		if _, err := s.GetPackage(ctx, packageID); err != nil {
			return model.Package{}, err
		}
		return model.Package{}, apperr.New(apperr.Conflict, "the package changed concurrently; retry")
	}
	return s.GetPackage(ctx, packageID)
}

func reusePurgedVersion(tx *gorm.DB, versionID int64, allowed bool, now time.Time) error {
	var status string
	if err := tx.Raw(`SELECT status FROM version WHERE id = ?`, versionID).Scan(&status).Error; err != nil {
		return translate(err, "version")
	}
	if status != string(model.VersionPurged) {
		return nil
	}
	if !allowed {
		return apperr.New(apperr.Conflict, "this version was purged and its version number cannot be published again; publish a new version")
	}
	err := tx.Exec(`UPDATE version SET status = ?, published_at = ?, updated_at = ? WHERE id = ?`, string(model.VersionNormal), now, now, versionID).Error
	return translate(err, "version")
}

func insertDirectories(tx *gorm.DB, driver Driver, repoID int64, dirs []string, now time.Time) error {
	stmt := `INSERT INTO directory (repository_id, path_hash, parent_hash, path, name, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?) ` + driver.pick(`ON CONFLICT (repository_id, path_hash) DO NOTHING`, `ON DUPLICATE KEY UPDATE path_hash = path_hash`)
	for _, d := range dirs {
		err := tx.Exec(stmt, repoID, pathHash(d), pathHash(parentOf(d)), d, baseOf(d), now, now).Error
		if err != nil {
			return translate(err, "directory")
		}
	}
	return nil
}

func (s *Store) RemoveAssetRow(ctx context.Context, repoID, id int64) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	return translate(s.db.WithContext(ctx).Where("repository_id = ? AND id = ?", repoID, id).Delete(&assetRow{}).Error, "file")
}

func (s *Store) setAssetStatus(ctx context.Context, repoID, id int64, from, to model.AssetStatus, deletedAt *time.Time, deletedBy string, now time.Time) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	return s.transaction(ctx, func(tx *gorm.DB) error {
		var row assetRow
		if err := tx.Where("repository_id = ? AND id = ? AND status = ?", repoID, id, string(from)).Take(&row).Error; err != nil {
			return translate(err, "file")
		}
		if err := tx.Model(&assetRow{}).Where("repository_id = ? AND id = ?", repoID, id).
			Updates(map[string]any{"status": string(to), "deleted_at": deletedAt, "updated_at": now}).Error; err != nil {
			return translate(err, "file")
		}
		if err := recordDeletion(tx, repoID, id, deletedBy); err != nil {
			return err
		}
		if row.PackageID != nil {
			if err := tx.Exec(`UPDATE package SET revision = revision + 1, updated_at = ? WHERE id = ?`, now, *row.PackageID).Error; err != nil {
				return translate(err, "package")
			}
		}
		return nil
	})
}

type assetDeletionRow struct {
	RepositoryID int64 `gorm:"primaryKey"`
	AssetID      int64 `gorm:"primaryKey"`
	DeletedBy    string
}

func (assetDeletionRow) TableName() string { return "asset_deletion" }

func recordDeletion(tx *gorm.DB, repoID, id int64, by string) error {
	if by == "" {
		return translate(tx.Where("repository_id = ? AND asset_id = ?", repoID, id).Delete(&assetDeletionRow{}).Error, "file")
	}
	return translate(tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "repository_id"}, {Name: "asset_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"deleted_by"}),
	}).Create(&assetDeletionRow{RepositoryID: repoID, AssetID: id, DeletedBy: by}).Error, "file")
}

func (s *Store) MarkAssetDeleted(ctx context.Context, repoID, id int64, at time.Time, by string) error {
	return s.setAssetStatus(ctx, repoID, id, model.AssetVisible, model.AssetDeleted, &at, by, at)
}

func (s *Store) RestoreAsset(ctx context.Context, repoID, id int64, at time.Time) error {
	return s.setAssetStatus(ctx, repoID, id, model.AssetDeleted, model.AssetVisible, nil, "", at)
}

func (s *Store) MarkAssetPurging(ctx context.Context, repoID, id int64, at time.Time) (model.Asset, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var out model.Asset
	err := s.transaction(ctx, func(tx *gorm.DB) error {
		var row assetRow
		if err := tx.Where("repository_id = ? AND id = ?", repoID, id).Take(&row).Error; err != nil {
			return translate(err, "file")
		}
		if row.Status == string(model.AssetPending) {
			return apperr.New(apperr.Conflict, "an upload to this path is still in progress")
		}
		if err := markPurging(tx, []assetRow{row}, at); err != nil {
			return err
		}
		row.Status = string(model.AssetPurging)
		out = row.toEngine()
		return nil
	})
	return out, err
}

func (s *Store) MarkVersionPurged(ctx context.Context, versionID int64, at time.Time) ([]model.Asset, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var out []model.Asset
	err := s.transaction(ctx, func(tx *gorm.DB) error {
		var ver versionRow
		if err := tx.Where("id = ?", versionID).Take(&ver).Error; err != nil {
			return translate(err, "version")
		}
		if err := tx.Model(&versionRow{}).Where("id = ?", versionID).
			Updates(map[string]any{"status": string(model.VersionPurged), "updated_at": at}).Error; err != nil {
			return translate(err, "version")
		}
		var rows []assetRow
		if err := tx.Where("version_id = ? AND status <> ?", versionID, string(model.AssetPending)).Order("path").Find(&rows).Error; err != nil {
			return translate(err, "file")
		}
		if err := markPurging(tx, rows, at); err != nil {
			return err
		}
		if err := tx.Exec(`UPDATE package SET revision = revision + 1, updated_at = ? WHERE id = ?`, at, ver.PackageID).Error; err != nil {
			return translate(err, "package")
		}
		out = make([]model.Asset, 0, len(rows))
		for _, r := range rows {
			r.Status = string(model.AssetPurging)
			out = append(out, r.toEngine())
		}
		return nil
	})
	return out, err
}

func markPurging(tx *gorm.DB, rows []assetRow, at time.Time) error {
	packages := map[int64]bool{}
	for _, row := range rows {
		deletedAt := at
		if row.DeletedAt != nil {
			deletedAt = *row.DeletedAt
		}
		if err := tx.Model(&assetRow{}).Where("repository_id = ? AND id = ?", row.RepositoryID, row.ID).
			Updates(map[string]any{"status": string(model.AssetPurging), "deleted_at": deletedAt, "updated_at": at}).Error; err != nil {
			return translate(err, "file")
		}
		if row.PackageID != nil && row.Status != string(model.AssetPurging) {
			packages[*row.PackageID] = true
		}
	}
	for id := range packages {
		if err := tx.Exec(`UPDATE package SET revision = revision + 1, updated_at = ? WHERE id = ?`, at, id).Error; err != nil {
			return translate(err, "package")
		}
	}
	return nil
}

func (s *Store) RemovePurgedAsset(ctx context.Context, repoID, id int64) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	err := s.db.WithContext(ctx).Where("repository_id = ? AND id = ? AND status = ?", repoID, id, string(model.AssetPurging)).Delete(&assetRow{}).Error
	return translate(err, "file")
}

func (s *Store) FindVersion(ctx context.Context, packageID int64, version string) (model.Version, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var row versionRow
	if err := s.db.WithContext(ctx).Where("package_id = ? AND version = ?", packageID, version).Take(&row).Error; err != nil {
		return model.Version{}, translate(err, "version")
	}
	return row.toEngine(), nil
}

func (s *Store) GetVersion(ctx context.Context, id int64) (model.Version, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var row versionRow
	if err := s.db.WithContext(ctx).Where("id = ?", id).Take(&row).Error; err != nil {
		return model.Version{}, translate(err, "version")
	}
	return row.toEngine(), nil
}

func (s *Store) RecordDownloads(ctx context.Context, counts []model.DownloadCount) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	return s.transaction(ctx, func(tx *gorm.DB) error {
		for _, c := range counts {
			err := tx.Exec(`UPDATE asset SET download_count = download_count + ?,
				last_downloaded_at = CASE WHEN last_downloaded_at IS NULL OR last_downloaded_at < ? THEN ? ELSE last_downloaded_at END
				WHERE repository_id = ? AND id = ?`, c.Count, c.At.Add(-24*time.Hour), c.At, c.RepositoryID, c.AssetID).Error
			if err != nil {
				return translate(err, "download counts")
			}
			err = tx.Exec(`UPDATE package SET download_count = download_count + ?,
				last_downloaded_at = CASE WHEN last_downloaded_at IS NULL OR last_downloaded_at < ? THEN ? ELSE last_downloaded_at END
				WHERE id = (SELECT package_id FROM asset WHERE repository_id = ? AND id = ?)`, c.Count, c.At.Add(-24*time.Hour), c.At, c.RepositoryID, c.AssetID).Error
			if err != nil {
				return translate(err, "download counts")
			}
		}
		return nil
	})
}

func (s *Store) FindPackage(ctx context.Context, repoID int64, name string) (model.Package, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var row packageRow
	if err := s.db.WithContext(ctx).Where("repository_id = ? AND name = ?", repoID, name).Take(&row).Error; err != nil {
		return model.Package{}, translate(err, "package")
	}
	return row.toEngine(), nil
}

func (s *Store) GetPackage(ctx context.Context, id int64) (model.Package, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var row packageRow
	if err := s.db.WithContext(ctx).Where("id = ?", id).Take(&row).Error; err != nil {
		return model.Package{}, translate(err, "package")
	}
	return row.toEngine(), nil
}

func (s *Store) ListVersions(ctx context.Context, packageID int64) ([]model.Version, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var rows []versionRow
	err := s.db.WithContext(ctx).Raw(`SELECT v.* FROM version v
		WHERE v.package_id = ? AND v.status <> 'purged'
		AND EXISTS (SELECT 1 FROM asset a WHERE a.version_id = v.id AND a.status = 'visible')
		ORDER BY v.id`, packageID).Scan(&rows).Error
	if err != nil {
		return nil, translate(err, "version")
	}
	out := make([]model.Version, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.toEngine())
	}
	return out, nil
}

func (s *Store) ListVersionAssets(ctx context.Context, versionID int64) ([]model.Asset, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var rows []assetRow
	if err := s.db.WithContext(ctx).Where("version_id = ? AND status = ?", versionID, string(model.AssetVisible)).Order("path").Find(&rows).Error; err != nil {
		return nil, translate(err, "file")
	}
	out := make([]model.Asset, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.toEngine())
	}
	return out, nil
}

func (s *Store) ListAssetsUnder(ctx context.Context, repoID int64, dirPath string, limit int) ([]model.Asset, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var rows []assetRow
	err := s.db.WithContext(ctx).Where("repository_id = ? AND parent_hash = ? AND status = ?", repoID, pathHash(dirPath), string(model.AssetVisible)).
		Order("name").Limit(limit).Find(&rows).Error
	if err != nil {
		return nil, translate(err, "file")
	}
	out := make([]model.Asset, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.toEngine())
	}
	return out, nil
}

func (s *Store) ListDirectory(ctx context.Context, repoID int64, dirPath, cursor string, limit int) (model.Page[model.DirEntry], error) {
	after, err := decodeCursor(cursor)
	if err != nil {
		return model.Page[model.DirEntry]{}, err
	}
	limit = clampLimit(limit, 100, 1000)
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	parent := pathHash(dirPath)
	type dirRow struct {
		Name string
		Path string
	}
	var dirs []dirRow
	if err := s.db.WithContext(ctx).Raw(`SELECT name, path FROM directory WHERE repository_id = ? AND parent_hash = ? AND `+s.driver.byteOrder("name")+` > ? ORDER BY `+s.driver.byteOrder("name")+` LIMIT ?`,
		repoID, parent, after, limit+1).Scan(&dirs).Error; err != nil {
		return model.Page[model.DirEntry]{}, translate(err, "directory")
	}
	var files []assetRow
	if err := s.db.WithContext(ctx).Where(`repository_id = ? AND parent_hash = ? AND status = ? AND `+s.driver.byteOrder("name")+` > ?`, repoID, parent, string(model.AssetVisible), after).
		Order(s.driver.byteOrder("name")).Limit(limit + 1).Find(&files).Error; err != nil {
		return model.Page[model.DirEntry]{}, translate(err, "file")
	}
	entries := make([]model.DirEntry, 0, len(dirs)+len(files))
	i, j := 0, 0
	for len(entries) < limit+1 && (i < len(dirs) || j < len(files)) {
		if j >= len(files) || (i < len(dirs) && dirs[i].Name <= files[j].Name) {
			entries = append(entries, model.DirEntry{Name: dirs[i].Name, Path: dirs[i].Path, IsDir: true})
			i++
			continue
		}
		a := files[j].toEngine()
		entries = append(entries, model.DirEntry{Name: files[j].Name, Path: files[j].Path, Asset: &a})
		j++
	}
	page := model.Page[model.DirEntry]{Items: entries}
	if len(entries) > limit {
		page.Items = entries[:limit]
		page.NextCursor = encodeCursor(entries[limit-1].Name)
	}
	return page, nil
}
