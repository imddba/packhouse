package maven

import (
	"regexp"
	"strconv"
	"strings"

	"example.com/packhouse/internal/apperr"
)

type Kind int

const (
	KindDirectory Kind = iota
	KindArtifact
	KindChecksum
	KindMetadata
)

const MetadataFile = "maven-metadata.xml"

const snapshotSuffix = "-SNAPSHOT"

var checksumAlgos = []string{"sha512", "sha256", "sha1", "md5"}

var (
	segmentPattern   = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._\-+~]*$`)
	timestampPattern = regexp.MustCompile(`^(\d{8}\.\d{6})-(\d+)`)
)

type Coord struct {
	GroupID     string
	ArtifactID  string
	Version     string
	FileVersion string
	Classifier  string
	Extension   string
	Snapshot    bool
	Timestamp   string
	Build       int
}

func (c Coord) PackageName() string {
	return c.GroupID + ":" + c.ArtifactID
}

type Path struct {
	Kind      Kind
	Raw       string
	Algo      string
	Base      *Path
	Coord     Coord
	MetaGroup string
	MetaArt   string
	MetaVer   string
}

func IsSnapshot(version string) bool {
	return strings.HasSuffix(version, snapshotSuffix)
}

func Parse(p string) (Path, error) {
	if p == "" || strings.HasSuffix(p, "/") {
		return Path{Kind: KindDirectory, Raw: p}, nil
	}
	for _, algo := range checksumAlgos {
		if base, ok := strings.CutSuffix(p, "."+algo); ok {
			bp, err := Parse(base)
			if err != nil {
				return Path{}, err
			}
			if bp.Kind == KindDirectory || bp.Kind == KindChecksum {
				return Path{}, invalidLayout()
			}
			return Path{Kind: KindChecksum, Raw: p, Algo: algo, Base: &bp, Coord: bp.Coord}, nil
		}
	}
	segs := strings.Split(p, "/")
	for _, s := range segs {
		if !segmentPattern.MatchString(s) {
			return Path{}, invalidLayout()
		}
	}
	name := segs[len(segs)-1]
	dirs := segs[:len(segs)-1]
	if name == MetadataFile {
		return parseMetadata(p, dirs)
	}
	if len(segs) < 4 {
		return Path{}, invalidLayout()
	}
	c, err := parseArtifact(dirs[:len(dirs)-2], dirs[len(dirs)-2], dirs[len(dirs)-1], name)
	if err != nil {
		return Path{}, err
	}
	return Path{Kind: KindArtifact, Raw: p, Coord: c}, nil
}

func parseMetadata(p string, dirs []string) (Path, error) {
	if len(dirs) == 0 {
		return Path{}, invalidLayout()
	}
	mp := Path{Kind: KindMetadata, Raw: p}
	last := dirs[len(dirs)-1]
	if IsSnapshot(last) && len(dirs) >= 3 {
		mp.MetaVer = last
		mp.MetaArt = dirs[len(dirs)-2]
		mp.MetaGroup = strings.Join(dirs[:len(dirs)-2], ".")
		return mp, nil
	}
	mp.MetaArt = last
	mp.MetaGroup = strings.Join(dirs[:len(dirs)-1], ".")
	return mp, nil
}

func parseArtifact(groupSegs []string, artifactID, version, name string) (Coord, error) {
	c := Coord{
		GroupID:    strings.Join(groupSegs, "."),
		ArtifactID: artifactID,
		Version:    version,
		Snapshot:   IsSnapshot(version),
	}
	rest, ok := strings.CutPrefix(name, artifactID+"-")
	if !ok {
		return Coord{}, invalidLayout()
	}
	switch {
	case strings.HasPrefix(rest, version):
		c.FileVersion = version
		rest = rest[len(version):]
	case c.Snapshot:
		base := strings.TrimSuffix(version, snapshotSuffix)
		after, ok := strings.CutPrefix(rest, base+"-")
		if !ok {
			return Coord{}, invalidLayout()
		}
		m := timestampPattern.FindStringSubmatch(after)
		if m == nil {
			return Coord{}, invalidLayout()
		}
		build, err := strconv.Atoi(m[2])
		if err != nil {
			return Coord{}, invalidLayout()
		}
		c.Timestamp = m[1]
		c.Build = build
		c.FileVersion = base + "-" + m[0]
		rest = after[len(m[0]):]
	default:
		return Coord{}, invalidLayout()
	}
	switch {
	case strings.HasPrefix(rest, "-"):
		classifier, ext, ok := strings.Cut(rest[1:], ".")
		if !ok || classifier == "" || ext == "" {
			return Coord{}, invalidLayout()
		}
		c.Classifier, c.Extension = classifier, ext
	case strings.HasPrefix(rest, ".") && len(rest) > 1:
		c.Extension = rest[1:]
	default:
		return Coord{}, invalidLayout()
	}
	return c, nil
}

func ArtifactPath(groupID, artifactID, version, classifier, extension string) string {
	name := artifactID + "-" + version
	if classifier != "" {
		name += "-" + classifier
	}
	return strings.ReplaceAll(groupID, ".", "/") + "/" + artifactID + "/" + version + "/" + name + "." + extension
}

func ArtifactDir(groupID, artifactID string) string {
	return strings.ReplaceAll(groupID, ".", "/") + "/" + artifactID
}

func invalidLayout() error {
	return apperr.New(apperr.Invalid, "path does not follow the Maven repository layout")
}
