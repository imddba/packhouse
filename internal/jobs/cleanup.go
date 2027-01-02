package jobs

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/format"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
)

const (
	maxPolicyName      = 200
	maxExcludePatterns = 100
	packageBatch       = 200
	day                = 24 * time.Hour
)

type Candidate struct {
	Package        string
	Version        string
	Path           string
	Files          int
	Size           int64
	Since          time.Time
	LastDownloaded *time.Time
	versionID      int64
}

type Preview struct {
	Items     []Candidate
	Total     int64
	Bytes     int64
	Truncated bool
}

type PolicyList struct {
	Policies []model.CleanupPolicy
	Default  *model.CleanupRules
}

func (s *Service) DefaultRules(repo model.Repository) *model.CleanupRules {
	if repo.Type != model.TypeProxy || s.cfg.ProxyDefaultDays <= 0 {
		return nil
	}
	return &model.CleanupRules{NotDownloadedDays: s.cfg.ProxyDefaultDays}
}

func validateRules(repo model.Repository, r *model.CleanupRules) error {
	if r.OlderThanDays < 0 || r.NotDownloadedDays < 0 || r.KeepLatest < 0 || r.MaxCacheBytes < 0 || r.MinKeep < 0 {
		return apperr.New(apperr.Invalid, "rule values must not be negative")
	}
	switch r.ReleaseType {
	case model.ReleaseStable, model.ReleaseSnapshot, model.ReleasePrerelease:
	default:
		return apperr.New(apperr.Invalid, "release_type must be snapshot or prerelease")
	}
	if len(r.ExcludeVersions) > maxExcludePatterns {
		return apperr.New(apperr.Invalid, "at most 100 excluded version patterns are allowed")
	}
	cleaned := r.ExcludeVersions[:0]
	for _, p := range r.ExcludeVersions {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if _, err := path.Match(p, ""); err != nil {
			return apperr.New(apperr.Invalid, "invalid version pattern "+p)
		}
		cleaned = append(cleaned, p)
	}
	r.ExcludeVersions = cleaned
	switch repo.Type {
	case model.TypeHosted:
		if r.MaxCacheBytes > 0 {
			return apperr.New(apperr.Invalid, "max_cache_bytes only applies to proxy repositories")
		}
		if r.OlderThanDays == 0 && r.NotDownloadedDays == 0 && r.KeepLatest == 0 && r.ReleaseType == model.ReleaseStable {
			return apperr.New(apperr.Invalid, "a hosted repository policy needs at least one of older_than_days, not_downloaded_days, keep_latest and release_type")
		}
	case model.TypeProxy:
		if r.KeepLatest > 0 || r.ReleaseType != model.ReleaseStable || r.MinKeep > 0 || len(r.ExcludeVersions) > 0 {
			return apperr.New(apperr.Invalid, "proxy repository policies support older_than_days, not_downloaded_days and max_cache_bytes only")
		}
		if r.OlderThanDays == 0 && r.NotDownloadedDays == 0 && r.MaxCacheBytes == 0 {
			return apperr.New(apperr.Invalid, "a proxy repository policy needs at least one of older_than_days, not_downloaded_days and max_cache_bytes")
		}
	default:
		return apperr.New(apperr.Invalid, "cleanup policies apply to hosted and proxy repositories only")
	}
	return nil
}

func normalizeName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > maxPolicyName {
		return "", apperr.New(apperr.Invalid, "name is required and must be at most 200 characters")
	}
	return name, nil
}

func (s *Service) ListPolicies(ctx context.Context, repo model.Repository) (PolicyList, error) {
	ps, err := s.store.ListCleanupPolicies(ctx, repo.ID)
	if err != nil {
		return PolicyList{}, err
	}
	out := PolicyList{Policies: ps}
	if len(ps) == 0 {
		out.Default = s.DefaultRules(repo)
	}
	return out, nil
}

func (s *Service) CreatePolicy(ctx context.Context, repo model.Repository, name string, rules model.CleanupRules, actor string) (model.CleanupPolicy, error) {
	name, err := normalizeName(name)
	if err != nil {
		return model.CleanupPolicy{}, err
	}
	if err := validateRules(repo, &rules); err != nil {
		return model.CleanupPolicy{}, err
	}
	return s.store.CreateCleanupPolicy(ctx, model.CleanupPolicy{
		RepositoryID: repo.ID, Name: name, Rules: rules, CreatedBy: actor, CreatedAt: s.clock.Now(),
	})
}

