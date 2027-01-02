//go:build integration

package jobs_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/config"
	"example.com/packhouse/internal/jobs"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/testkit"
	"example.com/packhouse/internal/testkit/apptest"
)

const (
	day      = 24 * time.Hour
	releases = "maven-releases"
	central  = "maven-central"
	public   = "maven-public"
)

type fixture struct {
	t        *testing.T
	env      *apptest.Env
	clk      *clock.Fake
	up       *testkit.Upstream
	admin    *apptest.Client
	deployer *apptest.Client
	anon     *apptest.Client
	svc      *jobs.Service
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	clk := clock.NewFake(testkit.Epoch)
	up := testkit.NewUpstream(t)
	env := apptest.New(t, apptest.Options{Clock: clk, Upstream: up.URL, Configure: func(c *config.Config) {
		c.Cleanup = config.Cleanup{Enabled: true, ProxyDefaultNotDownloaded: 180}
		c.Export.Enabled = true
		c.Orphans.Enabled = true
		c.Scrub.Enabled = true
		c.Jobs.BatchSize = 2
	}})
	admin := env.Admin(t)
	secret := admin.CreateToken("ci", []string{"read", "write", "delete"}, nil)
	anon := env.Client(t)
	anon.Portal = false
	return &fixture{t: t, env: env, clk: clk, up: up, admin: admin, deployer: env.TokenClient(t, secret), anon: anon, svc: env.App.Jobs}
}

func (f *fixture) advance(d time.Duration) {
	f.t.Helper()
	f.clk.Advance(d)
	f.relogin()
}

func (f *fixture) relogin() {
	f.t.Helper()
	c := f.env.Client(f.t)
	if status := c.JSON(http.MethodPost, "/api/v1/session", map[string]string{"username": apptest.AdminUser, "password": apptest.AdminNewPass}, nil); status != http.StatusOK {
		f.t.Fatalf("admin login: status %d", status)
	}
	f.admin = c
}

func (f *fixture) ctx() context.Context {
	return f.t.Context()
}

func (f *fixture) deploy(repo, p string, content []byte) {
	f.t.Helper()
	if status := f.deployer.Put("/repository/"+repo+"/"+p, content); status >= 300 {
		f.t.Fatalf("deploy %s: status %d", p, status)
	}
}

func (f *fixture) fetch(repo, p string) []byte {
	f.t.Helper()
	status, body := f.anon.Get("/repository/" + repo + "/" + p)
	if status != http.StatusOK {
		f.t.Fatalf("get %s/%s: status %d", repo, p, status)
	}
	return body
}

func (f *fixture) repo(name string) model.Repository {
	f.t.Helper()
	r, err := f.env.App.Store.GetRepository(f.ctx(), name)
	testkit.NoErr(f.t, err, "get repository %s", name)
	return r
}

func (f *fixture) run(name string) model.JobLease {
	f.t.Helper()
	l, err := f.svc.Runner().RunNow(f.ctx(), name, nil)
	testkit.NoErr(f.t, err, "run %s", name)
	if l.LastResult != model.JobResultSucceeded {
		f.t.Fatalf("job %s: %s %s", name, l.LastResult, l.LastError)
	}
	return l
}

func (f *fixture) visible(repo, p string) bool {
	f.t.Helper()
	_, err := f.env.App.Engine.FindVisibleAsset(f.ctx(), f.repo(repo), p)
	if err != nil && !apperr.Is(err, apperr.NotFound) {
		f.t.Fatalf("find %s: %v", p, err)
	}
	return err == nil
}

func (f *fixture) stored(repo model.Repository, p string) bool {
	f.t.Helper()
	_, err := f.env.App.Blobs.Head(f.ctx(), repo.Bucket, repo.ObjectKey(p))
	if err != nil && !apperr.Is(err, apperr.NotFound) {
		f.t.Fatalf("head %s: %v", p, err)
	}
	return err == nil
}

func (f *fixture) putObject(bucket, key string, content []byte) {
	f.t.Helper()
	testkit.NoErr(f.t, f.env.App.Blobs.Put(f.ctx(), bucket, key, bytes.NewReader(content), "application/octet-stream"), "put %s", key)
}

func jar(group, artifact, version string) string {
	return strings.ReplaceAll(group, ".", "/") + "/" + artifact + "/" + version + "/" + artifact + "-" + version + ".jar"
}

type policyView struct {
	ID         int64      `json:"id"`
	Repository string     `json:"repository"`
	Name       string     `json:"name"`
	Enabled    bool       `json:"enabled"`
	Rules      rulesView  `json:"rules"`
	Previewed  *time.Time `json:"previewed_at"`
	LastRunAt  *time.Time `json:"last_run_at"`
	Deleted    int64      `json:"last_run_deleted"`
	Bytes      int64      `json:"last_run_bytes"`
}

type rulesView struct {
	OlderThanDays     int      `json:"older_than_days,omitempty"`
	NotDownloadedDays int      `json:"not_downloaded_days,omitempty"`
	KeepLatest        int      `json:"keep_latest,omitempty"`
	ReleaseType       string   `json:"release_type,omitempty"`
	MaxCacheBytes     int64    `json:"max_cache_bytes,omitempty"`
	MinKeep           int      `json:"min_keep,omitempty"`
	ExcludeVersions   []string `json:"exclude_versions,omitempty"`
}

type previewView struct {
	Items []struct {
		Package string `json:"package"`
		Version string `json:"version"`
		Path    string `json:"path"`
		Files   int    `json:"files"`
		Size    int64  `json:"size"`
	} `json:"items"`
	Total     int64 `json:"total"`
	Bytes     int64 `json:"total_bytes"`
	Truncated bool  `json:"truncated"`
}

func (p previewView) versions() []string {
	var out []string
	for _, i := range p.Items {
		out = append(out, i.Version)
	}
	slices.Sort(out)
	return out
}

