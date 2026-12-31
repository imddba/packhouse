package maven

import (
	"bytes"
	"encoding/xml"
	"sort"
	"strconv"
	"time"

	"example.com/packhouse/internal/apperr"
)

const timestampLayout = "20060102150405"

type Metadata struct {
	XMLName      xml.Name    `xml:"metadata"`
	ModelVersion string      `xml:"modelVersion,attr,omitempty"`
	GroupID      string      `xml:"groupId,omitempty"`
	ArtifactID   string      `xml:"artifactId,omitempty"`
	Version      string      `xml:"version,omitempty"`
	Versioning   *Versioning `xml:"versioning,omitempty"`
	Plugins      *Plugins    `xml:"plugins,omitempty"`
}

type Versioning struct {
	Latest           string            `xml:"latest,omitempty"`
	Release          string            `xml:"release,omitempty"`
	Snapshot         *Snapshot         `xml:"snapshot,omitempty"`
	Versions         *Versions         `xml:"versions,omitempty"`
	LastUpdated      string            `xml:"lastUpdated,omitempty"`
	SnapshotVersions *SnapshotVersions `xml:"snapshotVersions,omitempty"`
}

type Versions struct {
	Version []string `xml:"version"`
}

type Snapshot struct {
	Timestamp   string `xml:"timestamp,omitempty"`
	BuildNumber int    `xml:"buildNumber,omitempty"`
	LocalCopy   bool   `xml:"localCopy,omitempty"`
}

type SnapshotVersions struct {
	SnapshotVersion []SnapshotVersion `xml:"snapshotVersion"`
}

type SnapshotVersion struct {
	Classifier string `xml:"classifier,omitempty"`
	Extension  string `xml:"extension"`
	Value      string `xml:"value"`
	Updated    string `xml:"updated"`
}

type Plugins struct {
	Plugin []Plugin `xml:"plugin"`
}

type Plugin struct {
	Name       string `xml:"name,omitempty"`
	Prefix     string `xml:"prefix"`
	ArtifactID string `xml:"artifactId"`
}

func (m Metadata) Marshal() []byte {
	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	enc := xml.NewEncoder(&buf)
	enc.Indent("", "  ")
	_ = enc.Encode(m)
	buf.WriteByte('\n')
	return buf.Bytes()
}

func ParseMetadata(b []byte) (Metadata, error) {
	var m Metadata
	if err := xml.Unmarshal(b, &m); err != nil {
		return Metadata{}, apperr.Wrap(apperr.Invalid, "invalid maven-metadata.xml", err)
	}
	return m, nil
}

func FormatTimestamp(t time.Time) string {
	return t.UTC().Format(timestampLayout)
}

func ArtifactMetadata(groupID, artifactID string, versions []string, updated time.Time) Metadata {
	sorted := append([]string(nil), versions...)
	sort.SliceStable(sorted, func(i, j int) bool { return CompareVersions(sorted[i], sorted[j]) < 0 })
	v := &Versioning{Versions: &Versions{Version: sorted}, LastUpdated: FormatTimestamp(updated)}
	if len(sorted) > 0 {
		v.Latest = sorted[len(sorted)-1]
	}
	for i := len(sorted) - 1; i >= 0; i-- {
		if !IsSnapshot(sorted[i]) {
			v.Release = sorted[i]
			break
		}
	}
	return Metadata{GroupID: groupID, ArtifactID: artifactID, Versioning: v}
}

type SnapshotFile struct {
	Coord   Coord
	Updated time.Time
}

