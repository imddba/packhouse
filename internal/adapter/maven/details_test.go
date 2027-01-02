package maven

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
)

func TestParsePOM(t *testing.T) {
	t.Parallel()
	pom := `<?xml version="1.0" encoding="UTF-8"?>
<project xmlns="http://maven.apache.org/POM/4.0.0">
  <parent><groupId>com.acme</groupId><artifactId>parent</artifactId><version>3.1</version></parent>
  <artifactId>lib</artifactId>
  <name>lib</name>
  <description> Utilities for ${project.artifactId} </description>
  <url>https://docs.example.com/${project.artifactId}/${project.version}</url>
  <licenses><license><name>Apache-2.0</name></license><license><name>MIT</name></license></licenses>
  <scm><connection>scm:git:git@git.example.com:acme/lib.git</connection></scm>
  <developers>
    <developer><id>ann</id><name>Ann Lee</name><email>ann@example.com</email></developer>
    <developer><id>bob</id></developer>
    <developer><email>cy@example.com</email></developer>
    <developer><organization>Acme</organization></developer>
  </developers>
  <properties><core.version>2.${minor}</core.version><minor>5</minor></properties>
  <dependencies>
    <dependency><groupId>${project.groupId}</groupId><artifactId>core</artifactId><version>${core.version}</version></dependency>
    <dependency><groupId>org.opt</groupId><artifactId>x</artifactId><scope>provided</scope><optional>true</optional></dependency>
    <dependency><artifactId>no-group</artifactId></dependency>
  </dependencies>
</project>`
	d, err := ParsePOM([]byte(pom))
	if err != nil {
		t.Fatal(err)
	}
	if d.Description != "Utilities for lib" || d.Homepage != "https://docs.example.com/lib/3.1" || d.License != "Apache-2.0, MIT" || d.RepositoryURL != "https://git.example.com/acme/lib" {
		t.Fatalf("details = %+v", d)
	}
	if strings.Join(d.Authors, "|") != "Ann Lee <ann@example.com>|bob|cy@example.com" || d.Keywords != nil {
		t.Fatalf("authors = %q, keywords = %q", d.Authors, d.Keywords)
	}
	want := []model.Dependency{{Name: "com.acme:core", Version: "2.5"}, {Name: "org.opt:x", Scope: "provided optional"}}
	if len(d.Dependencies) != 2 || d.Dependencies[0] != want[0] || d.Dependencies[1] != want[1] {
		t.Fatalf("dependencies = %+v", d.Dependencies)
	}
	named, err := ParsePOM([]byte(`<project><artifactId>a</artifactId><name>Friendly A</name><url>https://x/${unknown}</url><scm><url>https://git.example.com/a/${unknown}</url></scm></project>`))
	if err != nil || named.Description != "Friendly A" || named.Homepage != "" || named.RepositoryURL != "" {
		t.Fatalf("named = %+v %v", named, err)
	}
	latin, err := ParsePOM([]byte("<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?><project><description>caf\xe9</description></project>"))
	if err != nil || latin.Description != "café" {
		t.Fatalf("latin1 = %+v %v", latin, err)
	}
	if _, err := ParsePOM([]byte("not xml")); !apperr.Is(err, apperr.Invalid) {
		t.Fatalf("invalid POM error = %v", err)
	}
}

func TestMavenDetailsCapability(t *testing.T) {
	t.Parallel()
	a := &Adapter{}
	for v, want := range map[string]bool{"1.0": false, "1.0-SNAPSHOT": true, "2.0-RC1": true, "2.0-cr2": true, "1.0-alpha-1": true, "1.0-beta": true, "3.0-M1": true, "33.0-jre": false, "1.0.Final": false, "1.0-sp1": false} {
		if got := a.ReleaseType(v) != model.ReleaseStable; got != want {
			t.Errorf("ReleaseType(%q) = %q", v, a.ReleaseType(v))
		}
	}
	if v := a.PackageView(model.Package{}); v.LatestVersion != "" || v.Tags != nil {
		t.Errorf("package view = %+v", v)
	}
	if n := a.VersionNotice(model.Version{Status: model.VersionDeprecated}, model.VersionDetails{}); n != nil {
		t.Errorf("notice = %+v", n)
	}
	c := &capture{}
	_, _ = c.Write([]byte(strings.Repeat("x", maxPOM)))
	_, _ = c.Write([]byte("y"))
	if !c.overflow || c.buf.Len() != 0 {
		t.Errorf("capture overflow = %v %d", c.overflow, c.buf.Len())
	}
	if !isMainPOM(Coord{Extension: "pom"}) || isMainPOM(Coord{Extension: "pom", Classifier: "x"}) || isMainPOM(Coord{Extension: "jar"}) {
		t.Error("isMainPOM")
	}
}

func TestParsePOMBoundsPropertyExpansion(t *testing.T) {
	t.Parallel()
	big := strings.Repeat("x", 512<<10)
	refs := strings.Repeat("${a}", 100000)
	var deps strings.Builder
	for range 200 {
		deps.WriteString("<dependency><groupId>${b}</groupId><artifactId>x</artifactId><version>1</version></dependency>")
	}
	pom := `<project><artifactId>bomb</artifactId><properties><a>` + refs + `</a><b>` + big + `</b></properties>
  <description>${a}</description><dependencies>` + deps.String() + `</dependencies></project>`
	d, err := ParsePOM([]byte(pom))
	if err != nil {
		t.Fatal(err)
	}
	total := len(d.Description)
	for _, dep := range d.Dependencies {
		total += len(dep.Name)
	}
	if total > 8<<20 {
		t.Fatalf("expanded output is %d bytes, want it bounded", total)
	}
	if !strings.Contains(d.Description, "${") {
		t.Fatal("references beyond the budget must stay unexpanded")
	}
}

func jarWith(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestJarReadme(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"root markdown wins", map[string]string{"README.txt": "txt", "readme.md": "md", "META-INF/README.md": "meta"}, "md"},
		{"root plain before META-INF", map[string]string{"README": "plain", "META-INF/README.md": "meta"}, "plain"},
		{"META-INF markdown", map[string]string{"META-INF/README.md": "meta", "META-INF/README.txt": "metatxt", "com/x/README.md": "nested"}, "meta"},
		{"META-INF plain", map[string]string{"META-INF/readme": "metaplain"}, "metaplain"},
		{"none", map[string]string{"com/x/README.md": "nested", "META-INF/MANIFEST.MF": "m"}, ""},
	}
	for _, tc := range cases {
		data := jarWith(t, tc.files)
		got, err := JarReadme(bytes.NewReader(data), int64(len(data)))
		if err != nil || string(got) != tc.want {
			t.Errorf("%s: readme = %q, %v, want %q", tc.name, got, err, tc.want)
		}
	}
	if _, err := JarReadme(bytes.NewReader([]byte("not a jar")), 9); err == nil {
		t.Error("a file that is not a zip has a README")
	}
}
