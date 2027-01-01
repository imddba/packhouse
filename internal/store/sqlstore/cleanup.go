package sqlstore

import (
	"context"
	"encoding/json"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
)

type cleanupPolicyRow struct {
	ID             int64 `gorm:"primaryKey;autoIncrement"`
	RepositoryID   int64
	Name           string
	Enabled        bool
	Rules          []byte
	CreatedBy      string
	PreviewedAt    *time.Time
	LastRunAt      *time.Time
	LastRunDeleted int64
	LastRunBytes   int64
	CreatedAt      time.Time
	UpdatedAt      time.Time
	Repository     string `gorm:"->;-:migration"`
}

func (cleanupPolicyRow) TableName() string { return "cleanup_policy" }

func (r cleanupPolicyRow) toModel() (model.CleanupPolicy, error) {
	p := model.CleanupPolicy{
		ID: r.ID, RepositoryID: r.RepositoryID, Repository: r.Repository, Name: r.Name, Enabled: r.Enabled, CreatedBy: r.CreatedBy,
		PreviewedAt: r.PreviewedAt, LastRunAt: r.LastRunAt, LastRunDeleted: r.LastRunDeleted, LastRunBytes: r.LastRunBytes,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
	if len(r.Rules) > 0 {
		if err := json.Unmarshal(r.Rules, &p.Rules); err != nil {
			return model.CleanupPolicy{}, apperr.Wrap(apperr.Internal, "decode cleanup rules", err)
		}
	}
	return p, nil
}

const cleanupSelect = `SELECT c.*, r.name AS repository FROM cleanup_policy c JOIN repository r ON r.id = c.repository_id`

func (s *Store) CreateCleanupPolicy(ctx context.Context, p model.CleanupPolicy) (model.CleanupPolicy, error) {
	rules, err := encodeJSON(p.Rules, "cleanup rules")
	if err != nil {
		return model.CleanupPolicy{}, err
	}
	row := cleanupPolicyRow{
		RepositoryID: p.RepositoryID, Name: p.Name, Rules: rules, CreatedBy: p.CreatedBy, CreatedAt: p.CreatedAt, UpdatedAt: p.CreatedAt,
	}
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	if err := s.db.WithContext(ctx).Omit("Repository").Create(&row).Error; err != nil {
		return model.CleanupPolicy{}, translate(err, "cleanup policy")
	}
	return s.GetCleanupPolicy(ctx, row.ID)
}

func (s *Store) GetCleanupPolicy(ctx context.Context, id int64) (model.CleanupPolicy, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var rows []cleanupPolicyRow
	if err := s.db.WithContext(ctx).Raw(cleanupSelect+` WHERE c.id = ?`, id).Scan(&rows).Error; err != nil {
		return model.CleanupPolicy{}, translate(err, "cleanup policy")
	}
	if len(rows) == 0 {
		return model.CleanupPolicy{}, apperr.New(apperr.NotFound, "cleanup policy not found")
	}
	return rows[0].toModel()
}

func (s *Store) ListCleanupPolicies(ctx context.Context, repoID int64) ([]model.CleanupPolicy, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	q := cleanupSelect
	var args []any
	if repoID != 0 {
		q += ` WHERE c.repository_id = ?`
		args = append(args, repoID)
	}
	var rows []cleanupPolicyRow
	if err := s.db.WithContext(ctx).Raw(q+` ORDER BY c.repository_id, c.id`, args...).Scan(&rows).Error; err != nil {
		return nil, translate(err, "cleanup policy")
	}
	out := make([]model.CleanupPolicy, 0, len(rows))
	for _, r := range rows {
		p, err := r.toModel()
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

func (s *Store) policyChanged(ctx context.Context, id int64, rowsAffected int64, err error) (model.CleanupPolicy, error) {
	if err != nil {
		return model.CleanupPolicy{}, translate(err, "cleanup policy")
	}
	if rowsAffected == 0 {
		return model.CleanupPolicy{}, apperr.New(apperr.NotFound, "cleanup policy not found")
	}
	return s.GetCleanupPolicy(ctx, id)
}

func (s *Store) UpdateCleanupPolicy(ctx context.Context, p model.CleanupPolicy, now time.Time) (model.CleanupPolicy, error) {
	rules, err := encodeJSON(p.Rules, "cleanup rules")
	if err != nil {
		return model.CleanupPolicy{}, err
	}
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	res := s.db.WithContext(ctx).Model(&cleanupPolicyRow{}).Where("id = ?", p.ID).Updates(map[string]any{
		"name": p.Name, "rules": rules, "enabled": false, "previewed_at": nil, "updated_at": now,
	})
	return s.policyChanged(ctx, p.ID, res.RowsAffected, res.Error)
}

func (s *Store) SetCleanupPolicyEnabled(ctx context.Context, id int64, enabled bool, now time.Time) (model.CleanupPolicy, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	res := s.db.WithContext(ctx).Model(&cleanupPolicyRow{}).Where("id = ?", id).Updates(map[string]any{"enabled": enabled, "updated_at": now})
	return s.policyChanged(ctx, id, res.RowsAffected, res.Error)
}

func (s *Store) MarkCleanupPreviewed(ctx context.Context, id int64, at time.Time) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	return translate(s.db.WithContext(ctx).Model(&cleanupPolicyRow{}).Where("id = ?", id).Update("previewed_at", at).Error, "cleanup policy")
}

func (s *Store) RecordCleanupRun(ctx context.Context, r model.CleanupRun) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	return translate(s.db.WithContext(ctx).Model(&cleanupPolicyRow{}).Where("id = ?", r.PolicyID).Updates(map[string]any{
		"last_run_at": r.At, "last_run_deleted": r.Deleted, "last_run_bytes": r.Bytes,
	}).Error, "cleanup policy")
}

func (s *Store) DeleteCleanupPolicy(ctx context.Context, id int64) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	res := s.db.WithContext(ctx).Where("id = ?", id).Delete(&cleanupPolicyRow{})
	if res.Error != nil {
		return translate(res.Error, "cleanup policy")
	}
	if res.RowsAffected == 0 {
		return apperr.New(apperr.NotFound, "cleanup policy not found")
	}
	return nil
}