func (p previewView) paths() []string {
	var out []string
	for _, i := range p.Items {
		out = append(out, i.Path)
	}
	return out
}

func (f *fixture) createPolicy(repo, name string, rules rulesView) (int, policyView) {
	f.t.Helper()
	var out policyView
	status := f.admin.JSON(http.MethodPost, "/api/v1/repositories/"+repo+"/cleanup-policies", map[string]any{"name": name, "rules": rules}, &out)
	return status, out
}

func (f *fixture) syncPreview(id int64) previewView {
	f.t.Helper()
	var out previewView
	if status := f.admin.JSON(http.MethodPost, "/api/v1/cleanup-policies/"+strconv.FormatInt(id, 10)+"/preview", nil, &out); status != http.StatusOK {
		f.t.Fatalf("preview %d: status %d", id, status)
	}
	return out
}

type previewRunView struct {
	Status      string       `json:"status"`
	Current     bool         `json:"current"`
	RequestedBy string       `json:"requested_by"`
	StartedAt   *time.Time   `json:"started_at"`
	FinishedAt  *time.Time   `json:"finished_at"`
	Found       int64        `json:"found"`
	FoundBytes  int64        `json:"found_bytes"`
	Error       string       `json:"error"`
	Result      *previewView `json:"result"`
}

func (f *fixture) previewRun(method string, id int64) (int, previewRunView) {
	f.t.Helper()
	var out previewRunView
	status := f.admin.JSON(method, "/api/v1/cleanup-policies/"+strconv.FormatInt(id, 10)+"/preview-run", nil, &out)
	return status, out
}

func (f *fixture) preview(id int64) previewView {
	f.t.Helper()
	if status, run := f.previewRun(http.MethodPost, id); status != http.StatusAccepted || run.Status != "queued" || run.Result != nil {
		f.t.Fatalf("start preview %d: %d %+v", id, status, run)
	}
	f.run(jobs.JobCleanupPreview)
	status, run := f.previewRun(http.MethodGet, id)
	if status != http.StatusOK || run.Status != "succeeded" || !run.Current || run.Result == nil || run.Found != run.Result.Total || run.FinishedAt == nil {
		f.t.Fatalf("preview %d: %d %+v", id, status, run)
	}
	return *run.Result
}

func (f *fixture) enable(id int64) policyView {
	f.t.Helper()
	var out policyView
	if status := f.admin.JSON(http.MethodPost, "/api/v1/cleanup-policies/"+strconv.FormatInt(id, 10)+"/enable", nil, &out); status != http.StatusOK {
		f.t.Fatalf("enable %d: status %d", id, status)
	}
	return out
}

func TestRecycleDeletesExpiredFilesAndPendingUploads(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	repo := f.repo(releases)
	gone := []string{jar("com.acme", "lib", "1.0"), jar("com.acme", "lib", "1.1"), jar("com.acme", "lib", "1.2")}
	kept := jar("com.acme", "other", "2.0")
	for _, p := range append(slices.Clone(gone), kept) {
		f.deploy(releases, p, []byte("content of "+p))
	}
	for _, p := range gone {
		_, err := f.env.App.Engine.DeleteAsset(f.ctx(), repo, p, "admin")
		testkit.NoErr(t, err, "delete %s", p)
	}
	now := f.clk.Now()
	tmp := "com/acme/tmp/1/tmp-1.jar"
	_, err := f.env.App.Store.InsertPendingAsset(f.ctx(), model.Asset{
		RepositoryID: repo.ID, Path: tmp, ContentType: "application/java-archive", UploadedBy: "ci", CreatedAt: now, UpdatedAt: now,
	})
	testkit.NoErr(t, err, "insert pending")
	f.putObject(repo.Bucket, repo.ObjectKey(tmp), []byte("partial"))

	if l := f.run(jobs.JobRecycle); l.LastSummary["deleted"] != 0 {
		t.Fatalf("nothing expires before the retention: %+v", l.LastSummary)
	}
	if l := f.run(jobs.JobPendingUploads); l.LastSummary["deleted"] != 0 {
		t.Fatalf("fresh pending uploads stay: %+v", l.LastSummary)
	}
	f.clk.Advance(7*day + time.Hour)
	l := f.run(jobs.JobRecycle)
	if l.LastSummary["deleted"] != 3 || l.LastSummary["versions_removed"] != 3 || l.LastSummary["bytes"] == 0 {
		t.Fatalf("recycle summary = %+v", l.LastSummary)
	}
	for _, p := range gone {
		if f.stored(repo, p) {
			t.Fatalf("%s must be deleted from storage", p)
		}
	}
	if !f.visible(releases, kept) || !f.stored(repo, kept) {
		t.Fatal("files outside the recycle bin stay")
	}
	if _, err := f.env.App.Store.FindPackage(f.ctx(), repo.ID, "com.acme:lib"); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("a package without versions is removed: %v", err)
	}
	l = f.run(jobs.JobPendingUploads)
	if l.LastSummary["deleted"] != 1 || f.stored(repo, tmp) {
		t.Fatalf("pending upload cleanup = %+v", l.LastSummary)
	}
}

