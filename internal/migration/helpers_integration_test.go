//go:build integration

package migration_test

import (
	"context"
	"crypto/md5"  //nolint:gosec
	"crypto/sha1" //nolint:gosec
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/testkit"
	"example.com/packhouse/internal/testkit/apptest"
)

const (
	nexusUser = "nexus-reader"
	nexusPass = "nexus-reader-secret" //nolint:gosec
)

type env struct {
	*apptest.Env
	t        *testing.T
	admin    *apptest.Client
	nexus    *testkit.Nexus
	clock    *clock.Fake
	upstream *testkit.Upstream
}

func newEnv(t *testing.T) *env {
	t.Helper()
	fc := clock.NewFake(testkit.Epoch)
	up := testkit.NewUpstream(t)
	e := apptest.New(t, apptest.Options{Clock: fc, Upstream: up.URL})
	n := testkit.NewNexus(t)
	n.RequireAuth(nexusUser, nexusPass, true)
	return &env{Env: e, t: t, admin: e.Admin(t), nexus: n, clock: fc, upstream: up}
}

func (e *env) connection() map[string]any {
	return map[string]any{"url": e.nexus.URL, "username": nexusUser, "password": nexusPass}
}

func sha1Hex(b []byte) string {
	s := sha1.Sum(b) //nolint:gosec
	return hex.EncodeToString(s[:])
}

func md5Hex(b []byte) string {
	s := md5.Sum(b) //nolint:gosec
	return hex.EncodeToString(s[:])
}

type mavenArtifact struct {
	Group, Artifact, Version string
}

func (a mavenArtifact) dir() string {
	return strings.ReplaceAll(a.Group, ".", "/") + "/" + a.Artifact
}

func (a mavenArtifact) path(ext string) string {
	return a.dir() + "/" + a.Version + "/" + a.Artifact + "-" + a.Version + "." + ext
}

func (a mavenArtifact) jar() []byte {
	return []byte("jar bytes of " + a.Group + ":" + a.Artifact + ":" + a.Version)
}

func (a mavenArtifact) pom() []byte {
	return []byte(fmt.Sprintf("<project><groupId>%s</groupId><artifactId>%s</artifactId><version>%s</version></project>", a.Group, a.Artifact, a.Version))
}

func metadataXML(a mavenArtifact, versions ...string) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "<metadata><groupId>%s</groupId><artifactId>%s</artifactId><versioning><versions>", a.Group, a.Artifact)
	for _, v := range versions {
		fmt.Fprintf(&b, "<version>%s</version>", v)
	}
	b.WriteString("</versions></versioning></metadata>")
	return []byte(b.String())
}

func (e *env) putMaven(repo string, a mavenArtifact, at time.Time) {
	for _, f := range []struct {
		path string
		body []byte
	}{{a.path("jar"), a.jar()}, {a.path("pom"), a.pom()}} {
		e.nexus.Put(repo, f.path, f.body, at)
		e.nexus.Put(repo, f.path+".sha1", []byte(sha1Hex(f.body)), at)
		e.nexus.Put(repo, f.path+".md5", []byte(md5Hex(f.body)), at)
	}
	meta := metadataXML(a, a.Version)
	e.nexus.Put(repo, a.dir()+"/maven-metadata.xml", meta, at)
	e.nexus.Put(repo, a.dir()+"/maven-metadata.xml.sha1", []byte(sha1Hex(meta)), at)
}

type counters struct {
	Listed      int64 `json:"listed"`
	Imported    int64 `json:"imported"`
	Skipped     int64 `json:"skipped"`
	Failed      int64 `json:"failed"`
	Derived     int64 `json:"derived"`
	OutOfWindow int64 `json:"out_of_window"`
	Bytes       int64 `json:"bytes"`
}

type jobRepo struct {
	Source   string   `json:"source"`
	Target   string   `json:"target"`
	Action   string   `json:"action"`
	Message  string   `json:"message"`
	Done     bool     `json:"done"`
	Counters counters `json:"counters"`
}

type job struct {
	ID                int64     `json:"id"`
	Name              string    `json:"name"`
	Mode              string    `json:"mode"`
	Status            string    `json:"status"`
	Error             string    `json:"error"`
	Repositories      []jobRepo `json:"repositories"`
	Totals            counters  `json:"totals"`
	CurrentRepository string    `json:"current_repository"`
}

func (j job) repo(source string) jobRepo {
	for _, r := range j.Repositories {
		if r.Source == source {
			return r
		}
	}
	return jobRepo{}
}

type item struct {
	Repository string `json:"repository"`
	Target     string `json:"target"`
	Path       string `json:"path"`
	Status     string `json:"status"`
	Reason     string `json:"reason"`
	Checksum   string `json:"checksum"`
	SHA1       string `json:"sha1"`
}

type itemPage struct {
	Items      []item `json:"items"`
	NextCursor string `json:"next_cursor"`
}

func (e *env) createJob(body map[string]any) job {
	e.t.Helper()
	if _, ok := body["connection"]; !ok {
		body["connection"] = e.connection()
	}
	var out job
	status := e.admin.JSON(http.MethodPost, "/api/v1/migrations", body, &out)
	if status != http.StatusCreated {
		var errBody apptest.ErrorBody
		e.admin.JSON(http.MethodPost, "/api/v1/migrations", body, &errBody)
		e.t.Fatalf("create job: status %d %+v", status, errBody)
	}
	return out
}

func (e *env) job(id int64) job {
	e.t.Helper()
	var out job
	if status := e.admin.JSON(http.MethodGet, fmt.Sprintf("/api/v1/migrations/%d", id), nil, &out); status != http.StatusOK {
		e.t.Fatalf("get job: status %d", status)
	}
	return out
}

func (e *env) items(id int64, status string) []item {
	e.t.Helper()
	var all []item
	cursor := ""
	for {
		path := fmt.Sprintf("/api/v1/migrations/%d/items?limit=2", id)
		if status != "" {
			path += "&status=" + status
		}
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		var page itemPage
		if code := e.admin.JSON(http.MethodGet, path, nil, &page); code != http.StatusOK {
			e.t.Fatalf("items: status %d", code)
		}
		all = append(all, page.Items...)
		if page.NextCursor == "" {
			return all
		}
		cursor = page.NextCursor
	}
}

func (e *env) runJobs() {
	e.t.Helper()
	for range 10 {
		worked, err := e.App.Migrations.RunOnce(context.Background())
		if err != nil {
			e.t.Fatal(err)
		}
		if !worked {
			return
		}
	}
	e.t.Fatal("worker kept finding jobs")
}

func itemFor(items []item, path string) (item, bool) {
	for _, it := range items {
		if it.Path == path {
			return it, true
		}
	}
	return item{}, false
}

func (e *env) get(path string) (int, string) {
	e.t.Helper()
	status, body, _ := e.Client(e.t).Do(http.MethodGet, path, nil, nil)
	return status, string(body)
}
