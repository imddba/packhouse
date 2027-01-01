package npm

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
)

const sampleDocument = `{
  "_id": "@s/n", "_rev": "7-abc", "name": "@s/n", "description": "old", "readme": "x",
  "dist-tags": {"latest": "1.0.0", "beta": "2.0.0-beta.1", "gone": "9.9.9", "bad": 1},
  "versions": {
    "1.0.0": {"name": "@s/n", "version": "1.0.0", "description": "first", "scripts": {"postinstall": "node x"},
      "dist": {"tarball": "https://registry.npmjs.org/@s/n/-/n-1.0.0.tgz", "shasum": "ABCDEF0123456789abcdef0123456789abcdef01",
        "integrity": "sha512-` + sha512B64 + ` sha1-bad!"}},
    "2.0.0-beta.1": {"name": "@s/n", "version": "2.0.0-beta.1", "dist": {"tarball": "https://cdn.example/files/custom.tgz?x=1"}}
  },
  "time": {"created": "2020-01-01T00:00:00.000Z", "modified": "2021-01-01T00:00:00.000Z", "1.0.0": "2020-01-01T00:00:00.000Z"},
  "_attachments": {}
}`

const sha512B64 = "z4PhNX7vuL3xVChQ1m2AB9Yg5AULVxXcg/SpIdNs6c5H0NE8XYXysP+DGNKHfuwvY7kxvUdBeoGlODJ6+SfaPg=="

var scoped = Name{Full: "@s/n", Scope: "@s", Base: "n"}