func TestHostedCleanupPolicyLifecycle(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for _, v := range []string{"1.0", "1.1", "1.2", "2.0-rc1"} {
		f.deploy(releases, jar("com.acme", "lib", v), []byte("lib "+v))
		f.clk.Advance(time.Hour)
	}

	for _, bad := range []rulesView{{}, {MaxCacheBytes: 10}, {ReleaseType: "nightly"}, {KeepLatest: -1}, {OlderThanDays: 1, ExcludeVersions: []string{"["}}} {
		if status, _ := f.createPolicy(releases, "bad", bad); status != http.StatusBadRequest {
			t.Fatalf("rules %+v: status %d", bad, status)
		}
	}
	if status, _ := f.createPolicy(releases, " ", rulesView{KeepLatest: 1}); status != http.StatusBadRequest {
		t.Fatalf("empty name: status %d", status)
	}
	if status, _ := f.createPolicy("maven-public", "group", rulesView{KeepLatest: 1}); status != http.StatusBadRequest {
		t.Fatalf("group repository: status %d", status)
	}
	if status, _ := f.createPolicy("missing", "x", rulesView{KeepLatest: 1}); status != http.StatusNotFound {
		t.Fatalf("missing repository: status %d", status)
	}

	status, p := f.createPolicy(releases, "keep two", rulesView{KeepLatest: 2, ExcludeVersions: []string{"1.0", " "}})
	if status != http.StatusCreated || p.Enabled || p.Repository != releases || len(p.Rules.ExcludeVersions) != 1 {
		t.Fatalf("create: %d %+v", status, p)
	}
	if status, _ := f.createPolicy(releases, "keep two", rulesView{KeepLatest: 2}); status != http.StatusConflict {
		t.Fatalf("duplicate name: status %d", status)
	}
	id := strconv.FormatInt(p.ID, 10)
	if status := f.admin.JSON(http.MethodPost, "/api/v1/cleanup-policies/"+id+"/enable", nil, nil); status != http.StatusConflict {
		t.Fatalf("enable before preview: status %d", status)
	}
	pv := f.syncPreview(p.ID)
	if pv.Total != 1 || !slices.Equal(pv.versions(), []string{"1.1"}) || pv.Items[0].Files != 1 || pv.Bytes != int64(len("lib 1.1")) {
		t.Fatalf("preview = %+v", pv)
	}
	if p = f.enable(p.ID); !p.Enabled || p.Previewed == nil {
		t.Fatalf("enabled = %+v", p)
	}

	l := f.run(jobs.JobCleanup)
	if l.LastSummary["deleted"] != 1 {
		t.Fatalf("cleanup summary = %+v", l.LastSummary)
	}
	if f.visible(releases, jar("com.acme", "lib", "1.1")) || !f.visible(releases, jar("com.acme", "lib", "1.0")) {
		t.Fatal("the policy moves 1.1 to the recycle bin and keeps the excluded 1.0")
	}
	if !f.stored(f.repo(releases), jar("com.acme", "lib", "1.1")) {
		t.Fatal("deleted versions stay in storage until the recycle bin expires")
	}
	var got policyView
	if status := f.admin.JSON(http.MethodGet, "/api/v1/cleanup-policies/"+id, nil, &got); status != http.StatusOK || got.Deleted != 1 || got.LastRunAt == nil {
		t.Fatalf("get after run: %d %+v", status, got)
	}

	var updated policyView
	status = f.admin.JSON(http.MethodPut, "/api/v1/cleanup-policies/"+id, map[string]any{"name": "prereleases", "rules": rulesView{ReleaseType: "prerelease"}}, &updated)
	if status != http.StatusOK || updated.Enabled || updated.Previewed != nil || updated.Name != "prereleases" {
		t.Fatalf("update: %d %+v", status, updated)
	}
	if status := f.admin.JSON(http.MethodPut, "/api/v1/cleanup-policies/"+id, map[string]any{"name": "x", "rules": rulesView{}}, nil); status != http.StatusBadRequest {
		t.Fatalf("invalid update: status %d", status)
	}
	if pv := f.preview(p.ID); !slices.Equal(pv.versions(), []string{"2.0-rc1"}) {
		t.Fatalf("prerelease preview = %+v", pv)
	}
	var disabled policyView
	if status := f.admin.JSON(http.MethodPost, "/api/v1/cleanup-policies/"+id+"/disable", nil, &disabled); status != http.StatusOK || disabled.Enabled {
		t.Fatalf("disable: %d %+v", status, disabled)
	}

	f.advance(3 * day)
	f.fetch(releases, jar("com.acme", "lib", "1.0"))
	testkit.NoErr(t, f.env.App.FlushDownloads(f.ctx()), "flush downloads")
	_, idle := f.createPolicy(releases, "idle", rulesView{OlderThanDays: 1, NotDownloadedDays: 2})
	if pv := f.preview(idle.ID); !slices.Equal(pv.versions(), []string{"1.2", "2.0-rc1"}) {
		t.Fatalf("idle preview = %+v", pv)
	}
	_, guarded := f.createPolicy(releases, "guarded", rulesView{OlderThanDays: 1, MinKeep: 10})
	if pv := f.preview(guarded.ID); pv.Total != 0 {
		t.Fatalf("min_keep protects every version: %+v", pv)
	}

	var list struct {
		Items   []policyView `json:"items"`
		Default *rulesView   `json:"default_rules"`
	}
	if status := f.admin.JSON(http.MethodGet, "/api/v1/repositories/"+releases+"/cleanup-policies", nil, &list); status != http.StatusOK || len(list.Items) != 3 || list.Default != nil {
		t.Fatalf("list: %d %+v", status, list)
	}
	if status := f.admin.JSON(http.MethodDelete, "/api/v1/cleanup-policies/"+id, nil, nil); status != http.StatusNoContent {
		t.Fatalf("delete: status %d", status)
	}
	if status := f.admin.JSON(http.MethodGet, "/api/v1/cleanup-policies/"+id, nil, nil); status != http.StatusNotFound {
		t.Fatalf("get deleted: status %d", status)
	}
	anon := f.env.Client(t)
	if status := anon.JSON(http.MethodGet, "/api/v1/repositories/"+releases+"/cleanup-policies", nil, nil); status != http.StatusUnauthorized && status != http.StatusForbidden {
		t.Fatalf("anonymous list: status %d", status)
	}
}

