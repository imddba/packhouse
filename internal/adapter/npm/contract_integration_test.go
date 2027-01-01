//go:build integration

package npm_test

import (
	"testing"

	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/testkit/formattest"
)

type contractFixture struct{}

func (contractFixture) Format() model.Format { return model.FormatNpm }

func (contractFixture) Package(namespace, name, version string) formattest.Package {
	return formattest.Package{Namespace: "@" + namespace, Name: name, Version: version}
}

func fullName(p formattest.Package) string {
	return p.Namespace + "/" + p.Name
}

func (contractFixture) Publish(t *testing.T, p formattest.Package) []formattest.File {
	name := fullName(p)
	return []formattest.File{{Path: escape(name), Body: publishBody(t, name, p.Version, tarball(t, name, p.Version, nil), nil)}}
}

func (contractFixture) Main(t *testing.T, p formattest.Package) formattest.File {
	name := fullName(p)
	return formattest.File{Path: tarballPath(name, p.Version), Body: tarball(t, name, p.Version, nil)}
}

func (contractFixture) Metadata(p formattest.Package) string {
	return escape(fullName(p))
}

func (f contractFixture) PortalForm(t *testing.T, p formattest.Package) []formattest.Part {
	return []formattest.Part{
		{Name: "tag", Body: []byte("latest")},
		{Name: "tarball", FileName: p.Name + "-" + p.Version + ".tgz", Body: f.Main(t, p).Body},
	}
}

func (f contractFixture) ImportFiles(t *testing.T, p formattest.Package) []formattest.File {
	return []formattest.File{f.Main(t, p)}
}

func (contractFixture) DerivedPath(formattest.Package) string {
	return ""
}

func (contractFixture) ComponentName(p formattest.Package) string {
	return fullName(p)
}

func (contractFixture) Versions() []string {
	return []string{"1.2.0-beta.1", "1.2.0", "1.10.0"}
}

func (contractFixture) NamespacePrefix(p formattest.Package) string {
	return p.Namespace
}

func (contractFixture) InvalidNamespacePrefix() string {
	return "company"
}

func (f contractFixture) UpstreamFiles(t *testing.T, p formattest.Package) []formattest.File {
	name := fullName(p)
	doc := upstreamDocument(t, "https://registry.example/", name, map[string][]byte{p.Version: f.Main(t, p).Body}, map[string]string{"latest": p.Version})
	return []formattest.File{{Path: name, Body: doc}}
}

func TestFormatContract(t *testing.T) {
	t.Parallel()
	formattest.Run(t, contractFixture{})
}

func TestQueryPlans(t *testing.T) {
	formattest.Plans(t, contractFixture{})
}
