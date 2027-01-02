//go:build integration

package jobs_test

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"example.com/packhouse/internal/app"
	"example.com/packhouse/internal/config"
	"example.com/packhouse/internal/jobs"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/store/sqlstore"
	"example.com/packhouse/internal/testkit"
	"example.com/packhouse/internal/testkit/apptest"
)

func wipeDatabase(t *testing.T, env *apptest.Env) {
	t.Helper()
	ctx := t.Context()
	db := env.App.Store.DB()
	list := `SELECT tablename FROM pg_tables WHERE schemaname = current_schema()`
	if env.App.Store.Driver() == sqlstore.MySQL {
		list = `SELECT table_name FROM information_schema.tables WHERE table_schema = DATABASE()`
	}
	rows, err := db.QueryContext(ctx, list)
	testkit.NoErr(t, err, "list tables")
	var tables []string
	for rows.Next() {
		var name string
		testkit.NoErr(t, rows.Scan(&name), "scan table")
		if !strings.HasPrefix(name, "goose") {
			tables = append(tables, name)
		}
	}
	testkit.NoErr(t, rows.Close(), "close tables")
	if env.App.Store.Driver() != sqlstore.MySQL {
		_, err := db.ExecContext(ctx, "TRUNCATE TABLE "+strings.Join(tables, ", ")+" RESTART IDENTITY CASCADE")
		testkit.NoErr(t, err, "truncate")
		return
	}
	conn, err := db.Conn(ctx)
	testkit.NoErr(t, err, "connection")
	defer func() { _ = conn.Close() }()
	_, err = conn.ExecContext(ctx, "SET FOREIGN_KEY_CHECKS = 0")
	testkit.NoErr(t, err, "disable foreign keys")
	for _, name := range tables {
		_, err := conn.ExecContext(ctx, "TRUNCATE TABLE "+name)
		testkit.NoErr(t, err, "truncate %s", name)
	}
	_, err = conn.ExecContext(ctx, "SET FOREIGN_KEY_CHECKS = 1")
	testkit.NoErr(t, err, "enable foreign keys")
}

type restoreRepoView struct {
	Name       string   `json:"name"`
	Type       string   `json:"type"`
	Visibility string   `json:"visibility"`
	Bucket     string   `json:"bucket"`
	Members    []string `json:"members"`
	MemberOf   []string `json:"member_of"`
	Proxy      *struct {
		AuthType     string `json:"auth_type"`
		AuthUsername string `json:"auth_username"`
	} `json:"proxy"`
}

