//go:build integration

package migration_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"example.com/packhouse/internal/testkit"
	"example.com/packhouse/internal/testkit/apptest"
)

var (
	libA = mavenArtifact{"com.acme", "lib", "1.0"}
	libB = mavenArtifact{"com.acme", "lib", "1.1"}
	tool = mavenArtifact{"org.tools", "tool", "2.0"}
)

func (e *env) seedNexusLayout() {
	e.nexus.AddRepository(testkit.NexusRepo{Name: "nx-releases", Format: "maven2", Type: "hosted", WritePolicy: "ALLOW_ONCE", VersionPolicy: "RELEASE"})
	e.nexus.AddRepository(testkit.NexusRepo{Name: "nx-central", Format: "maven2", Type: "proxy", RemoteURL: e.upstream.URL})
	e.nexus.AddRepository(testkit.NexusRepo{Name: "nx-public", Format: "maven2", Type: "group", Members: []string{"nx-releases", "nx-central", "nx-unknown"}})
	e.nexus.AddRepository(testkit.NexusRepo{Name: "pypi-hosted", Format: "pypi", Type: "hosted"})
}

func (e *env) webhookDeliveries(repo string) func() int {
	e.t.Helper()
	var created struct {
		Webhook struct {
			ID int64 `json:"id"`
		} `json:"webhook"`
	}
	in := map[string]any{"name": "hook-" + repo, "url": "http://127.0.0.1:1/hook", "events": []string{"asset.published"}, "repository": repo}
	if status := e.admin.JSON(http.MethodPost, "/api/v1/webhooks", in, &created); status != http.StatusCreated {
		e.t.Fatalf("create webhook: %d", status)
	}
	return func() int {
		var page struct {
			Items []any `json:"items"`
		}
		if status := e.admin.JSON(http.MethodGet, fmt.Sprintf("/api/v1/webhooks/%d/deliveries", created.Webhook.ID), nil, &page); status != http.StatusOK {
			e.t.Fatalf("deliveries: %d", status)
		}
		return len(page.Items)
	}
}

