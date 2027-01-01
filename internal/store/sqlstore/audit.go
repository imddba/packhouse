package sqlstore

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
)

const (
	pgAuditPartitionPrefix    = "audit_log_p"
	mysqlAuditPartitionPrefix = "p"
	mysqlAuditCatchAll        = "p_max"
	partitionMonthLayout      = "200601"
)

func monthStart(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

func sqlTimestamp(t time.Time) string {
	return t.UTC().Format("2006-01-02 15:04:05")
}

func (s *Store) auditPartitions(ctx context.Context) ([]time.Time, error) {
	var names []string
	var err error
	prefix := pgAuditPartitionPrefix
	if s.driver == MySQL {
		prefix = mysqlAuditPartitionPrefix
		err = s.db.WithContext(ctx).Raw(`SELECT partition_name FROM information_schema.partitions
			WHERE table_schema = DATABASE() AND table_name = 'audit_log' AND partition_name IS NOT NULL`).Scan(&names).Error
	} else {
		err = s.db.WithContext(ctx).Raw(`SELECT c.relname FROM pg_inherits i JOIN pg_class c ON c.oid = i.inhrelid
			JOIN pg_class p ON p.oid = i.inhparent JOIN pg_namespace n ON n.oid = p.relnamespace
			WHERE p.relname = 'audit_log' AND n.nspname = current_schema()`).Scan(&names).Error
	}
	if err != nil {
		return nil, translate(err, "audit partition")
	}
	var months []time.Time
	for _, n := range names {
		m, err := time.Parse(partitionMonthLayout, strings.TrimPrefix(n, prefix))
		if err == nil && strings.HasPrefix(n, prefix) {
			months = append(months, m.UTC())
		}
	}
	slices.SortFunc(months, func(a, b time.Time) int { return a.Compare(b) })
	return months, nil
}

func (s *Store) EnsureAuditPartitions(ctx context.Context, months []time.Time) ([]string, error) {
	existing, err := s.auditPartitions(ctx)
	if err != nil {
		return nil, err
	}
	have := map[time.Time]bool{}
	for _, m := range existing {
		have[m] = true
	}
	var missing []time.Time
	for _, m := range months {
		m = monthStart(m)
		if have[m] || (s.driver == MySQL && len(existing) > 0 && !m.After(existing[len(existing)-1])) {
			continue
		}
		have[m] = true
		missing = append(missing, m)
	}
	slices.SortFunc(missing, func(a, b time.Time) int { return a.Compare(b) })
	if len(missing) == 0 {
		return nil, nil
	}
	if s.driver == MySQL {
		return s.addMySQLAuditPartitions(ctx, missing)
	}
	var created []string
	for _, m := range missing {
		name := pgAuditPartitionPrefix + m.Format(partitionMonthLayout)
		if err := s.addPostgresAuditPartition(ctx, name, m, m.AddDate(0, 1, 0)); err != nil {
			return created, err
		}
		created = append(created, name)
	}
	return created, nil
}

func (s *Store) addPostgresAuditPartition(ctx context.Context, name string, from, to time.Time) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		stmts := []struct {
			sql  string
			args []any
		}{
			{fmt.Sprintf(`CREATE TABLE %s (LIKE audit_log INCLUDING DEFAULTS INCLUDING CONSTRAINTS)`, name), nil},
			{fmt.Sprintf(`INSERT INTO %s SELECT * FROM audit_log_default WHERE occurred_at >= ? AND occurred_at < ?`, name), []any{from, to}},
			{`DELETE FROM audit_log_default WHERE occurred_at >= ? AND occurred_at < ?`, []any{from, to}},
			{fmt.Sprintf(`ALTER TABLE audit_log ATTACH PARTITION %s FOR VALUES FROM ('%s+00') TO ('%s+00')`, name, sqlTimestamp(from), sqlTimestamp(to)), nil},
		}
		for _, st := range stmts {
			if err := tx.Exec(st.sql, st.args...).Error; err != nil {
				return translate(err, "audit partition")
			}
		}
		return nil
	})
}

func (s *Store) addMySQLAuditPartitions(ctx context.Context, months []time.Time) ([]string, error) {
	parts := make([]string, 0, len(months)+1)
	names := make([]string, 0, len(months))
	for _, m := range months {
		name := mysqlAuditPartitionPrefix + m.Format(partitionMonthLayout)
		names = append(names, name)
		parts = append(parts, fmt.Sprintf(`PARTITION %s VALUES LESS THAN ('%s')`, name, sqlTimestamp(m.AddDate(0, 1, 0))))
	}
	parts = append(parts, `PARTITION `+mysqlAuditCatchAll+` VALUES LESS THAN (MAXVALUE)`)
	stmt := `ALTER TABLE audit_log REORGANIZE PARTITION ` + mysqlAuditCatchAll + ` INTO (` + strings.Join(parts, ", ") + `)`
	if err := s.db.WithContext(ctx).Exec(stmt).Error; err != nil {
		return nil, translate(err, "audit partition")
	}
	return names, nil
}

func (s *Store) DropAuditPartitions(ctx context.Context, before time.Time) ([]string, error) {
	existing, err := s.auditPartitions(ctx)
	if err != nil {
		return nil, err
	}
	var expired []string
	for _, m := range existing {
		if m.AddDate(0, 1, 0).After(before) {
			continue
		}
		if s.driver == MySQL {
			expired = append(expired, mysqlAuditPartitionPrefix+m.Format(partitionMonthLayout))
		} else {
			expired = append(expired, pgAuditPartitionPrefix+m.Format(partitionMonthLayout))
		}
	}
	if len(expired) == 0 {
		return nil, nil
	}
	stmt := `DROP TABLE ` + strings.Join(expired, ", ")
	if s.driver == MySQL {
		stmt = `ALTER TABLE audit_log DROP PARTITION ` + strings.Join(expired, ", ")
	}
	if err := s.db.WithContext(ctx).Exec(stmt).Error; err != nil {
		return nil, translate(err, "audit partition")
	}
	return expired, nil
}

func (s *Store) PruneAuditLog(ctx context.Context, before time.Time, limit int) (int64, error) {
	if s.driver == MySQL {
		return 0, nil
	}
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	res := s.db.WithContext(ctx).Exec(`DELETE FROM audit_log_default WHERE ctid IN (SELECT ctid FROM audit_log_default WHERE occurred_at < ? LIMIT ?)`, before, limit)
	return res.RowsAffected, translate(res.Error, "audit log")
}