func (s *Service) GetPolicy(ctx context.Context, id int64) (model.CleanupPolicy, error) {
	return s.store.GetCleanupPolicy(ctx, id)
}

func (s *Service) UpdatePolicy(ctx context.Context, p model.CleanupPolicy, name string, rules model.CleanupRules) (model.CleanupPolicy, error) {
	name, err := normalizeName(name)
	if err != nil {
		return model.CleanupPolicy{}, err
	}
	repo, err := s.store.GetRepositoryByID(ctx, p.RepositoryID)
	if err != nil {
		return model.CleanupPolicy{}, err
	}
	if err := validateRules(repo, &rules); err != nil {
		return model.CleanupPolicy{}, err
	}
	p.Name, p.Rules = name, rules
	return s.store.UpdateCleanupPolicy(ctx, p, s.clock.Now())
}

func (s *Service) SetPolicyEnabled(ctx context.Context, p model.CleanupPolicy, enabled bool) (model.CleanupPolicy, error) {
	if enabled && p.PreviewedAt == nil {
		return model.CleanupPolicy{}, apperr.New(apperr.Conflict, "preview the files this policy deletes before enabling it")
	}
	return s.store.SetCleanupPolicyEnabled(ctx, p.ID, enabled, s.clock.Now())
}

func (s *Service) DeletePolicy(ctx context.Context, id int64) error {
	return s.store.DeleteCleanupPolicy(ctx, id)
}

func (s *Service) PreviewPolicy(ctx context.Context, p model.CleanupPolicy) (Preview, error) {
	repo, err := s.store.GetRepositoryByID(ctx, p.RepositoryID)
	if err != nil {
		return Preview{}, err
	}
	out, err := s.collectPreview(ctx, repo, p.Rules, nil)
	if err != nil {
		return Preview{}, err
	}
	if err := s.store.MarkCleanupPreviewed(ctx, p.ID, s.clock.Now()); err != nil {
		return Preview{}, err
	}
	return out, nil
}

func (s *Service) collectPreview(ctx context.Context, repo model.Repository, rules model.CleanupRules, progress func(Preview) error) (Preview, error) {
	out := Preview{Items: []Candidate{}}
	err := s.evaluate(ctx, repo, rules, true, func(c Candidate) error {
		out.Total++
		out.Bytes += c.Size
		if len(out.Items) < s.cfg.PreviewLimit {
			out.Items = append(out.Items, c)
		} else {
			out.Truncated = true
		}
		if progress != nil {
			return progress(out)
		}
		return nil
	})
	if err != nil {
		return Preview{}, err
	}
	return out, nil
}

func (s *Service) CleanupPolicies(ctx context.Context, run *Run) error {
	repos, err := s.store.ListRepositories(ctx)
	if err != nil {
		return err
	}
	policies, err := s.store.ListCleanupPolicies(ctx, 0)
	if err != nil {
		return err
	}
	byRepo := map[int64][]model.CleanupPolicy{}
	for _, p := range policies {
		byRepo[p.RepositoryID] = append(byRepo[p.RepositoryID], p)
	}
	var failures []string
	for _, repo := range repos {
		if repo.Type == model.TypeGroup {
			continue
		}
		own := byRepo[repo.ID]
		if len(own) == 0 {
			if def := s.DefaultRules(repo); def != nil {
				if err := s.applyPolicy(ctx, run, repo, model.CleanupPolicy{Name: "default", Rules: *def}); err != nil {
					if errors.Is(err, ErrStopped) || ctx.Err() != nil {
						return ErrStopped
					}
					failures = append(failures, repo.Name+": "+apperr.MessageOf(err))
				}
			}
			continue
		}
		for _, p := range own {
			if !p.Enabled {
				continue
			}
			if err := s.applyPolicy(ctx, run, repo, p); err != nil {
				if errors.Is(err, ErrStopped) || ctx.Err() != nil {
					return ErrStopped
				}
				failures = append(failures, repo.Name+"/"+p.Name+": "+apperr.MessageOf(err))
			}
		}
	}
	if len(failures) > 0 {
		return fmt.Errorf("%d cleanup policies failed: %s", len(failures), strings.Join(failures, "; "))
	}
	return nil
}

