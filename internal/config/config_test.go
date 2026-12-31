package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "packhouse.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func clearEnv(t *testing.T) {
	t.Helper()
	for _, f := range Fields {
		t.Setenv(f.EnvName(), "")
	}
}

func TestLoadAppliesDefaultsAndRequiredEnvironment(t *testing.T) {
	clearEnv(t)
	t.Setenv("PKG_DATABASE_DSN", "postgres://db/packhouse")
	t.Setenv("PKG_S3_ENDPOINT", "http://s3:8333")
	c, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := Config{
		HTTP:     HTTP{Listen: ":8080", BaseURL: "http://localhost:8080", ShutdownTimeout: 30 * time.Second},
		Database: Database{Driver: "postgres", DSN: "postgres://db/packhouse", MaxOpenConns: 20, QueryTimeout: 5 * time.Second},
		S3:       S3{Endpoint: "http://s3:8333", Region: "us-east-1", BucketPrefix: "pkg-"},
		Auth: Auth{
			AdminGroup: "pkg-admins", SessionIdle: 8 * time.Hour, PasswordMinLength: 12, LockoutThreshold: 5,
			LockoutDuration: 15 * time.Minute, SecureCookies: true,
		},
		Webhook: Webhook{
			Interval: 5 * time.Second, Timeout: 10 * time.Second, MaxAttempts: 8, BackoffBase: 30 * time.Second,
			BackoffMax: time.Hour, Retention: 30 * 24 * time.Hour,
		},
		Migration: Migration{Interval: 5 * time.Second, Lease: 2 * time.Minute, Timeout: time.Minute},
		Log:       Log{Level: "info", Format: "json"},
	}
	if c != want {
		t.Errorf("Load = %+v\nwant %+v", c, want)
	}
}

func TestLoadReadsFileAndEnvironmentOverridesIt(t *testing.T) {
	clearEnv(t)
	t.Setenv("PKG_LOG_LEVEL", "debug")
	t.Setenv("PKG_S3_SECRET_KEY", "from-env")
	p := writeConfig(t, `
http:
  listen: "127.0.0.1:9090"
  base_url: "https://pkg.example.com"
  shutdown_timeout: 10s
database:
  dsn: "postgres://file/packhouse"
  max_open_conns: 50
  query_timeout: 2s
s3:
  endpoint: "https://s3.example.com"
  region: "cn-north-1"
  access_key: "ak"
  secret_key: "from-file"
  bucket_prefix: "prod-"
  auto_create_buckets: true
auth:
  admin_group: "ops"
  session_idle: 1h
  password_min_length: 16
  lockout_threshold: 3
  lockout_duration: 30m
  secure_cookies: false
webhook:
  interval: 2s
  max_attempts: 3
log:
  level: warn
  format: text
`)
	c, err := Load(p)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.HTTP.Listen != "127.0.0.1:9090" || c.HTTP.BaseURL != "https://pkg.example.com" || c.HTTP.ShutdownTimeout != 10*time.Second {
		t.Errorf("http = %+v", c.HTTP)
	}
	if c.Database.DSN != "postgres://file/packhouse" || c.Database.MaxOpenConns != 50 || c.Database.QueryTimeout != 2*time.Second {
		t.Errorf("database = %+v", c.Database)
	}
	if c.S3.Region != "cn-north-1" || c.S3.AccessKey != "ak" || c.S3.SecretKey != "from-env" || c.S3.BucketPrefix != "prod-" || !c.S3.AutoCreateBuckets {
		t.Errorf("s3 = %+v", c.S3)
	}
	if c.Auth.AdminGroup != "ops" || c.Auth.SessionIdle != time.Hour || c.Auth.PasswordMinLength != 16 || c.Auth.LockoutThreshold != 3 ||
		c.Auth.LockoutDuration != 30*time.Minute || c.Auth.SecureCookies {
		t.Errorf("auth = %+v", c.Auth)
	}
	if c.Webhook.Interval != 2*time.Second || c.Webhook.MaxAttempts != 3 || c.Webhook.Timeout != 10*time.Second {
		t.Errorf("webhook = %+v", c.Webhook)
	}
	if c.Log.Level != "debug" || c.Log.Format != "text" {
		t.Errorf("log = %+v", c.Log)
	}
}

