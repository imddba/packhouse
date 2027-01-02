package jobs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/format"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
)

const (
	ReindexActor  = "reindex"
	stagingMarker = ".pkg-staging-"
	phaseScan     = "scan"
	phaseRestore  = "restore"
	phaseDetails  = "details"
)

type ReindexState struct {
	Queue   []string `json:"queue,omitempty"`
	Current string   `json:"current,omitempty"`
	Phase   string   `json:"phase,omitempty"`
	After   string   `json:"after,omitempty"`
	Restore bool     `json:"restore"`
}

type ReindexRequest struct {
	Repositories []string
	Format       model.Format
	Restore      bool
}

func (s *Service) reindexTargets(ctx context.Context, req ReindexRequest) ([]string, error) {
	var out []string
	if req.Format != "" {
		if _, ok := s.formats.Module(req.Format); !ok {
			return nil, apperr.New(apperr.Invalid, "unknown format "+string(req.Format))
		}
		repos, err := s.store.ListRepositories(ctx)
		if err != nil {
			return nil, err
		}
		for _, r := range repos {
			if r.Format == req.Format && s.reindexable(r) {
				out = append(out, r.Name)
			}
		}
	}
	for _, name := range req.Repositories {
		r, err := s.store.GetRepository(ctx, strings.TrimSpace(name))
		if err != nil {
			return nil, err
		}
		if !s.reindexable(r) {
			return nil, apperr.New(apperr.Invalid, "only hosted and proxy repositories can be reindexed; "+r.Name+" is a "+string(r.Type)+" repository")
		}
		out = append(out, r.Name)
	}
	slices.Sort(out)
	out = slices.Compact(out)
	if len(out) == 0 {
		return nil, apperr.New(apperr.Invalid, "no hosted or proxy repository to reindex")
	}
	return out, nil
}

func (s *Service) reindexState(ctx context.Context, req ReindexRequest) (string, error) {
	targets, err := s.reindexTargets(ctx, req)
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(ReindexState{Queue: targets, Restore: req.Restore})
	return string(raw), err
}

func (s *Service) RequestReindex(ctx context.Context, req ReindexRequest) (model.JobLease, error) {
	state, err := s.reindexState(ctx, req)
	if err != nil {
		return model.JobLease{}, err
	}
	return s.runner.Request(ctx, JobReindex, &state)
}

func (s *Service) ReindexNow(ctx context.Context, req ReindexRequest) (model.JobLease, error) {
	state, err := s.reindexState(ctx, req)
	if err != nil {
		return model.JobLease{}, err
	}
	return s.runner.RunNow(ctx, JobReindex, &state)
}

func (s *Service) Reindex(ctx context.Context, run *Run) error {
	var st ReindexState
	if run.State() != "" {
		if err := json.Unmarshal([]byte(run.State()), &st); err != nil {
			run.SetState("")
			return apperr.Wrap(apperr.Invalid, "invalid reindex state", err)
		}
	}
	save := func() {
		raw, _ := json.Marshal(st)
		run.SetState(string(raw))
	}
	var failed []string
	for st.Current != "" || len(st.Queue) > 0 {
		if st.Current == "" {
			st.Current, st.Queue, st.Phase, st.After = st.Queue[0], st.Queue[1:], phaseScan, ""
			save()
		}
		if err := s.reindexRepository(ctx, run, &st, save); err != nil {
			if ctx.Err() != nil || errors.Is(err, ErrStopped) {
				return ErrStopped
			}
			failed = append(failed, st.Current+": "+apperr.MessageOf(err))
			s.log.WarnContext(ctx, "reindex failed", obs.FieldJob, JobReindex, obs.FieldRepo, st.Current, obs.FieldError, err)
		}
		st.Current, st.Phase, st.After = "", "", ""
		save()
		if err := run.Checkpoint(ctx); err != nil {
			return err
		}
	}
	run.SetState("")
	if len(failed) > 0 {
		return apperr.New(apperr.Internal, "reindex failed for "+strings.Join(failed, "; "))
	}
	return nil
}

func (s *Service) reindexRepository(ctx context.Context, run *Run, st *ReindexState, save func()) error {
	repo, err := s.store.GetRepository(ctx, st.Current)
	if err != nil {
		return err
	}
	if repo.Type == model.TypeProxy {
		return s.reindexCache(ctx, run, repo, st, save)
	}
	if repo.Type != model.TypeHosted {
		return apperr.New(apperr.Invalid, "only hosted and proxy repositories can be reindexed")
	}
	if st.Phase == phaseScan {
		if err := s.scanRepository(ctx, run, repo, st, save); err != nil {
			return err
		}
		st.Phase, st.After = phaseRestore, ""
		save()
		s.log.InfoContext(ctx, "repository index rebuilt from storage", obs.FieldJob, JobReindex, obs.FieldRepo, repo.Name)
	}
	if st.Phase == phaseRestore {
		if st.Restore {
			if err := s.restoreRepository(ctx, run, repo); err != nil {
				return err
			}
		}
		st.Phase, st.After = phaseDetails, ""
		save()
	}
	return s.refreshDetails(ctx, run, repo, st, save)
}

