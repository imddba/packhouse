package config

import (
	"os"
	"path/filepath"
	"reflect"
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
		HTTP:     HTTP{Listen: ":8080", BaseURL: "http://localhost:8080", ShutdownTimeout: 30 * time.Second, DrainDelay: 10 * time.Second, TrustedProxies: []string{}},
		Database: Database{Driver: "postgres", DSN: "postgres://db/packhouse", MaxOpenConns: 20, QueryTimeout: 5 * time.Second},
		S3:       S3{Endpoint: "http://s3:8333", Region: "us-east-1", BucketPrefix: "pkg-", ConnectTimeout: 5 * time.Second, ResponseTimeout: 20 * time.Second, MaxAttempts: 3},
		Auth: Auth{
			AdminGroup: "pkg-admins", SessionIdle: 8 * time.Hour, SessionMaxAge: 7 * 24 * time.Hour, PasswordMinLength: 12, LockoutThreshold: 5,
			LockoutDuration: 15 * time.Minute, SecureCookies: true, EmergencyNetworks: []string{},
			Local: Local{Enabled: true},
			OIDC: OIDC{
				Scopes: []string{"openid", "profile", "email"}, UsernameClaim: "preferred_username", GroupsClaim: "groups",
				DisplayName: "SSO", Timeout: 10 * time.Second, PersonalTokenMax: 30 * 24 * time.Hour, GroupMaxAge: 30 * 24 * time.Hour,
			},
		},
		Webhook: Webhook{
			Interval: 5 * time.Second, Timeout: 10 * time.Second, MaxAttempts: 8, BackoffBase: 30 * time.Second,
			BackoffMax: time.Hour, Retention: 30 * 24 * time.Hour,
		},
		Migration: Migration{Interval: 5 * time.Second, Lease: 2 * time.Minute, Timeout: time.Minute},
		Log:       Log{Level: "info", Format: "json"},
	}
	withJobDefaults(&want)
	if !reflect.DeepEqual(c, want) {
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
  drain_delay: 0s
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
  session_max_age: 48h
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
	if c.HTTP.Listen != "127.0.0.1:9090" || c.HTTP.BaseURL != "https://pkg.example.com" || c.HTTP.ShutdownTimeout != 10*time.Second || c.HTTP.DrainDelay != 0 {
		t.Errorf("http = %+v", c.HTTP)
	}
	if c.Database.DSN != "postgres://file/packhouse" || c.Database.MaxOpenConns != 50 || c.Database.QueryTimeout != 2*time.Second {
		t.Errorf("database = %+v", c.Database)
	}
	if c.S3.Region != "cn-north-1" || c.S3.AccessKey != "ak" || c.S3.SecretKey != "from-env" || c.S3.BucketPrefix != "prod-" || !c.S3.AutoCreateBuckets {
		t.Errorf("s3 = %+v", c.S3)
	}
	if c.Auth.AdminGroup != "ops" || c.Auth.SessionIdle != time.Hour || c.Auth.SessionMaxAge != 48*time.Hour || c.Auth.PasswordMinLength != 16 || c.Auth.LockoutThreshold != 3 ||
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
	err := Config{HTTP: HTTP{BaseURL: "/relative", DrainDelay: -time.Second}, Auth: Auth{PasswordMinLength: 4}}.Validate()
	if err == nil {
		t.Fatal("empty config validated")
	}
	for _, want := range []string{
		"http.listen must not be empty",
		"http.shutdown_timeout and http.drain_delay must not be negative",
		`http.base_url must be an absolute URL, got "/relative"`,
		`database.driver must be postgres or mysql, got ""`,
		"database.dsn must be set",
		"s3.endpoint must be set",
		"s3.bucket_prefix must not be empty",
		"auth.admin_group must not be empty",
		"auth.password_min_length must be at least 8",
		"auth.session_idle and auth.session_max_age must be positive",
		"at least one of auth.local.enabled and auth.oidc.enabled must be true",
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
		Auth:      Auth{AdminGroup: "admins", PasswordMinLength: 8, SessionIdle: time.Hour, SessionMaxAge: time.Hour, Local: Local{Enabled: true}},
		Webhook:   Webhook{Interval: time.Second, Timeout: time.Second, MaxAttempts: 1, BackoffBase: time.Second, BackoffMax: time.Second, Retention: time.Hour},
		Migration: Migration{Interval: time.Second, Lease: time.Minute, Timeout: time.Second},
		Log:       Log{Format: "json"},
	}
	withJobDefaults(&base)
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
	for _, secret := range []string{"database.dsn", "s3.access_key", "s3.secret_key", "auth.oidc.client_secret"} {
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

func withJobDefaults(c *Config) {
	c.Jobs = Jobs{Enabled: true, Interval: 30 * time.Second, Lease: 2 * time.Minute, BatchSize: 1000, DailyAt: "03:00", TimeZone: "Local", WeeklyDay: "sunday", StatsEvery: 15 * time.Minute}
	c.Recycle = Recycle{Interval: time.Hour, Retention: 7 * 24 * time.Hour, PendingMaxAge: 24 * time.Hour}
	c.Cleanup = Cleanup{Enabled: true, ProxyDefaultNotDownloaded: 180}
	c.Audit = Audit{Retention: 365 * 24 * time.Hour, PartitionsAhead: 2}
	c.Export = MetadataExport{Enabled: true, Retention: 30 * 24 * time.Hour}
	c.Orphans = OrphanScan{Enabled: true, MinAge: 24 * time.Hour, ReportLimit: 10000}
	c.Scrub = Scrub{Enabled: true, SampleSize: 1000}
	c.RateLimit = RateLimit{Enabled: true, Replicas: 1, LoginPerMinute: 20, AuthFailuresPerMinute: 30, TokenAPIPerMinute: 60, ExemptNetworks: []string{}}
}

func TestValidateJobs(t *testing.T) {
	t.Parallel()
	c := validConfig()
	at, err := c.Jobs.DailyOffset()
	if err != nil || at != 3*time.Hour {
		t.Fatalf("daily offset = %v %v", at, err)
	}
	if d, err := c.Jobs.Weekday(); err != nil || d != time.Sunday {
		t.Fatalf("weekday = %v %v", d, err)
	}
	empty := Jobs{}
	if at, _ := empty.DailyOffset(); at != 3*time.Hour {
		t.Errorf("empty daily_at = %v", at)
	}
	if loc, _ := empty.Location(); loc != time.UTC {
		t.Errorf("empty time zone = %v", loc)
	}
	bad := validConfig()
	bad.Jobs.DailyAt, bad.Jobs.TimeZone, bad.Jobs.WeeklyDay, bad.Jobs.BatchSize = "25:00", "Mars/Olympus", "someday", 0
	bad.Recycle.Retention, bad.Audit.Retention, bad.Scrub.SampleSize = 0, time.Hour, 0
	err = bad.Validate()
	for _, want := range []string{"jobs.daily_at", "jobs.time_zone", "jobs.weekly_day", "jobs.batch_size", "recycle.retention", "audit.retention", "scrub.sample_size"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error %v does not mention %s", err, want)
		}
	}
	for _, v := range []string{"3:5", "03:60", "x", "-1:00"} {
		if _, err := (Jobs{DailyAt: v}).DailyOffset(); err == nil {
			t.Errorf("daily_at %q accepted", v)
		}
	}
}

func validConfig() Config {
	c := baseConfig()
	withJobDefaults(&c)
	return c
}

func baseConfig() Config {
	return Config{
		HTTP:     HTTP{Listen: ":8080", BaseURL: "https://pkg.example.com/"},
		Database: Database{Driver: "mysql", DSN: "x"},
		S3:       S3{Endpoint: "http://s3", BucketPrefix: "pkg-"},
		Auth: Auth{
			AdminGroup: "admins", PasswordMinLength: 8, SessionIdle: time.Hour, SessionMaxAge: 24 * time.Hour, Local: Local{Enabled: true},
			OIDC: OIDC{
				Enabled: true, Issuer: "https://sso.example.com/realms/corp", ClientID: "packhouse", Scopes: []string{"openid"},
				UsernameClaim: "preferred_username", GroupsClaim: "groups", Timeout: time.Second, PersonalTokenMax: time.Hour, GroupMaxAge: time.Hour,
			},
		},
		Webhook:   Webhook{Interval: time.Second, Timeout: time.Second, MaxAttempts: 1, BackoffBase: time.Second, BackoffMax: time.Second, Retention: time.Hour},
		Migration: Migration{Interval: time.Second, Lease: time.Minute, Timeout: time.Second},
		Log:       Log{Level: "info", Format: "json"},
	}
}

func TestValidateLoginMethods(t *testing.T) {
	t.Parallel()
	if err := validConfig().Validate(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	ssoOnly := validConfig()
	ssoOnly.Auth.Local.Enabled = false
	ssoOnly.Auth.EmergencyAdmin = "rescue"
	ssoOnly.Auth.EmergencyNetworks = []string{"10.0.0.0/8", " fd00::/8"}
	if err := ssoOnly.Validate(); err != nil {
		t.Fatalf("sso-only config rejected: %v", err)
	}
	none := validConfig()
	none.Auth.Local.Enabled = false
	none.Auth.OIDC.Enabled = false
	if err := none.Validate(); err == nil || !strings.Contains(err.Error(), "at least one of auth.local.enabled") {
		t.Errorf("no login method accepted: %v", err)
	}
	broken := validConfig()
	broken.Auth.OIDC = OIDC{Enabled: true, Issuer: "sso.example.com", RedirectURL: "/callback", Scopes: []string{"profile"}}
	broken.Auth.EmergencyAdmin = "rescue"
	err := broken.Validate()
	for _, want := range []string{
		`auth.oidc.issuer must be an absolute URL, got "sso.example.com"`,
		"auth.oidc.client_id must be set",
		`auth.oidc.redirect_url must be an absolute URL, got "/callback"`,
		"auth.oidc.scopes must include openid",
		"auth.oidc.username_claim and auth.oidc.groups_claim must not be empty",
		"auth.oidc.timeout, auth.oidc.personal_token_max and auth.oidc.group_max_age must be positive",
		"auth.emergency_networks must be set when auth.emergency_admin is set",
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error missing %q:\n%v", want, err)
		}
	}
	badNet := validConfig()
	badNet.Auth.EmergencyNetworks = []string{"10.0.0.1"}
	if err := badNet.Validate(); err == nil || !strings.Contains(err.Error(), `"10.0.0.1" is not a CIDR range`) {
		t.Errorf("bad network accepted: %v", err)
	}
}

func TestValidateNetwork(t *testing.T) {
	t.Parallel()
	ok := validConfig()
	ok.HTTP.TrustedProxies = []string{"10.0.0.0/8", " 192.0.2.1", "fd00::/8"}
	ok.RateLimit.ExemptNetworks = []string{"198.51.100.0/24"}
	if err := ok.Validate(); err != nil {
		t.Fatalf("valid network config rejected: %v", err)
	}
	bad := validConfig()
	bad.HTTP.TrustedProxies = []string{"lb.example.com"}
	bad.RateLimit = RateLimit{Replicas: 0, LoginPerMinute: -1, ExemptNetworks: []string{"10.0.0.0/40"}}
	err := bad.Validate()
	for _, want := range []string{
		`http.trusted_proxies: "lb.example.com" is neither an address nor a CIDR range`,
		`rate_limit.exempt_networks: "10.0.0.0/40" is neither an address nor a CIDR range`,
		"rate_limit.replicas must be at least 1",
		"must not be negative",
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error missing %q:\n%v", want, err)
		}
	}
}