func TestRestoreMetadataAfterLosingTheDatabase(t *testing.T) {
	f := newFixture(t)
	ctx := f.ctx()
	admin := f.admin
	mustStatus := func(what string, status, want int) {
		t.Helper()
		if status != want {
			t.Fatalf("%s: status %d, want %d", what, status, want)
		}
	}
	mustStatus("create team-libs", admin.JSON(http.MethodPost, "/api/v1/repositories", map[string]any{
		"name": "team-libs", "format": "maven", "type": "hosted", "visibility": "private", "groups": []string{"maven-public"},
	}, nil), http.StatusCreated)
	mustStatus("create auth-proxy", admin.JSON(http.MethodPost, "/api/v1/repositories", map[string]any{
		"name": "auth-proxy", "format": "maven", "type": "proxy",
		"proxy": map[string]any{"upstream_url": f.up.URL, "auth_type": "basic", "auth_username": "bot", "auth_secret": "bot-password"},
	}, nil), http.StatusCreated)
	mustStatus("create dev1", admin.JSON(http.MethodPost, "/api/v1/users", map[string]any{"username": "dev1", "password": "dev1-password-123", "groups": []string{"team-a"}}, nil), http.StatusCreated)
	for _, action := range []string{"read", "write"} {
		mustStatus("grant "+action, admin.JSON(http.MethodPost, "/api/v1/grants", map[string]any{"subject_type": "group", "subject": "team-a", "repository": "team-libs", "action": action}, nil), http.StatusCreated)
	}
	var token struct {
		Secret string `json:"secret"`
	}
	dev := f.env.Client(t)
	mustStatus("dev1 login", dev.JSON(http.MethodPost, "/api/v1/session", map[string]string{"username": "dev1", "password": "dev1-password-123"}, nil), http.StatusOK)
	mustStatus("dev1 password", dev.JSON(http.MethodPut, "/api/v1/session/password", map[string]string{"current_password": "dev1-password-123", "new_password": "dev1-password-456"}, nil), http.StatusNoContent)
	mustStatus("group token", dev.JSON(http.MethodPost, "/api/v1/tokens", map[string]any{"name": "team-ci", "scopes": []string{"read", "write"}, "owner_group": "team-a"}, &token), http.StatusCreated)
	revoked := admin.CreateToken("old", []string{"read"}, nil)
	var tokenPage struct {
		Items []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"items"`
	}
	mustStatus("list tokens", admin.JSON(http.MethodGet, "/api/v1/tokens", nil, &tokenPage), http.StatusOK)
	for _, tk := range tokenPage.Items {
		if tk.Name == "old" {
			mustStatus("revoke", admin.JSON(http.MethodDelete, "/api/v1/tokens/"+strconv.FormatInt(tk.ID, 10), nil, nil), http.StatusNoContent)
		}
	}
	mustStatus("webhook", admin.JSON(http.MethodPost, "/api/v1/webhooks", map[string]any{"name": "ci-hook", "url": "http://127.0.0.1:1/hook", "events": []string{"asset.published"}}, nil), http.StatusCreated)
	status, policy := f.createPolicy("team-libs", "keep-one", rulesView{KeepLatest: 1})
	mustStatus("policy", status, http.StatusCreated)
	f.preview(policy.ID)
	f.enable(policy.ID)
	mustStatus("login methods", admin.JSON(http.MethodPut, "/api/v1/settings/auth", map[string]any{"local": true, "oidc": false}, nil), http.StatusOK)
	_, err := f.env.App.Store.CreateNamespace(ctx, model.Namespace{Format: model.FormatMaven, Prefix: "com.team", OwnerGroup: "team-a", Status: model.NamespaceApproved, RequestedBy: "dev1", ReviewedBy: "admin"})
	testkit.NoErr(t, err, "namespace")
	sso, err := f.env.App.Store.CreateUser(ctx, model.User{Username: "sso-user", Source: "oidc", Status: "active", CreatedAt: f.clk.Now(), UpdatedAt: f.clk.Now()})
	testkit.NoErr(t, err, "sso user")
	testkit.NoErr(t, f.env.App.Store.SetUserGroups(ctx, sso.ID, []string{"team-b"}), "sso groups")
	appJar := jar("com.team", "app", "1.0")
	ci := f.env.TokenClient(t, token.Secret)
	mustStatus("deploy", ci.Put("/repository/team-libs/"+appJar, []byte("app 1.0")), http.StatusCreated)

	f.run(jobs.JobMetadataExport)
	key, err := f.svc.LatestExport(ctx)
	testkit.NoErr(t, err, "latest export")

	wipeDatabase(t, f.env)
	env := apptest.New(t, apptest.Options{Share: f.env, Clock: f.clk, Configure: func(c *config.Config) { c.Export.Enabled = true }})
	testkit.NoErr(t, env.App.Bootstrap(ctx, app.BootstrapOptions{AdminUsername: apptest.AdminUser, AdminPassword: apptest.AdminPassword, CreateBuckets: true}), "bootstrap")
	svc := env.App.Jobs

	r, source, err := svc.OpenExportFrom(ctx, jobs.LatestExportName)
	testkit.NoErr(t, err, "open latest export")
	if !strings.HasSuffix(source, key) {
		t.Fatalf("source = %s, want %s", source, key)
	}
	exported := len(r.Header.Repositories)
	dry, err := svc.RestoreMetadata(ctx, r.Header, true)
	testkit.NoErr(t, err, "dry run")
	testkit.NoErr(t, r.Close(), "close export")
	if !dry.DryRun || dry.Counts["repositories"].Created != exported || dry.Counts["users"].Created != 2 || dry.Counts["users"].Skipped != 1 {
		t.Fatalf("dry run = %+v", dry)
	}
	if repos, _ := env.App.Store.ListRepositories(ctx); len(repos) != 0 {
		t.Fatalf("dry run created %d repositories", len(repos))
	}

	local := filepath.Join(t.TempDir(), "export.json.gz")
	body, _, err := env.App.Blobs.Get(ctx, svc.Settings().MetadataBucket, key, nil)
	testkit.NoErr(t, err, "download export")
	raw, err := io.ReadAll(body)
	_ = body.Close()
	testkit.NoErr(t, err, "read export")
	testkit.NoErr(t, os.WriteFile(local, raw, 0o600), "save export")
	r, source, err = svc.OpenExportFrom(ctx, local)
	testkit.NoErr(t, err, "open local export")
	if source != local {
		t.Fatalf("source = %s", source)
	}
	report, err := svc.RestoreMetadata(ctx, r.Header, false)
	testkit.NoErr(t, err, "restore")
	testkit.NoErr(t, r.Close(), "close local export")
	c := report.Counts
	if c["repositories"].Created != exported || c["namespaces"].Created != 1 || c["users"].Created != 2 || c["tokens"].Created < 2 || c["tokens"].Skipped < 1 ||
		c["grants"].Created != 2 || c["webhooks"].Created != 1 || c["cleanup_policies"].Created != 1 || c["settings"].Created == 0 {
		t.Fatalf("restore = %+v", report)
	}
	joined := strings.Join(report.Warnings, "\n")
	for _, want := range []string{"repository auth-proxy: re-enter the upstream basic credential", "local accounts have no password", "webhooks are disabled", "cleanup policies are disabled"} {
		if !strings.Contains(joined, want) {
			t.Errorf("warnings miss %q:\n%s", want, joined)
		}
	}
	r, _, err = svc.OpenExportFrom(ctx, svc.Settings().MetadataBucket+"/"+key)
	testkit.NoErr(t, err, "open export by key")
	again, err := svc.RestoreMetadata(ctx, r.Header, false)
	testkit.NoErr(t, err, "restore again")
	testkit.NoErr(t, r.Close(), "close export")
	for kind, n := range again.Counts {
		if n.Created != 0 {
			t.Errorf("second restore created %d %s", n.Created, kind)
		}
	}

	l, err := svc.ReindexNow(ctx, jobs.ReindexRequest{Format: model.FormatMaven, Restore: true})
	testkit.NoErr(t, err, "reindex")
	if l.LastResult != model.JobResultSucceeded || l.LastSummary["indexed"] == 0 {
		t.Fatalf("reindex = %+v", l)
	}

	ci = env.TokenClient(t, token.Secret)
	status, got := ci.Get("/repository/maven-public/" + appJar)
	if status != http.StatusOK || !bytes.Equal(got, []byte("app 1.0")) {
		t.Fatalf("download with the restored group token: %d %q", status, got)
	}
	if status, _ := env.TokenClient(t, revoked).Get("/repository/maven-public/" + appJar); status != http.StatusUnauthorized {
		t.Fatalf("revoked token after restore: %d", status)
	}
	anon := env.Client(t)
	anon.Portal = false
	if status, _ := anon.Get("/repository/maven-public/" + appJar); status == http.StatusOK {
		t.Fatal("private repository content is readable anonymously after restore")
	}
	admin2 := env.Admin(t)
	var teamLibs, proxy, group restoreRepoView
	mustStatus("get team-libs", admin2.JSON(http.MethodGet, "/api/v1/repositories/team-libs", nil, &teamLibs), http.StatusOK)
	mustStatus("get auth-proxy", admin2.JSON(http.MethodGet, "/api/v1/repositories/auth-proxy", nil, &proxy), http.StatusOK)
	mustStatus("get maven-public", admin2.JSON(http.MethodGet, "/api/v1/repositories/maven-public", nil, &group), http.StatusOK)
	if teamLibs.Visibility != "private" || !slices.Equal(teamLibs.MemberOf, []string{"maven-public"}) || teamLibs.Bucket != f.repo("maven-releases").Bucket {
		t.Fatalf("team-libs = %+v", teamLibs)
	}
	if proxy.Proxy == nil || proxy.Proxy.AuthType != "basic" || proxy.Proxy.AuthUsername != "bot" {
		t.Fatalf("auth-proxy = %+v", proxy)
	}
	if strings.Join(group.Members, ",") != "maven-releases,maven-snapshots,team-libs,maven-central" {
		t.Fatalf("maven-public members = %v", group.Members)
	}
	login := env.Client(t)
	if status := login.JSON(http.MethodPost, "/api/v1/session", map[string]string{"username": "dev1", "password": "dev1-password-456"}, nil); status != http.StatusUnauthorized {
		t.Fatalf("dev1 logs in without a reset: %d", status)
	}
	dev1, err := env.App.Store.GetUserByName(ctx, "dev1")
	testkit.NoErr(t, err, "dev1")
	if !dev1.MustChangePassword || dev1.PasswordHash != "" || !slices.Equal(dev1.Groups, []string{"team-a"}) {
		t.Fatalf("dev1 = %+v", dev1)
	}
	if u, err := env.App.Store.GetUserByName(ctx, "sso-user"); err != nil || u.Source != "oidc" || !slices.Equal(u.Groups, []string{"team-b"}) {
		t.Fatalf("sso-user = %+v %v", u, err)
	}
	hooks, err := env.App.Store.ListWebhooks(ctx)
	testkit.NoErr(t, err, "webhooks")
	if len(hooks) != 1 || hooks[0].Name != "ci-hook" || hooks[0].Enabled || len(hooks[0].Secret) < 16 {
		t.Fatalf("webhooks = %+v", hooks)
	}
	policies, err := env.App.Store.ListCleanupPolicies(ctx, 0)
	testkit.NoErr(t, err, "policies")
	if len(policies) != 1 || policies[0].Name != "keep-one" || policies[0].Enabled || policies[0].Rules.KeepLatest != 1 {
		t.Fatalf("policies = %+v", policies)
	}
	namespaces, err := env.App.Store.ListNamespaces(ctx, model.NamespaceFilter{})
	testkit.NoErr(t, err, "namespaces")
	if len(namespaces) != 1 || namespaces[0].Prefix != "com.team" || namespaces[0].Status != model.NamespaceApproved {
		t.Fatalf("namespaces = %+v", namespaces)
	}
	if _, _, err := svc.OpenExportFrom(ctx, "metadata/missing.json.gz"); err == nil {
		t.Fatal("opening a missing export succeeds")
	}
	if _, err := jobs.ReadExport(io.NopCloser(strings.NewReader("not gzip")), "x"); err == nil {
		t.Fatal("reading garbage succeeds")
	}
}
