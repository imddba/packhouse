package maven

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"path"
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
	Developers []struct {
		ID    string `xml:"id"`
		Name  string `xml:"name"`
		Email string `xml:"email"`
	} `xml:"developers>developer"`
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
	for _, dev := range doc.Developers {
		name, email := resolve(dev.Name), resolve(dev.Email)
		if name == "" {
			name = resolve(dev.ID)
		}
		switch {
		case name != "" && email != "":
			d.Authors = append(d.Authors, name+" <"+email+">")
		case name != "":
			d.Authors = append(d.Authors, name)
		case email != "":
			d.Authors = append(d.Authors, email)
		}
	}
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

func isMainJar(c Coord) bool {
	return c.Extension == "jar" && c.Classifier == ""
}

func jarReadmeRank(name string) int {
	dir, file := path.Split(name)
	rank := 0
	switch strings.ToLower(file) {
	case "readme.md", "readme.markdown":
		rank = 1
	case "readme", "readme.txt":
		rank = 2
	default:
		return 0
	}
	switch dir {
	case "":
		return rank
	case "META-INF/":
		return rank + 2
	}
	return 0
}

func JarReadme(r io.ReaderAt, size int64) ([]byte, error) {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, err
	}
	var best *zip.File
	bestRank := 0
	for _, f := range zr.File {
		if rank := jarReadmeRank(f.Name); rank != 0 && (bestRank == 0 || rank < bestRank) {
			best, bestRank = f, rank
		}
	}
	if best == nil {
		return nil, nil
	}
	rc, err := best.Open()
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()
	return io.ReadAll(io.LimitReader(rc, pkgmeta.MaxReadme+1))
}

type mainFiles struct {
	pom *engine.Asset
	jar *engine.Asset
}

func newer(cur *engine.Asset, f *engine.Asset) bool {
	return cur == nil || f.CreatedAt.After(cur.CreatedAt) || (f.CreatedAt.Equal(cur.CreatedAt) && f.Path > cur.Path)
}

func (a *Adapter) mainFiles(ctx context.Context, versionID int64) (mainFiles, error) {
	files, err := a.eng.Store().ListVersionFiles(ctx, versionID, maxPOMFiles)
	if err != nil {
		return mainFiles{}, err
	}
	var out mainFiles
	for i := range files {
		mp, err := Parse(files[i].Path)
		if err != nil || mp.Kind != KindArtifact {
			continue
		}
		switch {
		case isMainPOM(mp.Coord) && newer(out.pom, &files[i]):
			out.pom = &files[i]
		case isMainJar(mp.Coord) && newer(out.jar, &files[i]):
			out.jar = &files[i]
		}
	}
	return out, nil
}

func (a *Adapter) details(ctx context.Context, repo engine.Repository, pom []byte, jar *engine.Asset) (model.VersionDetails, error) {
	d, err := ParsePOM(pom)
	if err != nil || jar == nil {
		return d, err
	}
	readme, err := JarReadme(a.eng.AssetReaderAt(ctx, repo, *jar), jar.Size)
	if err != nil || len(readme) == 0 {
		return d, nil
	}
	r := pkgmeta.RenderReadme(readme, d.RepositoryURL, "")
	d.ReadmeHTML, d.ReadmeTruncated = r.HTML, r.Truncated
	return d, nil
}

func (a *Adapter) recordPOM(ctx context.Context, repo engine.Repository, asset engine.Asset, c *capture) {
	if asset.VersionID == nil || c.overflow {
		return
	}
	data := c.buf.Bytes()
	_ = a.eng.RecordDetails(ctx, repo, *asset.VersionID, func(ctx context.Context) (model.VersionDetails, error) {
		files, err := a.mainFiles(ctx, *asset.VersionID)
		if err != nil {
			return model.VersionDetails{}, err
		}
		return a.details(ctx, repo, data, files.jar)
	})
}

func (a *Adapter) recordJar(ctx context.Context, repo engine.Repository, asset engine.Asset) {
	if asset.VersionID == nil {
		return
	}
	files, err := a.mainFiles(ctx, *asset.VersionID)
	if err != nil || files.pom == nil {
		return
	}
	_ = a.recordFrom(ctx, repo, *asset.VersionID, files)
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
	files, err := a.mainFiles(ctx, v.ID)
	if err != nil {
		return err
	}
	if files.pom == nil {
		return apperr.New(apperr.NotFound, "version "+v.Version+" has no POM")
	}
	return a.recordFrom(ctx, repo, v.ID, files)
}

func (a *Adapter) recordFrom(ctx context.Context, repo model.Repository, versionID int64, files mainFiles) error {
	return a.eng.RecordDetails(ctx, repo, versionID, func(ctx context.Context) (model.VersionDetails, error) {
		body, err := a.eng.OpenAsset(ctx, repo, *files.pom)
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
		return a.details(ctx, repo, data, files.jar)
	})
}
