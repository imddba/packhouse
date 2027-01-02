package engine

import (
	"context"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/obs"
)

type VersionRef struct {
	Repo    Repository
	Package Package
	Version Version
	Actor   string
}

func (e *Engine) DeleteVersion(ctx context.Context, ref VersionRef) ([]Asset, error) {
	if ref.Repo.Type != TypeHosted {
		return nil, apperr.New(apperr.Invalid, "versions can only be deleted from hosted repositories")
	}
	if ref.Version.Status == VersionPurged {
		return nil, apperr.New(apperr.NotFound, "version "+ref.Version.Version+" was purged")
	}
	assets, err := e.store.MarkVersionAssetsDeleted(ctx, ref.Version.ID, e.clock.Now(), ref.Actor)
	if err != nil {
		return nil, err
	}
	if len(assets) == 0 {
		return nil, apperr.New(apperr.NotFound, "version "+ref.Version.Version+" of "+ref.Package.Name+" has no files to delete")
	}
	e.NotifyVersion(ctx, ref.Repo, Event{Type: EventVersionDeleted, Actor: ref.Actor, Package: ref.Package.Name, Version: ref.Version.Version}, assets...)
	e.log.InfoContext(ctx, "version moved to the recycle bin", obs.FieldRepo, ref.Repo.Name, obs.FieldPackage, ref.Package.Name,
		obs.FieldVersion, ref.Version.Version, obs.FieldCount, len(assets), obs.FieldUser, ref.Actor)
	return assets, nil
}

func (e *Engine) RestoreVersion(ctx context.Context, ref VersionRef) ([]Asset, error) {
	if ref.Repo.Type != TypeHosted {
		return nil, apperr.New(apperr.Invalid, "versions can only be restored in hosted repositories")
	}
	if ref.Version.Status == VersionPurged {
		return nil, apperr.New(apperr.Conflict, "version "+ref.Version.Version+" was purged and cannot be restored").
			WithReason(apperr.VersionPurged, map[string]any{"package": ref.Package.Name, "version": ref.Version.Version})
	}
	assets, err := e.store.RestoreVersionAssets(ctx, ref.Version.ID, e.clock.Now())
	if err != nil {
		return nil, err
	}
	if len(assets) == 0 {
		return nil, apperr.New(apperr.NotFound, "no file of version "+ref.Version.Version+" of "+ref.Package.Name+" is in the recycle bin")
	}
	e.NotifyVersion(ctx, ref.Repo, Event{Type: EventVersionRestored, Actor: ref.Actor, Package: ref.Package.Name, Version: ref.Version.Version}, assets...)
	e.log.InfoContext(ctx, "version restored from the recycle bin", obs.FieldRepo, ref.Repo.Name, obs.FieldPackage, ref.Package.Name,
		obs.FieldVersion, ref.Version.Version, obs.FieldCount, len(assets), obs.FieldUser, ref.Actor)
	return assets, nil
}

func (e *Engine) NotifyVersion(ctx context.Context, repo Repository, ev Event, assets ...Asset) {
	e.notify(ctx, repo, ev, assets...)
}
