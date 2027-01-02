package format

import (
	"context"
	"slices"

	"example.com/packhouse/internal/model"
)

type PackageVersions struct {
	Versions []model.Version
	View     PackageView
	Latest   int
	releases Versions
}

func (p PackageVersions) LatestVersion() *model.Version {
	if p.Latest < 0 {
		return nil
	}
	return &p.Versions[p.Latest]
}

func (p PackageVersions) Prerelease(version string) bool {
	return p.releases != nil && p.releases.ReleaseType(version) != model.ReleaseStable
}

func (p PackageVersions) Compare(a, b string) (int, bool) {
	if p.releases == nil {
		return 0, false
	}
	return p.releases.CompareVersions(a, b), true
}

func ResolveVersions(reg *Registry, f model.Format, pkg model.Package, versions []model.Version) PackageVersions {
	out := PackageVersions{Versions: versions, Latest: -1}
	if v, ok := Capability[Versions](reg, f); ok {
		slices.SortStableFunc(versions, func(a, b model.Version) int { return -v.CompareVersions(a.Version, b.Version) })
		out.releases = v
	}
	if d, ok := Capability[Details](reg, f); ok {
		out.View = d.PackageView(pkg)
	}
	out.View.Tags = visibleTags(out.View.Tags, versions)
	out.Latest = out.pickLatest()
	if out.View.LatestTag && out.Latest >= 0 {
		out.View.Tags["latest"] = versions[out.Latest].Version
	}
	return out
}

func visibleTags(tags map[string]string, versions []model.Version) map[string]string {
	out := make(map[string]string, len(tags))
	for tag, version := range tags {
		if slices.ContainsFunc(versions, func(v model.Version) bool { return v.Version == version }) {
			out[tag] = version
		}
	}
	return out
}

func (p PackageVersions) pickLatest() int {
	if len(p.Versions) == 0 {
		return -1
	}
	if want := p.View.Tags["latest"]; want != "" {
		if i := slices.IndexFunc(p.Versions, func(v model.Version) bool { return v.Version == want }); i >= 0 {
			return i
		}
	}
	for i, v := range p.Versions {
		if v.Status != model.VersionYanked && !p.Prerelease(v.Version) {
			return i
		}
	}
	return 0
}

type LatestStore interface {
	ListVersionKeys(ctx context.Context, packageID int64) ([]model.Version, error)
	SetLatestVersion(ctx context.Context, packageID, revision int64, version string) error
}

func RefreshLatest(ctx context.Context, reg *Registry, st LatestStore, f model.Format, pkg model.Package) (string, error) {
	versions, err := st.ListVersionKeys(ctx, pkg.ID)
	if err != nil {
		return "", err
	}
	latest := ""
	if v := ResolveVersions(reg, f, pkg, versions).LatestVersion(); v != nil {
		latest = v.Version
	}
	return latest, st.SetLatestVersion(ctx, pkg.ID, pkg.Revision, latest)
}
