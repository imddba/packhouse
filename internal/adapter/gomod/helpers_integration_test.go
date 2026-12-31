//go:build integration

package gomod_test

import (
	"bytes"
	"io"
	"net/http"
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

type client struct {
	t      *testing.T
	base   string
	secret string
}

type fixture struct {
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
		env: env, clock: clk, upstream: up, admin: admin,
		dev:  &client{t: t, base: env.URL, secret: secret},
		anon: &client{t: t, base: env.URL},
	}
}

func (c *client) do(method, path string, body []byte, header http.Header) reply {
	c.t.Helper()
	var r io.Reader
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
		req.SetBasicAuth("ci", c.secret)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		c.t.Fatalf("read %s: %v", path, err)
	}
	return reply{status: resp.StatusCode, body: data, header: resp.Header}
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
	return c.do(http.MethodPut, path, body, nil)
}

func (c *client) mustPut(path string, body []byte) {
	c.t.Helper()
	if r := c.put(path, body); r.status != http.StatusCreated {
		c.t.Fatalf("PUT %s: status %d %s", path, r.status, r.body)
	}
}

func expectStatus(t *testing.T, what string, got reply, want int) {
	t.Helper()
	if got.status != want {
		t.Fatalf("%s: status %d, want %d: %s", what, got.status, want, got.body)
	}
}

func modFor(module string) []byte {
	return []byte("module " + module + "\n\ngo 1.21\n")
}

func zipFor(t *testing.T, module, version string, withMod bool) []byte {
	t.Helper()
	files := map[string]string{"lib.go": "package lib\n\nconst Version = \"" + version + "\"\n"}
	if withMod {
		files["go.mod"] = string(modFor(module))
	}
	return testkit.GoModuleZip(t, module+"@"+version+"/", files)
}

func (c *client) publish(repo, escModule, module, version string) {
	c.t.Helper()
	c.mustPut(repo+"/"+escModule+"/@v/"+version+".mod", modFor(module))
	c.mustPut(repo+"/"+escModule+"/@v/"+version+".zip", zipFor(c.t, module, version, true))
}
