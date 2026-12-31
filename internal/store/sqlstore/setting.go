package sqlstore

import (
	"context"
	"time"

	"gorm.io/gorm/clause"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
)

type settingRow struct {
	Key       string `gorm:"primaryKey"`
	Value     []byte
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (settingRow) TableName() string { return "setting" }

func (s *Store) GetSetting(ctx context.Context, key string) ([]byte, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var row settingRow
	if err := s.db.WithContext(ctx).Where(clause.Eq{Column: clause.Column{Name: "key"}, Value: key}).Take(&row).Error; err != nil {
		return nil, translate(err, "setting")
	}
	return row.Value, nil
}

func (s *Store) PutSetting(ctx context.Context, key string, value []byte) error {
	if len(value) == 0 {
		return apperr.New(apperr.Invalid, "setting value must not be empty")
	}
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	now := s.now()
	row := settingRow{Key: key, Value: value, CreatedAt: now, UpdatedAt: now}
	return translate(s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value", "updated_at"}),
	}).Create(&row).Error, "setting")
}

func (s *Store) CountActiveGroupMembers(ctx context.Context, group string, sources []string) (int64, error) {
	if len(sources) == 0 {
		return 0, nil
	}
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var n int64
	err := s.db.WithContext(ctx).Model(&userRow{}).
		Joins("JOIN user_group ON user_group.user_id = user_account.id").
		Where("user_group.group_name = ? AND user_account.status = ? AND user_account.source IN ?", group, model.StatusActive, sources).
		Count(&n).Error
	return n, translate(err, "users")
}
