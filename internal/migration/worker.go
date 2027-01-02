package migration

import (
	"context"
	"errors"
	"strings"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
)

const (
	listAttempts   = 3
	listRetryDelay = 2 * time.Second
	systemActor    = "system"
)

var (
	errStopped    = errors.New("migration job stopped")
	errRetryLater = errors.New("retry at the end of the batch")
)

func (s *Service) Run(ctx context.Context) {
	for s.clock.Sleep(ctx, s.cfg.Interval) == nil {
		for {
			worked, err := s.RunOnce(ctx)
			if err != nil {
				s.log.WarnContext(ctx, "migration worker failed", obs.FieldError, err)
			}
			if !worked || err != nil || ctx.Err() != nil {
				break
			}
		}
	}
}

func (s *Service) RunOnce(ctx context.Context) (bool, error) {
	now := s.clock.Now()
	job, ok, err := s.store.ClaimMigrationJob(ctx, s.node, now, now.Add(s.cfg.Lease))
	if err != nil || !ok {
		return false, err
	}
	s.log.InfoContext(ctx, "migration job claimed", obs.FieldJob, job.ID, "node", s.node, "index", job.Index)
	r := &run{s: s, job: job, limit: newLimiter(s.clock, job.Options.BytesPerSecond, job.Options.FilesPerSecond), renewed: now}
	r.execute(ctx)
	return true, nil
}

type run struct {
	s        *Service
	job      model.MigrationJob
	client   *client
	limit    *limiter
	renewed  time.Time
	retrying bool
}

func (r *run) execute(ctx context.Context) {
	s := r.s
	c, err := newClient(Connection{URL: r.job.NexusURL, Username: r.job.Username, Password: r.job.Password}, s.transport, s.cfg.Timeout)
	if err != nil {
		r.finish(ctx, model.JobFailed, apperr.MessageOf(err))
		return
	}
	r.client = c
	for r.job.Index < len(r.job.Repos) {
		err := r.step(ctx)
		if errors.Is(err, errStopped) {
			if ctx.Err() != nil {
				r.release(ctx)
			}
			return
		}
		if err != nil {
			r.finish(ctx, model.JobFailed, apperr.MessageOf(err))
			return
		}
	}
	r.finish(ctx, model.JobSucceeded, "")
}

func (r *run) step(ctx context.Context) error {
	repo := &r.job.Repos[r.job.Index]
	if repo.Action != model.ActionImportFiles || repo.Done {
		r.job.Index++
		r.job.Token = ""
		return r.save(ctx, nil)
	}
	imp, ok := r.s.importers[repo.Format]
	if !ok {
		repo.Action, repo.Done, repo.Message = model.ActionSkipRepo, true, "format "+string(repo.Format)+" cannot be imported"
		return r.save(ctx, nil)
	}
	target, err := r.s.eng.Store().GetRepository(ctx, repo.Target)
	switch {
	case err == nil && (target.Type != model.TypeHosted || target.Format != repo.Format):
		repo.Action, repo.Done, repo.Message = model.ActionSkipRepo, true, "target "+repo.Target+" is not a hosted "+string(repo.Format)+" repository"
		return r.save(ctx, nil)
	case err != nil && (!apperr.Is(err, apperr.NotFound) || r.job.Mode != model.MigrationAssess):
		if apperr.Is(err, apperr.NotFound) {
			repo.Action, repo.Done, repo.Message = model.ActionSkipRepo, true, "target "+repo.Target+" does not exist"
			return r.save(ctx, nil)
		}
		return err
	}
	page, err := r.list(ctx, repo.Source)
	if err != nil {
		return err
	}
	var items []model.MigrationItem
	var later []Asset
	for _, a := range page.Items {
		if err := r.keepLease(ctx); err != nil {
			return err
		}
		item, err := r.handle(ctx, repo, imp, target, a)
		if errors.Is(err, errRetryLater) {
			later = append(later, a)
			continue
		}
		if err != nil {
			return err
		}
		if item != nil {
			items = append(items, *item)
		}
	}
	r.retrying = true
	defer func() { r.retrying = false }()
	for _, a := range later {
		if err := r.keepLease(ctx); err != nil {
			return err
		}
		item, err := r.handle(ctx, repo, imp, target, a)
		if err != nil {
			return err
		}
		if item != nil {
			items = append(items, *item)
		}
	}
	if page.ContinuationToken == "" {
		repo.Done = true
		r.job.Index++
		r.job.Token = ""
	} else {
		r.job.Token = page.ContinuationToken
	}
	return r.save(ctx, items)
}

