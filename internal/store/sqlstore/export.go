package sqlstore

import (
	"context"
	"encoding/json"
	"errors"

	"gorm.io/gorm"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
)

func (s *Store) ListSettings(ctx context.Context) (map[string]json.RawMessage, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var rows []settingRow
	if err := s.db.WithContext(ctx).Find(&rows).Error; err != nil {
		return nil, translate(err, "setting")
	}
	out := make(map[string]json.RawMessage, len(rows))
	for _, r := range rows {
		out[r.Key] = json.RawMessage(r.Value)
	}
	return out, nil
}

func (s *Store) ListTokensAfter(ctx context.Context, afterID int64, limit int) ([]model.Token, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var rows []tokenRow
	if err := s.db.WithContext(ctx).Where("id > ?", afterID).Order("id").Limit(limit).Find(&rows).Error; err != nil {
		return nil, translate(err, "token")
	}
	out := make([]model.Token, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.toAuth())
	}
	return out, nil
}

func (s *Store) ExportPackages(ctx context.Context, repoID, afterID int64, limit int) ([]model.ExportPackage, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var pkgs []packageRow
	if err := s.db.WithContext(ctx).Where("repository_id = ? AND id > ?", repoID, afterID).Order("id").Limit(limit).Find(&pkgs).Error; err != nil {
		return nil, translate(err, "package")
	}
	if len(pkgs) == 0 {
		return nil, nil
	}
	ids := make([]int64, 0, len(pkgs))
	for _, p := range pkgs {
		ids = append(ids, p.ID)
	}
	var vers []versionRow
	if err := s.db.WithContext(ctx).Where("package_id IN ?", ids).Order("package_id, id").Find(&vers).Error; err != nil {
		return nil, translate(err, "version")
	}
	byPkg := map[int64][]model.Version{}
	for _, v := range vers {
		byPkg[v.PackageID] = append(byPkg[v.PackageID], v.toEngine())
	}
	out := make([]model.ExportPackage, 0, len(pkgs))
	for _, p := range pkgs {
		out = append(out, model.ExportPackage{ID: p.ID, Name: p.Name, Metadata: json.RawMessage(p.Metadata), Versions: byPkg[p.ID]})
	}
	return out, nil
}

func (s *Store) RestoreVersion(ctx context.Context, r model.VersionRestore) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	meta := []byte(r.Metadata)
	if len(meta) == 0 {
		meta = []byte("{}")
	}
	return s.transaction(ctx, func(tx *gorm.DB) error {
		var existing versionRow
		err := tx.Where("package_id = ? AND version = ?", r.PackageID, r.Version).Take(&existing).Error
		switch {
		case err == nil:
			if err := tx.Model(&versionRow{}).Where("id = ?", existing.ID).Updates(map[string]any{
				"status": string(r.Status), "metadata": meta, "published_by": r.PublishedBy, "published_at": r.PublishedAt.UTC(), "updated_at": r.Now,
			}).Error; err != nil {
				return translate(err, "version")
			}
		case errors.Is(err, gorm.ErrRecordNotFound):
			if r.Status != model.VersionPurged {
				return apperr.New(apperr.NotFound, "version "+r.Version+" has no files to restore")
			}
			if err := tx.Create(&versionRow{
				PackageID: r.PackageID, Version: r.Version, Status: string(r.Status), Metadata: meta, PublishedBy: r.PublishedBy,
				PublishedAt: r.PublishedAt.UTC(), CreatedAt: r.Now, UpdatedAt: r.Now,
			}).Error; err != nil {
				return translate(err, "version")
			}
		default:
			return translate(err, "version")
		}
		return translate(tx.Exec(`UPDATE package SET revision = revision + 1, updated_at = ? WHERE id = ?`, r.Now, r.PackageID).Error, "package")
	})
}

func (s *Store) ListAssetsForScrub(ctx context.Context, after model.AssetCursor, limit int) ([]model.Asset, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var rows []assetRow
	err := s.db.WithContext(ctx).Where("(repository_id > ? OR (repository_id = ? AND id > ?)) AND status = ? AND sha256 <> ''",
		after.RepositoryID, after.RepositoryID, after.ID, string(model.AssetVisible)).
		Order("repository_id, id").Limit(limit).Find(&rows).Error
	if err != nil {
		return nil, translate(err, "file")
	}
	return assetsOf(rows), nil
}
