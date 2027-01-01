//go:build integration

package npm_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha1" //nolint:gosec
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/testkit"
	"example.com/packhouse/internal/testkit/apptest"
)

type reply struct {
	status int
	body   []byte
	header http.Header
}

func (r reply) json(t *testing.T, v any) {
	t.Helper()
	if err := json.Unmarshal(r.body, v); err != nil {
		t.Fatalf("decode %s: %v", r.body, err)
	}
}

type client struct {
	t      *testing.T
	base   string
	secret string
}

type fixture struct {
	t        *testing.T
	env      *apptest.Env
	clock    *clock.Fake
	upstream *testkit.Upstream
	admin    *apptest.Client
	dev      *client
	anon     *client
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	clk := clock.NewFake(testkit.Epoch)
	up := testkit.NewUpstream(t)
	env := apptest.New(t, apptest.Options{Clock: clk, Upstream: up.URL})
	admin := env.Admin(t)
	secret := admin.CreateToken("ci", []string{"read", "write", "delete"}, nil)
	return &fixture{
		t: t, env: env, clock: clk, upstream: up, admin: admin,
		dev:  &client{t: t, base: env.URL, secret: secret},
		anon: &client{t: t, base: env.URL},
	}
}

func (f *fixture) as(scopes ...string) *client {
	return &client{t: f.t, base: f.env.URL, secret: f.admin.CreateToken(strings.Join(scopes, "-"), scopes, nil)}
}

func (f *fixture) configure(repo string, body map[string]any) {
	f.t.Helper()
	if status, data, _ := f.admin.Do(http.MethodPut, "/api/v1/repositories/"+repo, mustJSON(f.t, body), http.Header{"Content-Type": {"application/json"}}); status != http.StatusOK {
		f.t.Fatalf("configure %s: status %d %s", repo, status, data)
	}
}

func (f *fixture) registerNamespace(prefix string) int64 {
	f.t.Helper()
	var out struct {
		ID int64 `json:"id"`
	}
	in := map[string]string{"format": "npm", "prefix": prefix, "owner_group": "npm-owners"}
	if status := f.admin.JSON(http.MethodPost, "/api/v1/namespaces", in, &out); status != http.StatusCreated {
		f.t.Fatalf("register namespace %s: status %d", prefix, status)
	}
	return out.ID
}

func (c *client) try(method, path string, body []byte, header http.Header) (reply, error) {
	c.t.Helper()
	var r io.Reader = http.NoBody
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, c.base+"/repository/"+path, r)
	if err != nil {
		c.t.Fatalf("build request: %v", err)
	}
	for k, v := range header {
		req.Header[k] = v
	}
	if c.secret != "" {
		req.Header.Set("Authorization", "Bearer "+c.secret)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return reply{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	return reply{status: resp.StatusCode, body: data, header: resp.Header}, err
}

func (c *client) do(method, path string, body []byte, header http.Header) reply {
	c.t.Helper()
	r, err := c.try(method, path, body, header)
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, path, err)
	}
	return r
}

func (c *client) get(path string) reply {
	c.t.Helper()
	return c.do(http.MethodGet, path, nil, nil)
}

func (c *client) mustGet(path string) reply {
	c.t.Helper()
	r := c.get(path)
	if r.status != http.StatusOK {
		c.t.Fatalf("GET %s: status %d %s", path, r.status, r.body)
	}
	return r
}

func (c *client) put(path string, body []byte) reply {
	c.t.Helper()
	return c.do(http.MethodPut, path, body, http.Header{"Content-Type": {"application/json"}})
}

func (c *client) publish(repo, name, version string, extra map[string]any, tags ...string) []byte {
	c.t.Helper()
	tgz := tarball(c.t, name, version, extra)
	r := c.put(repo+"/"+escape(name), publishBody(c.t, name, version, tgz, extra, tags...))
	if r.status != http.StatusCreated {
		c.t.Fatalf("publish %s@%s to %s: status %d %s", name, version, repo, r.status, r.body)
	}
	return tgz
}

