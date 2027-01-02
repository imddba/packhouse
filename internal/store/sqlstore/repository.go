package sqlstore

import (
	"context"
	"encoding/json"
	"time"

	"gorm.io/gorm"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
)

type repositoryRow struct {
	ID             int64
	Name           string
	Format         string
	Type           string
	Config         []byte
	Bucket         string
	MigrationState string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

func (repositoryRow) TableName() string { return "repository" }

type memberRow struct {
	GroupID   int64
	MemberID  int64
	Priority  int
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (memberRow) TableName() string { return "repository_member" }

func (r repositoryRow) toEngine(legacy LegacySettings) (model.Repository, error) {
	var cfg model.RepoConfig
	if len(r.Config) > 0 {
		if err := json.Unmarshal(r.Config, &cfg); err != nil {
			return model.Repository{}, apperr.Wrap(apperr.Internal, "decode repository config", err)
		}
		if len(cfg.Settings) == 0 && legacy != nil {
			cfg.Settings = legacy.LegacySettings(model.Format(r.Format), r.Config)
		}
	}
	return model.Repository{
		ID: r.ID, Name: r.Name, Format: model.Format(r.Format), Type: model.RepoType(r.Type),
		Config: cfg, Bucket: r.Bucket, Migration: model.MigrationState(r.MigrationState), CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}, nil
}

func (s *Store) loadMembers(ctx context.Context, db *gorm.DB, repos []model.Repository) error {
	ids := make([]int64, 0, len(repos))
	for _, r := range repos {
		if r.Type == model.TypeGroup {
			ids = append(ids, r.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	type row struct {
		GroupID  int64
		MemberID int64
		Priority int
		Name     string
		Type     string
	}
	var rows []row
	err := db.WithContext(ctx).Raw(`SELECT m.group_id, m.member_id, m.priority, r.name, r.type
		FROM repository_member m JOIN repository r ON r.id = m.member_id
		WHERE m.group_id IN ? ORDER BY m.group_id, m.priority, r.name`, ids).Scan(&rows).Error
	if err != nil {
		return translate(err, "repository members")
	}
	byGroup := map[int64][]model.Member{}
	for _, m := range rows {
		byGroup[m.GroupID] = append(byGroup[m.GroupID], model.Member{RepositoryID: m.MemberID, Name: m.Name, Type: model.RepoType(m.Type), Priority: m.Priority})
	}
	for i := range repos {
		repos[i].Members = byGroup[repos[i].ID]
	}
	return nil
}

func (s *Store) getRepository(ctx context.Context, where string, arg any) (model.Repository, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var row repositoryRow
	if err := s.db.WithContext(ctx).Where(where, arg).Take(&row).Error; err != nil {
		return model.Repository{}, translate(err, "repository")
	}
	r, err := row.toEngine(s.legacy)
	if err != nil {
		return model.Repository{}, err
	}
	out := []model.Repository{r}
	if err := s.loadMembers(ctx, s.db, out); err != nil {
		return model.Repository{}, err
	}
	return out[0], nil
}

func (s *Store) GetRepository(ctx context.Context, name string) (model.Repository, error) {
	return s.getRepository(ctx, "name = ?", name)
}

func (s *Store) GetRepositoryByID(ctx context.Context, id int64) (model.Repository, error) {
	return s.getRepository(ctx, "id = ?", id)
}

func (s *Store) ListRepositories(ctx context.Context) ([]model.Repository, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var rows []repositoryRow
	if err := s.db.WithContext(ctx).Order("name").Find(&rows).Error; err != nil {
		return nil, translate(err, "repository")
	}
	out := make([]model.Repository, 0, len(rows))
	for _, row := range rows {
		r, err := row.toEngine(s.legacy)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	if err := s.loadMembers(ctx, s.db, out); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) replaceMembers(ctx context.Context, tx *gorm.DB, r model.Repository, now time.Time) error {
	if err := tx.WithContext(ctx).Where("group_id = ?", r.ID).Delete(&memberRow{}).Error; err != nil {
		return translate(err, "repository members")
	}
	if r.Type != model.TypeGroup || len(r.Members) == 0 {
		return nil
	}
	rows := make([]memberRow, 0, len(r.Members))
	for _, m := range r.Members {
		rows = append(rows, memberRow{GroupID: r.ID, MemberID: m.RepositoryID, Priority: m.Priority, CreatedAt: now, UpdatedAt: now})
	}
	return translate(tx.WithContext(ctx).Create(&rows).Error, "repository member")
}

func (s *Store) CreateRepository(ctx context.Context, r model.Repository) (model.Repository, error) {
	return s.CreateRepositoryInGroups(ctx, r, nil)
}

func (s *Store) CreateRepositoryInGroups(ctx context.Context, r model.Repository, groupIDs []int64) (model.Repository, error) {
	cfg, err := json.Marshal(r.Config)
	if err != nil {
		return model.Repository{}, apperr.Wrap(apperr.Invalid, "encode repository config", err)
	}
	now := s.now()
	row := repositoryRow{Name: r.Name, Format: string(r.Format), Type: string(r.Type), Config: cfg, Bucket: r.Bucket, MigrationState: string(r.MigrationState()), CreatedAt: now, UpdatedAt: now}
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	err = s.transaction(ctx, func(tx *gorm.DB) error {
		if err := tx.Create(&row).Error; err != nil {
			return translate(err, "repository")
		}
		r.ID = row.ID
		if err := s.replaceMembers(ctx, tx, r, now); err != nil {
			return err
		}
		return s.joinGroups(ctx, tx, r, groupIDs, now)
	})
	if err != nil {
		return model.Repository{}, err
	}
	return s.GetRepositoryByID(ctx, row.ID)
}

func (s *Store) joinGroups(ctx context.Context, tx *gorm.DB, r model.Repository, groupIDs []int64, now time.Time) error {
	for _, gid := range groupIDs {
		var group repositoryRow
		if err := tx.WithContext(ctx).Where("id = ?", gid).Take(&group).Error; err != nil {
			return translate(err, "group")
		}
		if group.Type != string(model.TypeGroup) || group.Format != string(r.Format) || r.Type == model.TypeGroup {
			return apperr.New(apperr.Invalid, "repository "+group.Name+" is not a "+string(r.Format)+" group this repository can join")
		}
		var top struct{ Priority int }
		if err := tx.WithContext(ctx).Model(&memberRow{}).Select("COALESCE(MAX(priority), 0) AS priority").Where("group_id = ?", gid).Scan(&top).Error; err != nil {
			return translate(err, "repository members")
		}
		row := memberRow{GroupID: gid, MemberID: r.ID, Priority: top.Priority + 10, CreatedAt: now, UpdatedAt: now}
		if err := tx.WithContext(ctx).Create(&row).Error; err != nil {
			return translate(err, "repository member")
		}
	}
	return nil
}

func (s *Store) UpdateRepository(ctx context.Context, r model.Repository) (model.Repository, error) {
	cfg, err := json.Marshal(r.Config)
	if err != nil {
		return model.Repository{}, apperr.Wrap(apperr.Invalid, "encode repository config", err)
	}
	now := s.now()
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	err = s.transaction(ctx, func(tx *gorm.DB) error {
		res := tx.Model(&repositoryRow{}).Where("id = ?", r.ID).Updates(map[string]any{"config": cfg, "migration_state": string(r.MigrationState()), "updated_at": now})
		if res.Error != nil {
			return translate(res.Error, "repository")
		}
		if res.RowsAffected == 0 {
			return apperr.New(apperr.NotFound, "repository not found")
		}
		return s.replaceMembers(ctx, tx, r, now)
	})
	if err != nil {
		return model.Repository{}, err
	}
	return s.GetRepositoryByID(ctx, r.ID)
}

func (s *Store) DeleteRepository(ctx context.Context, id int64) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	res := s.db.WithContext(ctx).Where("id = ?", id).Delete(&repositoryRow{})
	if res.Error != nil {
		return translate(res.Error, "repository")
	}
	if res.RowsAffected == 0 {
		return apperr.New(apperr.NotFound, "repository not found")
	}
	return nil
}