func TestMigrationJobImportsHostedAndMapsProxyAndGroup(t *testing.T) {
	e := newEnv(t)
	e.seedNexusLayout()
	e.nexus.SetPageSize(4)
	at := testkit.Epoch.Add(-48 * time.Hour)
	for _, a := range []mavenArtifact{libA, libB, tool} {
		e.putMaven("nx-releases", a, at)
	}

	var assessed struct {
		Items []struct {
			Name            string `json:"name"`
			Supported       bool   `json:"supported"`
			PackhouseExists bool   `json:"packhouse_exists"`
		} `json:"items"`
	}
	if status := e.admin.JSON(http.MethodPost, "/api/v1/migrations/connect", e.connection(), &assessed); status != http.StatusOK || len(assessed.Items) != 4 {
		t.Fatalf("connect: %d %+v", status, assessed)
	}
	for _, r := range assessed.Items {
		if (r.Name == "pypi-hosted") == r.Supported || r.PackhouseExists {
			t.Fatalf("assessment entry %+v", r)
		}
	}
	var bad apptest.ErrorBody
	if status := e.admin.JSON(http.MethodPost, "/api/v1/migrations/connect", map[string]any{"url": e.nexus.URL, "username": nexusUser, "password": "wrong"}, &bad); status != http.StatusForbidden {
		t.Fatalf("bad credentials: %d %+v", status, bad)
	}

	assess := e.createJob(map[string]any{"mode": "assess", "repositories": []map[string]any{{"source": "nx-releases", "target": "nx-assess"}}})
	e.runJobs()
	assess = e.job(assess.ID)
	if assess.Status != "succeeded" || assess.Totals.Imported != 8 || assess.Totals.Derived != 14 || assess.Totals.Bytes == 0 {
		t.Fatalf("assess job = %+v", assess)
	}
	if status, _ := e.get("/api/v1/repositories/nx-assess"); status != http.StatusNotFound {
		t.Fatalf("assess created a repository: %d", status)
	}

	j := e.createJob(map[string]any{
		"name":         "maven",
		"repositories": []map[string]any{{"source": "nx-public"}, {"source": "pypi-hosted"}, {"source": "nx-central"}, {"source": "nx-releases"}},
	})
	if j.Status != "queued" || len(j.Repositories) != 4 || j.Repositories[2].Source != "nx-central" || j.Repositories[3].Source != "nx-public" {
		t.Fatalf("created job = %+v", j)
	}
	if r := j.repo("pypi-hosted"); r.Action != "skip" || !strings.Contains(r.Message, "pypi") {
		t.Fatalf("pypi repo = %+v", r)
	}
	if r := j.repo("nx-public"); r.Action != "configure" || !strings.Contains(r.Message, "nx-unknown") {
		t.Fatalf("group repo = %+v", r)
	}
	var group struct {
		Members        []string `json:"members"`
		MigrationState string   `json:"migration_state"`
		Nexus          *struct {
			URL         string `json:"url"`
			Repository  string `json:"repository"`
			HasPassword bool   `json:"has_password"`
		} `json:"nexus"`
	}
	if status := e.admin.JSON(http.MethodGet, "/api/v1/repositories/nx-public", nil, &group); status != http.StatusOK ||
		strings.Join(group.Members, ",") != "nx-releases,nx-central" || group.MigrationState != "local" ||
		group.Nexus == nil || group.Nexus.Repository != "nx-public" || !group.Nexus.HasPassword {
		t.Fatalf("group = %d %+v", status, group)
	}
	var proxy struct {
		Proxy struct {
			UpstreamURL string `json:"upstream_url"`
		} `json:"proxy"`
	}
	if status := e.admin.JSON(http.MethodGet, "/api/v1/repositories/nx-central", nil, &proxy); status != http.StatusOK || proxy.Proxy.UpstreamURL != e.upstream.URL {
		t.Fatalf("proxy = %d %+v", status, proxy)
	}

	deliveries := e.webhookDeliveries("nx-releases")
	e.runJobs()
	j = e.job(j.ID)
	if j.Status != "succeeded" || j.Totals.Imported != 6 || j.Totals.Derived != 16 || j.Totals.Failed != 0 || j.Totals.Listed != 22 {
		t.Fatalf("finished job = %+v", j)
	}
	items := e.items(j.ID, "imported")
	if len(items) != 6 {
		t.Fatalf("imported items = %+v", items)
	}
	for _, it := range items {
		if it.Checksum != "match" || it.Target != "nx-releases" || it.Repository != "nx-releases" || it.SHA1 == "" {
			t.Fatalf("item = %+v", it)
		}
	}
	if len(e.items(j.ID, "failed")) != 0 || len(e.items(j.ID, "")) != 6 {
		t.Fatal("unexpected report items")
	}
	if status, body := e.get("/repository/nx-releases/" + libA.path("jar")); status != http.StatusOK || body != string(libA.jar()) {
		t.Fatalf("jar = %d %q", status, body)
	}
	if status, body := e.get("/repository/nx-releases/" + libA.path("jar") + ".sha1"); status != http.StatusOK || body != sha1Hex(libA.jar()) {
		t.Fatalf("sha1 = %d %q", status, body)
	}
	if status, body := e.get("/repository/nx-releases/" + libA.dir() + "/maven-metadata.xml"); status != http.StatusOK ||
		!strings.Contains(body, "<version>1.0</version>") || !strings.Contains(body, "<version>1.1</version>") {
		t.Fatalf("metadata = %d %s", status, body)
	}
	if status, body := e.get("/api/v1/components?q=lib"); status != http.StatusOK || !strings.Contains(body, "com.acme:lib") {
		t.Fatalf("components = %d %s", status, body)
	}
	if n := deliveries(); n != 0 {
		t.Fatalf("imports emitted %d webhook deliveries", n)
	}
	var audit struct {
		Items []struct {
			Action string `json:"action"`
			Result string `json:"result"`
		} `json:"items"`
	}
	e.admin.JSON(http.MethodGet, "/api/v1/audit?limit=200", nil, &audit)
	seen := map[string]bool{}
	for _, a := range audit.Items {
		seen[a.Action] = true
	}
	if !seen["migration_create"] || !seen["migration_finish"] || !seen["repository_create"] {
		t.Fatalf("audit actions = %v", seen)
	}
	if status, body := e.get("/metrics"); status != http.StatusOK || !strings.Contains(body, `pkg_migration_files_total{repo="nx-releases",result="imported"} 6`) ||
		!strings.Contains(body, `pkg_migration_jobs_total{result="succeeded"} 2`) {
		t.Fatalf("metrics = %d", status)
	}
	var page struct {
		Items      []job  `json:"items"`
		NextCursor string `json:"next_cursor"`
	}
	if status := e.admin.JSON(http.MethodGet, "/api/v1/migrations?limit=1", nil, &page); status != http.StatusOK || len(page.Items) != 1 || page.Items[0].ID != j.ID || page.NextCursor == "" {
		t.Fatalf("list = %d %+v", status, page)
	}
	if status := e.admin.JSON(http.MethodGet, "/api/v1/migrations?limit=1&cursor="+page.NextCursor, nil, &page); status != http.StatusOK || len(page.Items) != 1 || page.Items[0].ID != assess.ID {
		t.Fatalf("second page = %d %+v", status, page)
	}
}

