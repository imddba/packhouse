package maven

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"example.com/packhouse/internal/apperr"
)

var metaEpoch = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

func TestArtifactMetadataSortsVersionsAndPicksLatestAndRelease(t *testing.T) {
	t.Parallel()
	m := ArtifactMetadata("org.example", "lib", []string{"1.10", "2.0-SNAPSHOT", "1.2", "1.9"}, metaEpoch)
	if m.GroupID != "org.example" || m.ArtifactID != "lib" || m.Versioning == nil {
		t.Fatalf("metadata = %+v", m)
	}
	want := []string{"1.2", "1.9", "1.10", "2.0-SNAPSHOT"}
	if !reflect.DeepEqual(m.Versioning.Versions.Version, want) {
		t.Errorf("versions = %v, want %v", m.Versioning.Versions.Version, want)
	}
	if m.Versioning.Latest != "2.0-SNAPSHOT" || m.Versioning.Release != "1.10" {
		t.Errorf("latest = %q release = %q", m.Versioning.Latest, m.Versioning.Release)
	}
	if m.Versioning.LastUpdated != "20260601120000" {
		t.Errorf("lastUpdated = %q", m.Versioning.LastUpdated)
	}
}

func TestArtifactMetadataWithOnlySnapshotsHasNoRelease(t *testing.T) {
	t.Parallel()
	m := ArtifactMetadata("g", "a", []string{"1.0-SNAPSHOT"}, metaEpoch)
	if m.Versioning.Release != "" || m.Versioning.Latest != "1.0-SNAPSHOT" {
		t.Errorf("versioning = %+v", m.Versioning)
	}
	empty := ArtifactMetadata("g", "a", nil, metaEpoch)
	if empty.Versioning.Latest != "" || empty.Versioning.Release != "" {
		t.Errorf("empty versioning = %+v", empty.Versioning)
	}
}

func TestFormatTimestampConvertsToUTC(t *testing.T) {
	t.Parallel()
	shanghai := time.FixedZone("CST", 8*3600)
	if got := FormatTimestamp(time.Date(2026, 6, 1, 20, 30, 5, 0, shanghai)); got != "20260601123005" {
		t.Errorf("FormatTimestamp = %q", got)
	}
}

func TestMetadataMarshalRoundTrip(t *testing.T) {
	t.Parallel()
	m := ArtifactMetadata("org.example", "lib", []string{"1.0", "1.1"}, metaEpoch)
	m.Plugins = &Plugins{Plugin: []Plugin{{Name: "Example", Prefix: "ex", ArtifactID: "ex-maven-plugin"}}}
	b := m.Marshal()
	s := string(b)
	if !strings.HasPrefix(s, "<?xml") || !strings.HasSuffix(s, "\n") {
		t.Errorf("marshal output missing header or trailing newline: %q", s)
	}
	for _, want := range []string{"<groupId>org.example</groupId>", "<release>1.1</release>", "<version>1.0</version>", "<prefix>ex</prefix>"} {
		if !strings.Contains(s, want) {
			t.Errorf("marshal output missing %s:\n%s", want, s)
		}
	}
	back, err := ParseMetadata(b)
	if err != nil {
		t.Fatalf("ParseMetadata: %v", err)
	}
	if back.GroupID != m.GroupID || back.Versioning.Release != "1.1" || len(back.Plugins.Plugin) != 1 {
		t.Errorf("round trip = %+v", back)
	}
}

func TestParseMetadataRejectsMalformedXML(t *testing.T) {
	t.Parallel()
	_, err := ParseMetadata([]byte("<metadata><groupId>broken"))
	if !apperr.Is(err, apperr.Invalid) {
		t.Fatalf("err = %v, want invalid", err)
	}
}

func snapFile(t *testing.T, p string, updated time.Time) SnapshotFile {
	t.Helper()
	mp, err := Parse(p)
	if err != nil {
		t.Fatalf("Parse(%q): %v", p, err)
	}
	return SnapshotFile{Coord: mp.Coord, Updated: updated}
}

