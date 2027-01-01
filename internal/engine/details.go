package engine

import (
	"context"
	"io"

	"example.com/packhouse/internal/obs"
	"example.com/packhouse/internal/pkgmeta"
)

func (e *Engine) OpenAsset(ctx context.Context, repo Repository, a Asset) (io.ReadCloser, error) {
	body, _, err := e.blobs.Get(ctx, repo.Bucket, repo.ObjectKey(a.Path), nil)
	return body, err
}

func (e *Engine) RecordDetails(ctx context.Context, repo Repository, versionID int64, extract func(context.Context) (VersionDetails, error)) error {
	ctx = context.WithoutCancel(ctx)
	d, err := extract(ctx)
	if err == nil {
		err = e.store.SaveVersionDetails(ctx, versionID, pkgmeta.Normalize(d), e.clock.Now())
	}
	result := "success"
	if err != nil {
		result = "failure"
		e.log.WarnContext(ctx, "extract package details failed", obs.FieldRepo, repo.Name, obs.FieldFormat, string(repo.Format), obs.FieldVersion, versionID, obs.FieldError, err)
	}
	if e.metrics != nil {
		e.metrics.VersionDetails.WithLabelValues(string(repo.Format), result).Inc()
	}
	return err
}

func (e *Engine) SummarizeRepositories(ctx context.Context) error {
	repos, err := e.store.ListRepositories(ctx)
	if err != nil {
		return err
	}
	for _, r := range repos {
		if r.Type != TypeHosted {
			continue
		}
		stats, err := e.store.ComputeRepositoryStats(ctx, r.ID, e.clock.Now())
		if err != nil {
			return err
		}
		if e.metrics != nil {
			e.metrics.RepositoryStats.WithLabelValues(r.Name, "packages").Set(float64(stats.Packages))
			e.metrics.RepositoryStats.WithLabelValues(r.Name, "files").Set(float64(stats.Files))
			e.metrics.RepositoryStats.WithLabelValues(r.Name, "bytes").Set(float64(stats.Bytes))
		}
		e.log.InfoContext(ctx, "summarized repository", obs.FieldRepo, r.Name, obs.FieldCount, stats.Files)
	}
	return nil
}
