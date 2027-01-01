package gomod

import (
	"context"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/model"
)

var _ engine.Importer = (*Adapter)(nil)

func (a *Adapter) ImportKind(p string) engine.ImportKind {
	gp, err := Parse(p)
	if err != nil {
		return engine.ImportUnsupported
	}
	switch gp.Kind {
	case KindMod, KindZip:
		return engine.ImportFile
	case KindInfo, KindList, KindLatest:
		return engine.ImportDerived
	}
	return engine.ImportUnsupported
}

func (a *Adapter) Import(ctx context.Context, req engine.ImportRequest) (engine.ImportResult, error) {
	if req.Repo.Type != engine.TypeHosted || req.Repo.Format != model.FormatGo {
		return engine.ImportResult{}, apperr.New(apperr.Invalid, "imports need a hosted Go repository")
	}
	gp, err := Parse(req.Path)
	if err != nil {
		return engine.ImportResult{}, err
	}
	pub := Publication{Module: gp.Module, Version: gp.Version, Zip: req.Body, Actor: req.Actor, Import: true, Expected: req.Expected}
	switch gp.Kind {
	case KindMod:
		as, err := a.putMod(ctx, req.Repo, pub)
		return engine.ImportResult{Asset: as}, err
	case KindZip:
		assets, err := a.publish(ctx, req.Repo, pub)
		if err != nil {
			return engine.ImportResult{}, err
		}
		return engine.ImportResult{Asset: assets[len(assets)-1]}, nil
	case KindInfo, KindList, KindLatest:
		return engine.ImportResult{Derived: true}, nil
	}
	return engine.ImportResult{}, apperr.New(apperr.Invalid, "checksum database paths cannot be imported")
}