func TestSnapshotMetadataPicksNewestBuildPerClassifierAndExtension(t *testing.T) {
	t.Parallel()
	dir := "org/example/lib/1.0-SNAPSHOT/"
	files := []SnapshotFile{
		snapFile(t, dir+"lib-1.0-20260601.120000-1.jar", metaEpoch),
		snapFile(t, dir+"lib-1.0-20260601.120000-1.pom", metaEpoch),
		snapFile(t, dir+"lib-1.0-20260602.090000-2.jar", metaEpoch.Add(time.Hour)),
		snapFile(t, dir+"lib-1.0-20260602.090000-2.pom", metaEpoch.Add(time.Hour)),
		snapFile(t, dir+"lib-1.0-20260602.090000-2-sources.jar", metaEpoch.Add(2*time.Hour)),
		snapFile(t, dir+"lib-1.0-SNAPSHOT.jar", metaEpoch.Add(3*time.Hour)),
	}
	m := SnapshotMetadata("org.example", "lib", "1.0-SNAPSHOT", files)
	if m.ModelVersion != "1.1.0" || m.Version != "1.0-SNAPSHOT" {
		t.Fatalf("header = %+v", m)
	}
	v := m.Versioning
	if v.Snapshot == nil || v.Snapshot.Timestamp != "20260602.090000" || v.Snapshot.BuildNumber != 2 {
		t.Errorf("snapshot = %+v", v.Snapshot)
	}
	if v.LastUpdated != "20260601150000" {
		t.Errorf("lastUpdated = %q", v.LastUpdated)
	}
	want := []SnapshotVersion{
		{Extension: "jar", Value: "1.0-20260602.090000-2", Updated: "20260601130000"},
		{Classifier: "sources", Extension: "jar", Value: "1.0-20260602.090000-2", Updated: "20260601140000"},
		{Extension: "pom", Value: "1.0-20260602.090000-2", Updated: "20260601130000"},
	}
	if !reflect.DeepEqual(v.SnapshotVersions.SnapshotVersion, want) {
		t.Errorf("snapshotVersions = %+v, want %+v", v.SnapshotVersions.SnapshotVersion, want)
	}
}

func TestSnapshotMetadataSameBuildPrefersLaterUpload(t *testing.T) {
	t.Parallel()
	dir := "org/example/lib/1.0-SNAPSHOT/"
	files := []SnapshotFile{
		snapFile(t, dir+"lib-1.0-20260601.130000-4.jar", metaEpoch.Add(time.Minute)),
		snapFile(t, dir+"lib-1.0-20260601.120000-4.jar", metaEpoch),
		snapFile(t, dir+"lib-1.0-20260601.140000-4.jar", metaEpoch.Add(time.Hour)),
	}
	m := SnapshotMetadata("org.example", "lib", "1.0-SNAPSHOT", files)
	if m.Versioning.Snapshot.Timestamp != "20260601.140000" {
		t.Errorf("snapshot = %+v", m.Versioning.Snapshot)
	}
	if got := m.Versioning.SnapshotVersions.SnapshotVersion[0].Value; got != "1.0-20260601.140000-4" {
		t.Errorf("snapshotVersion value = %q", got)
	}
}

func TestSnapshotMetadataWithoutTimestampsIsLocalCopy(t *testing.T) {
	t.Parallel()
	files := []SnapshotFile{snapFile(t, "org/example/lib/1.0-SNAPSHOT/lib-1.0-SNAPSHOT.jar", metaEpoch)}
	m := SnapshotMetadata("org.example", "lib", "1.0-SNAPSHOT", files)
	if m.Versioning.Snapshot == nil || !m.Versioning.Snapshot.LocalCopy {
		t.Errorf("snapshot = %+v", m.Versioning.Snapshot)
	}
	if m.Versioning.SnapshotVersions != nil {
		t.Errorf("snapshotVersions = %+v, want none", m.Versioning.SnapshotVersions)
	}
	empty := SnapshotMetadata("org.example", "lib", "1.0-SNAPSHOT", nil)
	if empty.Versioning.Snapshot != nil || empty.Versioning.LastUpdated != "" {
		t.Errorf("empty = %+v", empty.Versioning)
	}
}

func TestMergeOfNoneOrOneDocument(t *testing.T) {
	t.Parallel()
	if got := Merge(nil); !reflect.DeepEqual(got, Metadata{}) {
		t.Errorf("Merge(nil) = %+v", got)
	}
	one := ArtifactMetadata("g", "a", []string{"1"}, metaEpoch)
	if got := Merge([]Metadata{one}); !reflect.DeepEqual(got, one) {
		t.Errorf("Merge(one) = %+v", got)
	}
}

