package maven

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/format"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/pkgmeta"
)

const (
	maxPOM      = 2 << 20
	maxPOMFiles = 1000

	maxPropertyExpansion = 1 << 20
)

var propertyRef = regexp.MustCompile(`\$\{([^}]+)\}`)

type pomProperties map[string]string

func (p *pomProperties) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	*p = pomProperties{}
	for {
		tok, err := d.Token()
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			var v string
			if err := d.DecodeElement(&v, &t); err != nil {
				return err
			}
			(*p)[t.Name.Local] = strings.TrimSpace(v)
		case xml.EndElement:
			return nil
		}
	}
}

type pomDependency struct {
	GroupID    string `xml:"groupId"`
	ArtifactID string `xml:"artifactId"`
	Version    string `xml:"version"`
	Scope      string `xml:"scope"`
	Optional   string `xml:"optional"`
}

type pomDocument struct {
	GroupID     string `xml:"groupId"`
	ArtifactID  string `xml:"artifactId"`
	Version     string `xml:"version"`
	Name        string `xml:"name"`
	Description string `xml:"description"`
	URL         string `xml:"url"`
	Parent      struct {
		GroupID string `xml:"groupId"`
		Version string `xml:"version"`
	} `xml:"parent"`
	Licenses []struct {
		Name string `xml:"name"`
	} `xml:"licenses>license"`
	SCM struct {
		URL        string `xml:"url"`
		Connection string `xml:"connection"`
	} `xml:"scm"`
	Properties   pomProperties   `xml:"properties"`
	Dependencies []pomDependency `xml:"dependencies>dependency"`
}

func latin1Reader(charset string, input io.Reader) (io.Reader, error) {
	switch strings.ToLower(charset) {
	case "iso-8859-1", "latin1", "latin-1", "us-ascii", "ascii":
		data, err := io.ReadAll(input)
		if err != nil {
			return nil, err
		}
		out := make([]byte, 0, len(data))
		for _, b := range data {
			out = utf8.AppendRune(out, rune(b))
		}
		return bytes.NewReader(out), nil
	}
	return input, nil
}

func ParsePOM(data []byte) (model.VersionDetails, error) {
	var doc pomDocument
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.CharsetReader = latin1Reader
	dec.Strict = false
	if err := dec.Decode(&doc); err != nil {
		return model.VersionDetails{}, apperr.Wrap(apperr.Invalid, "the POM is not valid XML", err)
	}
	resolve := doc.resolver()
	d := model.VersionDetails{
		Description: resolve(doc.Description),
		Homepage:    resolve(doc.URL),
	}
	if d.Description == "" && doc.Name != "" && doc.Name != doc.ArtifactID {
		d.Description = resolve(doc.Name)
	}
	var licenses []string
	for _, l := range doc.Licenses {
		if name := strings.TrimSpace(resolve(l.Name)); name != "" {
			licenses = append(licenses, name)
		}
	}
	d.License = strings.Join(licenses, ", ")
	if scm := strings.TrimSpace(resolve(doc.SCM.URL)); scm != "" {
		d.RepositoryURL = repositoryURL(scm)
	}
	if d.RepositoryURL == "" {
		d.RepositoryURL = repositoryURL(resolve(doc.SCM.Connection))
	}
	for _, dep := range doc.Dependencies {
		if dep.GroupID == "" || dep.ArtifactID == "" {
			continue
		}
		scope := strings.TrimSpace(dep.Scope)
		if strings.TrimSpace(dep.Optional) == "true" {
			scope = strings.TrimSpace(scope + " optional")
		}
		d.Dependencies = append(d.Dependencies, model.Dependency{
			Name: resolve(dep.GroupID) + ":" + resolve(dep.ArtifactID), Version: resolve(dep.Version), Scope: scope,
		})
	}
	if strings.Contains(d.Homepage, "${") {
		d.Homepage = ""
	}
	return d, nil
}

