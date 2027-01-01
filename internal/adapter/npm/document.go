package npm

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"path"
	"strconv"
	"strings"
	"time"

	"example.com/packhouse/internal/apperr"
)

const (
	timeLayout        = "2006-01-02T15:04:05.000Z"
	contentFull       = "application/json"
	contentAbbrev     = "application/vnd.npm.install-v1+json"
	deprecatedDefault = "this version is deprecated"
)

var managedFields = map[string]bool{
	"_id": true, "_rev": true, "name": true, "dist-tags": true, "versions": true, "time": true,
	"_attachments": true, "_revisions": true, "modified": true,
}

var summaryFields = []string{
	"description", "readme", "readmeFilename", "keywords", "license", "homepage", "repository",
	"author", "bugs", "contributors", "maintainers",
}

var abbreviatedFields = []string{
	"name", "version", "deprecated", "dependencies", "optionalDependencies", "devDependencies",
	"bundleDependencies", "bundledDependencies", "peerDependencies", "peerDependenciesMeta", "bin",
	"directories", "dist", "engines", "os", "cpu", "libc", "funding", "license", "_hasShrinkwrap",
	"hasInstallScript", "acceptDependencies",
}

type document struct {
	Name     string
	Fields   map[string]json.RawMessage
	Versions map[string]json.RawMessage
	Tags     map[string]string
	Times    map[string]string
	Rev      string
}

func newDocument(name string) *document {
	return &document{
		Name: name, Fields: map[string]json.RawMessage{}, Versions: map[string]json.RawMessage{},
		Tags: map[string]string{}, Times: map[string]string{},
	}
}

func parseDocument(body []byte) (*document, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil {
		return nil, apperr.Wrap(apperr.BadGateway, "package document is not valid JSON", err)
	}
	var name string
	_ = json.Unmarshal(top["name"], &name)
	d := newDocument(name)
	if raw, ok := top["versions"]; ok {
		if err := json.Unmarshal(raw, &d.Versions); err != nil {
			return nil, apperr.Wrap(apperr.BadGateway, "package document has malformed versions", err)
		}
	}
	d.Tags = stringMap(top["dist-tags"])
	d.Times = stringMap(top["time"])
	_ = json.Unmarshal(top["_rev"], &d.Rev)
	for k, v := range top {
		if !managedFields[k] {
			d.Fields[k] = v
		}
	}
	return d, nil
}

func stringMap(raw json.RawMessage) map[string]string {
	out := map[string]string{}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return out
	}
	for k, v := range m {
		var s string
		if json.Unmarshal(v, &s) == nil {
			out[k] = s
		}
	}
	return out
}

func (d *document) versionList() []string {
	out := make([]string, 0, len(d.Versions))
	for v := range d.Versions {
		out = append(out, v)
	}
	return out
}

func (d *document) normalizeTags() {
	for tag, v := range d.Tags {
		if _, ok := d.Versions[v]; !ok {
			delete(d.Tags, tag)
		}
	}
	if _, ok := d.Tags["latest"]; !ok && len(d.Versions) > 0 {
		d.Tags["latest"] = Highest(d.versionList(), true)
	}
}

