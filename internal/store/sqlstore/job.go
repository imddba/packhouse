package sqlstore

import (
	"context"
	"encoding/json"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
)

type jobLeaseRow struct {
	Name           string `gorm:"primaryKey"`
	Owner          string
	LeaseUntil     *time.Time
	RequestedAt    *time.Time
	LastStartedAt  *time.Time
	LastFinishedAt *time.Time
	LastResult     string
	LastError      string
	LastItems      int64
	LastDurationMS int64 `gorm:"column:last_duration_ms"`
	LastSummary    []byte
	LastReport     string
	State          string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

func (jobLeaseRow) TableName() string { return "job_lease" }

func (r jobLeaseRow) toModel() model.JobLease {
	l := model.JobLease{
		Name: r.Name, Owner: r.Owner, LeaseUntil: r.LeaseUntil, RequestedAt: r.RequestedAt, LastStartedAt: r.LastStartedAt,
		LastFinishedAt: r.LastFinishedAt, LastResult: model.JobResult(r.LastResult), LastError: r.LastError, LastItems: r.LastItems,
		LastDurationMS: r.LastDurationMS, LastReport: r.LastReport, State: r.State, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
	if len(r.LastSummary) > 0 {
		_ = json.Unmarshal(r.LastSummary, &l.LastSummary)
	}
	return l
}

func (s *Store) EnsureJobLeases(ctx context.Context, names []string, now time.Time) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	stmt := `INSERT INTO job_lease (name, state, created_at, updated_at) VALUES (?, '', ?, ?) ` +
		s.driver.pick(`ON CONFLICT (name) DO NOTHING`, `ON DUPLICATE KEY UPDATE name = name`)
	for _, n := range names {
		if err := s.db.WithContext(ctx).Exec(stmt, n, now, now).Error; err != nil {
			return translate(err, "job")
		}
	}
	return nil
}

func (s *Store) ListJobLeases(ctx context.Context) ([]model.JobLease, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var rows []jobLeaseRow
	if err := s.db.WithContext(ctx).Order("name").Find(&rows).Error; err != nil {
		return nil, translate(err, "job")
	}
	out := make([]model.JobLease, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.toModel())
	}
	return out, nil
}

func (s *Store) GetJobLease(ctx context.Context, name string) (model.JobLease, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var row jobLeaseRow
	if err := s.db.WithContext(ctx).Where("name = ?", name).Take(&row).Error; err != nil {
		return model.JobLease{}, translate(err, "job")
	}
	return row.toModel(), nil
}

func (s *Store) AcquireJobLease(ctx context.Context, a model.JobAcquire) (model.JobLease, bool, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	due := ` AND (COALESCE(last_started_at, created_at) < ? OR requested_at IS NOT NULL OR last_result = 'stopped'
		OR (last_started_at IS NOT NULL AND (last_finished_at IS NULL OR last_finished_at < last_started_at))`
	if a.Eager {
		due += ` OR last_started_at IS NULL`
	}
	due += `)`
	args := []any{a.Owner, a.Until, a.Now, a.Now, a.Name, a.Now}
	if a.Force {
		due = ""
	} else {
		args = append(args, a.DueBefore)
	}
	res := s.db.WithContext(ctx).Exec(`UPDATE job_lease SET owner = ?, lease_until = ?, last_started_at = ?, requested_at = NULL, updated_at = ?
		WHERE name = ? AND (lease_until IS NULL OR lease_until < ?)`+due, args...)
	if res.Error != nil {
		return model.JobLease{}, false, translate(res.Error, "job")
	}
	if res.RowsAffected == 0 {
		return model.JobLease{}, false, nil
	}
	var row jobLeaseRow
	if err := s.db.WithContext(ctx).Where("name = ?", a.Name).Take(&row).Error; err != nil {
		return model.JobLease{}, false, translate(err, "job")
	}
	return row.toModel(), true, nil
}

func (s *Store) RenewJobLease(ctx context.Context, name, owner string, now, until time.Time) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	res := s.db.WithContext(ctx).Model(&jobLeaseRow{}).Where("name = ? AND owner = ?", name, owner).
		Updates(map[string]any{"lease_until": until, "updated_at": now})
	if res.Error != nil {
		return translate(res.Error, "job")
	}
	if res.RowsAffected == 0 {
		return apperr.New(apperr.Conflict, "job "+name+" is no longer leased by this replica")
	}
	return nil
}

func (s *Store) SaveJobState(ctx context.Context, name, owner, state string, now time.Time) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	res := s.db.WithContext(ctx).Model(&jobLeaseRow{}).Where("name = ? AND owner = ?", name, owner).
		Updates(map[string]any{"state": state, "updated_at": now})
	if res.Error != nil {
		return translate(res.Error, "job")
	}
	if res.RowsAffected == 0 {
		return apperr.New(apperr.Conflict, "job "+name+" is no longer leased by this replica")
	}
	return nil
}

func (s *Store) FinishJobLease(ctx context.Context, f model.JobFinish) error {
	summary := f.Summary
	if summary == nil {
		summary = map[string]int64{}
	}
	raw, err := encodeJSON(summary, "job summary")
	if err != nil {
		return err
	}
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	res := s.db.WithContext(ctx).Model(&jobLeaseRow{}).Where("name = ? AND owner = ?", f.Name, f.Owner).Updates(map[string]any{
		"owner": "", "lease_until": nil, "last_finished_at": f.At, "last_result": string(f.Result), "last_error": truncateText(f.Error, 1024),
		"last_items": f.Items, "last_duration_ms": f.Duration.Milliseconds(), "last_summary": raw, "last_report": truncateText(f.Report, 1024),
		"state": f.State, "updated_at": f.At,
	})
	if res.Error != nil {
		return translate(res.Error, "job")
	}
	if res.RowsAffected == 0 {
		return apperr.New(apperr.Conflict, "job "+f.Name+" is no longer leased by this replica")
	}
	return nil
}

func (s *Store) RequestJobRun(ctx context.Context, name string, state *string, at time.Time) (model.JobLease, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	updates := map[string]any{"requested_at": at, "updated_at": at}
	if state != nil {
		updates["state"] = *state
	}
	res := s.db.WithContext(ctx).Model(&jobLeaseRow{}).Where("name = ? AND (lease_until IS NULL OR lease_until < ?)", name, at).Updates(updates)
	if res.Error != nil {
		return model.JobLease{}, translate(res.Error, "job")
	}
	var row jobLeaseRow
	if err := s.db.WithContext(ctx).Where("name = ?", name).Take(&row).Error; err != nil {
		return model.JobLease{}, translate(err, "job")
	}
	if res.RowsAffected == 0 {
		return row.toModel(), apperr.New(apperr.Conflict, "job "+name+" is running; request it again after it finishes")
	}
	return row.toModel(), nil
}
