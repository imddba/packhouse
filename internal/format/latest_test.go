package format

import (
	"context"
	"errors"
	"strings"
	"testing"

	"example.com/packhouse/internal/model"
)

type ordered struct{ bare }

func (ordered) CompareVersions(a, b string) int { return strings.Compare(a, b) }

func (ordered) ReleaseType(v string) model.ReleaseType {
	if strings.Contains(v, "-") {
		return model.ReleasePrerelease
	}
	return model.ReleaseStable
}

type tagged struct{ ordered }

func (tagged) PackagePath(model.Package) string { return "" }

func (tagged) PackageView(p model.Package) PackageView {
	return PackageView{Tags: map[string]string{"latest": string(p.Metadata), "gone": "0.1"}, LatestTag: true}
}

func (tagged) VersionNotice(model.Version, model.VersionDetails) *Notice { return nil }

func (tagged) RefreshDetails(context.Context, model.Repository, model.Version) error { return nil }

func versions(vs ...string) []model.Version {
	out := make([]model.Version, 0, len(vs))
	for i, v := range vs {
		out = append(out, model.Version{ID: int64(i + 1), Version: v, Status: model.VersionNormal})
	}
	return out
}

func latestOf(p PackageVersions) string {
	if v := p.LatestVersion(); v != nil {
		return v.Version
	}
	return ""
}

func TestResolveVersions(t *testing.T) {
	t.Parallel()
	reg, err := NewRegistry(ordered{bare{"ordered"}}, tagged{ordered{bare{"tagged"}}}, bare{"plain"})
	if err != nil {
		t.Fatal(err)
	}
	r := ResolveVersions(reg, "ordered", model.Package{}, versions("1.0", "2.0-rc", "1.1"))
	if latestOf(r) != "1.1" || r.Versions[0].Version != "2.0-rc" || !r.Prerelease("2.0-rc") || r.Prerelease("1.1") {
		t.Fatalf("ordered = %+v", r)
	}
	if c, ok := r.Compare("1.0", "1.1"); !ok || c >= 0 {
		t.Fatalf("compare = %d %v", c, ok)
	}
	yanked := versions("1.0", "1.1")
	yanked[1].Status = model.VersionYanked
	if got := latestOf(ResolveVersions(reg, "ordered", model.Package{}, yanked)); got != "1.0" {
		t.Fatalf("yanked latest = %s", got)
	}
	if got := latestOf(ResolveVersions(reg, "ordered", model.Package{}, versions("2.0-rc", "1.0-rc"))); got != "2.0-rc" {
		t.Fatalf("only prereleases = %s", got)
	}
	r = ResolveVersions(reg, "tagged", model.Package{Metadata: []byte("1.0")}, versions("1.0", "1.1"))
	if latestOf(r) != "1.0" || len(r.View.Tags) != 1 {
		t.Fatalf("tagged = %s %v", latestOf(r), r.View.Tags)
	}
	r = ResolveVersions(reg, "tagged", model.Package{Metadata: []byte("9.9")}, versions("1.0", "1.1"))
	if latestOf(r) != "1.1" || r.View.Tags["latest"] != "1.1" {
		t.Fatalf("latest tag on a missing version = %s %v", latestOf(r), r.View.Tags)
	}
	r = ResolveVersions(reg, "plain", model.Package{}, versions("b", "a"))
	if latestOf(r) != "b" || r.Prerelease("b") {
		t.Fatalf("plain = %+v", r)
	}
	if _, ok := r.Compare("a", "b"); ok {
		t.Fatal("plain format compares versions")
	}
	if r := ResolveVersions(reg, "plain", model.Package{}, nil); r.LatestVersion() != nil {
		t.Fatalf("no versions = %+v", r)
	}
}

type latestStore struct {
	versions []model.Version
	err      error
	set      string
}

func (s *latestStore) ListVersionKeys(context.Context, int64) ([]model.Version, error) {
	return s.versions, s.err
}

func (s *latestStore) SetLatestVersion(_ context.Context, _, _ int64, v string) error {
	s.set = v
	return nil
}

func TestRefreshLatest(t *testing.T) {
	t.Parallel()
	reg, err := NewRegistry(ordered{bare{"ordered"}})
	if err != nil {
		t.Fatal(err)
	}
	st := &latestStore{versions: versions("1.0", "1.2")}
	if v, err := RefreshLatest(t.Context(), reg, st, "ordered", model.Package{ID: 1}); err != nil || v != "1.2" || st.set != "1.2" {
		t.Fatalf("refresh = %s %v %s", v, err, st.set)
	}
	st = &latestStore{set: "x"}
	if v, err := RefreshLatest(t.Context(), reg, st, "ordered", model.Package{ID: 1}); err != nil || v != "" || st.set != "" {
		t.Fatalf("refresh without versions = %q %v %q", v, err, st.set)
	}
	st = &latestStore{err: errors.New("boom")}
	if _, err := RefreshLatest(t.Context(), reg, st, "ordered", model.Package{ID: 1}); err == nil {
		t.Fatal("store error ignored")
	}
}
