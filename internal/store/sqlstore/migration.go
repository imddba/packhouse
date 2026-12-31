package sqlstore

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
)

const maxMigrationItemsPerInsert = 200

type migrationJobRow struct {
	ID            int64 `gorm:"primaryKey;autoIncrement"`
	Name          string
	Mode          string
	Status        string
	NexusURL      string `gorm:"column:nexus_url"`
	NexusUsername string
	NexusPassword string
	Options       []byte
	Repositories  []byte
	CursorIndex   int
	CursorToken   string
	Error         string
	LeaseOwner    string
	LeaseUntil    *time.Time
	CreatedBy     string
	CreatedAt     time.Time
	StartedAt     *time.Time
	FinishedAt    *time.Time
	UpdatedAt     time.Time
}

func (migrationJobRow) TableName() string { return "migration_job" }

func (r migrationJobRow) toModel() (model.MigrationJob, error) {
	j := model.MigrationJob{
		ID: r.ID, Name: r.Name, Mode: model.MigrationMode(r.Mode), Status: model.MigrationJobStatus(r.Status),
		NexusURL: r.NexusURL, Username: r.NexusUsername, Password: r.NexusPassword, Index: r.CursorIndex, Token: r.CursorToken,
		Error: r.Error, LeaseOwner: r.LeaseOwner, LeaseUntil: r.LeaseUntil, CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt,
		StartedAt: r.StartedAt, FinishedAt: r.FinishedAt, UpdatedAt: r.UpdatedAt,
	}
	if len(r.Options) > 0 {
		if err := json.Unmarshal(r.Options, &j.Options); err != nil {
			return model.MigrationJob{}, apperr.Wrap(apperr.Internal, "decode migration options", err)
		}
	}
	if len(r.Repositories) > 0 {
		if err := json.Unmarshal(r.Repositories, &j.Repos); err != nil {
			return model.MigrationJob{}, apperr.Wrap(apperr.Internal, "decode migration repositories", err)
		}
	}
	if j.Repos == nil {
		j.Repos = []model.MigrationRepo{}
	}
	return j, nil
}

func encodeJSON(v any, what string) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, apperr.Wrap(apperr.Invalid, "encode "+what, err)
	}
	return b, nil
}

func (s *Store) CreateMigrationJob(ctx context.Context, j model.MigrationJob) (model.MigrationJob, error) {
	opts, err := encodeJSON(j.Options, "migration options")
	if err != nil {
		return model.MigrationJob{}, err
	}
	if j.Repos == nil {
		j.Repos = []model.MigrationRepo{}
	}
	repos, err := encodeJSON(j.Repos, "migration repositories")
	if err != nil {
		return model.MigrationJob{}, err
	}
	status := j.Status
	if status == "" {
		status = model.JobQueued
	}
	row := migrationJobRow{
		Name: j.Name, Mode: string(j.Mode), Status: string(status), NexusURL: j.NexusURL, NexusUsername: j.Username,
		NexusPassword: j.Password, Options: opts, Repositories: repos, CursorIndex: j.Index, CursorToken: j.Token,
		Error: truncateText(j.Error, 1024), CreatedBy: j.CreatedBy, CreatedAt: j.CreatedAt, FinishedAt: j.FinishedAt, UpdatedAt: j.CreatedAt,
	}
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return model.MigrationJob{}, translate(err, "migration job")
	}
	return row.toModel()
}

func (s *Store) GetMigrationJob(ctx context.Context, id int64) (model.MigrationJob, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var row migrationJobRow
	if err := s.db.WithContext(ctx).Where("id = ?", id).Take(&row).Error; err != nil {
		return model.MigrationJob{}, translate(err, "migration job")
	}
	return row.toModel()
}

func idCursor(cursor string) (int64, error) {
	if cursor == "" {
		return 0, nil
	}
	raw, err := decodeCursor(cursor)
	if err != nil {
		return 0, err
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return 0, apperr.New(apperr.Invalid, "invalid cursor")
	}
	return id, nil
}

func (s *Store) ListMigrationJobs(ctx context.Context, cursor string, limit int) (model.Page[model.MigrationJob], error) {
	limit = clampLimit(limit, 50, 200)
	before, err := idCursor(cursor)
	if err != nil {
		return model.Page[model.MigrationJob]{}, err
	}
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	db := s.db.WithContext(ctx)
	if before > 0 {
		db = db.Where("id < ?", before)
	}
	var rows []migrationJobRow
	if err := db.Order("id DESC").Limit(limit + 1).Find(&rows).Error; err != nil {
		return model.Page[model.MigrationJob]{}, translate(err, "migration job")
	}
	page := model.Page[model.MigrationJob]{Items: []model.MigrationJob{}}
	for i, r := range rows {
		if i == limit {
			page.NextCursor = encodeCursor(strconv.FormatInt(rows[limit-1].ID, 10))
			break
		}
		j, err := r.toModel()
		if err != nil {
			return model.Page[model.MigrationJob]{}, err
		}
		page.Items = append(page.Items, j)
	}
	return page, nil
}

