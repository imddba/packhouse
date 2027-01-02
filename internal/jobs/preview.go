package jobs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
)

const previewProgressEvery = 2 * time.Second

type PreviewStatus struct {
	Run     model.CleanupPreviewRun
	Current bool
}

func RulesHash(r model.CleanupRules) string {
	b, err := json.Marshal(r)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (s *Service) RequestPreview(ctx context.Context, p model.CleanupPolicy, actor string) (PreviewStatus, error) {
	run, err := s.store.RequestCleanupPreview(ctx, p.ID, actor, s.clock.Now())
	if err != nil {
		return PreviewStatus{}, err
	}
	s.kickPreviews(ctx)
	return PreviewStatus{Run: run}, nil
}

func (s *Service) PreviewStatus(ctx context.Context, p model.CleanupPolicy) (PreviewStatus, error) {
	run, err := s.store.GetCleanupPreview(ctx, p.ID)
	if err != nil {
		return PreviewStatus{}, err
	}
	if run.Pending() {
		s.kickPreviews(ctx)
	}
	current := run.Status == model.PreviewSucceeded && run.RulesHash == RulesHash(p.Rules)
	return PreviewStatus{Run: run, Current: current}, nil
}

func (s *Service) kickPreviews(ctx context.Context) {
	if s.runner == nil {
		return
	}
	if _, err := s.runner.Request(ctx, JobCleanupPreview, nil); err != nil && !apperr.Is(err, apperr.Conflict) {
		s.log.WarnContext(ctx, "request cleanup preview job failed", obs.FieldJob, JobCleanupPreview, obs.FieldError, err)
	}
	s.runner.Wake(JobCleanupPreview)
}

func (s *Service) CleanupPreviews(ctx context.Context, run *Run) error {
	for {
		if err := run.Checkpoint(ctx); err != nil {
			return err
		}
		next, err := s.store.NextCleanupPreview(ctx)
		if apperr.Is(err, apperr.NotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := s.runPreview(ctx, run, next); err != nil {
			return err
		}
	}
}

func (s *Service) runPreview(ctx context.Context, run *Run, req model.CleanupPreviewRun) error {
	p, err := s.store.GetCleanupPolicy(ctx, req.PolicyID)
	if err != nil {
		return err
	}
	hash := RulesHash(p.Rules)
	started, err := s.store.StartCleanupPreview(ctx, p.ID, req.Generation, hash, s.clock.Now())
	if err != nil || !started {
		return err
	}
	req.Status, req.RulesHash = model.PreviewRunning, hash
	last := s.clock.Now()
	var pre Preview
	repo, err := s.store.GetRepositoryByID(ctx, p.RepositoryID)
	if err == nil {
		pre, err = s.collectPreview(ctx, repo, p.Rules, func(cur Preview) error {
			if err := run.Checkpoint(ctx); err != nil {
				return err
			}
			now := s.clock.Now()
			if now.Sub(last) < previewProgressEvery {
				return nil
			}
			last = now
			return s.store.UpdateCleanupPreviewProgress(ctx, p.ID, req.Generation, cur.Total, cur.Bytes, now)
		})
	}
	if errors.Is(err, ErrStopped) || ctx.Err() != nil {
		return ErrStopped
	}
	req.Total, req.Bytes, req.Truncated = pre.Total, pre.Bytes, pre.Truncated
	req.Status = model.PreviewSucceeded
	if err != nil {
		req.Status, req.Error = model.PreviewFailed, apperr.MessageOf(err)
		run.Count("failed", 1)
		s.log.WarnContext(ctx, "cleanup preview failed", obs.FieldJob, JobCleanupPreview, obs.FieldPolicy, p.Name, obs.FieldError, err)
	} else {
		req.Items = candidates(pre.Items)
		run.Count("previewed", 1)
	}
	finished, err := s.store.FinishCleanupPreview(ctx, req, s.clock.Now())
	if err != nil || !finished || req.Status != model.PreviewSucceeded {
		return err
	}
	return s.markPreviewed(ctx, p.ID, hash)
}

func (s *Service) markPreviewed(ctx context.Context, id int64, hash string) error {
	p, err := s.store.GetCleanupPolicy(ctx, id)
	if apperr.Is(err, apperr.NotFound) {
		return nil
	}
	if err != nil || RulesHash(p.Rules) != hash {
		return err
	}
	_, err = s.store.MarkCleanupPreviewedIf(ctx, id, p.UpdatedAt, s.clock.Now())
	s.log.InfoContext(ctx, "cleanup preview finished", obs.FieldJob, JobCleanupPreview, obs.FieldPolicy, p.Name)
	return err
}

func candidates(in []Candidate) []model.CleanupCandidate {
	out := make([]model.CleanupCandidate, 0, len(in))
	for _, c := range in {
		out = append(out, model.CleanupCandidate{
			Package: c.Package, Version: c.Version, Path: c.Path, Files: c.Files, Size: c.Size, Since: c.Since, LastDownloaded: c.LastDownloaded,
		})
	}
	return out
}