func TestMigrationReportsChecksumMismatchConflictsAndIncrementalRuns(t *testing.T) {
	e := newEnv(t)
	e.nexus.AddRepository(testkit.NexusRepo{Name: "nx-releases", Format: "maven2", Type: "hosted"})
	old := testkit.Epoch.Add(-72 * time.Hour)
	for _, a := range []mavenArtifact{libA, libB, tool} {
		e.putMaven("nx-releases", a, old)
	}
	e.nexus.Corrupt("nx-releases", libB.path("jar"))
	e.nexus.FailDownload("nx-releases", tool.path("pom"), http.StatusInternalServerError)
	e.nexus.Put("nx-releases", "not a maven path.txt", []byte("x"), old)
	e.nexus.PutAsset("nx-releases", &testkit.NexusAsset{Path: "org/nosum/x/1/x-1.jar", Content: []byte("no checksums"), LastModified: old})

	if status := e.admin.JSON(http.MethodPost, "/api/v1/repositories", map[string]any{"name": "target", "format": "maven", "type": "hosted"}, nil); status != http.StatusCreated {
		t.Fatalf("create target: %d", status)
	}
	if status := e.admin.Put("/repository/target/"+libA.path("jar"), libA.jar()); status != http.StatusCreated {
		t.Fatalf("seed identical: %d", status)
	}
	if status := e.admin.Put("/repository/target/"+libA.path("pom"), []byte("<project>different</project>")); status != http.StatusCreated {
		t.Fatalf("seed conflict: %d", status)
	}

	j := e.createJob(map[string]any{"repositories": []map[string]any{{"source": "nx-releases", "target": "target", "create": false}}, "rate_limit_files_per_second": 50, "rate_limit_bytes_per_second": 1 << 20})
	if r := j.repo("nx-releases"); r.Action != "import" || !strings.Contains(r.Message, "Nexus source set") {
		t.Fatalf("repo = %+v", r)
	}
	e.runJobs()
	j = e.job(j.ID)
	if j.Status != "succeeded" {
		t.Fatalf("job = %+v", j)
	}
	all := e.items(j.ID, "")
	check := func(path, status, checksum, reason string) {
		t.Helper()
		it, ok := itemFor(all, path)
		if !ok || it.Status != status || it.Checksum != checksum || !strings.Contains(it.Reason, reason) {
			t.Fatalf("item %s = %+v (found %v)", path, it, ok)
		}
	}
	check(libA.path("jar"), "skipped", "match", "identical")
	check(libA.path("pom"), "skipped", "mismatch", "conflict")
	check(libB.path("jar"), "failed", "mismatch", "checksum mismatch")
	check(libB.path("pom"), "imported", "match", "")
	check(tool.path("pom"), "failed", "not_checked", "download")
	check(tool.path("jar"), "imported", "match", "")
	check("not a maven path.txt", "failed", "not_checked", "not a valid maven")
	check("org/nosum/x/1/x-1.jar", "imported", "unavailable", "")
	if j.Totals.Imported != 3 || j.Totals.Skipped != 2 || j.Totals.Failed != 3 {
		t.Fatalf("totals = %+v", j.Totals)
	}
	if status, _ := e.get("/repository/target/" + libB.path("jar")); status != http.StatusNotFound {
		t.Fatalf("corrupted file was imported: %d", status)
	}
	if status, body := e.get("/repository/target/" + libA.path("pom")); status != http.StatusOK || body != "<project>different</project>" {
		t.Fatalf("conflicting file overwritten: %d %s", status, body)
	}

	fresh := testkit.Epoch.Add(-time.Hour)
	extra := mavenArtifact{"com.acme", "extra", "3.0"}
	e.putMaven("nx-releases", extra, fresh)
	since := testkit.Epoch.Add(-2 * time.Hour)
	inc := e.createJob(map[string]any{"repositories": []map[string]any{{"source": "nx-releases", "target": "target"}}, "since": since.Format(time.RFC3339), "until": testkit.Epoch.Format(time.RFC3339)})
	e.runJobs()
	inc = e.job(inc.ID)
	if inc.Status != "succeeded" || inc.Totals.Imported != 2 || inc.Totals.OutOfWindow != 24 || inc.Totals.Failed != 0 {
		t.Fatalf("incremental = %+v", inc)
	}
	if status, _ := e.get("/repository/target/" + extra.path("jar")); status != http.StatusOK {
		t.Fatalf("incremental file missing: %d", status)
	}

	over := e.createJob(map[string]any{"conflict": "overwrite", "repositories": []map[string]any{{"source": "nx-releases", "target": "target"}}, "since": since.Format(time.RFC3339)})
	e.runJobs()
	over = e.job(over.ID)
	if over.Totals.Failed != 2 {
		t.Fatalf("overwrite on a deny_redeploy repository = %+v", over.Totals)
	}
	for _, it := range e.items(over.ID, "failed") {
		if !strings.Contains(it.Reason, "conflict") {
			t.Fatalf("overwrite item = %+v", it)
		}
	}
}

