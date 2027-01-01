package jobs

import (
	"context"
	"fmt"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
)

func (s *Service) Recycle(ctx context.Context, run *Run) error {
	now := s.clock.Now()
	cutoff := now.Add(-s.cfg.RecycleRetention)
	stale := now.Add(-s.cfg.PendingMaxAge)
	repos := newRepoCache(s.store)
	for {
		if err := run.Checkpoint(ctx); err != nil {
			return err
		}
		batch, err := s.store.ClaimExpiredAssets(ctx, cutoff, stale, run.BatchSize(), s.clock.Now())
		if err != nil {
			return err
		}
		if len(batch) == 0 {
			break
		}
		before := run.items
		failed, err := s.removeAssets(ctx, run, repos, batch)
		if err != nil {
			return err
		}
		if run.items == before {
			break
		}
		if failed > 0 {
			return fmt.Errorf("deleting %d objects from storage failed; the files stay hidden and the next run retries them", failed)
		}
		if err := run.Pause(ctx); err != nil {
			return err
		}
	}
	backlog, err := s.store.CountExpiredAssets(ctx, cutoff)
	if err != nil {
		return err
	}
	run.Backlog(backlog)
	return nil
}

func (s *Service) removeAssets(ctx context.Context, run *Run, repos *repoCache, batch []model.Asset) (int, error) {
	failed := 0
	var versions []int64
	for _, a := range batch {
		repo, err := repos.get(ctx, a.RepositoryID)
		if apperr.Is(err, apperr.NotFound) {
			continue
		}
		if err != nil {
			return failed, err
		}
		if err := s.blobs.Delete(ctx, repo.Bucket, repo.ObjectKey(a.Path)); err != nil {
			failed++
			run.Count("failed", 1)
			s.log.WarnContext(ctx, "delete recycled object failed", obs.FieldJob, JobRecycle, obs.FieldRepo, repo.Name, obs.FieldPath, a.Path, obs.FieldError, err)
			continue
		}
		if err := s.store.RemovePurgedAsset(ctx, a.RepositoryID, a.ID); err != nil {
			return failed, err
		}
		run.Count("deleted", 1)
		run.Note("bytes", a.Size)
		if a.VersionID != nil {
			versions = append(versions, *a.VersionID)
		}
	}
	pruned, err := s.store.PruneEmptyVersions(ctx, versions, s.clock.Now())
	run.Note("versions_removed", pruned)
	return failed, err
}

func (s *Service) PendingUploads(ctx context.Context, run *Run) error {
	before := s.clock.Now().Add(-s.cfg.PendingMaxAge)
	repos := newRepoCache(s.store)
	for {
		if err := run.Checkpoint(ctx); err != nil {
			return err
		}
		batch, err := s.store.ListStalePending(ctx, before, run.BatchSize())
		if err != nil {
			return err
		}
		if len(batch) == 0 {
			return nil
		}
		failed := 0
		for _, a := range batch {
			repo, err := repos.get(ctx, a.RepositoryID)
			if apperr.Is(err, apperr.NotFound) {
				continue
			}
			if err != nil {
				return err
			}
			if err := s.blobs.Delete(ctx, repo.Bucket, repo.ObjectKey(a.Path)); err != nil {
				failed++
				run.Count("failed", 1)
				s.log.WarnContext(ctx, "delete abandoned upload failed", obs.FieldJob, JobPendingUploads, obs.FieldRepo, repo.Name, obs.FieldPath, a.Path, obs.FieldError, err)
				continue
			}
			removed, err := s.store.RemovePendingAsset(ctx, a.RepositoryID, a.ID, before)
			if err != nil {
				return err
			}
			if removed {
				run.Count("deleted", 1)
			}
		}
		if failed > 0 {
			return fmt.Errorf("deleting %d abandoned uploads from storage failed; the next run retries them", failed)
		}
		if err := run.Pause(ctx); err != nil {
			return err
		}
	}
}
