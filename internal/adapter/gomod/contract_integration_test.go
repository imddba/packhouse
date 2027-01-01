//go:build integration

package gomod_test

import (
	"testing"

	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/testkit/formattest"
)

type contractFixture struct{}

func (contractFixture) Format() model.Format { return model.FormatGo }

func (contractFixture) Package(namespace, name, version string) formattest.Package {
	return formattest.Package{Namespace: "git.example.com/" + namespace, Name: name, Version: version}
}

func modulePath(p formattest.Package) string {
	return p.Namespace + "/" + p.Name
}

func versionBase(p formattest.Package) string {
	return modulePath(p) + "/@v/" + p.Version
}

func (contractFixture) Publish(t *testing.T, p formattest.Package) []formattest.File {
	return []formattest.File{
		{Path: versionBase(p) + ".mod", Body: modFor(modulePath(p))},
		{Path: versionBase(p) + ".zip", Body: zipFor(t, modulePath(p), p.Version, true)},
	}
}

func (contractFixture) Main(t *testing.T, p formattest.Package) formattest.File {
	return formattest.File{Path: versionBase(p) + ".zip", Body: zipFor(t, modulePath(p), p.Version, true)}
}

func (contractFixture) Metadata(p formattest.Package) string {
	return modulePath(p) + "/@v/list"
}

func (contractFixture) PortalForm(t *testing.T, p formattest.Package) []formattest.Part {
	return []formattest.Part{
		{Name: "module", Body: []byte(modulePath(p))},
		{Name: "version", Body: []byte(p.Version)},
		{Name: "zip", FileName: p.Version + ".zip", Body: zipFor(t, modulePath(p), p.Version, true)},
	}
}

func (f contractFixture) ImportFiles(t *testing.T, p formattest.Package) []formattest.File {
	return f.Publish(t, p)
}

func (contractFixture) DerivedPath(p formattest.Package) string {
	return versionBase(p) + ".info"
}

func (contractFixture) ComponentName(p formattest.Package) string {
	return modulePath(p)
}

func (contractFixture) Versions() []string {
	return []string{"v1.2.0", "v1.9.0", "v1.10.0"}
}

func (contractFixture) NamespacePrefix(p formattest.Package) string {
	return p.Namespace + "/"
}

func (contractFixture) InvalidNamespacePrefix() string {
	return "/abs"
}

func TestFormatContract(t *testing.T) {
	t.Parallel()
	formattest.Run(t, contractFixture{})
}

func TestQueryPlans(t *testing.T) {
	formattest.Plans(t, contractFixture{})
}