func TestOIDCCallbackURL(t *testing.T) {
	t.Parallel()
	if got := (OIDC{}).CallbackURL("https://pkg.example.com/"); got != "https://pkg.example.com/api/v1/auth/oidc/callback" {
		t.Errorf("derived callback = %q", got)
	}
	if got := (OIDC{RedirectURL: "https://other/cb"}).CallbackURL("https://pkg.example.com"); got != "https://other/cb" {
		t.Errorf("explicit callback = %q", got)
	}
}

func TestLoadReadsOIDCSettings(t *testing.T) {
	clearEnv(t)
	t.Setenv("PKG_AUTH_OIDC_CLIENT_SECRET", "from-env")
	t.Setenv("PKG_AUTH_OIDC_SCOPES", "openid,profile,groups")
	p := writeConfig(t, `
database:
  dsn: "postgres://file/packhouse"
s3:
  endpoint: "https://s3.example.com"
auth:
  admin_group: "Platform-Admins"
  emergency_admin: "rescue"
  emergency_networks: ["192.168.10.0/24"]
  local:
    enabled: false
  oidc:
    enabled: true
    issuer: "https://sso.example.com"
    client_id: "packhouse"
    username_claim: "email"
    groups_claim: "roles"
    display_name: "Corp SSO"
    personal_token_max: 168h
`)
	c, err := Load(p)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	o := c.Auth.OIDC
	if c.Auth.Local.Enabled || !o.Enabled || o.Issuer != "https://sso.example.com" || o.ClientID != "packhouse" || o.ClientSecret != "from-env" ||
		o.UsernameClaim != "email" || o.GroupsClaim != "roles" || o.DisplayName != "Corp SSO" || o.PersonalTokenMax != 7*24*time.Hour ||
		o.GroupMaxAge != 30*24*time.Hour || !reflect.DeepEqual(o.Scopes, []string{"openid", "profile", "groups"}) {
		t.Errorf("oidc = %+v local = %+v", o, c.Auth.Local)
	}
	if c.Auth.EmergencyAdmin != "rescue" || !reflect.DeepEqual(c.Auth.EmergencyNetworks, []string{"192.168.10.0/24"}) {
		t.Errorf("emergency = %q %v", c.Auth.EmergencyAdmin, c.Auth.EmergencyNetworks)
	}
}

func TestValidateGrafanaURL(t *testing.T) {
	t.Parallel()
	ok := validConfig()
	ok.Monitor.GrafanaURL = "https://grafana.example.com/"
	if err := ok.Validate(); err != nil {
		t.Fatalf("valid grafana url rejected: %v", err)
	}
	bad := validConfig()
	bad.Monitor.GrafanaURL = "grafana"
	if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), "monitoring.grafana_url must be an absolute URL") {
		t.Fatalf("bad grafana url accepted: %v", err)
	}
}