func TestMigrationImportsGoModules(t *testing.T) {
	e := newEnv(t)
	e.nexus.AddRepository(testkit.NexusRepo{Name: "nx-go", Format: "go", Type: "hosted"})
	mod := "git.example.com/team/lib"
	zip := testkit.GoModuleZip(t, mod+"@v1.2.0/", map[string]string{"go.mod": "module " + mod + "\n", "lib.go": "package lib\n"})
	at := testkit.Epoch.Add(-time.Hour)
	e.nexus.Put("nx-go", mod+"/@v/v1.2.0.zip", zip, at)
	e.nexus.Put("nx-go", mod+"/@v/v1.2.0.mod", []byte("module "+mod+"\n"), at)
	e.nexus.Put("nx-go", mod+"/@v/v1.2.0.info", []byte(`{"Version":"v1.2.0"}`), at)
	e.nexus.Put("nx-go", mod+"/@v/list", []byte("v1.2.0\n"), at)
	e.nexus.Put("nx-go", "sumdb/sum.golang.org/latest", []byte("x"), at)

	j := e.createJob(map[string]any{"repositories": []map[string]any{{"source": "nx-go"}}})
	e.runJobs()
	j = e.job(j.ID)
	if j.Status != "succeeded" || j.Totals.Imported != 2 || j.Totals.Skipped != 0 || j.Totals.Derived != 2 || j.Totals.Failed != 1 {
		t.Fatalf("go job = %+v %+v", j, e.items(j.ID, ""))
	}
	if it, _ := itemFor(e.items(j.ID, ""), mod+"/@v/v1.2.0.mod"); it.Status != "imported" || !strings.Contains(it.Reason, "already imported by this migration") {
		t.Fatalf("mod item = %+v", it)
	}
	if status, body := e.get("/repository/nx-go/" + mod + "/@v/list"); status != http.StatusOK || body != "v1.2.0\n" {
		t.Fatalf("list = %d %q", status, body)
	}
	if status, body := e.get("/repository/nx-go/" + mod + "/@v/v1.2.0.info"); status != http.StatusOK || !strings.Contains(body, "v1.2.0") {
		t.Fatalf("info = %d %q", status, body)
	}
}