func TestBackgroundCleanupPreview(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for _, v := range []string{"1.0", "1.1", "1.2"} {
		f.deploy(releases, jar("com.acme", "lib", v), []byte("lib "+v))
		f.clk.Advance(time.Hour)
	}
	_, p := f.createPolicy(releases, "keep one", rulesView{KeepLatest: 1})
	id := strconv.FormatInt(p.ID, 10)
	if status, _ := f.previewRun(http.MethodGet, p.ID); status != http.StatusNotFound {
		t.Fatalf("no preview yet: status %d", status)
	}
	if status, _ := f.previewRun(http.MethodGet, 999999); status != http.StatusNotFound {
		t.Fatalf("missing policy: status %d", status)
	}
	if status := f.anon.JSON(http.MethodPost, "/api/v1/cleanup-policies/"+id+"/preview-run", nil, nil); status != http.StatusUnauthorized && status != http.StatusForbidden {
		t.Fatalf("anonymous start: status %d", status)
	}

	status, queued := f.previewRun(http.MethodPost, p.ID)
	if status != http.StatusAccepted || queued.Status != "queued" || queued.Current || queued.RequestedBy != apptest.AdminUser || queued.StartedAt != nil {
		t.Fatalf("start: %d %+v", status, queued)
	}
	if _, waiting := f.previewRun(http.MethodGet, p.ID); waiting.Status != "queued" {
		t.Fatalf("waiting = %+v", waiting)
	}
	if status := f.admin.JSON(http.MethodPost, "/api/v1/cleanup-policies/"+id+"/enable", nil, nil); status != http.StatusConflict {
		t.Fatalf("enable while the preview is queued: status %d", status)
	}
	l := f.run(jobs.JobCleanupPreview)
	if l.LastSummary["previewed"] != 1 {
		t.Fatalf("summary = %+v", l.LastSummary)
	}
	_, done := f.previewRun(http.MethodGet, p.ID)
	if done.Status != "succeeded" || !done.Current || done.Result == nil || !slices.Equal(done.Result.versions(), []string{"1.0", "1.1"}) ||
		done.Found != 2 || done.FoundBytes != int64(len("lib 1.0")+len("lib 1.1")) || done.StartedAt == nil {
		t.Fatalf("done = %+v", done)
	}
	if p = f.enable(p.ID); !p.Enabled || p.Previewed == nil {
		t.Fatalf("enable after the preview: %+v", p)
	}
	if l := f.run(jobs.JobCleanupPreview); l.LastSummary["previewed"] != 0 {
		t.Fatalf("nothing waits: %+v", l.LastSummary)
	}

	var updated policyView
	if status := f.admin.JSON(http.MethodPut, "/api/v1/cleanup-policies/"+id, map[string]any{"name": "keep two", "rules": rulesView{KeepLatest: 2}}, &updated); status != http.StatusOK {
		t.Fatalf("update: status %d", status)
	}
	if _, stale := f.previewRun(http.MethodGet, p.ID); stale.Status != "succeeded" || stale.Current {
		t.Fatalf("a preview of the old rules is not current: %+v", stale)
	}
	if status := f.admin.JSON(http.MethodPost, "/api/v1/cleanup-policies/"+id+"/enable", nil, nil); status != http.StatusConflict {
		t.Fatalf("enable with a stale preview: status %d", status)
	}
	if pv := f.preview(p.ID); !slices.Equal(pv.versions(), []string{"1.0"}) {
		t.Fatalf("preview of the new rules = %+v", pv)
	}
}

func TestProxyCleanupQuotaAndDefaultPolicy(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a, b := jar("org.ext", "a", "1.0"), jar("org.ext", "b", "1.0")
	f.up.Put(a, bytes.Repeat([]byte("a"), 100))
	f.up.Put(b, bytes.Repeat([]byte("b"), 200))
	f.fetch(central, a)
	f.fetch(central, b)
	f.advance(10 * day)
	f.fetch(central, a)
	testkit.NoErr(t, f.env.App.FlushDownloads(f.ctx()), "flush downloads")

	var list struct {
		Items   []policyView `json:"items"`
		Default *rulesView   `json:"default_rules"`
	}
	if status := f.admin.JSON(http.MethodGet, "/api/v1/repositories/"+central+"/cleanup-policies", nil, &list); status != http.StatusOK || list.Default == nil || list.Default.NotDownloadedDays != 180 {
		t.Fatalf("default rules: %d %+v", status, list)
	}
	if status, _ := f.createPolicy(central, "bad", rulesView{KeepLatest: 1}); status != http.StatusBadRequest {
		t.Fatalf("hosted-only rule on proxy: status %d", status)
	}
	_, quota := f.createPolicy(central, "quota", rulesView{MaxCacheBytes: 150})
	pv := f.preview(quota.ID)
	if !slices.Contains(pv.paths(), b) || slices.Contains(pv.paths(), a) || pv.Bytes != 200 {
		t.Fatalf("quota preview = %+v", pv)
	}
	f.enable(quota.ID)
	if l := f.run(jobs.JobCleanup); l.LastSummary["deleted"] < 1 {
		t.Fatalf("quota cleanup = %+v", l.LastSummary)
	}
	if f.stored(f.repo(central), b) || !f.stored(f.repo(central), a) {
		t.Fatal("the least recently downloaded file is evicted first")
	}
	f.fetch(central, b)
	if f.up.Hits(b) != 2 {
		t.Fatalf("an evicted file is fetched again: hits %d", f.up.Hits(b))
	}

	_, idle := f.createPolicy(central, "idle", rulesView{OlderThanDays: 5, NotDownloadedDays: 5})
	if pv := f.preview(idle.ID); slices.Contains(pv.paths(), b) || slices.Contains(pv.paths(), a) {
		t.Fatalf("idle proxy preview = %+v", pv)
	}
	if status := f.admin.JSON(http.MethodDelete, "/api/v1/cleanup-policies/"+strconv.FormatInt(quota.ID, 10), nil, nil); status != http.StatusNoContent {
		t.Fatalf("delete quota: %d", status)
	}
	if status := f.admin.JSON(http.MethodDelete, "/api/v1/cleanup-policies/"+strconv.FormatInt(idle.ID, 10), nil, nil); status != http.StatusNoContent {
		t.Fatalf("delete idle: %d", status)
	}
	f.advance(181 * day)
	if l := f.run(jobs.JobCleanup); l.LastSummary["deleted"] < 2 {
		t.Fatalf("default proxy policy = %+v", l.LastSummary)
	}
	if f.stored(f.repo(central), a) || f.stored(f.repo(central), b) {
		t.Fatal("files not downloaded for 180 days are evicted by the default policy")
	}
	f.fetch(central, a)
}

