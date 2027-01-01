//go:build integration

package app_test

import (
	"context"
	"net"
	"net/http"
	"runtime"
	"testing"
	"time"

	"example.com/packhouse/internal/app"
	"example.com/packhouse/internal/config"
	"example.com/packhouse/internal/store/sqlstore"
	"example.com/packhouse/internal/testkit"
	"example.com/packhouse/internal/testkit/apptest"
)

func TestBootstrapAndHealth(t *testing.T) {
	env := apptest.New(t, apptest.Options{})
	c := env.Client(t)
	if status, _ := c.Get("/healthz"); status != http.StatusOK {
		t.Fatalf("healthz: %d", status)
	}
	status, body := c.Get("/readyz")
	if status != http.StatusOK {
		t.Fatalf("readyz: %d %s", status, body)
	}
	admin := env.Admin(t)
	var repos struct {
		Items []struct {
			Name string `json:"name"`
		} `json:"items"`
	}
	if status := admin.JSON(http.MethodGet, "/api/v1/repositories", nil, &repos); status != http.StatusOK || len(repos.Items) != 10 {
		t.Fatalf("repositories: %d %+v", status, repos)
	}
	err := env.App.Bootstrap(t.Context(), app.BootstrapOptions{AdminUsername: "admin", AdminPassword: "another-password-1", CreateBuckets: true, SampleRepos: true})
	if err != nil {
		t.Fatalf("second bootstrap: %v", err)
	}
	if err := env.App.FlushDownloads(t.Context()); err != nil {
		t.Fatalf("flush: %v", err)
	}
}

func TestBootstrapRequiresBucketsUnlessCreating(t *testing.T) {
	env := apptest.New(t, apptest.Options{SkipBootstrap: true, Configure: func(c *config.Config) { c.S3.BucketPrefix += "x" }})
	err := env.App.Bootstrap(t.Context(), app.BootstrapOptions{})
	if err == nil {
		t.Fatal("expected missing bucket error")
	}
}

func newApp(t *testing.T, listen string, migrate bool) *app.App {
	t.Helper()
	s3env := testkit.S3(t)
	cfg := config.Config{
		HTTP:     config.HTTP{Listen: listen, ShutdownTimeout: 5 * time.Second, BaseURL: "http://localhost"},
		Database: config.Database{Driver: string(testkit.Driver()), DSN: testkit.Database(t), MaxOpenConns: 4, QueryTimeout: 5 * time.Second},
		S3:       config.S3{Endpoint: s3env.Endpoint, Region: "us-east-1", AccessKey: s3env.AccessKey, SecretKey: s3env.SecretKey, BucketPrefix: s3env.Prefix},
		Auth:     config.Auth{AdminGroup: "pkg-admins", SessionIdle: time.Hour, SessionMaxAge: 7 * 24 * time.Hour, PasswordMinLength: 12, LockoutThreshold: 5, LockoutDuration: time.Minute, Local: config.Local{Enabled: true}},
		Log:      config.Log{Level: "error", Format: "json"},
	}
	a, err := app.New(app.Options{Config: cfg, Logger: testkit.Logger(t)})
	if err != nil {
		t.Fatalf("new app: %v", err)
	}
	t.Cleanup(func() { _ = a.Close() })
	if migrate {
		if err := a.Migrate(t.Context()); err != nil {
			t.Fatalf("migrate: %v", err)
		}
	}
	return a
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func TestServeShutsDownOnCancel(t *testing.T) {
	addr := freeAddr(t)
	a := newApp(t, addr, true)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- a.Serve(ctx) }()
	ready := false
	for i := 0; i < 5000 && !ready; i++ {
		resp, err := http.Get("http://" + addr + "/healthz")
		if err == nil {
			_ = resp.Body.Close()
			ready = resp.StatusCode == http.StatusOK
		}
		runtime.Gosched()
	}
	if !ready {
		t.Fatal("server never became ready")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("serve: %v", err)
	}
}

func TestServeFailures(t *testing.T) {
	if err := newApp(t, "127.0.0.1:0", false).Serve(t.Context()); err == nil {
		t.Fatal("expected schema check failure")
	}
	if err := newApp(t, "256.0.0.1:99999", true).Serve(t.Context()); err == nil {
		t.Fatal("expected listen failure")
	}
}

func TestNewUsesEmbeddedPortalAndDefaults(t *testing.T) {
	a := newApp(t, "127.0.0.1:0", true)
	if a.Handler == nil || a.Clock == nil {
		t.Fatal("app not wired")
	}
	res, err := a.MigrateWith(t.Context(), sqlstore.MigrateOptions{})
	if err != nil || len(res.Applied) != 0 || res.Version == 0 {
		t.Fatalf("second migrate = %+v, %v", res, err)
	}
	if _, err := app.New(app.Options{Config: config.Config{Database: config.Database{DSN: "postgres://%zz"}}}); err == nil {
		t.Fatal("expected invalid dsn error")
	}
}