func SnapshotMetadata(groupID, artifactID, version string, files []SnapshotFile) Metadata {
	m := Metadata{ModelVersion: "1.1.0", GroupID: groupID, ArtifactID: artifactID, Version: version}
	v := &Versioning{}
	var latest SnapshotFile
	type key struct{ classifier, extension string }
	newest := map[key]SnapshotFile{}
	var lastUpdated time.Time
	for _, f := range files {
		if f.Updated.After(lastUpdated) {
			lastUpdated = f.Updated
		}
		if f.Coord.Timestamp == "" {
			continue
		}
		if f.Coord.Build > latest.Coord.Build || (f.Coord.Build == latest.Coord.Build && f.Coord.Timestamp > latest.Coord.Timestamp) {
			latest = f
		}
		k := key{f.Coord.Classifier, f.Coord.Extension}
		cur, ok := newest[k]
		if !ok || f.Coord.Build > cur.Coord.Build || (f.Coord.Build == cur.Coord.Build && f.Updated.After(cur.Updated)) {
			newest[k] = f
		}
	}
	if latest.Coord.Timestamp != "" {
		v.Snapshot = &Snapshot{Timestamp: latest.Coord.Timestamp, BuildNumber: latest.Coord.Build}
	} else if len(files) > 0 {
		v.Snapshot = &Snapshot{LocalCopy: true}
	}
	if !lastUpdated.IsZero() {
		v.LastUpdated = FormatTimestamp(lastUpdated)
	}
	if len(newest) > 0 {
		svs := make([]SnapshotVersion, 0, len(newest))
		for k, f := range newest {
			svs = append(svs, SnapshotVersion{
				Classifier: k.classifier,
				Extension:  k.extension,
				Value:      f.Coord.FileVersion,
				Updated:    FormatTimestamp(f.Updated),
			})
		}
		sort.Slice(svs, func(i, j int) bool {
			if svs[i].Extension != svs[j].Extension {
				return svs[i].Extension < svs[j].Extension
			}
			return svs[i].Classifier < svs[j].Classifier
		})
		v.SnapshotVersions = &SnapshotVersions{SnapshotVersion: svs}
	}
	m.Versioning = v
	return m
}

func Merge(docs []Metadata) Metadata {
	if len(docs) == 0 {
		return Metadata{}
	}
	if len(docs) == 1 {
		return docs[0]
	}
	out := Metadata{ModelVersion: docs[0].ModelVersion, GroupID: docs[0].GroupID, ArtifactID: docs[0].ArtifactID, Version: docs[0].Version}
	if out.Version != "" {
		return mergeSnapshot(docs, out)
	}
	seen := map[string]bool{}
	var versions []string
	var lastUpdated string
	plugins := map[string]Plugin{}
	for _, d := range docs {
		if d.Plugins != nil {
			for _, p := range d.Plugins.Plugin {
				if _, ok := plugins[p.Prefix]; !ok {
					plugins[p.Prefix] = p
				}
			}
		}
		if d.Versioning == nil {
			continue
		}
		if d.Versioning.LastUpdated > lastUpdated {
			lastUpdated = d.Versioning.LastUpdated
		}
		if d.Versioning.Versions == nil {
			continue
		}
		for _, v := range d.Versioning.Versions.Version {
			if !seen[v] {
				seen[v] = true
				versions = append(versions, v)
			}
		}
	}
	if len(plugins) > 0 {
		ps := make([]Plugin, 0, len(plugins))
		for _, p := range plugins {
			ps = append(ps, p)
		}
		sort.Slice(ps, func(i, j int) bool { return ps[i].Prefix < ps[j].Prefix })
		out.Plugins = &Plugins{Plugin: ps}
	}
	if len(versions) > 0 || lastUpdated != "" {
		merged := ArtifactMetadata(out.GroupID, out.ArtifactID, versions, time.Time{})
		merged.Versioning.LastUpdated = lastUpdated
		out.Versioning = merged.Versioning
	}
	return out
}

func mergeSnapshot(docs []Metadata, out Metadata) Metadata {
	best := docs[0]
	for _, d := range docs[1:] {
		if snapshotRank(d) > snapshotRank(best) {
			best = d
		}
	}
	out.Versioning = best.Versioning
	return out
}

func snapshotRank(m Metadata) string {
	if m.Versioning == nil {
		return ""
	}
	rank := m.Versioning.LastUpdated
	if m.Versioning.Snapshot != nil {
		rank += strconv.Itoa(1000000 + m.Versioning.Snapshot.BuildNumber)
	}
	return rank
}
