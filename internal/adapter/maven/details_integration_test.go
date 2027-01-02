//go:build integration

package maven_test

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"

	"example.com/packhouse/internal/model"
)

func readmeJar(t *testing.T, readme string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range map[string]string{"META-INF/MANIFEST.MF": "Manifest-Version: 1.0\n", "README.md": readme, "org/example/Lib.class": "class"} {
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

func richPOM(version string) []byte {
	return []byte(`<project><modelVersion>4.0.0</modelVersion><groupId>org.example</groupId><artifactId>documented</artifactId><version>` + version + `</version>
<description>Documented library</description><scm><url>https://git.example.com/acme/documented</url></scm>
<developers><developer><id>ann</id><name>Ann Lee</name><email>ann@example.com</email></developer></developers></project>`)
}

func (f *fixture) versionDetails(t *testing.T, name, version string) model.VersionDetails {
	t.Helper()
	st := f.env.App.Engine.Store()
	repo, err := st.GetRepository(t.Context(), "maven-releases")
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := st.FindPackage(t.Context(), repo.ID, name)
	if err != nil {
		t.Fatal(err)
	}
	v, err := st.FindVersion(t.Context(), pkg.ID, version)
	if err != nil {
		t.Fatal(err)
	}
	d, err := st.GetVersionDetails(t.Context(), v.ID)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestReadmeFromTheMainJar(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	base := "maven-releases/org/example/documented/"
	f.deployer.deployFile(base+"1.0/documented-1.0.jar", readmeJar(t, "# Documented 1.0\n\nSee [the guide](docs/guide.md).\n<script>x</script>"))
	f.deployer.deployFile(base+"1.0/documented-1.0-sources.jar", readmeJar(t, "# Sources"))
	f.deployer.deployFile(base+"1.0/documented-1.0.pom", richPOM("1.0"))
	d := f.versionDetails(t, "org.example:documented", "1.0")
	if !strings.Contains(d.ReadmeHTML, "Documented 1.0") || strings.Contains(d.ReadmeHTML, "script") ||
		!strings.Contains(d.ReadmeHTML, `href="https://git.example.com/acme/documented/blob/HEAD/docs/guide.md"`) {
		t.Fatalf("README after jar then POM = %s", d.ReadmeHTML)
	}
	if d.Description != "Documented library" || len(d.Authors) != 1 || d.Authors[0] != "Ann Lee <ann@example.com>" {
		t.Fatalf("details = %+v", d)
	}

	f.deployer.deployFile(base+"1.1/documented-1.1.pom", richPOM("1.1"))
	if d := f.versionDetails(t, "org.example:documented", "1.1"); d.ReadmeHTML != "" || d.Description != "Documented library" {
		t.Fatalf("details of a POM without its jar = %+v", d)
	}
	f.deployer.deployFile(base+"1.1/documented-1.1.jar", readmeJar(t, "# Documented 1.1"))
	if d := f.versionDetails(t, "org.example:documented", "1.1"); !strings.Contains(d.ReadmeHTML, "Documented 1.1") {
		t.Fatalf("README after POM then jar = %s", d.ReadmeHTML)
	}

	f.deployer.deployFile(base+"1.2/documented-1.2.jar", []byte("not a zip"))
	f.deployer.deployFile(base+"1.2/documented-1.2.pom", richPOM("1.2"))
	if d := f.versionDetails(t, "org.example:documented", "1.2"); d.ReadmeHTML != "" || d.Description != "Documented library" {
		t.Fatalf("details with a broken jar = %+v", d)
	}
}
