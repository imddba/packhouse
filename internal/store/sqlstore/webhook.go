package sqlstore

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"gorm.io/gorm"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
)

type webhookRow struct {
	ID             int64 `gorm:"primaryKey;autoIncrement"`
	Name           string
	URL            string `gorm:"column:url"`
	Secret         string
	Events         []byte
	Repository     string
	PackagePattern string
	Enabled        bool
	CreatedBy      string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

func (webhookRow) TableName() string { return "webhook" }

func (r webhookRow) toModel() model.Webhook {
	var events []model.EventType
	_ = json.Unmarshal(r.Events, &events)
	if events == nil {
		events = []model.EventType{}
	}
	return model.Webhook{
		ID: r.ID, Name: r.Name, URL: r.URL, Secret: r.Secret, Events: events, Repository: r.Repository,
		PackagePattern: r.PackagePattern, Enabled: r.Enabled, CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

func webhookEvents(events []model.EventType) ([]byte, error) {
	if events == nil {
		events = []model.EventType{}
	}
	b, err := json.Marshal(events)
	if err != nil {
		return nil, apperr.Wrap(apperr.Invalid, "encode webhook events", err)
	}
	return b, nil
}

type deliveryRow struct {
	ID             int64 `gorm:"primaryKey;autoIncrement"`
	WebhookID      int64
	EventID        string
	EventType      string
	Payload        string
	Status         string
	Attempts       int
	NextAttemptAt  time.Time
	LeaseOwner     string
	LeaseUntil     *time.Time
	LastStatusCode int
	LastError      string
	CompletedAt    *time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

func (deliveryRow) TableName() string { return "webhook_delivery" }

func (r deliveryRow) toModel() model.Delivery {
	return model.Delivery{
		ID: r.ID, WebhookID: r.WebhookID, EventID: r.EventID, EventType: model.EventType(r.EventType), Payload: []byte(r.Payload),
		Status: model.DeliveryStatus(r.Status), Attempts: r.Attempts, NextAttemptAt: r.NextAttemptAt, LeaseOwner: r.LeaseOwner,
		LeaseUntil: r.LeaseUntil, LastStatusCode: r.LastStatusCode, LastError: r.LastError, CompletedAt: r.CompletedAt,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

func (s *Store) ListWebhooks(ctx context.Context) ([]model.Webhook, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var rows []webhookRow
	if err := s.db.WithContext(ctx).Order("id").Find(&rows).Error; err != nil {
		return nil, translate(err, "webhook")
	}
	out := make([]model.Webhook, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.toModel())
	}
	return out, nil
}

func (s *Store) GetWebhook(ctx context.Context, id int64) (model.Webhook, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var row webhookRow
	if err := s.db.WithContext(ctx).Where("id = ?", id).Take(&row).Error; err != nil {
		return model.Webhook{}, translate(err, "webhook")
	}
	return row.toModel(), nil
}

func (s *Store) CreateWebhook(ctx context.Context, w model.Webhook) (model.Webhook, error) {
	events, err := webhookEvents(w.Events)
	if err != nil {
		return model.Webhook{}, err
	}
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	row := webhookRow{
		Name: w.Name, URL: w.URL, Secret: w.Secret, Events: events, Repository: w.Repository, PackagePattern: w.PackagePattern,
		Enabled: w.Enabled, CreatedBy: w.CreatedBy, CreatedAt: w.CreatedAt, UpdatedAt: w.CreatedAt,
	}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return model.Webhook{}, translate(err, "webhook")
	}
	return row.toModel(), nil
}

func (s *Store) UpdateWebhook(ctx context.Context, w model.Webhook) (model.Webhook, error) {
	events, err := webhookEvents(w.Events)
	if err != nil {
		return model.Webhook{}, err
	}
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	res := s.db.WithContext(ctx).Model(&webhookRow{}).Where("id = ?", w.ID).Updates(map[string]any{
		"name": w.Name, "url": w.URL, "secret": w.Secret, "events": events, "repository": w.Repository,
		"package_pattern": w.PackagePattern, "enabled": w.Enabled, "updated_at": w.UpdatedAt,
	})
	if res.Error != nil {
		return model.Webhook{}, translate(res.Error, "webhook")
	}
	if res.RowsAffected == 0 {
		return model.Webhook{}, apperr.New(apperr.NotFound, "webhook not found")
	}
	return s.GetWebhook(ctx, w.ID)
}

func (s *Store) DeleteWebhook(ctx context.Context, id int64) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	return s.transaction(ctx, func(tx *gorm.DB) error {
		if err := tx.Where("webhook_id = ?", id).Delete(&deliveryRow{}).Error; err != nil {
			return translate(err, "webhook delivery")
		}
		res := tx.Where("id = ?", id).Delete(&webhookRow{})
		if res.Error != nil {
			return translate(res.Error, "webhook")
		}
		if res.RowsAffected == 0 {
			return apperr.New(apperr.NotFound, "webhook not found")
		}
		return nil
	})
}

func (s *Store) InsertDeliveries(ctx context.Context, ds []model.Delivery) ([]model.Delivery, error) {
	if len(ds) == 0 {
		return nil, nil
	}
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	rows := make([]deliveryRow, 0, len(ds))
	for _, d := range ds {
		status := d.Status
		if status == "" {
			status = model.DeliveryPending
		}
		rows = append(rows, deliveryRow{
			WebhookID: d.WebhookID, EventID: d.EventID, EventType: string(d.EventType), Payload: string(d.Payload),
			Status: string(status), Attempts: d.Attempts, NextAttemptAt: d.NextAttemptAt, LeaseOwner: d.LeaseOwner, LeaseUntil: d.LeaseUntil,
			CreatedAt: d.CreatedAt, UpdatedAt: d.CreatedAt,
		})
	}
	err := s.transaction(ctx, func(tx *gorm.DB) error {
		for i := range rows {
			if err := tx.Create(&rows[i]).Error; err != nil {
				return translate(err, "webhook delivery")
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := make([]model.Delivery, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.toModel())
	}
	return out, nil
}

func (s *Store) ClaimDeliveries(ctx context.Context, owner string, now, until time.Time, limit int) ([]model.Delivery, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var ids []int64
	err := s.db.WithContext(ctx).Model(&deliveryRow{}).
		Where("status = ? AND next_attempt_at <= ? AND (lease_until IS NULL OR lease_until < ?)", string(model.DeliveryPending), now, now).
		Order("next_attempt_at").Order("id").Limit(clampLimit(limit, 20, 200)).Pluck("id", &ids).Error
	if err != nil {
		return nil, translate(err, "webhook delivery")
	}
	claimed := make([]int64, 0, len(ids))
	for _, id := range ids {
		res := s.db.WithContext(ctx).Exec(`UPDATE webhook_delivery SET lease_owner = ?, lease_until = ?, updated_at = ?
			WHERE id = ? AND status = ? AND next_attempt_at <= ? AND (lease_until IS NULL OR lease_until < ?)`,
			owner, until, now, id, string(model.DeliveryPending), now, now)
		if res.Error != nil {
			return nil, translate(res.Error, "webhook delivery")
		}
		if res.RowsAffected == 1 {
			claimed = append(claimed, id)
		}
	}
	if len(claimed) == 0 {
		return nil, nil
	}
	var rows []deliveryRow
	if err := s.db.WithContext(ctx).Where("id IN ? AND lease_owner = ?", claimed, owner).Order("id").Find(&rows).Error; err != nil {
		return nil, translate(err, "webhook delivery")
	}
	out := make([]model.Delivery, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.toModel())
	}
	return out, nil
}

func (s *Store) CompleteDelivery(ctx context.Context, r model.DeliveryResult) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var completed *time.Time
	if r.Status != model.DeliveryPending {
		completed = &r.At
	}
	res := s.db.WithContext(ctx).Model(&deliveryRow{}).Where("id = ? AND lease_owner = ?", r.ID, r.Owner).Updates(map[string]any{
		"status": string(r.Status), "attempts": r.Attempts, "next_attempt_at": r.NextAttemptAt,
		"last_status_code": r.StatusCode, "last_error": truncateText(r.Error, 1024), "completed_at": completed,
		"lease_owner": "", "lease_until": nil, "updated_at": r.At,
	})
	if res.Error != nil {
		return translate(res.Error, "webhook delivery")
	}
	if res.RowsAffected == 0 {
		return apperr.New(apperr.Conflict, "webhook delivery lease was lost")
	}
	return nil
}

func (s *Store) GetDelivery(ctx context.Context, id int64) (model.Delivery, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var row deliveryRow
	if err := s.db.WithContext(ctx).Where("id = ?", id).Take(&row).Error; err != nil {
		return model.Delivery{}, translate(err, "webhook delivery")
	}
	return row.toModel(), nil
}

func (s *Store) ListDeliveries(ctx context.Context, webhookID int64, cursor string, limit int) (model.Page[model.Delivery], error) {
	limit = clampLimit(limit, 50, 200)
	var before int64
	if cursor != "" {
		raw, err := decodeCursor(cursor)
		if err != nil {
			return model.Page[model.Delivery]{}, err
		}
		if before, err = strconv.ParseInt(raw, 10, 64); err != nil {
			return model.Page[model.Delivery]{}, apperr.New(apperr.Invalid, "invalid cursor")
		}
	}
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	db := s.db.WithContext(ctx).Where("webhook_id = ?", webhookID)
	if before > 0 {
		db = db.Where("id < ?", before)
	}
	var rows []deliveryRow
	if err := db.Order("id DESC").Limit(limit + 1).Find(&rows).Error; err != nil {
		return model.Page[model.Delivery]{}, translate(err, "webhook delivery")
	}
	page := model.Page[model.Delivery]{Items: []model.Delivery{}}
	for i, r := range rows {
		if i == limit {
			page.NextCursor = encodeCursor(strconv.FormatInt(rows[limit-1].ID, 10))
			break
		}
		page.Items = append(page.Items, r.toModel())
	}
	return page, nil
}

func (s *Store) PruneDeliveries(ctx context.Context, before time.Time) (int64, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	res := s.db.WithContext(ctx).Where("status <> ? AND completed_at < ?", string(model.DeliveryPending), before).Delete(&deliveryRow{})
	return res.RowsAffected, translate(res.Error, "webhook delivery")
}

func truncateText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && s[cut]&0xC0 == 0x80 {
		cut--
	}
	return s[:cut]
}