func TestAuditPartitions(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	l := f.run(jobs.JobAuditLog)
	if l.LastSummary["partitions_created"] != 3 {
		t.Fatalf("first run = %+v", l.LastSummary)
	}
	if l := f.run(jobs.JobAuditLog); l.LastSummary["partitions_created"] != 0 {
		t.Fatalf("second run = %+v", l.LastSummary)
	}
	var page struct {
		Items []json.RawMessage `json:"items"`
	}
	if status := f.admin.JSON(http.MethodGet, "/api/v1/audit", nil, &page); status != http.StatusOK || len(page.Items) == 0 {
		t.Fatalf("audit after partitioning: %d %d", status, len(page.Items))
	}
	f.advance(400 * day)
	l = f.run(jobs.JobAuditLog)
	if l.LastSummary["partitions_dropped"] == 0 || l.LastSummary["partitions_created"] == 0 {
		t.Fatalf("after a year = %+v", l.LastSummary)
	}
	if status := f.admin.JSON(http.MethodGet, "/api/v1/audit", nil, &page); status != http.StatusOK {
		t.Fatalf("audit after dropping: %d", status)
	}
}

func TestMetadataExportAndReindex(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	repo := f.repo(releases)
	lib := jar("com.acme", "lib", "1.0")
	f.deploy(releases, lib, []byte("lib 1.0"))
	f.deploy(releases, strings.TrimSuffix(lib, ".jar")+".pom", []byte("<project/>"))
	f.deploy(releases, jar("com.acme", "lib", "1.1"), []byte("lib 1.1"))
	pkg, err := f.env.App.Store.FindPackage(f.ctx(), repo.ID, "com.acme:lib")
	testkit.NoErr(t, err, "find package")
	before, err := f.env.App.Store.FindVersion(f.ctx(), pkg.ID, "1.0")
	testkit.NoErr(t, err, "find version")

	if _, err := f.svc.LatestExport(f.ctx()); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("no export yet: %v", err)
	}
	f.clk.Advance(time.Hour)
	l := f.run(jobs.JobMetadataExport)
	if l.LastSummary["packages"] == 0 || l.LastReport == "" {
		t.Fatalf("export = %+v", l)
	}
	key, err := f.svc.LatestExport(f.ctx())
	testkit.NoErr(t, err, "latest export")
	r, err := f.svc.OpenExport(f.ctx(), key)
	testkit.NoErr(t, err, "open export")
	h := r.Header
	if h.SchemaVersion != jobs.ExportSchemaVersion || !slices.Contains(h.Redacted, "user_account.password_hash") || len(h.Users) == 0 || len(h.Tokens) == 0 || len(h.Repositories) == 0 {
		t.Fatalf("export header = %+v", h)
	}
	if h.Tokens[0].HashHex == "" {
		t.Fatal("token hashes are exported")
	}
	var found *jobs.ExportPackage
	for {
		p, ok, err := r.Next()
		testkit.NoErr(t, err, "next package")
		if !ok {
			break
		}
		if p.Repository == releases && p.Name == "com.acme:lib" {
			found = &p
		}
	}
	testkit.NoErr(t, r.Close(), "close export")
	if found == nil || len(found.Versions) != 2 {
		t.Fatalf("exported package = %+v", found)
	}

	for _, q := range []string{"DELETE FROM asset WHERE repository_id = ?", "DELETE FROM directory WHERE repository_id = ?", "DELETE FROM package WHERE repository_id = ?"} {
		_, err := f.env.App.Store.DB().ExecContext(f.ctx(), rebind(f, q), repo.ID)
		testkit.NoErr(t, err, "wipe index")
	}
	f.env.App.Repos.Invalidate()
	testkit.NoErr(t, f.env.App.Blobs.Delete(f.ctx(), repo.Bucket, repo.ObjectKey(jar("com.acme", "lib", "1.1"))), "lose a file")
	f.putObject(repo.Bucket, repo.ObjectKey("com/acme/lib/1.0/.pkg-staging-abc"), []byte("partial"))
	f.putObject(repo.Bucket, repo.ObjectKey("com/acme/lib/1.0/lib-1.0.jar.sha1"), []byte("0000"))
	f.putObject(repo.Bucket, repo.ObjectKey("notes.txt"), []byte("hello"))
	if f.visible(releases, lib) {
		t.Fatal("index wiped")
	}

	if _, err := f.svc.ReindexNow(f.ctx(), jobs.ReindexRequest{Repositories: []string{public}}); !apperr.Is(err, apperr.Invalid) {
		t.Fatalf("group reindex: %v", err)
	}
	if _, err := f.svc.ReindexNow(f.ctx(), jobs.ReindexRequest{Format: "cobol"}); !apperr.Is(err, apperr.Invalid) {
		t.Fatalf("unknown format: %v", err)
	}
	if _, err := f.svc.ReindexNow(f.ctx(), jobs.ReindexRequest{}); !apperr.Is(err, apperr.Invalid) {
		t.Fatalf("empty request: %v", err)
	}
	f.clk.Advance(time.Hour)
	l, err = f.svc.ReindexNow(f.ctx(), jobs.ReindexRequest{Repositories: []string{releases}, Restore: true})
	testkit.NoErr(t, err, "reindex")
	sum := l.LastSummary
	if l.LastResult != model.JobResultSucceeded || sum["indexed"] != 2 || sum["versions_restored"] != 1 || sum["restore_missing_versions"] != 1 ||
		sum["skipped"] != 1 || sum["derived"] != 1 || sum["unsupported"] != 1 || sum["details_refreshed"]+sum["details_skipped"] != 1 || sum["details_failed"] != 0 {
		t.Fatalf("reindex = %+v", l)
	}
	if !f.visible(releases, lib) || !bytes.Equal(f.fetch(releases, lib), []byte("lib 1.0")) {
		t.Fatal("reindexed file is served again")
	}
	pkg, err = f.env.App.Store.FindPackage(f.ctx(), repo.ID, "com.acme:lib")
	testkit.NoErr(t, err, "find rebuilt package")
	after, err := f.env.App.Store.FindVersion(f.ctx(), pkg.ID, "1.0")
	testkit.NoErr(t, err, "find rebuilt version")
	if after.PublishedBy != before.PublishedBy || !after.PublishedAt.Equal(before.PublishedAt) || after.Status != before.Status {
		t.Fatalf("restored version = %+v, want %+v", after, before)
	}

	l, err = f.svc.ReindexNow(f.ctx(), jobs.ReindexRequest{Format: model.FormatMaven})
	testkit.NoErr(t, err, "reindex format")
	if l.LastSummary["present"] != 2 || l.LastSummary["indexed"] != 0 {
		t.Fatalf("second reindex = %+v", l.LastSummary)
	}

	var job struct {
		Name        string     `json:"name"`
		RequestedAt *time.Time `json:"requested_at"`
	}
	if status := f.admin.JSON(http.MethodPost, "/api/v1/reindex", map[string]any{"repositories": []string{releases}}, &job); status != http.StatusAccepted || job.Name != jobs.JobReindex || job.RequestedAt == nil {
		t.Fatalf("api reindex: %d %+v", status, job)
	}
	if ran, err := f.svc.Runner().TryRun(f.ctx(), jobs.JobReindex); err != nil || !ran {
		t.Fatalf("requested reindex runs on the next tick: %v %v", ran, err)
	}
	if status := f.admin.JSON(http.MethodPost, "/api/v1/reindex", map[string]any{"repositories": []string{public}}, nil); status != http.StatusBadRequest {
		t.Fatalf("api group reindex: %d", status)
	}

	f.advance(31 * day)
	if l := f.run(jobs.JobMetadataExport); l.LastSummary["exports_deleted"] != 1 {
		t.Fatalf("expired exports are pruned: %+v", l.LastSummary)
	}
}