func TestImportBypassesNameCheckAndNamespaceOwnership(t *testing.T) {
	e := newEnv(t)
	public := mavenArtifact{"org.public", "lib", "1.0"}
	owned := mavenArtifact{"com.owned", "core", "1.0"}
	e.upstream.Put(public.dir()+"/maven-metadata.xml", []byte("<metadata/>"))
	if status := e.admin.JSON(http.MethodPost, "/api/v1/namespaces", map[string]any{"format": "maven", "prefix": "com.owned", "owner_group": "team-a"}, nil); status != http.StatusCreated {
		t.Fatalf("namespace: %d", status)
	}
	if status := e.admin.Put("/repository/maven-releases/"+public.path("jar"), public.jar()); status != http.StatusConflict {
		t.Fatalf("client publish of a public name: %d", status)
	}
	e.nexus.AddRepository(testkit.NexusRepo{Name: "maven-releases", Format: "maven2", Type: "hosted"})
	e.putMaven("maven-releases", public, testkit.Epoch)
	e.putMaven("maven-releases", owned, testkit.Epoch)
	j := e.createJob(map[string]any{"repositories": []map[string]any{{"source": "maven-releases"}}})
	e.runJobs()
	j = e.job(j.ID)
	if j.Status != "succeeded" || j.Totals.Imported != 4 || j.Totals.Failed != 0 {
		t.Fatalf("job = %+v %+v", j, e.items(j.ID, "failed"))
	}
	for _, p := range []string{public.path("jar"), owned.path("jar")} {
		if status, _ := e.get("/repository/maven-releases/" + p); status != http.StatusOK {
			t.Fatalf("%s: %d", p, status)
		}
	}
}