func (doc pomDocument) resolver() func(string) string {
	props := map[string]string{}
	for k, v := range doc.Properties {
		props[k] = v
	}
	version, groupID := doc.Version, doc.GroupID
	if version == "" {
		version = doc.Parent.Version
	}
	if groupID == "" {
		groupID = doc.Parent.GroupID
	}
	for _, prefix := range []string{"project.", "pom.", ""} {
		props[prefix+"version"] = version
		props[prefix+"groupId"] = groupID
		props[prefix+"artifactId"] = doc.ArtifactID
	}
	props["project.parent.version"] = doc.Parent.Version
	props["project.parent.groupId"] = doc.Parent.GroupID
	budget := maxPropertyExpansion
	return func(s string) string {
		s = strings.TrimSpace(s)
		for range 5 {
			if !strings.Contains(s, "${") {
				break
			}
			s = propertyRef.ReplaceAllStringFunc(s, func(m string) string {
				v, ok := props[m[2:len(m)-1]]
				if !ok || len(v) > budget {
					return m
				}
				budget -= len(v)
				return v
			})
		}
		return s
	}
}

func repositoryURL(raw string) string {
	if strings.Contains(raw, "${") {
		return ""
	}
	return pkgmeta.RepositoryURL(raw)
}

type capture struct {
	buf      bytes.Buffer
	overflow bool
}

func (c *capture) Write(p []byte) (int, error) {
	if !c.overflow {
		if c.buf.Len()+len(p) > maxPOM {
			c.overflow = true
			c.buf.Reset()
		} else {
			c.buf.Write(p)
		}
	}
	return len(p), nil
}

func isMainPOM(c Coord) bool {
	return c.Extension == "pom" && c.Classifier == ""
}

func (a *Adapter) recordPOM(ctx context.Context, repo engine.Repository, asset engine.Asset, c *capture) {
	if asset.VersionID == nil || c.overflow {
		return
	}
	data := c.buf.Bytes()
	_ = a.eng.RecordDetails(ctx, repo, *asset.VersionID, func(context.Context) (model.VersionDetails, error) {
		return ParsePOM(data)
	})
}

func (a *Adapter) Prerelease(version string) bool {
	return hasPreQualifier(parseVersion(version))
}

func hasPreQualifier(items listItem) bool {
	for _, it := range items {
		switch v := it.(type) {
		case stringItem:
			switch string(v) {
			case "alpha", "beta", "milestone", "rc", "snapshot":
				return true
			}
		case listItem:
			if hasPreQualifier(v) {
				return true
			}
		}
	}
	return false
}

func (a *Adapter) PackageView(model.Package) format.PackageView {
	return format.PackageView{}
}

func (a *Adapter) VersionNotice(model.Version, model.VersionDetails) *format.Notice {
	return nil
}

func (a *Adapter) RefreshDetails(ctx context.Context, repo model.Repository, v model.Version) error {
	files, err := a.eng.Store().ListVersionFiles(ctx, v.ID, maxPOMFiles)
	if err != nil {
		return err
	}
	var pom *engine.Asset
	for i, f := range files {
		mp, err := Parse(f.Path)
		if err != nil || mp.Kind != KindArtifact || !isMainPOM(mp.Coord) {
			continue
		}
		if pom == nil || f.CreatedAt.After(pom.CreatedAt) || (f.CreatedAt.Equal(pom.CreatedAt) && f.Path > pom.Path) {
			pom = &files[i]
		}
	}
	if pom == nil {
		return apperr.New(apperr.NotFound, "version "+v.Version+" has no POM")
	}
	return a.eng.RecordDetails(ctx, repo, v.ID, func(ctx context.Context) (model.VersionDetails, error) {
		body, err := a.eng.OpenAsset(ctx, repo, *pom)
		if err != nil {
			return model.VersionDetails{}, err
		}
		defer func() { _ = body.Close() }()
		data, err := io.ReadAll(io.LimitReader(body, maxPOM+1))
		if err != nil {
			return model.VersionDetails{}, apperr.Wrap(apperr.Unavailable, "storage read failed", err)
		}
		if len(data) > maxPOM {
			return model.VersionDetails{}, errors.New("the POM is too large")
		}
		return ParsePOM(data)
	})
}
