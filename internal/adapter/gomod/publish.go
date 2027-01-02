package gomod

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
	modzip "golang.org/x/mod/zip"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
)

const (
	maxModFile  = modzip.MaxGoMod
	contentMod  = "text/plain; charset=utf-8"
	contentZip  = "application/zip"
	contentJSON = "application/json"
)

type Publication struct {
	Module   string
	Version  string
	Mod      []byte
	Zip      io.Reader
	Actor    string
	Import   bool
	Expected engine.Checksums
}

func CheckModuleVersion(mod, version string) error {
	if version == "" || module.CanonicalVersion(version) != version {
		return apperr.New(apperr.Invalid, fmt.Sprintf("version %q is not a canonical semantic version such as v1.2.3", version))
	}
	if err := module.Check(mod, version); err != nil {
		return apperr.New(apperr.Invalid, err.Error())
	}
	if semver.Build(version) == "+incompatible" {
		_, pathMajor, _ := module.SplitPathVersion(mod)
		if major := semver.Major(version); pathMajor != "" || major == "v0" || major == "v1" {
			return apperr.New(apperr.Invalid, "+incompatible is only valid for v2 or later versions of a module path without a major version suffix")
		}
	}
	return nil
}

func CheckModFile(mod string, data []byte) error {
	if len(data) > maxModFile {
		return apperr.New(apperr.TooLarge, "go.mod is too large")
	}
	f, err := modfile.ParseLax("go.mod", data, nil)
	if err != nil {
		return apperr.New(apperr.Invalid, "go.mod is invalid: "+err.Error())
	}
	if f.Module == nil {
		return apperr.New(apperr.Invalid, "go.mod has no module directive")
	}
	if f.Module.Mod.Path != mod {
		return apperr.New(apperr.Invalid, fmt.Sprintf("go.mod declares module %q but the upload is for %q", f.Module.Mod.Path, mod))
	}
	return nil
}

func SynthesizedMod(mod string) []byte {
	return []byte("module " + modfile.AutoQuote(mod) + "\n")
}

func InspectZip(mod, version, file string) ([]byte, bool, error) {
	m := module.Version{Path: mod, Version: version}
	if _, err := modzip.CheckZip(m, file); err != nil {
		return nil, false, apperr.New(apperr.Invalid, "invalid module zip: "+err.Error())
	}
	zr, err := zip.OpenReader(file)
	if err != nil {
		return nil, false, apperr.New(apperr.Invalid, "invalid module zip: "+err.Error())
	}
	defer func() { _ = zr.Close() }()
	name := mod + "@" + version + "/go.mod"
	for _, f := range zr.File {
		if f.Name != name {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, false, apperr.New(apperr.Invalid, "invalid module zip: "+err.Error())
		}
		data, err := io.ReadAll(io.LimitReader(rc, maxModFile+1))
		_ = rc.Close()
		if err != nil {
			return nil, false, apperr.New(apperr.Invalid, "invalid module zip: "+err.Error())
		}
		if err := CheckModFile(mod, data); err != nil {
			return nil, false, err
		}
		if strings.HasSuffix(version, "+incompatible") {
			return nil, false, apperr.New(apperr.Invalid, "a +incompatible version must not contain a go.mod file")
		}
		return data, true, nil
	}
	return nil, false, nil
}

func zipLimit(repo engine.Repository) int64 {
	limit := int64(modzip.MaxZipFile)
	if repo.Config.MaxFileSize > 0 && repo.Config.MaxFileSize < limit {
		limit = repo.Config.MaxFileSize
	}
	return limit
}

func spool(body io.Reader, limit int64) (*os.File, error) {
	f, err := os.CreateTemp("", "packhouse-gomod-*.zip")
	if err != nil {
		return nil, apperr.Wrap(apperr.Internal, "create temporary file", err)
	}
	n, err := io.Copy(f, io.LimitReader(body, limit+1))
	if err == nil && n > limit {
		err = apperr.New(apperr.TooLarge, "module zip is too large")
	}
	if err != nil {
		discard(f)
		var ae *apperr.Error
		if errors.As(err, &ae) {
			return nil, ae
		}
		return nil, apperr.Wrap(apperr.Invalid, "read request body", err)
	}
	return f, nil
}

func discard(f *os.File) {
	_ = f.Close()
	_ = os.Remove(f.Name())
}

func (a *Adapter) checkUnpublished(ctx context.Context, repo engine.Repository, mod, version, zipPath string) error {
	_, err := a.eng.FindVisibleAsset(ctx, repo, zipPath)
	switch {
	case err == nil:
		if repo.Config.WritePolicy == engine.WriteAllowRedeploy {
			return nil
		}
		return apperr.New(apperr.Conflict, "this version is already published and the repository does not allow redeployment").
			WithReason(apperr.VersionExists, map[string]any{"repository": repo.Name, "package": mod, "version": version, "path": zipPath})
	case apperr.Is(err, apperr.NotFound):
		return nil
	}
	return err
}

func (a *Adapter) PutMod(ctx context.Context, repo engine.Repository, mod, version string, body io.Reader, actor string) (engine.Asset, error) {
	as, err := a.putMod(ctx, repo, Publication{Module: mod, Version: version, Zip: body, Actor: actor})
	a.countPublish(repo, "mod", err)
	return as, err
}

