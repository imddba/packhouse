package gomod

import (
	"archive/zip"
	"context"
	"go/build/constraint"
	"go/doc"
	"go/parser"
	"go/token"
	"io"
	"path"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/semver"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/format"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/pkgmeta"
)

const (
	maxLicenseScan = 64 << 10
	maxBundledFile = 16 << 20
	maxSourceScan  = 64 << 10
	maxDocSources  = 20
)

var licenseSignatures = []struct {
	id   string
	all  []string
	none []string
}{
	{"Apache-2.0", []string{"apache license", "version 2.0"}, nil},
	{"MPL-2.0", []string{"mozilla public license", "2.0"}, nil},
	{"LGPL-3.0", []string{"gnu lesser general public license", "version 3"}, nil},
	{"GPL-3.0", []string{"gnu general public license", "version 3"}, nil},
	{"GPL-2.0", []string{"gnu general public license", "version 2"}, nil},
	{"BSD-3-Clause", []string{"redistribution and use in source and binary forms", "neither the name"}, nil},
	{"BSD-2-Clause", []string{"redistribution and use in source and binary forms"}, []string{"neither the name"}},
	{"MIT", []string{"permission is hereby granted, free of charge"}, nil},
	{"ISC", []string{"permission to use, copy, modify, and/or distribute this software"}, nil},
}

func DetectLicense(text []byte) string {
	lower := strings.Join(strings.Fields(strings.ToLower(string(text))), " ")
	for _, sig := range licenseSignatures {
		ok := true
		for _, s := range sig.all {
			ok = ok && strings.Contains(lower, s)
		}
		for _, s := range sig.none {
			ok = ok && !strings.Contains(lower, s)
		}
		if ok {
			return sig.id
		}
	}
	return ""
}

func ModDetails(mod []byte) model.VersionDetails {
	var d model.VersionDetails
	f, err := modfile.ParseLax("go.mod", mod, nil)
	if err != nil || f == nil {
		return d
	}
	if f.Module != nil {
		d.Deprecated = f.Module.Deprecated
	}
	for _, r := range f.Require {
		scope := ""
		if r.Indirect {
			scope = "indirect"
		}
		d.Dependencies = append(d.Dependencies, model.Dependency{Name: r.Mod.Path, Version: r.Mod.Version, Scope: scope})
	}
	for _, r := range f.Retract {
		d.Retractions = append(d.Retractions, model.Retraction{Low: r.Low, High: r.High, Rationale: r.Rationale})
	}
	return d
}

func readZipFile(f *zip.File, limit int64) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()
	return io.ReadAll(io.LimitReader(rc, limit))
}

func bundledLinks(zr *zip.Reader, root string, componentID int64, version string) pkgmeta.FileLinks {
	if componentID == 0 {
		return nil
	}
	files := map[string]bool{}
	for _, f := range zr.File {
		if name, ok := strings.CutPrefix(f.Name, root); ok && name != "" && !strings.HasSuffix(name, "/") {
			files[name] = true
		}
	}
	return func(name string, image bool) (string, bool) {
		if !files[name] || (image && !pkgmeta.BundledImage(name)) {
			return "", false
		}
		return pkgmeta.BundledFileURL(componentID, version, name), true
	}
}

func ZipDetails(zr *zip.Reader, mod, version string, goMod []byte, componentID int64) (model.VersionDetails, error) {
	d := ModDetails(goMod)
	root := mod + "@" + version + "/"
	links := bundledLinks(zr, root, componentID, version)
	d.Description = PackageSynopsis(zr, root)
	readmeRank, licenseRank := 0, 0
	for _, f := range zr.File {
		name, ok := strings.CutPrefix(f.Name, root)
		if !ok || strings.Contains(name, "/") {
			continue
		}
		lower := strings.ToLower(name)
		if rank := readmeFileRank(lower); rank != 0 && (readmeRank == 0 || rank < readmeRank) {
			data, err := readZipFile(f, pkgmeta.MaxReadme+1)
			if err != nil {
				return model.VersionDetails{}, err
			}
			r := pkgmeta.RenderBundledReadme(data, links)
			d.ReadmeHTML, d.ReadmeTruncated, readmeRank = r.HTML, r.Truncated, rank
		}
		if rank := licenseFileRank(lower); rank != 0 && (licenseRank == 0 || rank < licenseRank) {
			data, err := readZipFile(f, maxLicenseScan)
			if err != nil {
				return model.VersionDetails{}, err
			}
			if id := DetectLicense(data); id != "" {
				d.License, licenseRank = id, rank
			}
		}
	}
	return d, nil
}