func (s *Service) reindexable(r model.Repository) bool {
	if r.Type == model.TypeProxy {
		_, ok := format.Capability[format.CacheIndex](s.formats, r.Format)
		return ok
	}
	return r.Type == model.TypeHosted
}

func (s *Service) reindexCache(ctx context.Context, run *Run, repo model.Repository, st *ReindexState, save func()) error {
	if st.Phase == phaseScan {
		after, _ := strconv.ParseInt(st.After, 10, 64)
		for {
			if err := run.Checkpoint(ctx); err != nil {
				return err
			}
			entries, err := s.store.ListProxyEntriesAfter(ctx, repo.ID, after, run.BatchSize())
			if err != nil {
				return err
			}
			if len(entries) == 0 {
				break
			}
			fills := make([]engine.CacheFill, 0, len(entries))
			for _, e := range entries {
				if !e.FetchedAt.IsZero() && !e.Negative && !e.Mutable {
					fills = append(fills, engine.CacheFill{RepositoryID: repo.ID, EntryID: e.ID, Path: e.Path})
				}
			}
			res, err := s.IndexCache(ctx, fills, false)
			if err != nil {
				return err
			}
			run.Count("indexed", int64(res.Indexed))
			run.Count("present", int64(res.Present))
			run.Count("unsupported", int64(res.Skipped))
			run.Count("failed", int64(res.Failed))
			after = entries[len(entries)-1].ID
			st.After = strconv.FormatInt(after, 10)
			save()
		}
		st.Phase, st.After = phaseDetails, ""
		save()
		s.log.InfoContext(ctx, "cached files indexed", obs.FieldJob, JobReindex, obs.FieldRepo, repo.Name)
	}
	after, _ := strconv.ParseInt(st.After, 10, 64)
	for {
		if err := run.Checkpoint(ctx); err != nil {
			return err
		}
		pkgs, err := s.store.ListPackagesAfter(ctx, repo.ID, after, packageBatch)
		if err != nil || len(pkgs) == 0 {
			return err
		}
		ids := make([]int64, 0, len(pkgs))
		for _, p := range pkgs {
			ids = append(ids, p.ID)
		}
		pruned, err := s.store.PruneUncachedVersions(ctx, ids, s.clock.Now())
		if err != nil {
			return err
		}
		run.Count("versions_pruned", pruned)
		if err := s.store.InvalidateLatest(ctx, ids); err != nil {
			return err
		}
		for _, id := range ids {
			versions, err := s.store.ListVersionKeys(ctx, id)
			if err != nil {
				return err
			}
			for _, v := range versions {
				if ctx.Err() != nil {
					return ErrStopped
				}
				if s.refreshCachedVersion(ctx, repo, v.ID) {
					run.Count("details_refreshed", 1)
				} else {
					run.Count("details_skipped", 1)
				}
			}
		}
		after = ids[len(ids)-1]
		st.After = strconv.FormatInt(after, 10)
		save()
	}
}

func (s *Service) refreshDetails(ctx context.Context, run *Run, repo model.Repository, st *ReindexState, save func()) error {
	det, ok := format.Capability[format.Details](s.formats, repo.Format)
	if !ok {
		return nil
	}
	after, _ := strconv.ParseInt(st.After, 10, 64)
	for {
		if err := run.Checkpoint(ctx); err != nil {
			return err
		}
		pkgs, err := s.store.ListPackagesAfter(ctx, repo.ID, after, packageBatch)
		if err != nil || len(pkgs) == 0 {
			return err
		}
		ids := make([]int64, 0, len(pkgs))
		for _, p := range pkgs {
			ids = append(ids, p.ID)
		}
		stats, err := s.store.ListVersionStats(ctx, ids)
		if err != nil {
			return err
		}
		for _, v := range stats {
			if ctx.Err() != nil {
				return ErrStopped
			}
			err := det.RefreshDetails(ctx, repo, model.Version{ID: v.VersionID, PackageID: v.PackageID, Version: v.Version, Status: v.Status})
			switch {
			case err == nil:
				run.Count("details_refreshed", 1)
			case apperr.Is(err, apperr.NotFound):
				run.Count("details_skipped", 1)
			default:
				run.Count("details_failed", 1)
			}
		}
		after = ids[len(ids)-1]
		st.After = strconv.FormatInt(after, 10)
		save()
	}
}