func (s *Service) applyPolicy(ctx context.Context, run *Run, repo model.Repository, p model.CleanupPolicy) error {
	var deleted, bytes int64
	err := s.evaluate(ctx, repo, p.Rules, false, func(c Candidate) error {
		if err := run.Checkpoint(ctx); err != nil {
			return err
		}
		n, size, err := s.removeCandidate(ctx, repo, c)
		if err != nil {
			run.Count("failed", 1)
			s.log.WarnContext(ctx, "cleanup deletion failed", obs.FieldJob, JobCleanup, obs.FieldRepo, repo.Name, obs.FieldPolicy, p.Name,
				obs.FieldPath, c.Path, obs.FieldVersion, c.Version, obs.FieldError, err)
			return err
		}
		deleted += n
		bytes += size
		run.Count("deleted", n)
		run.Note("bytes", size)
		return nil
	})
	if p.ID != 0 {
		if rerr := s.store.RecordCleanupRun(context.WithoutCancel(ctx), model.CleanupRun{PolicyID: p.ID, At: s.clock.Now(), Deleted: deleted, Bytes: bytes}); rerr != nil && err == nil {
			err = rerr
		}
	}
	s.log.InfoContext(ctx, "cleanup policy applied", obs.FieldJob, JobCleanup, obs.FieldRepo, repo.Name, obs.FieldPolicy, p.Name,
		obs.FieldCount, deleted, obs.FieldBytes, bytes)
	if deleted > 0 {
		s.auditSystem(context.WithoutCancel(ctx), "cleanup_policy_run", repo.Name, map[string]any{"policy": p.Name, "deleted": deleted, "bytes": bytes})
	}
	return err
}

func (s *Service) removeCandidate(ctx context.Context, repo model.Repository, c Candidate) (int64, int64, error) {
	if repo.Type == model.TypeHosted {
		assets, err := s.store.MarkVersionAssetsDeleted(ctx, c.versionID, s.clock.Now(), systemActor)
		if err != nil {
			return 0, 0, err
		}
		var size int64
		for _, a := range assets {
			size += a.Size
		}
		return int64(len(assets)), size, nil
	}
	if _, err := s.store.HideProxyEntry(ctx, repo.ID, c.Path, s.clock.Now()); err != nil {
		if apperr.Is(err, apperr.NotFound) {
			return 0, 0, nil
		}
		return 0, 0, err
	}
	if err := s.blobs.Delete(ctx, repo.Bucket, repo.ObjectKey(c.Path)); err != nil {
		return 0, 0, err
	}
	if err := s.store.DeleteProxyEntry(ctx, repo.ID, c.Path); err != nil {
		return 0, 0, err
	}
	return 1, c.Size, nil
}

func (s *Service) evaluate(ctx context.Context, repo model.Repository, rules model.CleanupRules, dryRun bool, emit func(Candidate) error) error {
	switch repo.Type {
	case model.TypeHosted:
		return s.evaluateHosted(ctx, repo, rules, emit)
	case model.TypeProxy:
		return s.evaluateProxy(ctx, repo, rules, dryRun, emit)
	}
	return apperr.New(apperr.Invalid, "cleanup policies apply to hosted and proxy repositories only")
}

func olderThan(t time.Time, now time.Time, days int) bool {
	return days > 0 && t.Before(now.Add(-time.Duration(days)*day))
}

func excluded(patterns []string, version string) bool {
	for _, p := range patterns {
		if ok, _ := path.Match(p, version); ok {
			return true
		}
	}
	return false
}

func (s *Service) releaseType(repo model.Repository, version string) model.ReleaseType {
	if v, ok := format.Capability[format.Versions](s.formats, repo.Format); ok {
		return v.ReleaseType(version)
	}
	return model.ReleaseStable
}

func (s *Service) hostedMatch(repo model.Repository, rules model.CleanupRules, v model.VersionStat, rank int, now time.Time) bool {
	if rank < rules.MinKeep || excluded(rules.ExcludeVersions, v.Version) {
		return false
	}
	if rules.KeepLatest > 0 && rank < rules.KeepLatest {
		return false
	}
	if rules.OlderThanDays > 0 && !olderThan(v.PublishedAt, now, rules.OlderThanDays) {
		return false
	}
	if rules.NotDownloadedDays > 0 {
		last := v.PublishedAt
		if v.LastDownloaded != nil && v.LastDownloaded.After(last) {
			last = *v.LastDownloaded
		}
		if !olderThan(last, now, rules.NotDownloadedDays) {
			return false
		}
	}
	if rules.ReleaseType != model.ReleaseStable && s.releaseType(repo, v.Version) != rules.ReleaseType {
		return false
	}
	return true
}