func expectStatus(t *testing.T, what string, got reply, want int) {
	t.Helper()
	if got.status != want {
		t.Fatalf("%s: status %d, want %d: %s", what, got.status, want, got.body)
	}
}

func mustJSON(t testing.TB, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func escape(name string) string {
	return strings.Replace(name, "/", "%2f", 1)
}

func baseName(name string) string {
	if i := strings.IndexByte(name, '/'); i >= 0 {
		return name[i+1:]
	}
	return name
}

func tarballPath(name, version string) string {
	return name + "/-/" + baseName(name) + "-" + version + ".tgz"
}

func manifest(name, version string, extra map[string]any) map[string]any {
	m := map[string]any{"name": name, "version": version, "description": "package " + name, "main": "index.js"}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

func tarball(t testing.TB, name, version string, extra map[string]any) []byte {
	t.Helper()
	pkg := mustJSON(t, manifest(name, version, extra))
	files := []struct {
		name string
		body []byte
	}{
		{"package/package.json", pkg},
		{"package/index.js", []byte("module.exports = " + `"` + name + "@" + version + `"` + "\n")},
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range files {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Mode: 0o644, Size: int64(len(f.body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(f.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func integrity(b []byte) string {
	sum := sha512.Sum512(b)
	return "sha512-" + base64.StdEncoding.EncodeToString(sum[:])
}

func shasum(b []byte) string {
	sum := sha1.Sum(b) //nolint:gosec
	return hex.EncodeToString(sum[:])
}

func publishBody(t testing.TB, name, version string, tgz []byte, extra map[string]any, tags ...string) []byte {
	t.Helper()
	if len(tags) == 0 {
		tags = []string{"latest"}
	}
	m := manifest(name, version, extra)
	m["_id"] = name + "@" + version
	m["dist"] = map[string]any{"integrity": integrity(tgz), "shasum": shasum(tgz), "tarball": "http://ignored/" + tarballPath(name, version)}
	distTags := map[string]string{}
	for _, tag := range tags {
		distTags[tag] = version
	}
	return mustJSON(t, map[string]any{
		"_id": name, "name": name, "description": "package " + name,
		"dist-tags": distTags,
		"versions":  map[string]any{version: m},
		"access":    nil,
		"_attachments": map[string]any{
			name + "-" + version + ".tgz": map[string]any{"content_type": "application/octet-stream", "data": base64.StdEncoding.EncodeToString(tgz), "length": len(tgz)},
		},
	})
}

func upstreamDocument(t testing.TB, registry, name string, versions map[string][]byte, tags map[string]string) []byte {
	t.Helper()
	vs := map[string]any{}
	times := map[string]string{"created": "2020-01-01T00:00:00.000Z", "modified": "2020-02-01T00:00:00.000Z"}
	for v, tgz := range versions {
		m := manifest(name, v, nil)
		m["dist"] = map[string]any{"tarball": registry + tarballPath(name, v), "integrity": integrity(tgz), "shasum": shasum(tgz)}
		vs[v] = m
		times[v] = "2020-01-15T00:00:00.000Z"
	}
	return mustJSON(t, map[string]any{"_id": name, "name": name, "dist-tags": tags, "versions": vs, "time": times, "readme": "upstream readme"})
}

type packument struct {
	Name     string                     `json:"name"`
	Rev      string                     `json:"_rev"`
	Tags     map[string]string          `json:"dist-tags"`
	Versions map[string]versionManifest `json:"versions"`
	Time     map[string]string          `json:"time"`
	Readme   string                     `json:"readme"`
}

type versionManifest struct {
	Name       string `json:"name"`
	Version    string `json:"version"`
	Deprecated string `json:"deprecated"`
	Dist       struct {
		Tarball   string `json:"tarball"`
		Integrity string `json:"integrity"`
		Shasum    string `json:"shasum"`
	} `json:"dist"`
	NpmUser *struct {
		Name string `json:"name"`
	} `json:"_npmUser"`
}

func (c *client) document(repo, name string) packument {
	c.t.Helper()
	var p packument
	c.mustGet(repo+"/"+escape(name)).json(c.t, &p)
	return p
}
