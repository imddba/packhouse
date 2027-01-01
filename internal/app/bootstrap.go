package app

import (
	"context"
	"fmt"
	"strings"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/format"
)

type BootstrapOptions struct {
	AdminUsername string
	AdminPassword string
	CreateBuckets bool
	SampleRepos   bool
	Params        map[string]string
}

func (a *App) bootstrapBuckets() []string {
	prefix := a.Config.S3.BucketPrefix
	var out []string
	for _, f := range a.Formats.Formats() {
		out = append(out, engine.BucketName(prefix, f, engine.TypeHosted))
	}
	return append(out, prefix+engine.CacheBucket, prefix+engine.MetadataBucket)
}

func (a *App) Bootstrap(ctx context.Context, o BootstrapOptions) error {
	for _, b := range a.bootstrapBuckets() {
		err := a.Blobs.CheckBucket(ctx, b)
		if err == nil {
			continue
		}
		if !o.CreateBuckets {
			return fmt.Errorf("bucket %s is not available: %w", b, err)
		}
		if err := a.Blobs.CreateBucket(ctx, b); err != nil {
			return fmt.Errorf("create bucket %s: %w", b, err)
		}
		a.Logger.Info("created bucket", "bucket", b)
	}
	if o.AdminPassword != "" {
		created, err := a.Auth.EnsureAdmin(ctx, o.AdminUsername, o.AdminPassword)
		if err != nil {
			return fmt.Errorf("create admin account: %w", err)
		}
		if created {
			a.Logger.Info("created administrator account", "user", o.AdminUsername)
		}
	}
	if !o.SampleRepos {
		return nil
	}
	for _, m := range a.Formats.Modules() {
		d, ok := m.(format.Defaults)
		if !ok {
			continue
		}
		defs := d.DefaultRepositories(formatParams(o.Params, string(m.Format())))
		if err := a.ensureGroup(ctx, defs.Members, defs.Group); err != nil {
			return err
		}
	}
	a.Repos.Invalidate()
	return nil
}

func formatParams(all map[string]string, f string) map[string]string {
	out := map[string]string{}
	for k, v := range all {
		if name, ok := strings.CutPrefix(k, f+"."); ok {
			out[name] = v
		}
	}
	return out
}

func (a *App) ensureGroup(ctx context.Context, members []engine.Repository, group engine.Repository) error {
	for i, d := range members {
		m, err := a.ensureRepo(ctx, d)
		if err != nil {
			return err
		}
		group.Members = append(group.Members, engine.Member{RepositoryID: m.ID, Name: m.Name, Type: m.Type, Priority: (i + 1) * 10})
	}
	_, err := a.ensureRepo(ctx, group)
	return err
}

func (a *App) ensureRepo(ctx context.Context, r engine.Repository) (engine.Repository, error) {
	existing, err := a.Store.GetRepository(ctx, r.Name)
	if err == nil {
		return existing, nil
	}
	if !apperr.Is(err, apperr.NotFound) {
		return engine.Repository{}, err
	}
	if r.Bucket == "" {
		r.Bucket = engine.BucketName(a.Config.S3.BucketPrefix, r.Format, r.Type)
	}
	created, err := a.Store.CreateRepository(ctx, r)
	if err != nil {
		return engine.Repository{}, fmt.Errorf("create repository %s: %w", r.Name, err)
	}
	a.Logger.Info("created repository", "repo", r.Name)
	return created, nil
}
