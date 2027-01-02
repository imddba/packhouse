package jobs

import (
	"context"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/format"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
)

const CacheActor = "proxy-cache"

type CacheIndexResult struct {
	Indexed int
	Present int
	Skipped int
	Failed  int
}

func (r *CacheIndexResult) add(o CacheIndexResult) {
	r.Indexed += o.Indexed
	r.Present += o.Present
	r.Skipped += o.Skipped
	r.Failed += o.Failed
}

func (s *Service) FlushCacheFills(ctx context.Context) (CacheIndexResult, error) {
	fills, dropped := s.eng.CacheFills().Drain()
	if dropped > 0 {
		s.countCacheIndex("dropped", dropped)
		s.log.WarnContext(ctx, "cache fills dropped because too many were pending; run reindex on the proxy repositories to index them", obs.FieldCount, dropped)
	}
	return s.IndexCache(ctx, fills, true)
}

func (s *Service) IndexCache(ctx context.Context, fills []engine.CacheFill, refresh bool) (CacheIndexResult, error) {
	byRepo := map[int64][]engine.CacheFill{}
	var order []int64
	for _, f := range fills {
		if _, ok := byRepo[f.RepositoryID]; !ok {
			order = append(order, f.RepositoryID)
		}
		byRepo[f.RepositoryID] = append(byRepo[f.RepositoryID], f)
	}
	var total CacheIndexResult
	for _, id := range order {
		repo, err := s.store.GetRepositoryByID(ctx, id)
		if apperr.Is(err, apperr.NotFound) {
			continue
		}
		if err != nil {
			return total, err
		}
		res, err := s.indexRepositoryCache(ctx, repo, byRepo[id], refresh)
		total.add(res)
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

func (s *Service) indexRepositoryCache(ctx context.Context, repo model.Repository, fills []engine.CacheFill, refresh bool) (CacheIndexResult, error) {
	var res CacheIndexResult
	idx, ok := format.Capability[format.CacheIndex](s.formats, repo.Format)
	if !ok || repo.Type != model.TypeProxy {
		res.Skipped = len(fills)
		s.countCacheIndex("skipped", res.Skipped)
		return res, nil
	}
	var refreshIDs []int64
	for _, f := range fills {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		co, ok := idx.CachedCoordinates(f.Path)
		if !ok {
			res.Skipped++
			continue
		}
		versionID, linked, err := s.store.RecordCachedFile(ctx, model.CachedFile{
			RepositoryID: repo.ID, EntryID: f.EntryID, Coordinates: co, Actor: CacheActor, At: s.clock.Now(),
		})
		switch {
		case err != nil:
			res.Failed++
			s.log.WarnContext(ctx, "index cached file failed", obs.FieldRepo, repo.Name, obs.FieldPath, f.Path, obs.FieldError, err)
		case linked:
			res.Indexed++
			if refresh && versionID != 0 && !containsID(refreshIDs, versionID) {
				refreshIDs = append(refreshIDs, versionID)
			}
		case versionID != 0:
			res.Present++
		default:
			res.Skipped++
		}
	}
	for _, id := range refreshIDs {
		s.refreshCachedVersion(ctx, repo, id)
	}
	s.countCacheIndex("indexed", res.Indexed)
	s.countCacheIndex("present", res.Present)
	s.countCacheIndex("skipped", res.Skipped)
	s.countCacheIndex("failed", res.Failed)
	return res, nil
}

func (s *Service) refreshCachedVersion(ctx context.Context, repo model.Repository, versionID int64) bool {
	det, ok := format.Capability[format.Details](s.formats, repo.Format)
	if !ok {
		return false
	}
	v, err := s.store.GetVersion(ctx, versionID)
	if err != nil {
		return false
	}
	err = det.RefreshDetails(ctx, repo, v)
	if err != nil && !apperr.Is(err, apperr.NotFound) {
		s.log.WarnContext(ctx, "extract details of cached version failed", obs.FieldRepo, repo.Name, obs.FieldVersion, v.Version, obs.FieldError, err)
	}
	return err == nil
}

func containsID(ids []int64, id int64) bool {
	for _, v := range ids {
		if v == id {
			return true
		}
	}
	return false
}

func (s *Service) countCacheIndex(result string, n int) {
	if s.metrics != nil && n > 0 {
		s.metrics.CacheIndex.WithLabelValues(result).Add(float64(n))
	}
}