func (d *document) summarize() {
	latest, ok := d.Versions[d.Tags["latest"]]
	if !ok {
		return
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(latest, &m) != nil {
		return
	}
	for _, k := range summaryFields {
		if v, ok := m[k]; ok {
			d.Fields[k] = v
		}
	}
}

func merge(docs []*document) *document {
	if len(docs) == 1 {
		return docs[0]
	}
	out := newDocument(docs[0].Name)
	maps.Copy(out.Fields, docs[0].Fields)
	out.Rev = docs[0].Rev
	for _, d := range docs {
		for v, raw := range d.Versions {
			if _, taken := out.Versions[v]; taken {
				continue
			}
			out.Versions[v] = raw
			if t, ok := d.Times[v]; ok {
				out.Times[v] = t
			}
		}
		for tag, v := range d.Tags {
			if _, taken := out.Tags[tag]; !taken {
				if _, provided := d.Versions[v]; provided {
					out.Tags[tag] = v
				}
			}
		}
		if c := d.Times["created"]; c != "" && (out.Times["created"] == "" || c < out.Times["created"]) {
			out.Times["created"] = c
		}
		if m := d.Times["modified"]; m > out.Times["modified"] {
			out.Times["modified"] = m
		}
	}
	return out
}

func tarballFile(raw json.RawMessage, n Name, version string) string {
	var dist struct {
		Tarball string `json:"tarball"`
	}
	var m struct {
		Dist json.RawMessage `json:"dist"`
	}
	if json.Unmarshal(raw, &m) == nil {
		_ = json.Unmarshal(m.Dist, &dist)
	}
	t := dist.Tarball
	if i := strings.Index(t, "?"); i >= 0 {
		t = t[:i]
	}
	if i := strings.LastIndex(t, "/-/"); i >= 0 {
		t = t[i+3:]
	} else {
		t = path.Base(t)
	}
	if t == "" || t == "." || t == "/" || strings.Contains(t, "/") || !strings.HasSuffix(t, ".tgz") {
		return n.TarballName(version)
	}
	return t
}

type integrity struct {
	Integrity string `json:"integrity"`
	Shasum    string `json:"shasum"`
}

func (d *document) integrityOf(n Name, file string) (integrity, bool) {
	for v, raw := range d.Versions {
		if tarballFile(raw, n, v) != file {
			continue
		}
		var m struct {
			Dist integrity `json:"dist"`
		}
		if json.Unmarshal(raw, &m) != nil {
			return integrity{}, false
		}
		return m.Dist, true
	}
	return integrity{}, false
}

func renderVersion(raw json.RawMessage, n Name, version, base string, abbreviated bool) (json.RawMessage, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, apperr.Wrap(apperr.BadGateway, "malformed manifest for version "+version, err)
	}
	dist := map[string]json.RawMessage{}
	if d, ok := m["dist"]; ok {
		_ = json.Unmarshal(d, &dist)
	}
	url, _ := json.Marshal(base + n.Full + "/-/" + tarballFile(raw, n, version))
	dist["tarball"] = url
	m["dist"], _ = json.Marshal(dist)
	if abbreviated {
		if _, ok := m["hasInstallScript"]; !ok && hasInstallScript(m["scripts"]) {
			m["hasInstallScript"] = json.RawMessage("true")
		}
		picked := make(map[string]json.RawMessage, len(abbreviatedFields))
		for _, k := range abbreviatedFields {
			if v, ok := m[k]; ok {
				picked[k] = v
			}
		}
		m = picked
	}
	return json.Marshal(m)
}

func hasInstallScript(raw json.RawMessage) bool {
	var scripts map[string]json.RawMessage
	if json.Unmarshal(raw, &scripts) != nil {
		return false
	}
	for _, k := range []string{"preinstall", "install", "postinstall"} {
		if _, ok := scripts[k]; ok {
			return true
		}
	}
	return false
}

func (d *document) render(n Name, base string, abbreviated bool) ([]byte, error) {
	versions := make(map[string]json.RawMessage, len(d.Versions))
	for v, raw := range d.Versions {
		out, err := renderVersion(raw, n, v, base, abbreviated)
		if err != nil {
			return nil, err
		}
		versions[v] = out
	}
	var out map[string]any
	if abbreviated {
		out = map[string]any{"name": d.Name, "dist-tags": d.Tags, "versions": versions}
		if m := d.Times["modified"]; m != "" {
			out["modified"] = m
		}
	} else {
		out = make(map[string]any, len(d.Fields)+6)
		for k, v := range d.Fields {
			out[k] = v
		}
		out["_id"], out["name"], out["dist-tags"], out["versions"], out["time"] = d.Name, d.Name, d.Tags, versions, d.Times
		if d.Rev != "" {
			out["_rev"] = d.Rev
		}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(out); err != nil {
		return nil, apperr.Wrap(apperr.Internal, "encode package document", err)
	}
	return buf.Bytes(), nil
}

func formatTime(t time.Time) string {
	return t.UTC().Format(timeLayout)
}

func revision(name string, rev int64) string {
	sum := sha256.Sum256([]byte(name + "\x00" + strconv.FormatInt(rev, 10)))
	return strconv.FormatInt(rev, 10) + "-" + hex.EncodeToString(sum[:16])
}
