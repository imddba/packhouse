package maven

import (
	"bytes"
	"context"
	"encoding/xml"
	"io"
	"strings"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
)

type UploadCoordinates struct {
	GroupID     string
	ArtifactID  string
	Version     string
	Packaging   string
	GeneratePOM bool
}

type UploadSession struct {
	adapter *Adapter
	target  engine.Repository
	who     engine.Principal
	coords  UploadCoordinates
	seen    map[string]bool
	hasPOM  bool
	assets  []engine.Asset
}

type pomModel struct {
	XMLName      xml.Name `xml:"project"`
	Xmlns        string   `xml:"xmlns,attr"`
	ModelVersion string   `xml:"modelVersion"`
	GroupID      string   `xml:"groupId"`
	ArtifactID   string   `xml:"artifactId"`
	Version      string   `xml:"version"`
	Packaging    string   `xml:"packaging,omitempty"`
}

func GeneratePOM(groupID, artifactID, version, packaging string) []byte {
	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	enc := xml.NewEncoder(&buf)
	enc.Indent("", "  ")
	_ = enc.Encode(pomModel{
		Xmlns:        "http://maven.apache.org/POM/4.0.0",
		ModelVersion: "4.0.0",
		GroupID:      groupID,
		ArtifactID:   artifactID,
		Version:      version,
		Packaging:    packaging,
	})
	buf.WriteByte('\n')
	return buf.Bytes()
}

func (c UploadCoordinates) validate() error {
	for name, v := range map[string]string{"group_id": c.GroupID, "artifact_id": c.ArtifactID, "version": c.Version} {
		if v == "" {
			return apperr.New(apperr.Invalid, name+" is required")
		}
	}
	for _, seg := range append(strings.Split(c.GroupID, "."), c.ArtifactID, c.Version) {
		if !segmentPattern.MatchString(seg) {
			return apperr.New(apperr.Invalid, "coordinates contain invalid characters")
		}
	}
	if IsSnapshot(c.Version) {
		return apperr.New(apperr.Invalid, "snapshot versions cannot be uploaded from the portal; use mvn deploy")
	}
	return nil
}

func (a *Adapter) BeginUpload(ctx context.Context, repo engine.Repository, who engine.Principal, c UploadCoordinates) (*UploadSession, error) {
	target, err := a.writeTarget(ctx, repo)
	if err != nil {
		return nil, err
	}
	if err := c.validate(); err != nil {
		return nil, err
	}
	if err := checkVersionPolicy(target, Coord{Version: c.Version}); err != nil {
		return nil, err
	}
	dir := ArtifactDir(c.GroupID, c.ArtifactID) + "/" + c.Version + "/"
	if !a.authz.Can(ctx, who, target, dir, engine.ActionWrite) {
		if who.Anonymous {
			return nil, apperr.New(apperr.Unauthenticated, "authentication required")
		}
		return nil, apperr.New(apperr.Forbidden, "permission denied")
	}
	return &UploadSession{adapter: a, target: target, who: who, coords: c, seen: map[string]bool{}}, nil
}

func (s *UploadSession) Target() engine.Repository {
	return s.target
}

func (s *UploadSession) Add(ctx context.Context, classifier, extension string, body io.Reader) (engine.Asset, error) {
	ext := strings.TrimPrefix(strings.TrimSpace(extension), ".")
	classifier = strings.TrimSpace(classifier)
	if ext == "" || strings.ContainsAny(ext, "/\\") {
		return engine.Asset{}, apperr.New(apperr.Invalid, "each file needs an extension")
	}
	if classifier != "" && !segmentPattern.MatchString(classifier) {
		return engine.Asset{}, apperr.New(apperr.Invalid, "classifier contains invalid characters")
	}
	key := classifier + "." + ext
	if s.seen[key] {
		return engine.Asset{}, apperr.New(apperr.Invalid, "two files share the same classifier and extension")
	}
	s.seen[key] = true
	if classifier == "" && ext == "pom" {
		s.hasPOM = true
	}
	p := ArtifactPath(s.coords.GroupID, s.coords.ArtifactID, s.coords.Version, classifier, ext)
	if !s.adapter.authz.Can(ctx, s.who, s.target, p, engine.ActionWrite) {
		return engine.Asset{}, apperr.New(apperr.Forbidden, "permission denied")
	}
	mp, err := Parse(p)
	if err != nil {
		return engine.Asset{}, err
	}
	if err := s.adapter.putArtifact(ctx, s.target, mp, body, s.who); err != nil {
		return engine.Asset{}, err
	}
	as, err := s.adapter.eng.FindVisibleAsset(ctx, s.target, p)
	if err != nil {
		return engine.Asset{}, err
	}
	s.assets = append(s.assets, as)
	return as, nil
}

func (s *UploadSession) Finish(ctx context.Context) ([]engine.Asset, error) {
	if len(s.assets) == 0 {
		return nil, apperr.New(apperr.Invalid, "at least one file is required")
	}
	if !s.hasPOM && s.coords.GeneratePOM {
		packaging := s.coords.Packaging
		if packaging == "" {
			packaging = "jar"
		}
		pom := GeneratePOM(s.coords.GroupID, s.coords.ArtifactID, s.coords.Version, packaging)
		if _, err := s.Add(ctx, "", "pom", bytes.NewReader(pom)); err != nil {
			return s.assets, err
		}
	}
	return s.assets, nil
}