func TestLoadMissingFileFails(t *testing.T) {
	clearEnv(t)
	_, err := Load(filepath.Join(t.TempDir(), "absent.yaml"))
	if err == nil || !strings.Contains(err.Error(), "read config") {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadUndecodableValueFails(t *testing.T) {
	clearEnv(t)
	p := writeConfig(t, "http:\n  shutdown_timeout: forever\n")
	_, err := Load(p)
	if err == nil || !strings.Contains(err.Error(), "decode config") {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadRunsValidation(t *testing.T) {
	clearEnv(t)
	t.Setenv("PKG_LOG_FORMAT", "xml")
	_, err := Load("")
	if err == nil {
		t.Fatal("Load accepted a config without dsn and endpoint")
	}
	for _, want := range []string{"database.dsn must be set", "s3.endpoint must be set", `log.format must be json or text, got "xml"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q missing %q", err, want)
		}
	}
}

func TestValidateReportsEveryProblem(t *testing.T) {
	t.Parallel()
	err := Config{HTTP: HTTP{BaseURL: "/relative"}, Auth: Auth{PasswordMinLength: 4}}.Validate()
	if err == nil {
		t.Fatal("empty config validated")
	}
	for _, want := range []string{
		"http.listen must not be empty",
		`http.base_url must be an absolute URL, got "/relative"`,
		`database.driver must be postgres or mysql, got ""`,
		"database.dsn must be set",
		"s3.endpoint must be set",
		"s3.bucket_prefix must not be empty",
		"auth.admin_group must not be empty",
		"auth.password_min_length must be at least 8",
		"webhook.interval, webhook.timeout, webhook.backoff_base and webhook.retention must be positive",
		"webhook.max_attempts must be at least 1",
		`log.level must be debug, info, warn or error, got ""`,
		`log.format must be json or text, got ""`,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error missing %q:\n%v", want, err)
		}
	}
	if err := (Config{HTTP: HTTP{Listen: ":1", BaseURL: "http://%zz"}}).Validate(); err == nil || !strings.Contains(err.Error(), "http.base_url") {
		t.Errorf("unparsable base url accepted: %v", err)
	}
}

func TestValidateAcceptsEveryLogLevel(t *testing.T) {
	t.Parallel()
	base := Config{
		HTTP:      HTTP{Listen: ":8080", BaseURL: "http://localhost:8080"},
		Database:  Database{Driver: "postgres", DSN: "x"},
		S3:        S3{Endpoint: "http://s3", BucketPrefix: "pkg-"},
		Auth:      Auth{AdminGroup: "admins", PasswordMinLength: 8},
		Webhook:   Webhook{Interval: time.Second, Timeout: time.Second, MaxAttempts: 1, BackoffBase: time.Second, BackoffMax: time.Second, Retention: time.Hour},
		Migration: Migration{Interval: time.Second, Lease: time.Minute, Timeout: time.Second},
		Log:       Log{Format: "json"},
	}
	noLease := base
	noLease.Log.Level = "info"
	noLease.Migration.Lease = 0
	if err := noLease.Validate(); err == nil || !strings.Contains(err.Error(), "migration.lease") {
		t.Errorf("zero migration lease accepted: %v", err)
	}
	short := base
	short.Log.Level = "info"
	short.Webhook.BackoffMax = time.Millisecond
	if err := short.Validate(); err == nil || !strings.Contains(err.Error(), "webhook.backoff_max") {
		t.Errorf("short backoff_max accepted: %v", err)
	}
	for _, level := range []string{"debug", "info", "warn", "error"} {
		c := base
		c.Log.Level = level
		if err := c.Validate(); err != nil {
			t.Errorf("level %s rejected: %v", level, err)
		}
	}
}

func TestFieldEnvNamesAndCatalog(t *testing.T) {
	t.Parallel()
	if got := (Field{Key: "s3.auto_create_buckets"}).EnvName(); got != "PKG_S3_AUTO_CREATE_BUCKETS" {
		t.Errorf("EnvName = %q", got)
	}
	seen := map[string]bool{}
	for _, f := range Fields {
		if seen[f.Key] {
			t.Errorf("duplicate field %s", f.Key)
		}
		seen[f.Key] = true
		if f.Description == "" {
			t.Errorf("field %s has no description", f.Key)
		}
		if !strings.HasPrefix(f.EnvName(), "PKG_") || strings.ContainsAny(f.EnvName(), ".abcdefghijklmnopqrstuvwxyz") {
			t.Errorf("field %s env name %q", f.Key, f.EnvName())
		}
	}
	for _, secret := range []string{"database.dsn", "s3.access_key", "s3.secret_key"} {
		found := false
		for _, f := range Fields {
			if f.Key == secret {
				found = f.Secret
			}
		}
		if !found {
			t.Errorf("%s should be marked secret", secret)
		}
	}
}
