package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
)

func NewEventID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func eventAssets(assets ...Asset) []EventAsset {
	out := make([]EventAsset, 0, len(assets))
	for _, a := range assets {
		out = append(out, EventAsset{Path: a.Path, SHA256: a.Checksums.SHA256, Size: a.Size})
	}
	return out
}

func (e *Engine) names(ctx context.Context, a Asset) (pkg, version string) {
	if a.PackageID != nil {
		if p, err := e.store.GetPackage(ctx, *a.PackageID); err == nil {
			pkg = p.Name
		}
	}
	if a.VersionID != nil {
		if v, err := e.store.GetVersion(ctx, *a.VersionID); err == nil {
			version = v.Version
		}
	}
	return pkg, version
}

func (e *Engine) describe(ctx context.Context, ev Event, a Asset) Event {
	if e.events != nil {
		ev.Package, ev.Version = e.names(ctx, a)
	}
	return ev
}

func (e *Engine) notify(ctx context.Context, repo Repository, ev Event, assets ...Asset) {
	if e.events == nil {
		return
	}
	ev.ID = NewEventID()
	ev.OccurredAt = e.clock.Now()
	ev.Repository, ev.RepositoryType, ev.Format = repo.Name, repo.Type, repo.Format
	if ev.Assets == nil {
		ev.Assets = eventAssets(assets...)
	}
	e.events.Notify(context.WithoutCancel(ctx), ev)
}
