package jobs

import (
	"context"
	"time"

	"example.com/packhouse/internal/obs"
)

func (s *Service) AuditPartitions(ctx context.Context, run *Run) error {
	now := s.clock.Now().UTC()
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	months := make([]time.Time, 0, s.cfg.AuditMonthsAhead+1)
	for i := 0; i <= s.cfg.AuditMonthsAhead; i++ {
		months = append(months, month.AddDate(0, i, 0))
	}
	created, err := s.store.EnsureAuditPartitions(ctx, months)
	run.Count("partitions_created", int64(len(created)))
	if len(created) > 0 {
		s.log.InfoContext(ctx, "audit log partitions created", obs.FieldJob, JobAuditLog, obs.FieldCount, len(created), obs.FieldPartitions, created)
	}
	if err != nil {
		return err
	}
	cutoff := now.Add(-s.cfg.AuditRetention)
	dropped, err := s.store.DropAuditPartitions(ctx, cutoff)
	run.Count("partitions_dropped", int64(len(dropped)))
	if len(dropped) > 0 {
		s.log.InfoContext(ctx, "expired audit log partitions dropped", obs.FieldJob, JobAuditLog, obs.FieldCount, len(dropped), obs.FieldPartitions, dropped)
	}
	if err != nil {
		return err
	}
	for {
		if err := run.Checkpoint(ctx); err != nil {
			return err
		}
		n, err := s.store.PruneAuditLog(ctx, cutoff, run.BatchSize())
		if err != nil {
			return err
		}
		run.Count("rows_deleted", n)
		if n < int64(run.BatchSize()) {
			return nil
		}
		if err := run.Pause(ctx); err != nil {
			return err
		}
	}
}
