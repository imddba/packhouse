package jobs

import (
	"context"

	"example.com/packhouse/internal/format"
	"example.com/packhouse/internal/obs"
)

func (s *Service) LatestVersions(ctx context.Context, run *Run) error {
	var after int64
	for {
		if err := run.Checkpoint(ctx); err != nil {
			return err
		}
		batch, err := s.store.ListStaleLatest(ctx, after, run.BatchSize())
		if err != nil || len(batch) == 0 {
			return err
		}
		for _, p := range batch {
			after = p.ID
			if _, err := format.RefreshLatest(ctx, s.formats, s.store, p.Format, p.Package); err != nil {
				run.Count("failed", 1)
				s.log.WarnContext(ctx, "refresh latest version failed", obs.FieldJob, JobLatestVersions, obs.FieldPackage, p.Name, obs.FieldError, err)
				continue
			}
			run.Count("refreshed", 1)
		}
		if err := run.Pause(ctx); err != nil {
			return err
		}
	}
}