var claimableJobs = []string{string(model.JobQueued), string(model.JobRunning)}

func (s *Store) ClaimMigrationJob(ctx context.Context, owner string, now, until time.Time) (model.MigrationJob, bool, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var ids []int64
	err := s.db.WithContext(ctx).Model(&migrationJobRow{}).
		Where("status IN ? AND (lease_until IS NULL OR lease_until < ?)", claimableJobs, now).
		Order("id").Limit(10).Pluck("id", &ids).Error
	if err != nil {
		return model.MigrationJob{}, false, translate(err, "migration job")
	}
	for _, id := range ids {
		res := s.db.WithContext(ctx).Exec(`UPDATE migration_job SET status = ?, lease_owner = ?, lease_until = ?,
			started_at = COALESCE(started_at, ?), updated_at = ?
			WHERE id = ? AND status IN ? AND (lease_until IS NULL OR lease_until < ?)`,
			string(model.JobRunning), owner, until, now, now, id, claimableJobs, now)
		if res.Error != nil {
			return model.MigrationJob{}, false, translate(res.Error, "migration job")
		}
		if res.RowsAffected == 1 {
			var row migrationJobRow
			if err := s.db.WithContext(ctx).Where("id = ?", id).Take(&row).Error; err != nil {
				return model.MigrationJob{}, false, translate(err, "migration job")
			}
			j, err := row.toModel()
			return j, err == nil, err
		}
	}
	return model.MigrationJob{}, false, nil
}

func (s *Store) RenewMigrationLease(ctx context.Context, id int64, owner string, now, until time.Time) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	res := s.db.WithContext(ctx).Model(&migrationJobRow{}).
		Where("id = ? AND lease_owner = ? AND status = ?", id, owner, string(model.JobRunning)).
		Updates(map[string]any{"lease_until": until, "updated_at": now})
	if res.Error != nil {
		return translate(res.Error, "migration job")
	}
	if res.RowsAffected == 0 {
		return apperr.New(apperr.Conflict, "migration job lease was lost or the job is no longer running")
	}
	return nil
}

func itemKey(repo, path string) []byte {
	sum := sha256.Sum256([]byte(repo + "\x00" + path))
	return sum[:]
}

func (s *Store) insertMigrationItems(tx *gorm.DB, jobID int64, items []model.MigrationItem) error {
	for start := 0; start < len(items); start += maxMigrationItemsPerInsert {
		end := min(start+maxMigrationItemsPerInsert, len(items))
		var sb strings.Builder
		sb.WriteString(`INSERT INTO migration_item (job_id, item_key, repository, target, path, status, reason, size, sha1, sha256, checksum, created_at) VALUES `)
		args := make([]any, 0, (end-start)*12)
		for i, it := range items[start:end] {
			if i > 0 {
				sb.WriteString(", ")
			}
			sb.WriteString("(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)")
			args = append(args, jobID, itemKey(it.Repository, it.Path), it.Repository, it.Target, it.Path, string(it.Status),
				truncateText(it.Reason, 1024), it.Size, it.SHA1, it.SHA256, string(it.Checksum), it.CreatedAt)
		}
		sb.WriteString(s.driver.pick(` ON CONFLICT (job_id, item_key) DO NOTHING`, ` ON DUPLICATE KEY UPDATE id = id`))
		if err := tx.Exec(sb.String(), args...).Error; err != nil {
			return translate(err, "migration item")
		}
	}
	return nil
}

func (s *Store) SaveMigrationProgress(ctx context.Context, p model.MigrationProgress) error {
	repos, err := encodeJSON(p.Repos, "migration repositories")
	if err != nil {
		return err
	}
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	return s.transaction(ctx, func(tx *gorm.DB) error {
		res := tx.Model(&migrationJobRow{}).
			Where("id = ? AND lease_owner = ? AND status = ?", p.JobID, p.Owner, string(model.JobRunning)).
			Updates(map[string]any{
				"repositories": repos, "cursor_index": p.Index, "cursor_token": p.Token,
				"lease_until": p.LeaseUntil, "updated_at": p.At,
			})
		if res.Error != nil {
			return translate(res.Error, "migration job")
		}
		if res.RowsAffected == 0 {
			return apperr.New(apperr.Conflict, "migration job lease was lost or the job is no longer running")
		}
		return s.insertMigrationItems(tx, p.JobID, p.Items)
	})
}

