package npm

import (
	"context"
	"io"
	"maps"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/model"
)

func (a *Adapter) ImportKind(p string) engine.ImportKind {
	route, err := ParseRoute(p)
	if err != nil {
		return engine.ImportUnsupported
	}
	switch route.Kind {
	case KindTarball, KindPackument:
		return engine.ImportFile
	}
	return engine.ImportUnsupported
}

func (a *Adapter) Import(ctx context.Context, req engine.ImportRequest) (engine.ImportResult, error) {
	if req.Repo.Type != engine.TypeHosted || req.Repo.Format != model.FormatNpm {
		return engine.ImportResult{}, apperr.New(apperr.Invalid, "imports need a hosted npm repository")
	}
	route, err := ParseRoute(req.Path)
	if err != nil {
		return engine.ImportResult{}, err
	}
	switch route.Kind {
	case KindTarball:
		asset, err := a.publishTarball(ctx, req.Repo, tarballUpload{Want: route.Name, File: route.File, Body: req.Body, Expected: req.Expected, Actor: req.Actor, Import: true})
		return engine.ImportResult{Asset: asset}, err
	case KindPackument:
		return engine.ImportResult{Derived: true}, a.importDocument(ctx, req.Repo, route.Name, req.Body)
	}
	return engine.ImportResult{}, apperr.New(apperr.Invalid, "only package documents and tarballs can be imported")
}

func (a *Adapter) importDocument(ctx context.Context, repo engine.Repository, n Name, body io.Reader) error {
	raw, err := io.ReadAll(io.LimitReader(body, maxPackument+1))
	if err != nil {
		return apperr.Wrap(apperr.Unavailable, "read package document", err)
	}
	if len(raw) > maxPackument {
		return apperr.New(apperr.TooLarge, "package document is too large")
	}
	doc, err := parseDocument(raw)
	if err != nil {
		return apperr.Wrap(apperr.Invalid, apperr.MessageOf(err), err)
	}
	store := a.eng.Store()
	pkg, err := store.FindPackage(ctx, repo.ID, n.Full)
	if apperr.Is(err, apperr.NotFound) {
		return apperr.New(apperr.Conflict, "no version of "+n.Full+" is imported yet; its dist-tags, publish times and deprecations are applied when the import runs again")
	}
	if err != nil {
		return err
	}
	stash := nexusMeta{Time: map[string]string{}, Deprecated: map[string]string{}}
	for v, manifest := range doc.Versions {
		if t, ok := doc.Times[v]; ok {
			stash.Time[v] = t
		}
		if msg, ok := deprecation(manifest); ok && msg != "" {
			stash.Deprecated[v] = msg
		}
	}
	err = a.updateMeta(ctx, repo, n.Full, func(m *packageMeta) bool {
		maps.Copy(m.DistTags, doc.Tags)
		m.Nexus = &stash
		return true
	})
	if err != nil {
		return err
	}
	versions, err := store.ListVersions(ctx, pkg.ID)
	if err != nil {
		return err
	}
	for _, v := range versions {
		if err := a.applyImported(ctx, v, stash); err != nil {
			return err
		}
	}
	return nil
}

func (a *Adapter) applyNexusStash(ctx context.Context, repo engine.Repository, n Name, version string, asset engine.Asset) error {
	if asset.VersionID == nil {
		return nil
	}
	store := a.eng.Store()
	pkg, err := store.FindPackage(ctx, repo.ID, n.Full)
	if err != nil {
		return err
	}
	meta := parseMeta(pkg.Metadata)
	if meta.Nexus == nil {
		return nil
	}
	v, err := store.GetVersion(ctx, *asset.VersionID)
	if err != nil {
		return err
	}
	return a.applyImported(ctx, v, *meta.Nexus)
}

func (a *Adapter) applyImported(ctx context.Context, v engine.Version, stash nexusMeta) error {
	if msg, ok := stash.Deprecated[v.Version]; ok && v.Status != model.VersionDeprecated {
		if err := a.deprecate(ctx, v, msg); err != nil {
			return err
		}
	}
	t, err := time.Parse(time.RFC3339Nano, stash.Time[v.Version])
	if err != nil || t.Equal(v.PublishedAt) {
		return nil
	}
	_, err = a.eng.Store().UpdateVersion(ctx, engine.VersionUpdate{ID: v.ID, PublishedAt: &t, Now: a.eng.Clock().Now()})
	return err
}
