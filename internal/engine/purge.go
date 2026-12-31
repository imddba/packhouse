package engine

import (
	"context"
	"slices"
	"strings"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/obs"
)

type PurgeRequest struct {
	Repo    Repository
	Path    string
	Package string
	Version string
	Actor   string
	Reason  string
	Deny    bool
}

type PurgeResult struct {
	Assets        []EventAsset
	Package       string
	Version       string
	VersionPurged bool
	Denied        bool
}

func purgeFilePath(raw string) (string, error) {
	p, err := CleanPath(raw)
	if err != nil {
		return "", err
	}
	if p == "" || strings.HasSuffix(p, "/") {
		return "", apperr.New(apperr.Invalid, "path must name a file")
	}
	return p, nil
}

func (e *Engine) PurgeAsset(ctx context.Context, req PurgeRequest) (PurgeResult, error) {
	repo := req.Repo
	if repo.Type != TypeHosted {
		return PurgeResult{}, apperr.New(apperr.Invalid, "files can only be purged from hosted repositories")
	}
	p, err := purgeFilePath(req.Path)
	if err != nil {
		return PurgeResult{}, err
	}
	a, err := e.store.FindAsset(ctx, repo.ID, p)
	if err != nil {
		return PurgeResult{}, err
	}
	ctx = context.WithoutCancel(ctx)
	marked, err := e.store.MarkAssetPurging(ctx, repo.ID, a.ID, e.clock.Now())
	if err != nil {
		return PurgeResult{}, err
	}
	if err := e.removePurged(ctx, repo, []Asset{marked}); err != nil {
		return PurgeResult{}, err
	}
	pkg, version := e.names(ctx, marked)
	res := PurgeResult{Assets: eventAssets(marked), Package: pkg, Version: version}
	e.notify(ctx, repo, Event{Type: EventAssetPurged, Actor: req.Actor, Reason: req.Reason, Package: pkg, Version: version}, marked)
	e.log.InfoContext(ctx, "file purged", obs.FieldRepo, repo.Name, obs.FieldPath, p, obs.FieldUser, req.Actor)
	return res, nil
}

func (e *Engine) PurgeVersion(ctx context.Context, req PurgeRequest) (PurgeResult, error) {
	repo := req.Repo
	if repo.Type != TypeHosted {
		return PurgeResult{}, apperr.New(apperr.Invalid, "versions can only be purged from hosted repositories")
	}
	if req.Package == "" || req.Version == "" {
		return PurgeResult{}, apperr.New(apperr.Invalid, "package and version are required")
	}
	pkg, err := e.store.FindPackage(ctx, repo.ID, req.Package)
	if err != nil {
		return PurgeResult{}, err
	}
	ver, err := e.store.FindVersion(ctx, pkg.ID, req.Version)
	if err != nil {
		return PurgeResult{}, err
	}
	ctx = context.WithoutCancel(ctx)
	assets, err := e.store.MarkVersionPurged(ctx, ver.ID, e.clock.Now())
	if err != nil {
		return PurgeResult{}, err
	}
	if err := e.removePurged(ctx, repo, assets); err != nil {
		return PurgeResult{}, err
	}
	res := PurgeResult{Assets: eventAssets(assets...), Package: pkg.Name, Version: ver.Version, VersionPurged: true}
	e.notify(ctx, repo, Event{Type: EventVersionPurged, Actor: req.Actor, Reason: req.Reason, Package: pkg.Name, Version: ver.Version, Assets: res.Assets})
	e.log.InfoContext(ctx, "version purged", obs.FieldRepo, repo.Name, obs.FieldPackage, pkg.Name, obs.FieldVersion, ver.Version,
		obs.FieldCount, len(assets), obs.FieldUser, req.Actor)
	return res, nil
}

func (e *Engine) removePurged(ctx context.Context, repo Repository, assets []Asset) error {
	for _, a := range assets {
		if err := e.blobs.Delete(ctx, repo.Bucket, repo.ObjectKey(a.Path)); err != nil {
			e.log.WarnContext(ctx, "delete purged object failed", obs.FieldRepo, repo.Name, obs.FieldPath, a.Path, obs.FieldError, err)
			return apperr.Wrap(apperr.Unavailable, "storage delete failed; the files stay hidden, submit the purge again to finish it", err)
		}
	}
	for _, a := range assets {
		if err := e.store.RemovePurgedAsset(ctx, repo.ID, a.ID); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) PurgeCache(ctx context.Context, req PurgeRequest) (PurgeResult, error) {
	repo := req.Repo
	if repo.Type != TypeProxy {
		return PurgeResult{}, apperr.New(apperr.Invalid, "cached files can only be purged from proxy repositories")
	}
	p, err := purgeFilePath(req.Path)
	if err != nil {
		return PurgeResult{}, err
	}
	ctx = context.WithoutCancel(ctx)
	res := PurgeResult{}
	if req.Deny {
		if err := e.addDenyPath(ctx, repo, p); err != nil {
			return PurgeResult{}, err
		}
		res.Denied = true
	}
	entry, err := e.store.HideProxyEntry(ctx, repo.ID, p, e.clock.Now())
	found := err == nil
	if err != nil && (!apperr.Is(err, apperr.NotFound) || !req.Deny) {
		return PurgeResult{}, err
	}
	if err := e.blobs.Delete(ctx, repo.Bucket, repo.ObjectKey(p)); err != nil {
		e.log.WarnContext(ctx, "delete purged cache object failed", obs.FieldRepo, repo.Name, obs.FieldPath, p, obs.FieldError, err)
		return PurgeResult{}, apperr.Wrap(apperr.Unavailable, "storage delete failed; the cached file stays hidden, submit the purge again to finish it", err)
	}
	if found {
		if err := e.store.DeleteProxyEntry(ctx, repo.ID, p); err != nil {
			return PurgeResult{}, err
		}
		if !entry.Negative {
			res.Assets = []EventAsset{{Path: p, SHA256: entry.SHA256, Size: entry.Size}}
		}
	}
	e.notify(ctx, repo, Event{Type: EventAssetPurged, Actor: req.Actor, Reason: req.Reason, Assets: []EventAsset{{Path: p, SHA256: entry.SHA256, Size: entry.Size}}})
	e.log.InfoContext(ctx, "cached file purged", obs.FieldRepo, repo.Name, obs.FieldPath, p, obs.FieldUser, req.Actor, obs.FieldDeny, req.Deny)
	return res, nil
}

func (e *Engine) addDenyPath(ctx context.Context, repo Repository, p string) error {
	current, err := e.store.GetRepositoryByID(ctx, repo.ID)
	if err != nil {
		return err
	}
	if current.Config.Proxy == nil {
		return apperr.New(apperr.Invalid, "repository has no proxy settings")
	}
	if slices.Contains(current.Config.Proxy.DenyPaths, p) {
		return nil
	}
	current.Config.Proxy.DenyPaths = append(current.Config.Proxy.DenyPaths, p)
	_, err = e.store.UpdateRepository(ctx, current)
	return err
}

func (e *Engine) deniedPath(ctx context.Context, repo Repository, p string) error {
	rule, ok := repo.Config.Proxy.Denies(p)
	if !ok {
		return nil
	}
	e.countCache(repo, "denied")
	e.log.InfoContext(ctx, "path denied by proxy deny rule", obs.FieldRule, "deny_path", obs.FieldRepo, repo.Name, obs.FieldPath, p, obs.FieldDeny, rule)
	return apperr.New(apperr.NotFound, "path is denied in this proxy repository")
}