func PackageSynopsis(zr *zip.Reader, root string) string {
	var sources []*zip.File
	for _, f := range zr.File {
		name, ok := strings.CutPrefix(f.Name, root)
		if ok && !strings.Contains(name, "/") && strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
			sources = append(sources, f)
		}
	}
	slices.SortFunc(sources, func(a, b *zip.File) int {
		ad, bd := strings.HasSuffix(a.Name, "/doc.go"), strings.HasSuffix(b.Name, "/doc.go")
		if ad != bd {
			if ad {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	for _, f := range sources[:min(len(sources), maxDocSources)] {
		data, err := readZipFile(f, maxSourceScan)
		if err != nil {
			continue
		}
		if s := sourceSynopsis(f.Name, data); s != "" {
			return s
		}
	}
	return ""
}

func sourceSynopsis(name string, src []byte) string {
	file, err := parser.ParseFile(token.NewFileSet(), name, src, parser.PackageClauseOnly|parser.ParseComments)
	if err != nil || file.Doc == nil || file.Name == nil || file.Name.Name == "documentation" {
		return ""
	}
	for _, group := range file.Comments {
		if group.Pos() >= file.Package {
			break
		}
		for _, c := range group.List {
			if constraint.IsGoBuild(c.Text) {
				if expr, err := constraint.Parse(c.Text); err == nil && !expr.Eval(func(tag string) bool { return tag != "ignore" }) {
					return ""
				}
			}
		}
	}
	return new(doc.Package).Synopsis(file.Doc.Text())
}

func readmeFileRank(lower string) int {
	switch lower {
	case "readme.md", "readme.markdown":
		return 1
	case "readme", "readme.txt":
		return 2
	}
	return 0
}

func licenseFileRank(lower string) int {
	switch lower {
	case "license", "license.md", "license.txt", "licence", "licence.md":
		return 1
	case "copying", "copying.md", "copying.txt":
		return 2
	}
	return 0
}

func zipFileDetails(file, mod, version string, goMod []byte, componentID int64) (model.VersionDetails, error) {
	zr, err := zip.OpenReader(file)
	if err != nil {
		return model.VersionDetails{}, apperr.Wrap(apperr.Invalid, "open module zip", err)
	}
	defer func() { _ = zr.Close() }()
	return ZipDetails(&zr.Reader, mod, version, goMod, componentID)
}

func (a *Adapter) recordZipDetails(ctx context.Context, repo engine.Repository, asset engine.Asset, file string, pub Publication, goMod []byte) {
	if asset.VersionID == nil {
		return
	}
	var componentID int64
	if asset.PackageID != nil {
		componentID = *asset.PackageID
	}
	_ = a.eng.RecordDetails(ctx, repo, *asset.VersionID, func(context.Context) (model.VersionDetails, error) {
		return zipFileDetails(file, pub.Module, pub.Version, goMod, componentID)
	})
}

func (a *Adapter) PackageView(model.Package) format.PackageView {
	return format.PackageView{}
}

func (a *Adapter) VersionNotice(v model.Version, latest model.VersionDetails) *format.Notice {
	for _, r := range latest.Retractions {
		if semver.Compare(r.Low, v.Version) <= 0 && semver.Compare(v.Version, r.High) <= 0 {
			return &format.Notice{Kind: format.NoticeRetracted, Message: r.Rationale}
		}
	}
	return nil
}

func (a *Adapter) RefreshDetails(ctx context.Context, repo model.Repository, v model.Version) error {
	pkg, err := a.eng.Store().GetPackage(ctx, v.PackageID)
	if err != nil {
		return err
	}
	modPath, _ := FilePath(pkg.Name, v.Version, ".mod")
	zipPath, _ := FilePath(pkg.Name, v.Version, ".zip")
	zipAsset, err := a.eng.FindStoredFile(ctx, repo, zipPath)
	if apperr.Is(err, apperr.NotFound) && repo.Type == model.TypeProxy {
		return a.recordModDetails(ctx, repo, v.ID, modPath)
	}
	if err != nil {
		return err
	}
	return a.eng.RecordDetails(ctx, repo, v.ID, func(ctx context.Context) (model.VersionDetails, error) {
		goMod, err := a.eng.ReadStored(ctx, repo, modPath, maxModFile)
		if err != nil && !apperr.Is(err, apperr.NotFound) {
			return model.VersionDetails{}, err
		}
		body, err := a.eng.OpenAsset(ctx, repo, zipAsset)
		if err != nil {
			return model.VersionDetails{}, err
		}
		defer func() { _ = body.Close() }()
		tmp, err := spool(body, zipLimit(repo))
		if err != nil {
			return model.VersionDetails{}, err
		}
		defer discard(tmp)
		return zipFileDetails(tmp.Name(), pkg.Name, v.Version, goMod, pkg.ID)
	})
}

func (a *Adapter) recordModDetails(ctx context.Context, repo model.Repository, versionID int64, modPath string) error {
	if _, err := a.eng.FindStoredFile(ctx, repo, modPath); err != nil {
		return err
	}
	return a.eng.RecordDetails(ctx, repo, versionID, func(ctx context.Context) (model.VersionDetails, error) {
		goMod, err := a.eng.ReadStored(ctx, repo, modPath, maxModFile)
		if err != nil {
			return model.VersionDetails{}, err
		}
		return ModDetails(goMod), nil
	})
}

func (a *Adapter) OpenBundledFile(ctx context.Context, repo model.Repository, pkg model.Package, v model.Version, name string) (format.BundledFile, error) {
	clean := path.Clean(name)
	if name == "" || clean != name || strings.HasPrefix(clean, "/") || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return format.BundledFile{}, apperr.New(apperr.Invalid, "invalid file path")
	}
	zipPath, err := FilePath(pkg.Name, v.Version, ".zip")
	if err != nil {
		return format.BundledFile{}, err
	}
	asset, err := a.eng.FindStoredFile(ctx, repo, zipPath)
	if err != nil {
		return format.BundledFile{}, err
	}
	zr, err := zip.NewReader(a.eng.AssetReaderAt(ctx, repo, asset), asset.Size)
	if err != nil {
		return format.BundledFile{}, apperr.Wrap(apperr.Internal, "open module zip", err)
	}
	want := pkg.Name + "@" + v.Version + "/" + clean
	for _, f := range zr.File {
		if f.Name != want {
			continue
		}
		if f.UncompressedSize64 > maxBundledFile {
			return format.BundledFile{}, apperr.New(apperr.TooLarge, "file is too large to show")
		}
		rc, err := f.Open()
		if err != nil {
			return format.BundledFile{}, apperr.Wrap(apperr.Internal, "open file in module zip", err)
		}
		return format.BundledFile{Body: rc, Size: int64(f.UncompressedSize64)}, nil
	}
	return format.BundledFile{}, apperr.New(apperr.NotFound, "file not found in module")
}