func TestCancelAndResumeThroughTheAPI(t *testing.T) {
	e := newEnv(t)
	e.nexus.AddRepository(testkit.NexusRepo{Name: "nx-releases", Format: "maven2", Type: "hosted"})
	e.putMaven("nx-releases", libA, testkit.Epoch)
	j := e.createJob(map[string]any{"repositories": []map[string]any{{"source": "nx-releases"}}})
	path := fmt.Sprintf("/api/v1/migrations/%d", j.ID)
	var out job
	if status := e.admin.JSON(http.MethodPost, path+"/cancel", nil, &out); status != http.StatusOK || out.Status != "cancelled" {
		t.Fatalf("cancel: %d %+v", status, out)
	}
	if worked, err := e.App.Migrations.RunOnce(context.Background()); worked || err != nil {
		t.Fatalf("cancelled job ran: %v %v", worked, err)
	}
	if status := e.admin.JSON(http.MethodPost, path+"/cancel", nil, nil); status != http.StatusConflict {
		t.Fatalf("second cancel: %d", status)
	}
	if status := e.admin.JSON(http.MethodPost, path+"/resume", nil, &out); status != http.StatusOK || out.Status != "queued" || out.CurrentRepository != "nx-releases" {
		t.Fatalf("resume: %d %+v", status, out)
	}
	e.runJobs()
	if got := e.job(j.ID); got.Status != "succeeded" || got.Totals.Imported != 2 {
		t.Fatalf("resumed job = %+v", got)
	}
	if status := e.admin.JSON(http.MethodPost, path+"/resume", nil, nil); status != http.StatusConflict {
		t.Fatalf("resume finished: %d", status)
	}
	if status := e.admin.JSON(http.MethodPost, "/api/v1/migrations/999999/cancel", nil, nil); status != http.StatusNotFound {
		t.Fatalf("cancel missing: %d", status)
	}
	if status := e.admin.JSON(http.MethodGet, path+"/items?status=bogus", nil, nil); status != http.StatusBadRequest {
		t.Fatalf("bad status filter: %d", status)
	}
	if status := e.admin.JSON(http.MethodGet, path+"/items?cursor=!!", nil, nil); status != http.StatusBadRequest {
		t.Fatalf("bad cursor: %d", status)
	}
	if status := e.admin.JSON(http.MethodGet, "/api/v1/migrations/999999/items", nil, nil); status != http.StatusNotFound {
		t.Fatalf("items of missing job: %d", status)
	}
	anon := e.Client(t)
	for _, req := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/migrations"},
		{http.MethodPost, "/api/v1/migrations"},
		{http.MethodGet, path},
		{http.MethodPost, path + "/cancel"},
		{http.MethodGet, path + "/items"},
		{http.MethodPost, "/api/v1/migrations/connect"},
	} {
		if status := anon.JSON(req.method, req.path, map[string]any{}, nil); status != http.StatusUnauthorized {
			t.Fatalf("%s %s anonymous: %d", req.method, req.path, status)
		}
	}
	for _, body := range []map[string]any{
		{"connection": e.connection(), "repositories": []map[string]any{}},
		{"connection": e.connection(), "repositories": []map[string]any{{"source": "missing"}}},
		{"connection": map[string]any{"url": "ftp://x"}, "repositories": []map[string]any{{"source": "nx-releases"}}},
		{"connection": e.connection(), "mode": "mirror", "repositories": []map[string]any{{"source": "nx-releases"}}},
	} {
		if status := e.admin.JSON(http.MethodPost, "/api/v1/migrations", body, nil); status != http.StatusBadRequest {
			t.Fatalf("invalid job %v accepted: %d", body, status)
		}
	}
	e.nexus.AddRepository(testkit.NexusRepo{Name: "nx-snap", Format: "maven2", Type: "hosted"})
	if status := e.admin.JSON(http.MethodPost, "/api/v1/repositories", map[string]any{"name": "snap-proxy", "format": "maven", "type": "proxy", "proxy": map[string]any{"upstream_url": e.upstream.URL}}, nil); status != http.StatusCreated {
		t.Fatalf("create proxy: %d", status)
	}
	wrong := e.createJob(map[string]any{"repositories": []map[string]any{{"source": "nx-snap", "target": "snap-proxy"}, {"source": "nx-releases", "target": "absent", "create": false}}})
	if wrong.repo("nx-snap").Action != "skip" || wrong.repo("nx-releases").Action != "skip" {
		t.Fatalf("wrong targets = %+v", wrong)
	}
	e.runJobs()
	if got := e.job(wrong.ID); got.Status != "succeeded" || got.Totals.Listed != 0 {
		t.Fatalf("skipped job = %+v", got)
	}
}

func TestListingFailuresFailTheJobAndResumeContinues(t *testing.T) {
	e := newEnv(t)
	e.nexus.AddRepository(testkit.NexusRepo{Name: "nx-releases", Format: "maven2", Type: "hosted"})
	e.nexus.SetPageSize(3)
	e.putMaven("nx-releases", libA, testkit.Epoch)
	j := e.createJob(map[string]any{"repositories": []map[string]any{{"source": "nx-releases"}}})
	e.nexus.FailAssetListing(http.StatusBadGateway, http.StatusBadGateway, http.StatusBadGateway)
	e.runJobs()
	failed := e.job(j.ID)
	if failed.Status != "failed" || !strings.Contains(failed.Error, "list assets of nx-releases") {
		t.Fatalf("job = %+v", failed)
	}
	var out job
	if status := e.admin.JSON(http.MethodPost, fmt.Sprintf("/api/v1/migrations/%d/resume", j.ID), nil, &out); status != http.StatusOK || out.Error != "" {
		t.Fatalf("resume: %d %+v", status, out)
	}
	e.runJobs()
	if got := e.job(j.ID); got.Status != "succeeded" || got.Totals.Imported != 2 {
		t.Fatalf("resumed = %+v", got)
	}
}