func rebind(f *fixture, q string) string {
	if f.env.App.Store.Driver() == "postgres" {
		return strings.Replace(q, "?", "$1", 1)
	}
	return q
}

func TestReindexBackfillsTheProxyCache(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	repo := f.repo(central)
	lib := jar("com.remote", "lib", "1.0")
	pom := strings.TrimSuffix(lib, ".jar") + ".pom"
	f.up.Put(lib, []byte("remote lib"))
	f.up.Put(pom, []byte("<project><description>Fetched from upstream</description></project>"))
	f.up.Put("com/remote/lib/maven-metadata.xml", []byte("<metadata/>"))
	f.fetch(central, lib)
	f.fetch(central, pom)
	f.fetch(central, "com/remote/lib/maven-metadata.xml")

	res, err := f.svc.FlushCacheFills(f.ctx())
	testkit.NoErr(t, err, "flush")
	if res.Indexed != 2 || res.Failed != 0 {
		t.Fatalf("flush = %+v", res)
	}
	pkg, err := f.env.App.Store.FindPackage(f.ctx(), repo.ID, "com.remote:lib")
	testkit.NoErr(t, err, "find cached package")
	v, err := f.env.App.Store.FindVersion(f.ctx(), pkg.ID, "1.0")
	testkit.NoErr(t, err, "find cached version")
	details, err := f.env.App.Store.GetVersionDetails(f.ctx(), v.ID)
	testkit.NoErr(t, err, "details")
	if details.Description != "Fetched from upstream" {
		t.Fatalf("details = %+v", details)
	}

	_, err = f.env.App.Store.DB().ExecContext(f.ctx(), rebind(f, "DELETE FROM package WHERE repository_id = ?"), repo.ID)
	testkit.NoErr(t, err, "forget the cached packages")
	l, err := f.svc.ReindexNow(f.ctx(), jobs.ReindexRequest{Repositories: []string{central}})
	testkit.NoErr(t, err, "reindex proxy")
	sum := l.LastSummary
	if l.LastResult != model.JobResultSucceeded || sum["indexed"] != 2 || sum["failed"] != 0 || sum["details_refreshed"] != 1 {
		t.Fatalf("reindex = %+v", l)
	}
	if _, err := f.env.App.Store.FindPackage(f.ctx(), repo.ID, "com.remote:lib"); err != nil {
		t.Fatalf("package is back: %v", err)
	}
	l, err = f.svc.ReindexNow(f.ctx(), jobs.ReindexRequest{Repositories: []string{central}})
	testkit.NoErr(t, err, "reindex again")
	if l.LastSummary["present"] != 2 || l.LastSummary["indexed"] != 0 {
		t.Fatalf("second reindex = %+v", l.LastSummary)
	}
	if f.env.App.Engine.CacheFills() == nil {
		t.Fatal("engine has no fill recorder")
	}
}

