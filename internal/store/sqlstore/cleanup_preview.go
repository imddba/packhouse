package sqlstore

import (
	"context"
	"encoding/json"
	"time"

	"gorm.io/gorm"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
)

type cleanupPreviewRow struct {
	PolicyID    int64 `gorm:"primaryKey"`
	Generation  int64
	Status      string
	RulesHash   string
	RequestedBy string
	RequestedAt time.Time
	StartedAt   *time.Time
	FinishedAt  *time.Time
	Total       int64
	TotalBytes  int64
	Truncated   bool
	Items       []byte
	Error       string
	UpdatedAt   time.Time
}

func (cleanupPreviewRow) TableName() string { return "cleanup_preview" }

func (r cleanupPreviewRow) toModel() (model.CleanupPreviewRun, error) {
	out := model.CleanupPreviewRun{
		PolicyID: r.PolicyID, Generation: r.Generation, Status: model.CleanupPreviewStatus(r.Status), RulesHash: r.RulesHash,
		RequestedBy: r.RequestedBy, RequestedAt: r.RequestedAt, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt,
		Total: r.Total, Bytes: r.TotalBytes, Truncated: r.Truncated, Error: r.Error, Items: []model.CleanupCandidate{},
	}
	if len(r.Items) > 0 {
		if err := json.Unmarshal(r.Items, &out.Items); err != nil {
			return model.CleanupPreviewRun{}, apperr.Wrap(apperr.Internal, "decode cleanup preview", err)
		}
	}
	return out, nil
}

func (s *Store) RequestCleanupPreview(ctx context.Context, policyID int64, by string, at time.Time) (model.CleanupPreviewRun, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	reset := map[string]any{
		"generation": gorm.Expr("generation + 1"), "status": string(model.PreviewQueued), "requested_by": by, "requested_at": at, "started_at": nil, "finished_at": nil,
		"total": 0, "total_bytes": 0, "truncated": false, "items": nil, "error": "", "updated_at": at,
	}
	for attempt := 0; ; attempt++ {
		res := s.db.WithContext(ctx).Table("cleanup_preview").Where("policy_id = ?", policyID).
			Updates(reset)
		if res.Error != nil {
			return model.CleanupPreviewRun{}, translate(res.Error, "cleanup preview")
		}
		if res.RowsAffected > 0 {
			return s.GetCleanupPreview(ctx, policyID)
		}
		row := cleanupPreviewRow{
			PolicyID: policyID, Generation: 1, Status: string(model.PreviewQueued), RequestedBy: by, RequestedAt: at, UpdatedAt: at,
		}
		err := translate(s.db.WithContext(ctx).Omit("Items").Create(&row).Error, "cleanup preview")
		if err == nil {
			return s.GetCleanupPreview(ctx, policyID)
		}
		if !apperr.Is(err, apperr.Conflict) || attempt > 0 {
			return model.CleanupPreviewRun{}, err
		}
	}
}

func (s *Store) GetCleanupPreview(ctx context.Context, policyID int64) (model.CleanupPreviewRun, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var rows []cleanupPreviewRow
	if err := s.db.WithContext(ctx).Where("policy_id = ?", policyID).Limit(1).Find(&rows).Error; err != nil {
		return model.CleanupPreviewRun{}, translate(err, "cleanup preview")
	}
	if len(rows) == 0 {
		return model.CleanupPreviewRun{}, apperr.New(apperr.NotFound, "the policy has no preview yet")
	}
	return rows[0].toModel()
}

func (s *Store) NextCleanupPreview(ctx context.Context) (model.CleanupPreviewRun, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var rows []cleanupPreviewRow
	err := s.db.WithContext(ctx).Omit("Items").
		Where("status IN ?", []string{string(model.PreviewQueued), string(model.PreviewRunning)}).
		Order("requested_at, policy_id").Limit(1).Find(&rows).Error
	if err != nil {
		return model.CleanupPreviewRun{}, translate(err, "cleanup preview")
	}
	if len(rows) == 0 {
		return model.CleanupPreviewRun{}, apperr.New(apperr.NotFound, "no cleanup preview is waiting")
	}
	return rows[0].toModel()
}

func (s *Store) StartCleanupPreview(ctx context.Context, policyID, generation int64, rulesHash string, at time.Time) (bool, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	res := s.db.WithContext(ctx).Table("cleanup_preview").
		Where("policy_id = ? AND generation = ? AND status IN ?", policyID, generation, []string{string(model.PreviewQueued), string(model.PreviewRunning)}).
		Updates(map[string]any{
			"status": string(model.PreviewRunning), "rules_hash": rulesHash, "started_at": at, "total": 0, "total_bytes": 0, "updated_at": at,
		})
	return res.RowsAffected > 0, translate(res.Error, "cleanup preview")
}

func (s *Store) UpdateCleanupPreviewProgress(ctx context.Context, policyID, generation, total, bytes int64, at time.Time) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	return translate(s.db.WithContext(ctx).Table("cleanup_preview").
		Where("policy_id = ? AND generation = ? AND status = ?", policyID, generation, string(model.PreviewRunning)).
		Updates(map[string]any{"total": total, "total_bytes": bytes, "updated_at": at}).Error, "cleanup preview")
}

func (s *Store) FinishCleanupPreview(ctx context.Context, r model.CleanupPreviewRun, at time.Time) (bool, error) {
	updates := map[string]any{
		"status": string(r.Status), "finished_at": at, "total": r.Total, "total_bytes": r.Bytes, "truncated": r.Truncated,
		"error": truncateRunes(r.Error, 1000), "updated_at": at, "items": nil,
	}
	if r.Status == model.PreviewSucceeded {
		items, err := encodeJSON(r.Items, "cleanup preview")
		if err != nil {
			return false, err
		}
		updates["items"] = items
	}
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	res := s.db.WithContext(ctx).Table("cleanup_preview").
		Where("policy_id = ? AND generation = ? AND status = ?", r.PolicyID, r.Generation, string(model.PreviewRunning)).
		Updates(updates)
	return res.RowsAffected > 0, translate(res.Error, "cleanup preview")
}

func (s *Store) MarkCleanupPreviewedIf(ctx context.Context, id int64, updatedAt, at time.Time) (bool, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	res := s.db.WithContext(ctx).Model(&cleanupPolicyRow{}).Where("id = ? AND updated_at = ?", id, updatedAt).Update("previewed_at", at)
	return res.RowsAffected > 0, translate(res.Error, "cleanup policy")
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