func (s *Store) FinishMigrationJob(ctx context.Context, id int64, owner string, status model.MigrationJobStatus, message string, at time.Time) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	res := s.db.WithContext(ctx).Model(&migrationJobRow{}).
		Where("id = ? AND lease_owner = ? AND status = ?", id, owner, string(model.JobRunning)).
		Updates(map[string]any{
			"status": string(status), "error": truncateText(message, 1024), "finished_at": at,
			"lease_owner": "", "lease_until": nil, "updated_at": at,
		})
	if res.Error != nil {
		return translate(res.Error, "migration job")
	}
	if res.RowsAffected == 0 {
		return apperr.New(apperr.Conflict, "migration job lease was lost or the job is no longer running")
	}
	return nil
}

func (s *Store) ReleaseMigrationLease(ctx context.Context, id int64, owner string, at time.Time) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	res := s.db.WithContext(ctx).Model(&migrationJobRow{}).Where("id = ? AND lease_owner = ?", id, owner).
		Updates(map[string]any{"lease_owner": "", "lease_until": nil, "updated_at": at})
	return translate(res.Error, "migration job")
}

func (s *Store) TransitionMigrationJob(ctx context.Context, id int64, from []model.MigrationJobStatus, to model.MigrationJobStatus, at time.Time) (model.MigrationJob, error) {
	states := make([]string, 0, len(from))
	for _, f := range from {
		states = append(states, string(f))
	}
	updates := map[string]any{"status": string(to), "updated_at": at}
	switch to {
	case model.JobQueued:
		updates["error"] = ""
		updates["finished_at"] = nil
	case model.JobCancelled, model.JobSucceeded, model.JobFailed:
		updates["finished_at"] = at
	}
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	res := s.db.WithContext(ctx).Model(&migrationJobRow{}).Where("id = ? AND status IN ?", id, states).Updates(updates)
	if res.Error != nil {
		return model.MigrationJob{}, translate(res.Error, "migration job")
	}
	if res.RowsAffected == 0 {
		j, err := s.GetMigrationJob(ctx, id)
		if err != nil {
			return model.MigrationJob{}, err
		}
		return j, apperr.New(apperr.Conflict, "migration job is "+string(j.Status))
	}
	return s.GetMigrationJob(ctx, id)
}

type migrationItemRow struct {
	ID         int64
	JobID      int64
	Repository string
	Target     string
	Path       string
	Status     string
	Reason     string
	Size       int64
	SHA1       string `gorm:"column:sha1"`
	SHA256     string `gorm:"column:sha256"`
	Checksum   string
	CreatedAt  time.Time
}

func (migrationItemRow) TableName() string { return "migration_item" }

func (s *Store) ListMigrationItems(ctx context.Context, jobID int64, status model.MigrationItemStatus, cursor string, limit int) (model.Page[model.MigrationItem], error) {
	limit = clampLimit(limit, 50, 200)
	after, err := idCursor(cursor)
	if err != nil {
		return model.Page[model.MigrationItem]{}, err
	}
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	db := s.db.WithContext(ctx).Where("job_id = ?", jobID)
	if status != "" {
		db = db.Where("status = ?", string(status))
	}
	if after > 0 {
		db = db.Where("id > ?", after)
	}
	var rows []migrationItemRow
	if err := db.Order("id").Limit(limit + 1).Find(&rows).Error; err != nil {
		return model.Page[model.MigrationItem]{}, translate(err, "migration item")
	}
	page := model.Page[model.MigrationItem]{Items: []model.MigrationItem{}}
	for i, r := range rows {
		if i == limit {
			page.NextCursor = encodeCursor(strconv.FormatInt(rows[limit-1].ID, 10))
			break
		}
		page.Items = append(page.Items, model.MigrationItem{
			JobID: r.JobID, ID: r.ID, Repository: r.Repository, Target: r.Target, Path: r.Path,
			Status: model.MigrationItemStatus(r.Status), Reason: r.Reason, Size: r.Size, SHA1: r.SHA1, SHA256: r.SHA256,
			Checksum: model.ChecksumResult(r.Checksum), CreatedAt: r.CreatedAt,
		})
	}
	return page, nil
}
