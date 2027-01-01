//go:build integration

package maven_test

import (
	"strings"
	"testing"

	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/testkit/formattest"
)

type contractFixture struct{}

func (contractFixture) Format() model.Format { return model.FormatMaven }

func (contractFixture) Package(namespace, name, version string) formattest.Package {
	return formattest.Package{Namespace: "org." + namespace, Name: name, Version: version}
}

func artifactBase(p formattest.Package) string {
	return strings.ReplaceAll(p.Namespace, ".", "/") + "/" + p.Name + "/" + p.Version + "/" + p.Name + "-" + p.Version
}

func jarFile(p formattest.Package) formattest.File {
	return formattest.File{Path: artifactBase(p) + ".jar", Body: []byte("jar " + p.Namespace + ":" + p.Name + ":" + p.Version)}
}

func pomFile(p formattest.Package) formattest.File {
	return formattest.File{Path: artifactBase(p) + ".pom", Body: pomFor(p.Namespace, p.Name, p.Version)}
}

func (contractFixture) Publish(_ *testing.T, p formattest.Package) []formattest.File {
	return []formattest.File{pomFile(p), jarFile(p)}
}

func (contractFixture) Main(_ *testing.T, p formattest.Package) formattest.File {
	return jarFile(p)
}

func (contractFixture) Metadata(p formattest.Package) string {
	return strings.ReplaceAll(p.Namespace, ".", "/") + "/" + p.Name + "/maven-metadata.xml"
}

func (contractFixture) PortalForm(_ *testing.T, p formattest.Package) []formattest.Part {
	jar := jarFile(p)
	return []formattest.Part{
		{Name: "group_id", Body: []byte(p.Namespace)},
		{Name: "artifact_id", Body: []byte(p.Name)},
		{Name: "version", Body: []byte(p.Version)},
		{Name: "generate_pom", Body: []byte("true")},
		{Name: "files", FileName: p.Name + "-" + p.Version + ".jar", Body: jar.Body},
	}
}

func (contractFixture) ImportFiles(_ *testing.T, p formattest.Package) []formattest.File {
	return []formattest.File{pomFile(p), jarFile(p)}
}

func (contractFixture) DerivedPath(p formattest.Package) string {
	return artifactBase(p) + ".jar.sha1"
}

func (contractFixture) ComponentName(p formattest.Package) string {
	return p.Namespace + ":" + p.Name
}

func (contractFixture) Versions() []string {
	return []string{"1.2", "1.9", "1.10"}
}

func (contractFixture) NamespacePrefix(p formattest.Package) string {
	return p.Namespace
}

func (contractFixture) InvalidNamespacePrefix() string {
	return "org..bad"
}

func TestFormatContract(t *testing.T) {
	t.Parallel()
	formattest.Run(t, contractFixture{})
}

func TestQueryPlans(t *testing.T) {
	formattest.Plans(t, contractFixture{})
}