func (r *run) list(ctx context.Context, source string) (AssetPage, error) {
	var lastErr error
	for attempt := 1; attempt <= listAttempts; attempt++ {
		page, err := r.client.Assets(ctx, source, r.job.Token)
		if err == nil {
			return page, nil
		}
		if ctx.Err() != nil {
			return AssetPage{}, errStopped
		}
		lastErr = err
		r.s.log.WarnContext(ctx, "listing nexus assets failed", obs.FieldJob, r.job.ID, obs.FieldRepo, source, obs.FieldAttempt, attempt, obs.FieldError, err)
		if apperr.Is(err, apperr.Forbidden) || attempt == listAttempts {
			break
		}
		if err := r.s.clock.Sleep(ctx, listRetryDelay*time.Duration(attempt)); err != nil {
			return AssetPage{}, errStopped
		}
		if err := r.keepLease(ctx); err != nil {
			return AssetPage{}, err
		}
	}
	return AssetPage{}, apperr.Wrap(apperr.CodeOf(lastErr), "list assets of "+source+": "+apperr.MessageOf(lastErr), lastErr)
}

func (r *run) keepLease(ctx context.Context) error {
	if ctx.Err() != nil {
		return errStopped
	}
	now := r.s.clock.Now()
	if now.Sub(r.renewed) < r.s.cfg.Lease/3 {
		return nil
	}
	if err := r.s.store.RenewMigrationLease(ctx, r.job.ID, r.s.node, now, now.Add(r.s.cfg.Lease)); err != nil {
		return r.lost(ctx, err)
	}
	r.renewed = now
	return nil
}

func (r *run) lost(ctx context.Context, cause error) error {
	if !apperr.Is(cause, apperr.Conflict) {
		if ctx.Err() != nil {
			return errStopped
		}
		return cause
	}
	r.s.log.InfoContext(ctx, "migration job stopped: cancelled or claimed by another replica", obs.FieldJob, r.job.ID)
	r.release(ctx)
	r.count(model.JobCancelled)
	return errStopped
}

func (r *run) release(ctx context.Context) {
	if err := r.s.store.ReleaseMigrationLease(context.WithoutCancel(ctx), r.job.ID, r.s.node, r.s.clock.Now()); err != nil {
		r.s.log.WarnContext(ctx, "release migration lease failed", obs.FieldJob, r.job.ID, obs.FieldError, err)
	}
}

func (r *run) save(ctx context.Context, items []model.MigrationItem) error {
	if ctx.Err() != nil {
		return errStopped
	}
	now := r.s.clock.Now()
	err := r.s.store.SaveMigrationProgress(ctx, model.MigrationProgress{
		JobID: r.job.ID, Owner: r.s.node, Repos: r.job.Repos, Index: r.job.Index, Token: r.job.Token,
		Items: items, At: now, LeaseUntil: now.Add(r.s.cfg.Lease),
	})
	if err != nil {
		return r.lost(ctx, err)
	}
	r.renewed = now
	return nil
}

func (r *run) count(status model.MigrationJobStatus) {
	if r.s.metrics != nil {
		r.s.metrics.MigrationJobs.WithLabelValues(string(status)).Inc()
	}
}

func (r *run) finish(ctx context.Context, status model.MigrationJobStatus, message string) {
	s := r.s
	ctx = context.WithoutCancel(ctx)
	if err := s.store.FinishMigrationJob(ctx, r.job.ID, s.node, status, message, s.clock.Now()); err != nil {
		_ = r.lost(ctx, err)
		return
	}
	r.count(status)
	totals := r.job.Totals()
	level := s.log.InfoContext
	if status == model.JobFailed {
		level = s.log.WarnContext
	}
	level(ctx, "migration job finished", obs.FieldJob, r.job.ID, obs.FieldStatus, string(status), "imported", totals.Imported,
		"skipped", totals.Skipped, "failed", totals.Failed, obs.FieldError, message)
	if s.audit != nil {
		result := "success"
		if status != model.JobSucceeded {
			result = "failure"
		}
		s.audit.Audit(ctx, model.AuditEntry{
			Actor: systemActor, Action: "migration_finish", Result: result,
			Details: map[string]any{"job_id": r.job.ID, "name": r.job.Name, "mode": r.job.Mode, "status": status, "error": message, "totals": totals},
		})
	}
}

func (r *run) countFile(target, result string) {
	if r.s.metrics != nil {
		r.s.metrics.MigrationFiles.WithLabelValues(target, result).Inc()
	}
}

func expectedSums(a Asset) engine.Checksums {
	return engine.Checksums{SHA1: strings.ToLower(a.Checksum.SHA1), SHA256: strings.ToLower(a.Checksum.SHA256)}
}

func sameContent(existing engine.Checksums, want engine.Checksums) bool {
	switch {
	case want.SHA256 != "" && existing.SHA256 != "":
		return strings.EqualFold(want.SHA256, existing.SHA256)
	case want.SHA1 != "" && existing.SHA1 != "":
		return strings.EqualFold(want.SHA1, existing.SHA1)
	}
	return false
}

