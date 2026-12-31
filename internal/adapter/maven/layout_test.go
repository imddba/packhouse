package maven

import (
	"testing"

	"example.com/packhouse/internal/apperr"
)

func TestParseDirectories(t *testing.T) {
	t.Parallel()
	for _, p := range []string{"", "org/", "org/example/lib/"} {
		got, err := Parse(p)
		if err != nil {
			t.Fatalf("Parse(%q): %v", p, err)
		}
		if got.Kind != KindDirectory || got.Raw != p {
			t.Errorf("Parse(%q) = %+v, want directory", p, got)
		}
	}
}

func TestParseArtifacts(t *testing.T) {
	t.Parallel()
	cases := []struct {
		path string
		want Coord
	}{
		{
			path: "org/example/lib/1.0/lib-1.0.jar",
			want: Coord{GroupID: "org.example", ArtifactID: "lib", Version: "1.0", FileVersion: "1.0", Extension: "jar"},
		},
		{
			path: "org/example/lib/1.0/lib-1.0-sources.jar",
			want: Coord{GroupID: "org.example", ArtifactID: "lib", Version: "1.0", FileVersion: "1.0", Classifier: "sources", Extension: "jar"},
		},
		{
			path: "org/example/lib/1.0/lib-1.0.tar.gz",
			want: Coord{GroupID: "org.example", ArtifactID: "lib", Version: "1.0", FileVersion: "1.0", Extension: "tar.gz"},
		},
		{
			path: "com/acme/deep/group/tool/2.3.4/tool-2.3.4.pom",
			want: Coord{GroupID: "com.acme.deep.group", ArtifactID: "tool", Version: "2.3.4", FileVersion: "2.3.4", Extension: "pom"},
		},
		{
			path: "org/example/lib/1.0-SNAPSHOT/lib-1.0-SNAPSHOT.jar",
			want: Coord{GroupID: "org.example", ArtifactID: "lib", Version: "1.0-SNAPSHOT", FileVersion: "1.0-SNAPSHOT", Extension: "jar", Snapshot: true},
		},
		{
			path: "org/example/lib/1.0-SNAPSHOT/lib-1.0-20260601.120000-3.jar",
			want: Coord{
				GroupID: "org.example", ArtifactID: "lib", Version: "1.0-SNAPSHOT", FileVersion: "1.0-20260601.120000-3",
				Extension: "jar", Snapshot: true, Timestamp: "20260601.120000", Build: 3,
			},
		},
		{
			path: "org/example/lib/1.0-SNAPSHOT/lib-1.0-20260601.120000-12-tests.jar",
			want: Coord{
				GroupID: "org.example", ArtifactID: "lib", Version: "1.0-SNAPSHOT", FileVersion: "1.0-20260601.120000-12",
				Classifier: "tests", Extension: "jar", Snapshot: true, Timestamp: "20260601.120000", Build: 12,
			},
		},
	}
	for _, tc := range cases {
		got, err := Parse(tc.path)
		if err != nil {
			t.Fatalf("Parse(%q): %v", tc.path, err)
		}
		if got.Kind != KindArtifact || got.Raw != tc.path {
			t.Errorf("Parse(%q) kind = %v raw = %q", tc.path, got.Kind, got.Raw)
		}
		if got.Coord != tc.want {
			t.Errorf("Parse(%q) coord = %+v, want %+v", tc.path, got.Coord, tc.want)
		}
	}
}

func TestParseChecksums(t *testing.T) {
	t.Parallel()
	for _, algo := range []string{"sha1", "md5", "sha256", "sha512"} {
		p := "org/example/lib/1.0/lib-1.0.jar." + algo
		got, err := Parse(p)
		if err != nil {
			t.Fatalf("Parse(%q): %v", p, err)
		}
		if got.Kind != KindChecksum || got.Algo != algo || got.Base == nil {
			t.Fatalf("Parse(%q) = %+v", p, got)
		}
		if got.Base.Kind != KindArtifact || got.Base.Raw != "org/example/lib/1.0/lib-1.0.jar" {
			t.Errorf("Parse(%q) base = %+v", p, got.Base)
		}
		if got.Coord.ArtifactID != "lib" || got.Coord.Version != "1.0" {
			t.Errorf("Parse(%q) coord = %+v", p, got.Coord)
		}
	}
	got, err := Parse("org/example/lib/maven-metadata.xml.sha256")
	if err != nil {
		t.Fatalf("metadata checksum: %v", err)
	}
	if got.Kind != KindChecksum || got.Base.Kind != KindMetadata || got.Base.MetaArt != "lib" {
		t.Errorf("metadata checksum = %+v base %+v", got, got.Base)
	}
}