func (s *Service) evaluateHosted(ctx context.Context, repo model.Repository, rules model.CleanupRules, emit func(Candidate) error) error {
	now := s.clock.Now()
	var after int64
	for {
		if ctx.Err() != nil {
			return ErrStopped
		}
		pkgs, err := s.store.ListPackagesAfter(ctx, repo.ID, after, packageBatch)
		if err != nil || len(pkgs) == 0 {
			return err
		}
		ids := make([]int64, 0, len(pkgs))
		for _, p := range pkgs {
			ids = append(ids, p.ID)
		}
		after = ids[len(ids)-1]
		stats, err := s.store.ListVersionStats(ctx, ids)
		if err != nil {
			return err
		}
		rank, current := 0, int64(0)
		for _, v := range stats {
			if v.PackageID != current {
				rank, current = 0, v.PackageID
			}
			match := s.hostedMatch(repo, rules, v, rank, now)
			rank++
			if !match {
				continue
			}
			err := emit(Candidate{
				Package: v.Package, Version: v.Version, Files: v.Assets, Size: v.Size, Since: v.PublishedAt, LastDownloaded: v.LastDownloaded, versionID: v.VersionID,
			})
			if err != nil {
				return err
			}
		}
	}
}

func proxyCandidate(e model.ProxyEntry) Candidate {
	since := e.CreatedAt
	if !e.FetchedAt.IsZero() && e.FetchedAt.Before(since) {
		since = e.FetchedAt
	}
	return Candidate{Path: e.Path, Files: 1, Size: e.Size, Since: since, LastDownloaded: e.LastDownload}
}

func (s *Service) evaluateProxy(ctx context.Context, repo model.Repository, rules model.CleanupRules, dryRun bool, emit func(Candidate) error) error {
	now := s.clock.Now()
	removed := map[int64]bool{}
	var removedBytes int64
	if rules.OlderThanDays > 0 || rules.NotDownloadedDays > 0 {
		var after int64
		for {
			if ctx.Err() != nil {
				return ErrStopped
			}
			entries, err := s.store.ListProxyEntriesAfter(ctx, repo.ID, after, packageBatch)
			if err != nil {
				return err
			}
			if len(entries) == 0 {
				break
			}
			after = entries[len(entries)-1].ID
			for _, e := range entries {
				if e.FetchedAt.IsZero() {
					continue
				}
				c := proxyCandidate(e)
				if rules.OlderThanDays > 0 && !olderThan(c.Since, now, rules.OlderThanDays) {
					continue
				}
				last := c.Since
				if e.LastDownload != nil {
					last = *e.LastDownload
				}
				if rules.NotDownloadedDays > 0 && !olderThan(last, now, rules.NotDownloadedDays) {
					continue
				}
				if err := emit(c); err != nil {
					return err
				}
				removed[e.ID] = true
				if !e.Negative {
					removedBytes += e.Size
				}
			}
		}
	}
	if rules.MaxCacheBytes <= 0 {
		return nil
	}
	total, err := s.store.ProxyCacheSize(ctx, repo.ID)
	if err != nil {
		return err
	}
	excess := total - rules.MaxCacheBytes
	if dryRun {
		excess -= removedBytes
	}
	var cursor model.DownloadCursor
	for excess > 0 {
		if ctx.Err() != nil {
			return ErrStopped
		}
		entries, err := s.store.ListProxyEntriesByDownload(ctx, repo.ID, cursor, packageBatch)
		if err != nil || len(entries) == 0 {
			return err
		}
		last := entries[len(entries)-1]
		cursor = model.DownloadCursor{At: last.LastDownload, ID: last.ID}
		for _, e := range entries {
			if removed[e.ID] {
				continue
			}
			if err := emit(proxyCandidate(e)); err != nil {
				return err
			}
			excess -= e.Size
			if excess <= 0 {
				break
			}
		}
	}
	return nil
}
