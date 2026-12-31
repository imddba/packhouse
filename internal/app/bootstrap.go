package app

import (
	"context"
	"fmt"

	"example.com/packhouse/internal/adapter/gomod"
	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
)

type BootstrapOptions struct {
	AdminUsername string
	AdminPassword string
	CreateBuckets bool
	SampleRepos   bool
	MavenUpstream string
	GoUpstream    string
	GoSumDBURL    string
}

func (a *App) Bootstrap(ctx context.Context, o BootstrapOptions) error {
	prefix := a.Config.S3.BucketPrefix
	buckets := []string{prefix + "maven-hosted", prefix + "go-hosted", prefix + "cache", prefix + "meta"}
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
	if err := a.bootstrapMaven(ctx, prefix, o.MavenUpstream); err != nil {
		return err
	}
	if err := a.bootstrapGo(ctx, prefix, o.GoUpstream, o.GoSumDBURL); err != nil {
		return err
	}
	a.Repos.Invalidate()
	return nil
}

func (a *App) bootstrapMaven(ctx context.Context, prefix, upstream string) error {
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
	group := engine.Repository{
		Name: "maven-public", Format: engine.FormatMaven, Type: engine.TypeGroup,
		Config: engine.RepoConfig{Visibility: engine.VisibilityPublic, Group: &engine.GroupConfig{WriteMember: "maven-releases"}},
	}
	return a.ensureGroup(ctx, defs, group)
}

func (a *App) bootstrapGo(ctx context.Context, prefix, upstream, sumdb string) error {
	if upstream == "" {
		upstream = gomod.DefaultUpstream
	}
	defs := []engine.Repository{
		{
			Name: "go-hosted", Format: engine.FormatGo, Type: engine.TypeHosted, Bucket: prefix + "go-hosted",
			Config: engine.RepoConfig{Visibility: engine.VisibilityPublic, WritePolicy: engine.WriteDenyRedeploy, VersionPolicy: engine.VersionMixed},
		},
		{
			Name: "go-proxy", Format: engine.FormatGo, Type: engine.TypeProxy, Bucket: prefix + "cache",
			Config: engine.RepoConfig{Visibility: engine.VisibilityPublic, Proxy: &engine.ProxyConfig{UpstreamURL: upstream, Mode: engine.ProxyOnline, SumDBURL: sumdb}},
		},
	}
	group := engine.Repository{
		Name: "go-group", Format: engine.FormatGo, Type: engine.TypeGroup,
		Config: engine.RepoConfig{Visibility: engine.VisibilityPublic, Group: &engine.GroupConfig{WriteMember: "go-hosted"}},
	}
	return a.ensureGroup(ctx, defs, group)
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
	created, err := a.Store.CreateRepository(ctx, r)
	if err != nil {
		return engine.Repository{}, fmt.Errorf("create repository %s: %w", r.Name, err)
	}
	a.Logger.Info("created repository", "repo", r.Name)
	return created, nil
}
