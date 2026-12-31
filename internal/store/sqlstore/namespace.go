package sqlstore

import (
	"context"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
)

type namespaceRow struct {
	ID          int64
	Format      string
	Prefix      string
	OwnerGroup  string
	Status      string
	RequestedBy string
	ReviewedBy  string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

func (namespaceRow) TableName() string { return "namespace" }

func (r namespaceRow) toModel() model.Namespace {
	return model.Namespace{
		ID: r.ID, Format: model.Format(r.Format), Prefix: r.Prefix, OwnerGroup: r.OwnerGroup,
		Status: model.NamespaceStatus(r.Status), RequestedBy: r.RequestedBy, ReviewedBy: r.ReviewedBy,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

func (s *Store) ListNamespaces(ctx context.Context, f model.NamespaceFilter) ([]model.Namespace, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	db := s.db.WithContext(ctx)
	if f.Status != "" {
		db = db.Where("status = ?", string(f.Status))
	}
	if f.Format != "" {
		db = db.Where("format = ?", string(f.Format))
	}
	var rows []namespaceRow
	if err := db.Order("format").Order(s.driver.byteOrder("prefix")).Find(&rows).Error; err != nil {
		return nil, translate(err, "namespace")
	}
	out := make([]model.Namespace, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.toModel())
	}
	return out, nil
}

func (s *Store) GetNamespace(ctx context.Context, id int64) (model.Namespace, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var row namespaceRow
	if err := s.db.WithContext(ctx).Where("id = ?", id).Take(&row).Error; err != nil {
		return model.Namespace{}, translate(err, "namespace")
	}
	return row.toModel(), nil
}

func (s *Store) CreateNamespace(ctx context.Context, n model.Namespace) (model.Namespace, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	now := s.now()
	row := namespaceRow{
		Format: string(n.Format), Prefix: n.Prefix, OwnerGroup: n.OwnerGroup, Status: string(n.Status),
		RequestedBy: n.RequestedBy, ReviewedBy: n.ReviewedBy, CreatedAt: now, UpdatedAt: now,
	}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return model.Namespace{}, translate(err, "namespace")
	}
	return row.toModel(), nil
}

func (s *Store) ApproveNamespace(ctx context.Context, id int64, reviewer string, at time.Time) (model.Namespace, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	res := s.db.WithContext(ctx).Model(&namespaceRow{}).
		Where("id = ? AND status = ?", id, string(model.NamespacePending)).
		Updates(map[string]any{"status": string(model.NamespaceApproved), "reviewed_by": reviewer, "updated_at": at})
	if res.Error != nil {
		return model.Namespace{}, translate(res.Error, "namespace")
	}
	if res.RowsAffected == 0 {
		return model.Namespace{}, s.notPending(ctx, id)
	}
	return s.GetNamespace(ctx, id)
}

func (s *Store) DeleteNamespace(ctx context.Context, id int64, status model.NamespaceStatus) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	db := s.db.WithContext(ctx).Where("id = ?", id)
	if status != "" {
		db = db.Where("status = ?", string(status))
	}
	res := db.Delete(&namespaceRow{})
	if res.Error != nil {
		return translate(res.Error, "namespace")
	}
	if res.RowsAffected == 0 {
		return s.notPending(ctx, id)
	}
	return nil
}

func (s *Store) notPending(ctx context.Context, id int64) error {
	if _, err := s.GetNamespace(ctx, id); err != nil {
		return err
	}
	return apperr.New(apperr.Conflict, "namespace request is not pending")
}