func TestParseMetadataPaths(t *testing.T) {
	t.Parallel()
	cases := []struct {
		path               string
		group, art, verDir string
	}{
		{"org/example/lib/maven-metadata.xml", "org.example", "lib", ""},
		{"org/example/lib/1.0-SNAPSHOT/maven-metadata.xml", "org.example", "lib", "1.0-SNAPSHOT"},
		{"org/example/plugins/maven-metadata.xml", "org.example", "plugins", ""},
		{"lib/maven-metadata.xml", "", "lib", ""},
		{"lib/1.0-SNAPSHOT/maven-metadata.xml", "lib", "1.0-SNAPSHOT", ""},
	}
	for _, tc := range cases {
		got, err := Parse(tc.path)
		if err != nil {
			t.Fatalf("Parse(%q): %v", tc.path, err)
		}
		if got.Kind != KindMetadata || got.MetaGroup != tc.group || got.MetaArt != tc.art || got.MetaVer != tc.verDir {
			t.Errorf("Parse(%q) = group %q art %q ver %q", tc.path, got.MetaGroup, got.MetaArt, got.MetaVer)
		}
	}
}

func TestParseRejectsInvalidLayouts(t *testing.T) {
	t.Parallel()
	bad := []string{
		"maven-metadata.xml",
		"maven-metadata.xml.sha1",
		"org/example/.sha1",
		"org/example/lib/1.0/lib-1.0.jar.sha1.md5",
		"a/b.sha1",
		"org/../lib/1.0/lib-1.0.jar",
		"org//lib/1.0/lib-1.0.jar",
		"org/ex ample/lib/1.0/lib-1.0.jar",
		"a/b/c",
		"org/example/lib/1.0/other-1.0.jar",
		"org/example/lib/1.0/lib-2.0.jar",
		"org/example/lib/1.0/lib-1.0",
		"org/example/lib/1.0/lib-1.0.",
		"org/example/lib/1.0/lib-1.0x",
		"org/example/lib/1.0/lib-1.0-sources",
		"org/example/lib/1.0/lib-1.0-.jar",
		"org/example/lib/1.0/lib-1.0-sources.",
		"org/example/lib/1.0-SNAPSHOT/lib-2.0-20260601.120000-1.jar",
		"org/example/lib/1.0-SNAPSHOT/lib-1.0-latest.jar",
		"org/example/lib/1.0-SNAPSHOT/lib-1.0-20260601.120000-99999999999999999999.jar",
	}
	for _, p := range bad {
		got, err := Parse(p)
		if err == nil {
			t.Errorf("Parse(%q) = %+v, want error", p, got)
			continue
		}
		if !apperr.Is(err, apperr.Invalid) {
			t.Errorf("Parse(%q) error code = %s, want invalid", p, apperr.CodeOf(err))
		}
	}
}

func TestArtifactPathHelpers(t *testing.T) {
	t.Parallel()
	if got := ArtifactPath("org.example", "lib", "1.0", "", "jar"); got != "org/example/lib/1.0/lib-1.0.jar" {
		t.Errorf("ArtifactPath = %q", got)
	}
	if got := ArtifactPath("org.example", "lib", "1.0", "javadoc", "jar"); got != "org/example/lib/1.0/lib-1.0-javadoc.jar" {
		t.Errorf("ArtifactPath with classifier = %q", got)
	}
	if got := ArtifactDir("com.acme.tools", "cli"); got != "com/acme/tools/cli" {
		t.Errorf("ArtifactDir = %q", got)
	}
	if got := (Coord{GroupID: "org.example", ArtifactID: "lib"}).PackageName(); got != "org.example:lib" {
		t.Errorf("PackageName = %q", got)
	}
	if !IsSnapshot("1.0-SNAPSHOT") || IsSnapshot("1.0") || IsSnapshot("1.0-snapshot") {
		t.Error("IsSnapshot misclassified a version")
	}
	round, err := Parse(ArtifactPath("org.example", "lib", "1.0", "sources", "jar"))
	if err != nil || round.Coord.Classifier != "sources" {
		t.Errorf("ArtifactPath did not round-trip through Parse: %+v %v", round, err)
	}
}
