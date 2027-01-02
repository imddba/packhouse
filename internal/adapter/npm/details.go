package npm

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path"
	"slices"
	"strings"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/format"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/pkgmeta"
)

const (
	maxTarballScan = 64 << 20
	missingReadme  = "ERROR: No README data found!"
)

var dependencyScopes = []struct{ field, scope string }{
	{"dependencies", ""},
	{"peerDependencies", "peer"},
	{"optionalDependencies", "optional"},
}

func stringField(m map[string]json.RawMessage, key string) string {
	var s string
	if raw, ok := m[key]; ok {
		_ = json.Unmarshal(raw, &s)
	}
	return s
}

func licenseName(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var obj struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(raw, &obj) == nil && obj.Type != "" {
		return obj.Type
	}
	var list []struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(raw, &list) == nil {
		names := make([]string, 0, len(list))
		for _, l := range list {
			if l.Type != "" {
				names = append(names, l.Type)
			}
		}
		if len(names) > 1 {
			return "(" + strings.Join(names, " OR ") + ")"
		}
		return strings.Join(names, "")
	}
	return ""
}

func repositoryOf(raw json.RawMessage) (string, string) {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return pkgmeta.RepositoryURL(s), ""
	}
	var obj struct {
		URL       string `json:"url"`
		Directory string `json:"directory"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		return pkgmeta.RepositoryURL(obj.URL), obj.Directory
	}
	return "", ""
}

func keywordsOf(raw json.RawMessage) []string {
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		return list
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' })
	}
	return nil
}

func personName(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if i := strings.Index(s, "("); i >= 0 {
			s = s[:i]
		}
		return strings.TrimSpace(s)
	}
	var p struct {
		Name  string `json:"name"`
		Email string `json:"email"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return ""
	}
	switch {
	case p.Name != "" && p.Email != "":
		return p.Name + " <" + p.Email + ">"
	case p.Name != "":
		return p.Name
	}
	return p.Email
}

func authorsOf(manifest map[string]json.RawMessage) []string {
	if a := personName(manifest["author"]); a != "" {
		return []string{a}
	}
	var people []json.RawMessage
	_ = json.Unmarshal(manifest["maintainers"], &people)
	var out []string
	for _, p := range people {
		if name := personName(p); name != "" {
			out = append(out, name)
		}
	}
	return out
}

func ManifestDetails(manifest map[string]json.RawMessage, readme []byte) model.VersionDetails {
	d := model.VersionDetails{
		Description: stringField(manifest, "description"),
		Homepage:    stringField(manifest, "homepage"),
		License:     licenseName(manifest["license"]),
		Keywords:    keywordsOf(manifest["keywords"]),
		Authors:     authorsOf(manifest),
	}
	if d.License == "" {
		d.License = licenseName(manifest["licenses"])
	}
	repo, dir := repositoryOf(manifest["repository"])
	d.RepositoryURL = repo
	for _, ds := range dependencyScopes {
		deps := stringMap(manifest[ds.field])
		names := make([]string, 0, len(deps))
		for name := range deps {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			d.Dependencies = append(d.Dependencies, model.Dependency{Name: name, Version: deps[name], Scope: ds.scope})
		}
	}
	if len(readme) == 0 {
		if s := stringField(manifest, "readme"); s != missingReadme {
			readme = []byte(s)
		}
	}
	r := pkgmeta.RenderReadme(readme, repo, dir)
	d.ReadmeHTML, d.ReadmeTruncated = r.HTML, r.Truncated
	return d
}

func readmeRank(name string) int {
	base := strings.ToLower(name)
	switch base {
	case "readme.md", "readme.markdown":
		return 1
	case "readme", "readme.txt":
		return 2
	}
	return 0
}

func tarballReadme(r io.Reader) ([]byte, error) {
	readme, _, err := scanTarball(r, false)
	return readme, err
}