func TestOrphanScanAndScrub(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	repo := f.repo(releases)
	good, bad, lost := jar("com.acme", "good", "1.0"), jar("com.acme", "bad", "1.0"), jar("com.acme", "lost", "1.0")
	for _, p := range []string{good, bad, lost} {
		f.deploy(releases, p, []byte("original "+p))
	}
	f.putObject(repo.Bucket, repo.ObjectKey(bad), []byte("tampered"))
	testkit.NoErr(t, f.env.App.Blobs.Delete(f.ctx(), repo.Bucket, repo.ObjectKey(lost)), "delete object")
	orphan := repo.ObjectKey("com/acme/orphan/1.0/orphan-1.0.jar")
	f.putObject(repo.Bucket, orphan, []byte("orphan"))
	f.putObject(repo.Bucket, "retired-repo/x/y.jar", []byte("old"))
	proxy := f.repo(central)
	f.up.Put(jar("org.ext", "c", "1.0"), []byte("cached"))
	f.fetch(central, jar("org.ext", "c", "1.0"))
	f.putObject(proxy.Bucket, proxy.ObjectKey("org/ext/d/1.0/d-1.0.jar"), []byte("stray"))
	info, err := f.env.App.Blobs.Head(f.ctx(), repo.Bucket, orphan)
	testkit.NoErr(t, err, "head orphan")

	l := f.run(jobs.JobScrub)
	if l.LastSummary["checked"] != 3 || l.LastSummary[jobs.ScrubMismatch] != 1 || l.LastSummary[jobs.ScrubMissing] != 1 || l.LastReport == "" {
		t.Fatalf("scrub = %+v", l)
	}

	if status := f.admin.JSON(http.MethodGet, "/api/v1/orphans", nil, nil); status != http.StatusNotFound {
		t.Fatalf("no report yet: %d", status)
	}
	f.clk.Set(info.LastModified.Add(-time.Hour))
	f.relogin()
	if l := f.run(jobs.JobOrphanScan); l.LastSummary["orphans"] != 0 {
		t.Fatalf("recent objects are not orphans yet: %+v", l.LastSummary)
	}
	f.clk.Set(info.LastModified.Add(2 * day))
	f.relogin()
	l = f.run(jobs.JobOrphanScan)
	if l.LastSummary["orphans"] != 3 || l.LastReport == "" {
		t.Fatalf("orphan scan = %+v", l)
	}
	var report struct {
		Orphans int64 `json:"orphans"`
		Items   []struct {
			Key    string `json:"key"`
			Reason string `json:"reason"`
		} `json:"items"`
	}
	if status := f.admin.JSON(http.MethodGet, "/api/v1/orphans", nil, &report); status != http.StatusOK || report.Orphans != 3 || len(report.Items) != 3 {
		t.Fatalf("report: %d %+v", status, report)
	}
	reasons := map[string]string{}
	for _, i := range report.Items {
		reasons[i.Key] = i.Reason
	}
	if reasons[orphan] != jobs.ReasonNotIndexed || reasons["retired-repo/x/y.jar"] != jobs.ReasonUnknownRepository {
		t.Fatalf("reasons = %v", reasons)
	}
	var deleted struct {
		Deleted int64 `json:"deleted"`
		Kept    int64 `json:"kept"`
	}
	if status := f.admin.JSON(http.MethodPost, "/api/v1/orphans/delete", nil, &deleted); status != http.StatusOK || deleted.Deleted != 3 {
		t.Fatalf("delete orphans: %d %+v", status, deleted)
	}
	if _, err := f.env.App.Blobs.Head(f.ctx(), repo.Bucket, orphan); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("orphan deleted: %v", err)
	}
	if !f.stored(repo, good) {
		t.Fatal("indexed files stay")
	}
}

func TestOrphanScanResumesFromItsState(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	repo := f.repo(releases)
	keys := []string{repo.ObjectKey("com/acme/a/1.0/a-1.0.jar"), repo.ObjectKey("com/acme/b/1.0/b-1.0.jar"), repo.ObjectKey("com/acme/c/1.0/c-1.0.jar")}
	for _, k := range keys {
		f.putObject(repo.Bucket, k, []byte("stray"))
	}
	info, err := f.env.App.Blobs.Head(f.ctx(), repo.Bucket, keys[2])
	testkit.NoErr(t, err, "head")
	f.clk.Set(info.LastModified.Add(2 * day))
	f.relogin()

	state := func(generated time.Time) string {
		raw, err := json.Marshal(map[string]any{
			"bucket": repo.Bucket,
			"after":  keys[0],
			"report": map[string]any{
				"generated_at": generated, "buckets": []string{repo.Bucket}, "scanned": 40, "orphans": 1, "orphan_bytes": 9,
				"items": []map[string]any{{"bucket": repo.Bucket, "key": "earlier", "size": 9, "reason": jobs.ReasonUnknownRepository}},
			},
		})
		testkit.NoErr(t, err, "state")
		return string(raw)
	}
	resumeAt := f.clk.Now().Add(-time.Hour)
	if l := f.runWith(jobs.JobOrphanScan, state(resumeAt)); l.State != "" || l.LastSummary["orphans"] != 3 {
		t.Fatalf("resumed scan = %+v", l)
	}
	report, err := f.svc.LatestOrphanReport(f.ctx())
	testkit.NoErr(t, err, "report")
	got := map[string]bool{}
	for _, i := range report.Items {
		got[i.Key] = true
	}
	if !report.GeneratedAt.Equal(resumeAt) || report.Orphans != 3 || report.OrphanBytes != 19 || report.Scanned < 42 || !got["earlier"] || got[keys[0]] || !got[keys[1]] || !got[keys[2]] {
		t.Fatalf("resumed report = %+v", report)
	}

	f.advance(time.Hour)
	if l := f.runWith(jobs.JobOrphanScan, state(f.clk.Now().Add(-3*day))); l.LastSummary["orphans"] != 3 || l.State != "" {
		t.Fatalf("stale state starts over = %+v", l)
	}
	report, err = f.svc.LatestOrphanReport(f.ctx())
	testkit.NoErr(t, err, "report")
	if !report.GeneratedAt.Equal(f.clk.Now()) || report.Orphans != 3 || report.OrphanBytes != 15 {
		t.Fatalf("fresh report = %+v", report)
	}

	if l := f.runWith(jobs.JobOrphanScan, "not json"); l.LastSummary["orphans"] != 3 {
		t.Fatalf("invalid state starts over = %+v", l)
	}
}

