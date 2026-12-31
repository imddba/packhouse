package app

import (
	"context"
	"fmt"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
)

type BootstrapOptions struct {
	AdminUsername string
	AdminPassword string
	CreateBuckets bool
	SampleRepos   bool
	MavenUpstream string
}

func (a *App) Bootstrap(ctx context.Context, o BootstrapOptions) error {
	prefix := a.Config.S3.BucketPrefix
	buckets := []string{prefix + "maven-hosted", prefix + "cache", prefix + "meta"}
	for _, b := range buckets {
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
	upstream := o.MavenUpstream
	if upstream == "" {
		upstream = "https://repo1.maven.org/maven2/"
	}
	defs := []engine.Repository{
		{
			Name: "maven-releases", Format: engine.FormatMaven, Type: engine.TypeHosted, Bucket: prefix + "maven-hosted",
			Config: engine.RepoConfig{Visibility: engine.VisibilityPublic, WritePolicy: engine.WriteDenyRedeploy, VersionPolicy: engine.VersionRelease},
		},
		{
			Name: "maven-snapshots", Format: engine.FormatMaven, Type: engine.TypeHosted, Bucket: prefix + "maven-hosted",
			Config: engine.RepoConfig{Visibility: engine.VisibilityPublic, WritePolicy: engine.WriteAllowRedeploy, VersionPolicy: engine.VersionSnapshot},
		},
		{
			Name: "maven-central", Format: engine.FormatMaven, Type: engine.TypeProxy, Bucket: prefix + "cache",
			Config: engine.RepoConfig{Visibility: engine.VisibilityPublic, Proxy: &engine.ProxyConfig{UpstreamURL: upstream, Mode: engine.ProxyOnline}},
		},
	}
	byName := map[string]engine.Repository{}
	for _, d := range defs {
		r, err := a.ensureRepo(ctx, d)
		if err != nil {
			return err
		}
		byName[r.Name] = r
	}
	group := engine.Repository{
		Name: "maven-public", Format: engine.FormatMaven, Type: engine.TypeGroup,
		Config: engine.RepoConfig{Visibility: engine.VisibilityPublic, Group: &engine.GroupConfig{WriteMember: "maven-releases"}},
	}
	for i, n := range []string{"maven-releases", "maven-snapshots", "maven-central"} {
		m := byName[n]
		group.Members = append(group.Members, engine.Member{RepositoryID: m.ID, Name: m.Name, Type: m.Type, Priority: (i + 1) * 10})
	}
	if _, err := a.ensureRepo(ctx, group); err != nil {
		return err
	}
	a.Repos.Invalidate()
	return nil
}

func (a *App) ensureRepo(ctx context.Context, r engine.Repository) (engine.Repository, error) {
	existing, err := a.Store.GetRepository(ctx, r.Name)
	if err == nil {
		return existing, nil
	}
	if !apperr.Is(err, apperr.NotFound) {
		return engine.Repository{}, err
	}
	created, err := a.Store.CreateRepository(ctx, r)
	if err != nil {
		return engine.Repository{}, fmt.Errorf("create repository %s: %w", r.Name, err)
	}
	a.Logger.Info("created repository", "repo", r.Name)
	return created, nil
}