func scanTarball(r io.Reader, wantManifest bool) ([]byte, []byte, error) {
	gz, err := gzip.NewReader(io.LimitReader(r, maxTarballScan))
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = gz.Close() }()
	tr := tar.NewReader(io.LimitReader(gz, maxTarballScan))
	var best, manifest []byte
	bestRank := 0
	done := func() bool { return bestRank == 1 && (!wantManifest || manifest != nil) }
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return best, manifest, nil
		}
		if err != nil {
			if best != nil || manifest != nil {
				return best, manifest, nil
			}
			return nil, nil, err
		}
		name := strings.TrimPrefix(path.Clean("/"+h.Name), "/")
		dir, file := path.Split(name)
		if h.Typeflag != tar.TypeReg || strings.Count(dir, "/") != 1 {
			continue
		}
		if wantManifest && manifest == nil && file == "package.json" {
			if manifest, err = io.ReadAll(io.LimitReader(tr, maxPackageJSON)); err != nil {
				return nil, nil, err
			}
			if done() {
				return best, manifest, nil
			}
			continue
		}
		rank := readmeRank(file)
		if rank == 0 || (bestRank != 0 && rank >= bestRank) {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(tr, pkgmeta.MaxReadme+1))
		if err != nil {
			return nil, nil, err
		}
		best, bestRank = data, rank
		if done() {
			return best, manifest, nil
		}
	}
}

func (a *Adapter) extractDetails(ctx context.Context, repo engine.Repository, tarball engine.Asset, manifest map[string]json.RawMessage) (model.VersionDetails, error) {
	body, err := a.eng.OpenAsset(ctx, repo, tarball)
	if err != nil {
		return model.VersionDetails{}, err
	}
	defer func() { _ = body.Close() }()
	readme, packageJSON, err := scanTarball(body, len(manifest) == 0)
	if err != nil {
		return model.VersionDetails{}, apperr.Wrap(apperr.Invalid, "read README from the tarball", err)
	}
	if len(manifest) == 0 && json.Unmarshal(packageJSON, &manifest) != nil {
		manifest = map[string]json.RawMessage{}
	}
	return ManifestDetails(manifest, readme), nil
}

func (a *Adapter) recordDetails(ctx context.Context, repo engine.Repository, tarball engine.Asset, manifest map[string]json.RawMessage) {
	if tarball.VersionID == nil {
		return
	}
	_ = a.eng.RecordDetails(ctx, repo, *tarball.VersionID, func(ctx context.Context) (model.VersionDetails, error) {
		return a.extractDetails(ctx, repo, tarball, manifest)
	})
}

func (a *Adapter) PackageView(pkg model.Package) format.PackageView {
	tags := parseMeta(pkg.Metadata).DistTags
	return format.PackageView{LatestVersion: tags["latest"], Tags: tags, LatestTag: true}
}

func (a *Adapter) VersionNotice(v model.Version, _ model.VersionDetails) *format.Notice {
	msg, _ := deprecation(v.Metadata)
	if msg == "" {
		if v.Status != model.VersionDeprecated {
			return nil
		}
		msg = deprecatedDefault
	}
	return &format.Notice{Kind: format.NoticeDeprecated, Message: msg}
}

func (a *Adapter) RefreshDetails(ctx context.Context, repo model.Repository, v model.Version) error {
	st := a.eng.Store()
	full, err := st.GetVersion(ctx, v.ID)
	if err != nil {
		return err
	}
	var manifest map[string]json.RawMessage
	if json.Unmarshal(full.Metadata, &manifest) != nil || manifest == nil {
		manifest = map[string]json.RawMessage{}
	}
	files, err := st.ListVersionFiles(ctx, v.ID, 10)
	if err != nil {
		return err
	}
	for _, f := range files {
		if strings.HasSuffix(f.Path, ".tgz") {
			return a.eng.RecordDetails(ctx, repo, v.ID, func(ctx context.Context) (model.VersionDetails, error) {
				return a.extractDetails(ctx, repo, f, manifest)
			})
		}
	}
	return apperr.New(apperr.NotFound, "version "+v.Version+" has no tarball")
}
