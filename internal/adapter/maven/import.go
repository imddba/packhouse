package maven

import (
	"bytes"
	"context"
	"encoding/json"
	"io"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/model"
)

var _ engine.Importer = (*Adapter)(nil)

func (a *Adapter) ImportKind(p string) engine.ImportKind {
	mp, err := Parse(p)
	if err != nil {
		return engine.ImportUnsupported
	}
	switch mp.Kind {
	case KindChecksum:
		return engine.ImportDerived
	case KindMetadata:
		if mp.MetaVer != "" {
			return engine.ImportDerived
		}
		return engine.ImportFile
	case KindArtifact:
		return engine.ImportFile
	}
	return engine.ImportUnsupported
}

func (a *Adapter) Import(ctx context.Context, req engine.ImportRequest) (engine.ImportResult, error) {
	if req.Repo.Type != engine.TypeHosted || req.Repo.Format != model.FormatMaven {
		return engine.ImportResult{}, apperr.New(apperr.Invalid, "imports need a hosted Maven repository")
	}
	mp, err := Parse(req.Path)
	if err != nil {
		return engine.ImportResult{}, err
	}
	switch mp.Kind {
	case KindChecksum:
		return engine.ImportResult{Derived: true}, nil
	case KindMetadata:
		return a.importMetadata(ctx, req, mp)
	case KindArtifact:
		as, err := a.importArtifact(ctx, req, mp)
		return engine.ImportResult{Asset: as}, err
	}
	return engine.ImportResult{}, apperr.New(apperr.Invalid, "cannot import a directory")
}

func (a *Adapter) importMetadata(ctx context.Context, req engine.ImportRequest, mp Path) (engine.ImportResult, error) {
	if mp.MetaVer != "" {
		return engine.ImportResult{Derived: true}, nil
	}
	body, err := io.ReadAll(io.LimitReader(req.Body, maxSmallBody+1))
	if err != nil {
		return engine.ImportResult{}, apperr.Wrap(apperr.Unavailable, "read metadata", err)
	}
	if len(body) > maxSmallBody {
		return engine.ImportResult{}, apperr.New(apperr.TooLarge, "metadata file too large")
	}
	if !bytes.Contains(body, []byte("<plugins>")) {
		return engine.ImportResult{Derived: true}, nil
	}
	if _, err := ParseMetadata(body); err != nil {
		return engine.ImportResult{}, err
	}
	as, err := a.eng.Put(ctx, engine.PutRequest{
		Repo: req.Repo, Path: mp.Raw, Body: bytes.NewReader(body), ContentType: "application/xml",
		Mutable: true, Actor: req.Actor, Expected: req.Expected, Import: true,
	})
	return engine.ImportResult{Asset: as}, err
}

func (a *Adapter) importArtifact(ctx context.Context, req engine.ImportRequest, mp Path) (engine.Asset, error) {
	if err := checkVersionPolicy(req.Repo, mp.Coord); err != nil {
		return engine.Asset{}, err
	}
	meta, _ := json.Marshal(map[string]string{"group_id": mp.Coord.GroupID, "artifact_id": mp.Coord.ArtifactID})
	return a.eng.Put(ctx, engine.PutRequest{
		Repo:        req.Repo,
		Path:        mp.Raw,
		Body:        req.Body,
		ContentType: contentType(mp.Raw),
		Coordinates: &engine.Coordinates{
			Package:   mp.Coord.PackageName(),
			Namespace: mp.Coord.GroupID,
			Version:   mp.Coord.Version,
			Metadata:  meta,
		},
		Mutable:  mp.Coord.Snapshot && mp.Coord.Timestamp == "",
		Actor:    req.Actor,
		Expected: req.Expected,
		Import:   true,
	})
}