func (f *fixture) runWith(name, state string) model.JobLease {
	f.t.Helper()
	l, err := f.svc.Runner().RunNow(f.ctx(), name, &state)
	testkit.NoErr(f.t, err, "run %s", name)
	if l.LastResult != model.JobResultSucceeded {
		f.t.Fatalf("job %s: %s %s", name, l.LastResult, l.LastError)
	}
	return l
}

func TestJobsAPI(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	var list struct {
		Items []struct {
			Name     string `json:"name"`
			Schedule string `json:"schedule"`
			Timing   struct {
				Kind         string `json:"kind"`
				EverySeconds *int64 `json:"every_seconds"`
				At           string `json:"at"`
				TimeZone     string `json:"time_zone"`
			} `json:"timing"`
		} `json:"items"`
	}
	if status := f.admin.JSON(http.MethodGet, "/api/v1/jobs", nil, &list); status != http.StatusOK {
		t.Fatalf("list jobs: %d", status)
	}
	var names []string
	for _, j := range list.Items {
		names = append(names, j.Name)
		switch j.Name {
		case jobs.JobRecycle:
			if j.Timing.Kind != "every" || j.Timing.EverySeconds == nil || *j.Timing.EverySeconds <= 0 {
				t.Fatalf("recycle timing = %+v", j.Timing)
			}
		case jobs.JobReindex:
			if j.Timing.Kind != "on_demand" || j.Timing.At != "" {
				t.Fatalf("reindex timing = %+v", j.Timing)
			}
		}
	}
	want := []string{jobs.JobAuditLog, jobs.JobCleanup, jobs.JobCleanupPreview, jobs.JobScrub, jobs.JobLatestVersions, jobs.JobMetadataExport, jobs.JobOrphanScan, jobs.JobPendingUploads, jobs.JobRecycle, jobs.JobReindex, jobs.JobRepoStats}
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Fatalf("jobs = %v", names)
	}
	var job struct {
		Name        string     `json:"name"`
		RequestedAt *time.Time `json:"requested_at"`
		NextRunAt   *time.Time `json:"next_run_at"`
	}
	if status := f.admin.JSON(http.MethodPost, "/api/v1/jobs/recycle/run", nil, &job); status != http.StatusAccepted || job.RequestedAt == nil || job.NextRunAt == nil {
		t.Fatalf("run job: %d %+v", status, job)
	}
	if ran, err := f.svc.Runner().TryRun(f.ctx(), jobs.JobRecycle); err != nil || !ran {
		t.Fatalf("requested job runs: %v %v", ran, err)
	}

	f.deploy(releases, jar("com.acme", "lib", "1.0"), []byte("lib 1.0"))
	var repo struct {
		Stats *struct {
			Packages int64 `json:"packages"`
			Files    int64 `json:"files"`
			Bytes    int64 `json:"bytes"`
		} `json:"stats"`
	}
	if status := f.admin.JSON(http.MethodGet, "/api/v1/repositories/"+releases, nil, &repo); status != http.StatusOK || repo.Stats != nil {
		t.Fatalf("no stats before the job ran: %d %+v", status, repo.Stats)
	}
	stale, err := f.env.App.Store.ListStaleLatest(f.ctx(), 0, 10)
	testkit.NoErr(t, err, "list stale latest versions")
	if len(stale) != 1 || stale[0].Name != "com.acme:lib" || stale[0].Format != model.FormatMaven {
		t.Fatalf("stale latest versions = %+v", stale)
	}
	f.run(jobs.JobLatestVersions)
	if stale, err = f.env.App.Store.ListStaleLatest(f.ctx(), 0, 10); err != nil || len(stale) != 0 {
		t.Fatalf("stale after the job = %+v %v", stale, err)
	}
	pkg, err := f.env.App.Store.FindPackage(f.ctx(), f.repo(releases).ID, "com.acme:lib")
	testkit.NoErr(t, err, "find package")
	if sum, err := f.env.App.Store.GetPackageSummary(f.ctx(), pkg.ID); err != nil || sum.LatestVersion != "1.0" || !sum.LatestCurrent {
		t.Fatalf("summary after the job = %+v %v", sum, err)
	}
	f.run(jobs.JobRepoStats)
	if status := f.admin.JSON(http.MethodGet, "/api/v1/repositories/"+releases, nil, &repo); status != http.StatusOK || repo.Stats == nil || repo.Stats.Packages != 1 || repo.Stats.Files != 1 || repo.Stats.Bytes != int64(len("lib 1.0")) {
		t.Fatalf("stats after the job: %d %+v", status, repo.Stats)
	}
	var all struct {
		Items []struct {
			Name  string          `json:"name"`
			Type  string          `json:"type"`
			Stats json.RawMessage `json:"stats"`
		} `json:"items"`
	}
	if status := f.admin.JSON(http.MethodGet, "/api/v1/repositories", nil, &all); status != http.StatusOK {
		t.Fatalf("list repositories: %d", status)
	}
	for _, r := range all.Items {
		if (r.Type == "hosted") != (len(r.Stats) > 0) {
			t.Fatalf("stats of %s = %s", r.Name, r.Stats)
		}
	}
	if status := f.admin.JSON(http.MethodPost, "/api/v1/jobs/reindex/run", nil, nil); status != http.StatusBadRequest {
		t.Fatalf("reindex through run: %d", status)
	}
	if status := f.admin.JSON(http.MethodPost, "/api/v1/jobs/nope/run", nil, nil); status != http.StatusNotFound {
		t.Fatalf("unknown job: %d", status)
	}
	anon := f.env.Client(t)
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/jobs"},
		{http.MethodPost, "/api/v1/jobs/recycle/run"},
		{http.MethodPost, "/api/v1/reindex"},
		{http.MethodGet, "/api/v1/orphans"},
		{http.MethodPost, "/api/v1/orphans/delete"},
	} {
		if status := anon.JSON(c.method, c.path, map[string]any{}, nil); status != http.StatusUnauthorized {
			t.Fatalf("%s %s anonymously: %d", c.method, c.path, status)
		}
	}
}