func (a *Adapter) putMod(ctx context.Context, repo engine.Repository, pub Publication) (engine.Asset, error) {
	mod, version := pub.Module, pub.Version
	if err := CheckModuleVersion(mod, version); err != nil {
		return engine.Asset{}, err
	}
	data, err := io.ReadAll(io.LimitReader(pub.Zip, maxModFile+1))
	if err != nil {
		return engine.Asset{}, apperr.Wrap(apperr.Invalid, "read request body", err)
	}
	if err := CheckModFile(mod, data); err != nil {
		return engine.Asset{}, err
	}
	modPath, _ := FilePath(mod, version, ".mod")
	zipPath, _ := FilePath(mod, version, ".zip")
	if err := a.checkUnpublished(ctx, repo, mod, version, zipPath); err != nil {
		return engine.Asset{}, err
	}
	if !pub.Import {
		if err := a.checkModuleName(ctx, repo, mod, modPath); err != nil {
			return engine.Asset{}, err
		}
	}
	return a.putFile(ctx, repo, pub, modPath, bytes.NewReader(data), contentMod, true, pub.Expected)
}

func (a *Adapter) Publish(ctx context.Context, repo engine.Repository, pub Publication) ([]engine.Asset, error) {
	assets, err := a.publish(ctx, repo, pub)
	a.countPublish(repo, "zip", err)
	if err == nil {
		a.log.InfoContext(ctx, "published go module", obs.FieldRepo, repo.Name, "module", pub.Module, "version", pub.Version, obs.FieldUser, pub.Actor)
	}
	return assets, err
}

func (a *Adapter) publish(ctx context.Context, repo engine.Repository, pub Publication) ([]engine.Asset, error) {
	mod, version := pub.Module, pub.Version
	if err := CheckModuleVersion(mod, version); err != nil {
		return nil, err
	}
	if pub.Mod != nil {
		if err := CheckModFile(mod, pub.Mod); err != nil {
			return nil, err
		}
	}
	modPath, _ := FilePath(mod, version, ".mod")
	zipPath, _ := FilePath(mod, version, ".zip")
	if err := a.checkUnpublished(ctx, repo, mod, version, zipPath); err != nil {
		return nil, err
	}
	if !pub.Import {
		if err := a.checkModuleName(ctx, repo, mod, modPath); err != nil {
			return nil, err
		}
	}
	tmp, err := spool(pub.Zip, zipLimit(repo))
	if err != nil {
		return nil, err
	}
	defer discard(tmp)
	zipMod, hasMod, err := InspectZip(mod, version, tmp.Name())
	if err != nil {
		return nil, err
	}
	modBody, err := a.modToStore(ctx, repo, mod, modPath, pub.Mod, zipMod, hasMod)
	if err != nil {
		return nil, err
	}
	var out []engine.Asset
	if modBody != nil {
		as, err := a.putFile(ctx, repo, pub, modPath, bytes.NewReader(modBody), contentMod, true, engine.Checksums{})
		if err != nil {
			return nil, err
		}
		out = append(out, as)
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return nil, apperr.Wrap(apperr.Internal, "rewind temporary file", err)
	}
	as, err := a.putFile(ctx, repo, pub, zipPath, tmp, contentZip, false, pub.Expected)
	if err != nil {
		return nil, err
	}
	goMod := pub.Mod
	if goMod == nil && hasMod {
		goMod = zipMod
	}
	if goMod == nil {
		goMod = modBody
	}
	a.recordZipDetails(ctx, repo, as, tmp.Name(), pub, goMod)
	return append(out, as), nil
}

func (a *Adapter) modToStore(ctx context.Context, repo engine.Repository, mod, modPath string, given, zipMod []byte, hasMod bool) ([]byte, error) {
	mismatch := apperr.New(apperr.Invalid, "the .mod file does not match the go.mod inside the module zip")
	if given != nil {
		if hasMod && !bytes.Equal(given, zipMod) {
			return nil, mismatch
		}
		return given, nil
	}
	stored, _, err := a.eng.ReadHosted(ctx, repo, modPath, maxModFile)
	switch {
	case err == nil:
		if hasMod && !bytes.Equal(stored, zipMod) {
			return nil, mismatch
		}
		return nil, nil
	case !apperr.Is(err, apperr.NotFound):
		return nil, err
	case hasMod:
		return zipMod, nil
	}
	return SynthesizedMod(mod), nil
}

func (a *Adapter) putFile(ctx context.Context, repo engine.Repository, pub Publication, p string, body io.Reader, contentType string, mutable bool, expected engine.Checksums) (engine.Asset, error) {
	meta, _ := json.Marshal(map[string]string{"module": pub.Module})
	return a.eng.Put(ctx, engine.PutRequest{
		Repo:        repo,
		Path:        p,
		Body:        body,
		ContentType: contentType,
		Coordinates: &engine.Coordinates{Package: pub.Module, Version: pub.Version, Metadata: meta},
		Mutable:     mutable,
		Actor:       pub.Actor,
		Expected:    expected,
		Import:      pub.Import,
	})
}

func (a *Adapter) countPublish(repo engine.Repository, kind string, err error) {
	if a.metrics == nil {
		return
	}
	result := "success"
	if err != nil {
		result = string(apperr.CodeOf(err))
	}
	a.metrics.Publishes.WithLabelValues(repo.Name, string(model.FormatGo), kind, result).Inc()
}

func (a *Adapter) checkModuleName(ctx context.Context, repo engine.Repository, mod, p string) error {
	if !repo.Config.UpstreamNameCheck() {
		return nil
	}
	upstreams, err := a.repos.UpstreamProxies(ctx, repo)
	if err != nil {
		return err
	}
	esc, err := module.EscapePath(mod)
	if err != nil {
		return apperr.Wrap(apperr.Invalid, "invalid module path", err)
	}
	return a.eng.CheckPackageName(ctx, engine.NameCheck{
		Repo: repo, Package: mod, Path: p, Probe: esc + "/@v/list", Upstreams: upstreams,
	})
}