func mustDocument(t *testing.T, body string) *document {
	t.Helper()
	d, err := parseDocument([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestParseDocument(t *testing.T) {
	t.Parallel()
	d := mustDocument(t, sampleDocument)
	if d.Name != "@s/n" || d.Rev != "7-abc" || len(d.Versions) != 2 || d.Times["1.0.0"] == "" {
		t.Fatalf("document = %+v", d)
	}
	if _, ok := d.Fields["_attachments"]; ok {
		t.Error("managed fields are not kept")
	}
	if _, ok := d.Tags["bad"]; ok {
		t.Error("non-string tags are dropped")
	}
	d.normalizeTags()
	if len(d.Tags) != 2 || d.Tags["latest"] != "1.0.0" {
		t.Errorf("tags = %v", d.Tags)
	}
	for _, body := range []string{`nope`, `{"versions": []}`} {
		if _, err := parseDocument([]byte(body)); !apperr.Is(err, apperr.BadGateway) {
			t.Errorf("parseDocument(%s) = %v", body, err)
		}
	}
}

func TestNormalizeTagsPicksLatest(t *testing.T) {
	t.Parallel()
	d := newDocument("x")
	d.Versions = map[string]json.RawMessage{"1.0.0": nil, "1.1.0": nil, "2.0.0-rc.1": nil}
	d.normalizeTags()
	if d.Tags["latest"] != "1.1.0" {
		t.Errorf("latest = %s", d.Tags["latest"])
	}
	empty := newDocument("x")
	empty.normalizeTags()
	if len(empty.Tags) != 0 {
		t.Errorf("tags = %v", empty.Tags)
	}
}

func TestSummarizeCopiesLatestFields(t *testing.T) {
	t.Parallel()
	d := mustDocument(t, sampleDocument)
	d.summarize()
	if string(d.Fields["description"]) != `"first"` {
		t.Errorf("description = %s", d.Fields["description"])
	}
	d.Tags["latest"] = "missing"
	d.summarize()
	d.Versions["broken"] = json.RawMessage(`[]`)
	d.Tags["latest"] = "broken"
	d.summarize()
}

func TestMerge(t *testing.T) {
	t.Parallel()
	hosted := newDocument("x")
	hosted.Fields["description"] = json.RawMessage(`"hosted"`)
	hosted.Rev = "1-a"
	hosted.Versions["1.0.0"] = json.RawMessage(`{"from":"hosted"}`)
	hosted.Times = map[string]string{"1.0.0": "h", "created": "2022", "modified": "2023"}
	hosted.Tags = map[string]string{"latest": "1.0.0", "ghost": "5.0.0"}
	proxy := newDocument("x")
	proxy.Versions["1.0.0"] = json.RawMessage(`{"from":"proxy"}`)
	proxy.Versions["2.0.0"] = json.RawMessage(`{"from":"proxy"}`)
	proxy.Times = map[string]string{"1.0.0": "p", "2.0.0": "p2", "created": "2010", "modified": "2024"}
	proxy.Tags = map[string]string{"latest": "2.0.0", "next": "2.0.0"}
	if merge([]*document{hosted}) != hosted {
		t.Error("a single document is returned as is")
	}
	m := merge([]*document{hosted, proxy})
	if string(m.Versions["1.0.0"]) != `{"from":"hosted"}` || m.Times["1.0.0"] != "h" || m.Times["2.0.0"] != "p2" {
		t.Errorf("versions = %v times = %v", m.Versions, m.Times)
	}
	if m.Tags["latest"] != "1.0.0" || m.Tags["next"] != "2.0.0" || m.Tags["ghost"] != "" {
		t.Errorf("tags = %v", m.Tags)
	}
	if m.Times["created"] != "2010" || m.Times["modified"] != "2024" || m.Rev != "1-a" || string(m.Fields["description"]) != `"hosted"` {
		t.Errorf("merged = %+v", m)
	}
}

func TestTarballFile(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]string{
		`{"dist":{"tarball":"https://r/@s/n/-/n-1.0.0.tgz"}}`:  "n-1.0.0.tgz",
		`{"dist":{"tarball":"https://cdn/files/other.tgz?x"}}`: "other.tgz",
		`{"dist":{"tarball":"https://r/@s/n/-/"}}`:             "n-1.0.0.tgz",
		`{"dist":{"tarball":"https://r/archive.zip"}}`:         "n-1.0.0.tgz",
		`{"dist":{}}`: "n-1.0.0.tgz",
		`[]`:          "n-1.0.0.tgz",
		`{"dist":{"tarball":"@s/n/-/n-1.0.0.tgz"}}`: "n-1.0.0.tgz",
	} {
		if got := tarballFile(json.RawMessage(raw), scoped, "1.0.0"); got != want {
			t.Errorf("tarballFile(%s) = %s, want %s", raw, got, want)
		}
	}
}

func TestIntegrity(t *testing.T) {
	t.Parallel()
	d := mustDocument(t, sampleDocument)
	in, ok := d.integrityOf(scoped, "n-1.0.0.tgz")
	if !ok {
		t.Fatal("integrity not found")
	}
	sums := in.checksums()
	if len(sums.SHA512) != 128 || sums.SHA1 != "abcdef0123456789abcdef0123456789abcdef01" {
		t.Errorf("checksums = %+v", sums)
	}
	if integrityString(sums) != "sha512-"+sha512B64 {
		t.Errorf("integrityString = %s", integrityString(sums))
	}
	if _, ok := d.integrityOf(scoped, "custom.tgz"); !ok {
		t.Error("custom tarball names are matched")
	}
	if _, ok := d.integrityOf(scoped, "n-3.0.0.tgz"); ok {
		t.Error("unknown tarballs have no integrity")
	}
	d.Versions["9.0.0"] = json.RawMessage(`{"dist":{"tarball":"x/-/n-9.0.0.tgz","shasum":7}}`)
	if _, ok := d.integrityOf(scoped, "n-9.0.0.tgz"); ok {
		t.Error("malformed dist sections are ignored")
	}
	other := integrity{Integrity: "sha256-" + b64(32) + "?opt sha1-" + b64(20) + " md5-" + b64(16) + " nodash", Shasum: "nothex-nothex-nothex-nothex-nothex-nothe"}
	sums = other.checksums()
	if len(sums.SHA256) != 64 || len(sums.SHA1) != 40 || sums.SHA512 != "" {
		t.Errorf("checksums = %+v", sums)
	}
	if integrityString(engine.Checksums{SHA512: "zz"}) != "" {
		t.Error("invalid sha512 yields no integrity")
	}
}

func b64(n int) string {
	return base64.StdEncoding.EncodeToString(make([]byte, n))
}

func TestRender(t *testing.T) {
	t.Parallel()
	d := mustDocument(t, sampleDocument)
	d.normalizeTags()
	full, err := d.render(scoped, "http://ph/repository/npm-group/", false)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(full, &out); err != nil {
		t.Fatal(err)
	}
	if string(out["_rev"]) != `"7-abc"` || string(out["_id"]) != `"@s/n"` || out["time"] == nil || out["readme"] == nil {
		t.Errorf("full document = %s", full)
	}
	if !strings.Contains(string(full), `"tarball":"http://ph/repository/npm-group/@s/n/-/n-1.0.0.tgz"`) ||
		!strings.Contains(string(full), `"tarball":"http://ph/repository/npm-group/@s/n/-/custom.tgz"`) {
		t.Errorf("tarball URLs are not rewritten: %s", full)
	}
	abbrev, err := d.render(scoped, "http://ph/repository/npm-group/", true)
	if err != nil {
		t.Fatal(err)
	}
	var short struct {
		Name     string                                `json:"name"`
		Modified string                                `json:"modified"`
		Versions map[string]map[string]json.RawMessage `json:"versions"`
		Readme   *string                               `json:"readme"`
	}
	if err := json.Unmarshal(abbrev, &short); err != nil {
		t.Fatal(err)
	}
	v := short.Versions["1.0.0"]
	if short.Name != "@s/n" || short.Modified == "" || short.Readme != nil || string(v["hasInstallScript"]) != "true" || v["description"] != nil || v["scripts"] != nil {
		t.Errorf("abbreviated document = %s", abbrev)
	}
	if _, ok := short.Versions["2.0.0-beta.1"]["hasInstallScript"]; ok {
		t.Error("versions without install scripts have no hasInstallScript")
	}
	d.Versions["3.0.0"] = json.RawMessage(`[]`)
	if _, err := d.render(scoped, "", false); !apperr.Is(err, apperr.BadGateway) {
		t.Errorf("malformed manifest = %v", err)
	}
	if hasInstallScript(json.RawMessage(`"x"`)) {
		t.Error("malformed scripts")
	}
}

func TestPackageMeta(t *testing.T) {
	t.Parallel()
	m := parseMeta(nil)
	if m.DistTags == nil || string(m.raw()) != `{}` {
		t.Errorf("empty meta = %s", m.raw())
	}
	m.Nexus = &nexusMeta{}
	if string(m.raw()) != `{}` {
		t.Errorf("empty nexus stash is dropped: %s", m.raw())
	}
	m = parseMeta(json.RawMessage(`{"dist-tags":{"latest":"1.0.0"},"nexus":{"time":{"1.0.0":"t"}}}`))
	if m.DistTags["latest"] != "1.0.0" || m.Nexus.Time["1.0.0"] != "t" {
		t.Errorf("meta = %+v", m)
	}
}

func TestRevisionAndTime(t *testing.T) {
	t.Parallel()
	if a, b := revision("x", 3), revision("x", 4); a == b || !strings.HasPrefix(a, "3-") {
		t.Errorf("revisions = %s %s", a, b)
	}
	if got := formatTime(time.Date(2024, 5, 6, 7, 8, 9, 123456789, time.FixedZone("x", 3600))); got != "2024-05-06T06:08:09.123Z" {
		t.Errorf("formatTime = %s", got)
	}
}

func TestDeprecationHelpers(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]struct {
		msg     string
		present bool
	}{
		`{"deprecated":"use v2"}`: {"use v2", true},
		`{"deprecated":""}`:       {"", true},
		`{"deprecated":false}`:    {"", true},
		`{"deprecated":true}`:     {deprecatedDefault, true},
		`{}`:                      {"", false},
		`[]`:                      {"", false},
	} {
		msg, present := deprecation(json.RawMessage(raw))
		if msg != want.msg || present != want.present {
			t.Errorf("deprecation(%s) = %q %v", raw, msg, present)
		}
	}
	if got := string(withDeprecation(json.RawMessage(`{"a":1}`))); got != `{"a":1,"deprecated":"`+deprecatedDefault+`"}` {
		t.Errorf("withDeprecation = %s", got)
	}
	if got := string(withDeprecation(json.RawMessage(`{"deprecated":"x"}`))); got != `{"deprecated":"x"}` {
		t.Errorf("withDeprecation keeps messages: %s", got)
	}
	if got := string(withDeprecation(json.RawMessage(`[]`))); got != `[]` {
		t.Errorf("withDeprecation = %s", got)
	}
}
