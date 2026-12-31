//go:build integration

package maven_test

import (
	"bytes"
	"crypto/md5"  //nolint:gosec
	"crypto/sha1" //nolint:gosec
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"io"
	"net/http"
	"testing"

	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/testkit"
	"example.com/packhouse/internal/testkit/apptest"
)

type mvn struct {
	t      *testing.T
	base   string
	user   string
	secret string
}

type reply struct {
	status int
	body   []byte
	header http.Header
}

type fixture struct {
	env      *apptest.Env
	clock    *clock.Fake
	upstream *testkit.Upstream
	admin    *apptest.Client
	deployer *mvn
	anon     *mvn
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	clk := clock.NewFake(testkit.Epoch)
	up := testkit.NewUpstream(t)
	env := apptest.New(t, apptest.Options{Clock: clk, Upstream: up.URL})
	admin := env.Admin(t)
	secret := admin.CreateToken("ci", []string{"read", "write", "delete"}, nil)
	return &fixture{
		env:      env,
		clock:    clk,
		upstream: up,
		admin:    admin,
		deployer: &mvn{t: t, base: env.URL, user: "ci", secret: secret},
		anon:     &mvn{t: t, base: env.URL},
	}
}

func (f *fixture) as(secret string) *mvn {
	return &mvn{t: f.deployer.t, base: f.env.URL, user: "ci", secret: secret}
}

func (m *mvn) do(method, path string, body []byte, header http.Header) reply {
	m.t.Helper()
	r, err := m.try(method, path, body, header)
	if err != nil {
		m.t.Fatalf("%s %s: %v", method, path, err)
	}
	return r
}

func (m *mvn) try(method, path string, body []byte, header http.Header) (reply, error) {
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, m.base+"/repository/"+path, r)
	if err != nil {
		m.t.Fatalf("build request: %v", err)
	}
	for k, v := range header {
		req.Header[k] = v
	}
	if m.secret != "" {
		req.SetBasicAuth(m.user, m.secret)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return reply{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return reply{status: resp.StatusCode, header: resp.Header}, err
	}
	return reply{status: resp.StatusCode, body: data, header: resp.Header}, nil
}

func (m *mvn) get(path string) reply {
	m.t.Helper()
	return m.do(http.MethodGet, path, nil, nil)
}

func (m *mvn) getWith(path, key, value string) reply {
	m.t.Helper()
	return m.do(http.MethodGet, path, nil, http.Header{key: {value}})
}

func (m *mvn) head(path string) reply {
	m.t.Helper()
	return m.do(http.MethodHead, path, nil, nil)
}

func (m *mvn) put(path string, body []byte) int {
	m.t.Helper()
	return m.do(http.MethodPut, path, body, nil).status
}

func (m *mvn) del(path string) int {
	m.t.Helper()
	return m.do(http.MethodDelete, path, nil, nil).status
}

func (m *mvn) mustPut(path string, body []byte) {
	m.t.Helper()
	if status := m.put(path, body); status != http.StatusCreated {
		m.t.Fatalf("PUT %s: status %d", path, status)
	}
}

func (m *mvn) deployFile(path string, body []byte) {
	m.t.Helper()
	m.mustPut(path, body)
	m.mustPut(path+".sha1", []byte(sha1Hex(body)))
	m.mustPut(path+".md5", []byte(md5Hex(body)))
}

func (m *mvn) mustGet(path string) reply {
	m.t.Helper()
	r := m.get(path)
	if r.status != http.StatusOK {
		m.t.Fatalf("GET %s: status %d %s", path, r.status, r.body)
	}
	return r
}

func expectStatus(t *testing.T, what string, got, want int) {
	t.Helper()
	if got != want {
		t.Fatalf("%s: status %d, want %d", what, got, want)
	}
}

func sha1Hex(b []byte) string {
	s := sha1.Sum(b) //nolint:gosec
	return hex.EncodeToString(s[:])
}

func md5Hex(b []byte) string {
	s := md5.Sum(b) //nolint:gosec
	return hex.EncodeToString(s[:])
}

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func sha512Hex(b []byte) string {
	s := sha512.Sum512(b)
	return hex.EncodeToString(s[:])
}

func clientMetadata(groupID, artifactID string, versions ...string) []byte {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><metadata><groupId>` + groupID + `</groupId><artifactId>` + artifactID + `</artifactId><versioning><versions>`)
	for _, v := range versions {
		b.WriteString("<version>" + v + "</version>")
	}
	b.WriteString(`</versions><lastUpdated>20260601120000</lastUpdated></versioning></metadata>`)
	return b.Bytes()
}

func pomFor(groupID, artifactID, version string) []byte {
	return []byte(`<project><modelVersion>4.0.0</modelVersion><groupId>` + groupID + `</groupId><artifactId>` + artifactID + `</artifactId><version>` + version + `</version></project>`)
}