func TestMergeUnionsVersionsAndPlugins(t *testing.T) {
	t.Parallel()
	a := ArtifactMetadata("org.example", "lib", []string{"1.0", "1.1"}, metaEpoch)
	a.Plugins = &Plugins{Plugin: []Plugin{{Prefix: "zeta", ArtifactID: "zeta-maven-plugin"}, {Prefix: "alpha", ArtifactID: "first"}}}
	b := ArtifactMetadata("org.example", "lib", []string{"1.1", "0.9", "2.0-SNAPSHOT"}, metaEpoch.Add(time.Hour))
	b.Plugins = &Plugins{Plugin: []Plugin{{Prefix: "alpha", ArtifactID: "second"}}}
	noVersioning := Metadata{GroupID: "org.example", ArtifactID: "lib"}
	noVersions := Metadata{Versioning: &Versioning{LastUpdated: "20250101000000"}}
	m := Merge([]Metadata{a, noVersioning, b, noVersions})
	want := []string{"0.9", "1.0", "1.1", "2.0-SNAPSHOT"}
	if !reflect.DeepEqual(m.Versioning.Versions.Version, want) {
		t.Errorf("versions = %v, want %v", m.Versioning.Versions.Version, want)
	}
	if m.Versioning.Release != "1.1" || m.Versioning.Latest != "2.0-SNAPSHOT" {
		t.Errorf("release = %q latest = %q", m.Versioning.Release, m.Versioning.Latest)
	}
	if m.Versioning.LastUpdated != "20260601130000" {
		t.Errorf("lastUpdated = %q", m.Versioning.LastUpdated)
	}
	if len(m.Plugins.Plugin) != 2 || m.Plugins.Plugin[0].Prefix != "alpha" || m.Plugins.Plugin[0].ArtifactID != "first" || m.Plugins.Plugin[1].Prefix != "zeta" {
		t.Errorf("plugins = %+v", m.Plugins.Plugin)
	}
}

func TestMergeOfPluginOnlyDocumentsHasNoVersioning(t *testing.T) {
	t.Parallel()
	a := Metadata{Plugins: &Plugins{Plugin: []Plugin{{Prefix: "a", ArtifactID: "a-maven-plugin"}}}}
	b := Metadata{Plugins: &Plugins{Plugin: []Plugin{{Prefix: "b", ArtifactID: "b-maven-plugin"}}}}
	m := Merge([]Metadata{a, b})
	if m.Versioning != nil {
		t.Errorf("versioning = %+v, want nil", m.Versioning)
	}
	if len(m.Plugins.Plugin) != 2 {
		t.Errorf("plugins = %+v", m.Plugins.Plugin)
	}
}

func TestMergeSnapshotDocumentsPicksHighestRank(t *testing.T) {
	t.Parallel()
	older := Metadata{ModelVersion: "1.1.0", GroupID: "g", ArtifactID: "a", Version: "1.0-SNAPSHOT", Versioning: &Versioning{
		LastUpdated: "20260601120000", Snapshot: &Snapshot{Timestamp: "20260601.120000", BuildNumber: 1},
	}}
	newer := Metadata{ModelVersion: "1.1.0", GroupID: "g", ArtifactID: "a", Version: "1.0-SNAPSHOT", Versioning: &Versioning{
		LastUpdated: "20260602120000", Snapshot: &Snapshot{Timestamp: "20260602.120000", BuildNumber: 2},
	}}
	bare := Metadata{Version: "1.0-SNAPSHOT"}
	local := Metadata{Version: "1.0-SNAPSHOT", Versioning: &Versioning{LastUpdated: "20260601000000"}}
	m := Merge([]Metadata{older, bare, newer, local})
	if m.Version != "1.0-SNAPSHOT" || m.ModelVersion != "1.1.0" || m.GroupID != "g" {
		t.Errorf("header = %+v", m)
	}
	if m.Versioning.Snapshot.BuildNumber != 2 {
		t.Errorf("merged snapshot = %+v", m.Versioning.Snapshot)
	}
	if got := Merge([]Metadata{bare, local}); got.Versioning == nil || got.Versioning.LastUpdated != "20260601000000" {
		t.Errorf("merge without snapshots = %+v", got.Versioning)
	}
}