func (s *Service) scanRepository(ctx context.Context, run *Run, repo model.Repository, st *ReindexState, save func()) error {
	imp, ok := format.Capability[format.Importer](s.formats, repo.Format)
	if !ok {
		return apperr.New(apperr.Invalid, "format "+string(repo.Format)+" cannot be reindexed")
	}
	prefix := repo.Name + "/"
	rctx := engine.WithReindex(ctx)
	for {
		if err := run.Checkpoint(ctx); err != nil {
			return err
		}
		page, err := s.blobs.List(ctx, repo.Bucket, prefix, st.After, run.BatchSize())
		if err != nil {
			return err
		}
		for _, obj := range page.Objects {
			if ctx.Err() != nil {
				return ErrStopped
			}
			s.indexObject(rctx, run, repo, imp, strings.TrimPrefix(obj.Key, prefix))
			st.After = obj.Key
		}
		save()
		if !page.Truncated || len(page.Objects) == 0 {
			return nil
		}
	}
}

func (s *Service) indexObject(ctx context.Context, run *Run, repo model.Repository, imp engine.Importer, p string) {
	if strings.Contains(p, stagingMarker) {
		run.Count("skipped", 1)
		return
	}
	if _, err := s.store.FindAsset(ctx, repo.ID, p); err == nil {
		run.Count("present", 1)
		return
	}
	switch imp.ImportKind(p) {
	case engine.ImportDerived:
		run.Count("derived", 1)
		return
	case engine.ImportUnsupported:
		run.Count("unsupported", 1)
		s.log.InfoContext(ctx, "object is not a file of this format; skipped", obs.FieldJob, JobReindex, obs.FieldRepo, repo.Name, obs.FieldPath, p)
		return
	}
	body, _, err := s.blobs.Get(ctx, repo.Bucket, repo.ObjectKey(p), nil)
	if err != nil {
		run.Count("failed", 1)
		s.log.WarnContext(ctx, "read object for reindex failed", obs.FieldJob, JobReindex, obs.FieldRepo, repo.Name, obs.FieldPath, p, obs.FieldError, err)
		return
	}
	res, err := imp.Import(ctx, engine.ImportRequest{Repo: repo, Path: p, Body: body, Actor: ReindexActor})
	_ = body.Close()
	switch {
	case err != nil:
		run.Count("failed", 1)
		s.log.WarnContext(ctx, "reindex of object failed", obs.FieldJob, JobReindex, obs.FieldRepo, repo.Name, obs.FieldPath, p, obs.FieldError, err)
	case res.Derived:
		run.Count("derived", 1)
	default:
		run.Count("indexed", 1)
	}
}

func (s *Service) restoreRepository(ctx context.Context, run *Run, repo model.Repository) error {
	key, err := s.LatestExport(ctx)
	if apperr.Is(err, apperr.NotFound) {
		run.Count("restore_skipped", 1)
		s.log.WarnContext(ctx, "no metadata export to restore from", obs.FieldJob, JobReindex, obs.FieldRepo, repo.Name)
		return nil
	}
	if err != nil {
		return err
	}
	r, err := s.OpenExport(ctx, key)
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	run.Report(s.cfg.MetadataBucket + "/" + key)
	for {
		if err := run.Checkpoint(ctx); err != nil {
			return err
		}
		p, ok, err := r.Next()
		if err != nil {
			return apperr.Wrap(apperr.Invalid, "read metadata export "+key, err)
		}
		if !ok {
			return nil
		}
		if p.Repository != repo.Name {
			continue
		}
		if err := s.restorePackage(ctx, run, repo, p); err != nil {
			return err
		}
	}
}

func (s *Service) restorePackage(ctx context.Context, run *Run, repo model.Repository, p ExportPackage) error {
	pkg, err := s.store.FindPackage(ctx, repo.ID, p.Name)
	if apperr.Is(err, apperr.NotFound) {
		run.Count("restore_missing_packages", 1)
		return nil
	}
	if err != nil {
		return err
	}
	rebuilt := false
	for _, v := range p.Versions {
		current, err := s.store.FindVersion(ctx, pkg.ID, v.Version)
		switch {
		case err == nil && current.PublishedBy != ReindexActor:
			continue
		case err != nil && !apperr.Is(err, apperr.NotFound):
			return err
		case err != nil && v.Status != model.VersionPurged:
			run.Count("restore_missing_versions", 1)
			continue
		}
		if err := s.store.RestoreVersion(ctx, model.VersionRestore{
			PackageID: pkg.ID, Version: v.Version, Status: v.Status, Metadata: v.Metadata, PublishedBy: v.PublishedBy, PublishedAt: v.PublishedAt, Now: s.clock.Now(),
		}); err != nil {
			return err
		}
		rebuilt = true
		run.Count("versions_restored", 1)
	}
	if len(p.Metadata) == 0 || (!rebuilt && len(pkg.Metadata) > 2) || bytes.Equal(pkg.Metadata, p.Metadata) {
		return nil
	}
	pkg, err = s.store.FindPackage(ctx, repo.ID, p.Name)
	if err != nil {
		return err
	}
	if _, err := s.store.UpdatePackageMetadata(ctx, pkg.ID, pkg.Revision, p.Metadata, s.clock.Now()); err != nil {
		return err
	}
	run.Count("packages_restored", 1)
	return nil
}