func (r *run) item(repo *model.MigrationRepo, a Asset, p string, status model.MigrationItemStatus, reason string, checksum model.ChecksumResult) *model.MigrationItem {
	switch status {
	case model.ItemImported:
		repo.Counters.Imported++
	case model.ItemSkipped:
		repo.Counters.Skipped++
	case model.ItemFailed:
		repo.Counters.Failed++
	}
	r.countFile(repo.Target, string(status))
	return &model.MigrationItem{
		JobID: r.job.ID, Repository: repo.Source, Target: repo.Target, Path: p, Status: status, Reason: reason, Size: a.FileSize,
		SHA1: strings.ToLower(a.Checksum.SHA1), SHA256: strings.ToLower(a.Checksum.SHA256), Checksum: checksum, CreatedAt: r.s.clock.Now(),
	}
}

func (r *run) handle(ctx context.Context, repo *model.MigrationRepo, imp engine.Importer, target engine.Repository, a Asset) (*model.MigrationItem, error) {
	p := strings.TrimPrefix(a.Path, "/")
	if !r.retrying {
		repo.Counters.Listed++
	}
	if !r.job.Options.InWindow(a.Modified()) {
		repo.Counters.OutOfWindow++
		r.countFile(repo.Target, "out_of_window")
		return nil, nil
	}
	switch imp.ImportKind(p) {
	case engine.ImportDerived:
		repo.Counters.Derived++
		r.countFile(repo.Target, "derived")
		return nil, nil
	case engine.ImportUnsupported:
		return r.item(repo, a, p, model.ItemFailed, "path is not a valid "+string(repo.Format)+" repository path", model.ChecksumNotChecked), nil
	}
	want := expectedSums(a)
	verified := model.ChecksumMatch
	if want == (engine.Checksums{}) {
		verified = model.ChecksumUnavailable
	}
	if target.ID != 0 {
		existing, err := r.s.eng.Store().FindAsset(ctx, target.ID, p)
		switch {
		case err == nil && existing.Status == model.AssetVisible && r.job.Options.Conflict == model.ConflictSkip:
			return r.existing(repo, a, p, existing, want), nil
		case err != nil && !apperr.Is(err, apperr.NotFound):
			if ctx.Err() != nil {
				return nil, errStopped
			}
			return r.item(repo, a, p, model.ItemFailed, apperr.MessageOf(err), model.ChecksumNotChecked), nil
		}
	}
	if r.job.Mode == model.MigrationAssess {
		repo.Counters.Imported++
		repo.Counters.Bytes += a.FileSize
		return nil, nil
	}
	return r.importFile(ctx, repo, imp, target, a, p, want, verified)
}

func (r *run) existing(repo *model.MigrationRepo, a Asset, p string, existing engine.Asset, want engine.Checksums) *model.MigrationItem {
	if !sameContent(existing.Checksums, want) {
		return r.item(repo, a, p, model.ItemSkipped, "conflict: a different file already exists at this path", model.ChecksumMismatch)
	}
	if existing.UploadedBy == r.job.Actor() {
		repo.Counters.Bytes += existing.Size
		return r.item(repo, a, p, model.ItemImported, "already imported by this migration", model.ChecksumMatch)
	}
	return r.item(repo, a, p, model.ItemSkipped, "already exists with identical content", model.ChecksumMatch)
}

func (r *run) importFile(ctx context.Context, repo *model.MigrationRepo, imp engine.Importer, target engine.Repository, a Asset, p string, want engine.Checksums, verified model.ChecksumResult) (*model.MigrationItem, error) {
	if err := r.limit.file(ctx); err != nil {
		return nil, errStopped
	}
	body, err := r.client.Open(ctx, repo.Source, p)
	if err != nil {
		if ctx.Err() != nil {
			return nil, errStopped
		}
		return r.item(repo, a, p, model.ItemFailed, "download from nexus failed: "+apperr.MessageOf(err), model.ChecksumNotChecked), nil
	}
	res, err := imp.Import(ctx, engine.ImportRequest{Repo: target, Path: p, Body: r.limit.reader(ctx, body), Expected: want, Actor: r.job.Actor()})
	_ = body.Close()
	if err != nil {
		if ctx.Err() != nil {
			return nil, errStopped
		}
		if apperr.Is(err, apperr.Conflict) && !r.retrying {
			r.s.log.InfoContext(ctx, "import deferred to the end of the batch", obs.FieldJob, r.job.ID, obs.FieldRepo, repo.Target, obs.FieldPath, p, obs.FieldError, err)
			return nil, errRetryLater
		}
		if apperr.Is(err, apperr.ChecksumMismatch) {
			r.s.log.WarnContext(ctx, "imported file failed checksum verification", obs.FieldJob, r.job.ID, obs.FieldRepo, repo.Target, obs.FieldPath, p, obs.FieldError, err)
			return r.item(repo, a, p, model.ItemFailed, "checksum mismatch: "+apperr.MessageOf(err), model.ChecksumMismatch), nil
		}
		return r.item(repo, a, p, model.ItemFailed, string(apperr.CodeOf(err))+": "+apperr.MessageOf(err), model.ChecksumNotChecked), nil
	}
	if res.Derived {
		repo.Counters.Derived++
		r.countFile(repo.Target, "derived")
		return nil, nil
	}
	repo.Counters.Bytes += res.Asset.Size
	return r.item(repo, a, p, model.ItemImported, "", verified), nil
}
