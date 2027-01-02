package config

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/spf13/viper"
)

type HTTP struct {
	Listen          string        `mapstructure:"listen"`
	BaseURL         string        `mapstructure:"base_url"`
	ShutdownTimeout time.Duration `mapstructure:"shutdown_timeout"`
	DrainDelay      time.Duration `mapstructure:"drain_delay"`
	TrustedProxies  []string      `mapstructure:"trusted_proxies"`
}

type Database struct {
	Driver       string        `mapstructure:"driver"`
	DSN          string        `mapstructure:"dsn"`
	MaxOpenConns int           `mapstructure:"max_open_conns"`
	QueryTimeout time.Duration `mapstructure:"query_timeout"`
}

type S3 struct {
	Endpoint          string        `mapstructure:"endpoint"`
	Region            string        `mapstructure:"region"`
	AccessKey         string        `mapstructure:"access_key"`
	SecretKey         string        `mapstructure:"secret_key"`
	BucketPrefix      string        `mapstructure:"bucket_prefix"`
	AutoCreateBuckets bool          `mapstructure:"auto_create_buckets"`
	ConnectTimeout    time.Duration `mapstructure:"connect_timeout"`
	ResponseTimeout   time.Duration `mapstructure:"response_timeout"`
	MaxAttempts       int           `mapstructure:"max_attempts"`
}

type Auth struct {
	AdminGroup        string        `mapstructure:"admin_group"`
	SessionIdle       time.Duration `mapstructure:"session_idle"`
	SessionMaxAge     time.Duration `mapstructure:"session_max_age"`
	PasswordMinLength int           `mapstructure:"password_min_length"`
	LockoutThreshold  int           `mapstructure:"lockout_threshold"`
	LockoutDuration   time.Duration `mapstructure:"lockout_duration"`
	SecureCookies     bool          `mapstructure:"secure_cookies"`
	EmergencyAdmin    string        `mapstructure:"emergency_admin"`
	EmergencyNetworks []string      `mapstructure:"emergency_networks"`
	Local             Local         `mapstructure:"local"`
	OIDC              OIDC          `mapstructure:"oidc"`
}

type Local struct {
	Enabled bool `mapstructure:"enabled"`
}

type OIDC struct {
	Enabled          bool          `mapstructure:"enabled"`
	Issuer           string        `mapstructure:"issuer"`
	ClientID         string        `mapstructure:"client_id"`
	ClientSecret     string        `mapstructure:"client_secret"`
	RedirectURL      string        `mapstructure:"redirect_url"`
	Scopes           []string      `mapstructure:"scopes"`
	UsernameClaim    string        `mapstructure:"username_claim"`
	GroupsClaim      string        `mapstructure:"groups_claim"`
	DisplayName      string        `mapstructure:"display_name"`
	Timeout          time.Duration `mapstructure:"timeout"`
	PersonalTokenMax time.Duration `mapstructure:"personal_token_max"`
	GroupMaxAge      time.Duration `mapstructure:"group_max_age"`
}

const OIDCCallbackPath = "/api/v1/auth/oidc/callback"

func (o OIDC) CallbackURL(baseURL string) string {
	if o.RedirectURL != "" {
		return o.RedirectURL
	}
	return strings.TrimSuffix(baseURL, "/") + OIDCCallbackPath
}

type Webhook struct {
	Interval    time.Duration `mapstructure:"interval"`
	Timeout     time.Duration `mapstructure:"timeout"`
	MaxAttempts int           `mapstructure:"max_attempts"`
	BackoffBase time.Duration `mapstructure:"backoff_base"`
	BackoffMax  time.Duration `mapstructure:"backoff_max"`
	Retention   time.Duration `mapstructure:"retention"`
}

type Migration struct {
	Interval time.Duration `mapstructure:"interval"`
	Lease    time.Duration `mapstructure:"lease"`
	Timeout  time.Duration `mapstructure:"timeout"`
}

type Jobs struct {
	Enabled    bool          `mapstructure:"enabled"`
	Interval   time.Duration `mapstructure:"interval"`
	Lease      time.Duration `mapstructure:"lease"`
	BatchSize  int           `mapstructure:"batch_size"`
	BatchPause time.Duration `mapstructure:"batch_pause"`
	DailyAt    string        `mapstructure:"daily_at"`
	TimeZone   string        `mapstructure:"time_zone"`
	WeeklyDay  string        `mapstructure:"weekly_day"`
	StatsEvery time.Duration `mapstructure:"stats_interval"`
}

func (j Jobs) Location() (*time.Location, error) {
	if j.TimeZone == "" {
		return time.UTC, nil
	}
	return time.LoadLocation(j.TimeZone)
}

func (j Jobs) DailyOffset() (time.Duration, error) {
	if j.DailyAt == "" {
		return 3 * time.Hour, nil
	}
	h, m, ok := strings.Cut(j.DailyAt, ":")
	hours, herr := strconv.Atoi(h)
	minutes, merr := strconv.Atoi(m)
	if !ok || herr != nil || merr != nil || hours < 0 || hours > 23 || minutes < 0 || minutes > 59 || len(m) != 2 {
		return 0, fmt.Errorf("jobs.daily_at must be HH:MM, got %q", j.DailyAt)
	}
	return time.Duration(hours)*time.Hour + time.Duration(minutes)*time.Minute, nil
}

func (j Jobs) Weekday() (time.Weekday, error) {
	if j.WeeklyDay == "" {
		return time.Sunday, nil
	}
	for d := time.Sunday; d <= time.Saturday; d++ {
		if strings.EqualFold(d.String(), j.WeeklyDay) {
			return d, nil
		}
	}
	return 0, fmt.Errorf("jobs.weekly_day must be a weekday name such as sunday, got %q", j.WeeklyDay)
}

type Recycle struct {
	Interval      time.Duration `mapstructure:"interval"`
	Retention     time.Duration `mapstructure:"retention"`
	PendingMaxAge time.Duration `mapstructure:"pending_max_age"`
}

type Cleanup struct {
	Enabled                   bool `mapstructure:"enabled"`
	ProxyDefaultNotDownloaded int  `mapstructure:"proxy_default_not_downloaded_days"`
}

type Audit struct {
	Retention       time.Duration `mapstructure:"retention"`
	PartitionsAhead int           `mapstructure:"partitions_ahead"`
}

type MetadataExport struct {
	Enabled   bool          `mapstructure:"enabled"`
	Retention time.Duration `mapstructure:"retention"`
}

type OrphanScan struct {
	Enabled     bool          `mapstructure:"enabled"`
	MinAge      time.Duration `mapstructure:"min_age"`
	ReportLimit int           `mapstructure:"report_limit"`
}

type Scrub struct {
	Enabled    bool `mapstructure:"enabled"`
	SampleSize int  `mapstructure:"sample_size"`
}

type RateLimit struct {
	Enabled               bool     `mapstructure:"enabled"`
	Replicas              int      `mapstructure:"replicas"`
	LoginPerMinute        int      `mapstructure:"login_per_minute"`
	AuthFailuresPerMinute int      `mapstructure:"auth_failures_per_minute"`
	TokenAPIPerMinute     int      `mapstructure:"token_api_per_minute"`
	ExemptNetworks        []string `mapstructure:"exempt_networks"`
}

type Downloads struct {
	Dir string `mapstructure:"dir"`
}

type Monitoring struct {
	GrafanaURL string `mapstructure:"grafana_url"`
}

type Log struct {
	Level  string `mapstructure:"level"`
	Format string `mapstructure:"format"`
}

type Config struct {
	HTTP      HTTP           `mapstructure:"http"`
	Database  Database       `mapstructure:"database"`
	S3        S3             `mapstructure:"s3"`
	Auth      Auth           `mapstructure:"auth"`
	Webhook   Webhook        `mapstructure:"webhook"`
	Migration Migration      `mapstructure:"migration"`
	Jobs      Jobs           `mapstructure:"jobs"`
	Recycle   Recycle        `mapstructure:"recycle"`
	Cleanup   Cleanup        `mapstructure:"cleanup"`
	Audit     Audit          `mapstructure:"audit"`
	Export    MetadataExport `mapstructure:"metadata_export"`
	Orphans   OrphanScan     `mapstructure:"orphan_scan"`
	Scrub     Scrub          `mapstructure:"scrub"`
	RateLimit RateLimit      `mapstructure:"rate_limit"`
	Downloads Downloads      `mapstructure:"downloads"`
	Monitor   Monitoring     `mapstructure:"monitoring"`
	Log       Log            `mapstructure:"log"`
}

type Field struct {
	Key         string
	Default     any
	Secret      bool
	Description string
}

func (f Field) EnvName() string {
	return "PKG_" + strings.ToUpper(strings.ReplaceAll(f.Key, ".", "_"))
}

var Fields = []Field{
	{Key: "http.listen", Default: ":8080", Description: "Address the HTTP server listens on."},
	{Key: "http.base_url", Default: "http://localhost:8080", Description: "Public base URL used to build download links in metadata."},
	{Key: "http.shutdown_timeout", Default: 30 * time.Second, Description: "Time allowed for in-flight requests to finish after the drain delay. Keep the systemd TimeoutStopSec above http.drain_delay plus this value."},
	{Key: "http.drain_delay", Default: 10 * time.Second, Description: "After SIGTERM, /readyz fails and the server keeps serving for this long so the load balancer stops sending new requests; set it to at least the health check interval times the failure threshold."},
	{Key: "http.trusted_proxies", Default: []string{}, Description: "Addresses or CIDR ranges (comma-separated in the environment variable) of the load balancers and reverse proxies in front of the service. Only requests from these peers may set the client address with X-Forwarded-For; the rightmost untrusted entry is used as the client address for rate limiting, audit entries, the emergency administrator check and access logs. Empty trusts no proxy and uses the peer address."},
	{Key: "database.driver", Default: "postgres", Description: "Database driver: postgres or mysql."},
	{Key: "database.dsn", Default: "", Secret: true, Description: "Database connection string. postgres: postgres://user:pass@host:5432/db?sslmode=disable; mysql: user:pass@tcp(host:3306)/db. For mysql, parseTime, UTC, READ-COMMITTED isolation and the utf8mb4_0900_bin collation are always applied."},
	{Key: "database.max_open_conns", Default: 20, Description: "Maximum open database connections per replica."},
	{Key: "database.query_timeout", Default: 5 * time.Second, Description: "Statement timeout for request-path queries."},
	{Key: "s3.endpoint", Default: "", Description: "S3 endpoint URL. Path-style addressing is always used."},
	{Key: "s3.region", Default: "us-east-1", Description: "S3 region name sent in signatures."},
	{Key: "s3.access_key", Default: "", Secret: true, Description: "S3 access key."},
	{Key: "s3.secret_key", Default: "", Secret: true, Description: "S3 secret key."},
	{Key: "s3.bucket_prefix", Default: "pkg-", Description: "Prefix for every bucket name."},
	{Key: "s3.auto_create_buckets", Default: false, Description: "Create missing buckets on repository creation."},
	{Key: "s3.connect_timeout", Default: 5 * time.Second, Description: "Timeout for opening a connection to S3."},
	{Key: "s3.response_timeout", Default: 20 * time.Second, Description: "Time S3 may take to start answering a request after it was sent, per attempt. Bounds how long downloads and uploads wait when S3 stops responding."},
	{Key: "s3.max_attempts", Default: 3, Description: "Attempts per S3 request, including the first, for errors that can be retried."},
	{Key: "auth.admin_group", Default: "pkg-admins", Description: "Group whose members are platform administrators."},
	{Key: "auth.session_idle", Default: 8 * time.Hour, Description: "Portal session idle timeout."},
	{Key: "auth.session_max_age", Default: 7 * 24 * time.Hour, Description: "Absolute lifetime of a portal session. A session ends this long after login even while it stays active, and the user logs in again."},
	{Key: "auth.password_min_length", Default: 12, Description: "Minimum length of local account passwords."},
	{Key: "auth.lockout_threshold", Default: 5, Description: "Consecutive failed logins before an account is locked."},
	{Key: "auth.lockout_duration", Default: 15 * time.Minute, Description: "How long a locked account stays locked."},
	{Key: "auth.secure_cookies", Default: true, Description: "Mark session cookies Secure. Disable only for plain-HTTP local development."},
	{Key: "auth.emergency_admin", Default: "", Description: "Local emergency administrator account. It can log in with its password even when password login is switched off, but only from auth.emergency_networks. Empty disables the exemption."},
	{Key: "auth.emergency_networks", Default: []string{}, Description: "CIDR ranges (comma-separated in the environment variable) the emergency administrator may log in from. Required when auth.emergency_admin is set."},
	{Key: "auth.local.enabled", Default: true, Description: "Initial state of password login for local accounts. Administrators can switch login methods in the portal; their choice is stored in the database and takes precedence."},
	{Key: "auth.oidc.enabled", Default: false, Description: "Enable OpenID Connect single sign-on. When false, single sign-on cannot be switched on in the portal. When true it is switched on until an administrator switches it off."},
	{Key: "auth.oidc.issuer", Default: "", Description: "OpenID Connect issuer URL; the discovery document is read from <issuer>/.well-known/openid-configuration. Required when auth.oidc.enabled is true."},
	{Key: "auth.oidc.client_id", Default: "", Description: "Client ID registered with the identity provider. Required when auth.oidc.enabled is true."},
	{Key: "auth.oidc.client_secret", Default: "", Secret: true, Description: "Client secret registered with the identity provider. May be empty for public clients; PKCE is always used."},
	{Key: "auth.oidc.redirect_url", Default: "", Description: "Callback URL registered with the identity provider. Empty means http.base_url followed by " + OIDCCallbackPath + "."},
	{Key: "auth.oidc.scopes", Default: []string{"openid", "profile", "email"}, Description: "Scopes requested at login (comma-separated in the environment variable). Must include openid; add groups if the provider only returns the groups claim for that scope."},
	{Key: "auth.oidc.username_claim", Default: "preferred_username", Description: "ID token claim used as the platform username of single sign-on users."},
	{Key: "auth.oidc.groups_claim", Default: "groups", Description: "ID token claim with the user's groups. The groups replace the user's groups at every login and may include auth.admin_group."},
	{Key: "auth.oidc.display_name", Default: "SSO", Description: "Name of the identity provider shown on the login button."},
	{Key: "auth.oidc.timeout", Default: 10 * time.Second, Description: "Timeout of each request to the identity provider (discovery, keys and code exchange)."},
	{Key: "auth.oidc.personal_token_max", Default: 30 * 24 * time.Hour, Description: "Longest lifetime of personal tokens owned by single sign-on users. The platform cannot ask the identity provider whether a user still exists, so the limit is lower than for local accounts."},
	{Key: "auth.oidc.group_max_age", Default: 30 * 24 * time.Hour, Description: "How long the groups recorded at a single sign-on user's last login are trusted. After that the user's portal sessions end and personal tokens stop working until the user logs in again."},
	{Key: "webhook.interval", Default: 5 * time.Second, Description: "How often each replica looks for webhook deliveries that are due."},
	{Key: "webhook.timeout", Default: 10 * time.Second, Description: "Timeout of one webhook HTTP request, including reading the response headers."},
	{Key: "webhook.max_attempts", Default: 8, Description: "Delivery attempts per event and subscription before the delivery is marked failed."},
	{Key: "webhook.backoff_base", Default: 30 * time.Second, Description: "Wait before the second attempt; doubles after every failed attempt."},
	{Key: "webhook.backoff_max", Default: time.Hour, Description: "Upper bound of the wait between two attempts."},
	{Key: "webhook.retention", Default: 30 * 24 * time.Hour, Description: "How long finished webhook deliveries are kept for the delivery history."},
	{Key: "migration.interval", Default: 5 * time.Second, Description: "How often each replica looks for a Nexus migration job to run."},
	{Key: "migration.lease", Default: 2 * time.Minute, Description: "Lease of the replica running a migration job; renewed while it works, another replica resumes the job after the lease expires."},
	{Key: "migration.timeout", Default: time.Minute, Description: "Timeout for connecting to Nexus and for receiving the response headers of a Nexus request during migration."},
	{Key: "jobs.enabled", Default: true, Description: "Run background jobs (recycle, cleanup, exports, scans) on this replica. Every job runs on one replica at a time, coordinated by a lease row in the database, so all replicas can keep this on."},
	{Key: "jobs.interval", Default: 30 * time.Second, Description: "How often each replica checks whether a background job is due."},
	{Key: "jobs.lease", Default: 2 * time.Minute, Description: "Lease of the replica running a background job; renewed while it works. When a replica dies, another one resumes the job after the lease expires."},
	{Key: "jobs.batch_size", Default: 1000, Description: "Rows or objects a background job handles per batch and per database transaction."},
	{Key: "jobs.batch_pause", Default: time.Duration(0), Description: "Pause between two batches of a background job, to limit the load on the database and storage."},
	{Key: "jobs.daily_at", Default: "03:00", Description: "Time of day (HH:MM in jobs.time_zone) at which daily and weekly jobs start: cleanup policies, audit partitions, metadata export, orphan scan and data scrub."},
	{Key: "jobs.time_zone", Default: "Local", Description: "Time zone of jobs.daily_at, such as Asia/Shanghai or UTC. Local uses the time zone of the server."},
	{Key: "jobs.weekly_day", Default: "sunday", Description: "Day of the week on which the weekly orphan scan and data scrub run."},
	{Key: "jobs.stats_interval", Default: 15 * time.Minute, Description: "How often the package, file and byte counts of hosted repositories are recomputed for the portal and the pkg_repository_contents metric."},
	{Key: "recycle.interval", Default: time.Hour, Description: "How often the recycle job deletes expired files from the recycle bin and the pending-upload job cleans up abandoned uploads."},
	{Key: "recycle.retention", Default: 7 * 24 * time.Hour, Description: "How long deleted files stay in the recycle bin and can be restored before their objects and index rows are deleted."},
	{Key: "recycle.pending_max_age", Default: 24 * time.Hour, Description: "Age after which an upload that never completed is considered abandoned and its record and object are deleted."},
	{Key: "cleanup.enabled", Default: true, Description: "Run the daily cleanup policy job. When false no policy deletes anything, including the default proxy policy."},
	{Key: "cleanup.proxy_default_not_downloaded_days", Default: 180, Description: "Proxy repositories without a cleanup policy of their own delete cached files not downloaded for this many days. 0 switches the default policy off."},
	{Key: "audit.retention", Default: 365 * 24 * time.Hour, Description: "How long audit log entries are kept. Whole monthly partitions are dropped once every entry in them is older than this."},
	{Key: "audit.partitions_ahead", Default: 2, Description: "Monthly audit log partitions created ahead of the current month."},
	{Key: "metadata_export.enabled", Default: true, Description: "Export the platform metadata that cannot be rebuilt from stored files (dist-tags, version states, accounts, token hashes, grants, namespaces, repository configuration and settings) to the pkg-meta bucket every day."},
	{Key: "metadata_export.retention", Default: 30 * 24 * time.Hour, Description: "How long daily metadata exports are kept. The newest export is always kept."},
	{Key: "orphan_scan.enabled", Default: true, Description: "Compare storage with the index every week and write a report of objects that no index row refers to to the pkg-meta bucket."},
	{Key: "orphan_scan.min_age", Default: 24 * time.Hour, Description: "Objects younger than this are never reported as orphans, so uploads in progress are not mistaken for them."},
	{Key: "orphan_scan.report_limit", Default: 10000, Description: "Orphaned objects listed in one report; the totals count all of them."},
	{Key: "scrub.enabled", Default: true, Description: "Re-hash a sample of hosted files every week and report files whose SHA-256 no longer matches the index."},
	{Key: "scrub.sample_size", Default: 1000, Description: "Files checked per weekly data scrub run. Each run continues where the previous one stopped, so over time every file is checked."},
	{Key: "rate_limit.enabled", Default: true, Description: "Limit logins, failed authentications and token management requests per client address. Limits are kept in memory on each replica."},
	{Key: "rate_limit.replicas", Default: 1, Description: "Number of replicas behind the load balancer. The per-minute limits below are for the whole service; each replica enforces its share, the limit divided by this number and rounded up."},
	{Key: "rate_limit.login_per_minute", Default: 20, Description: "Password and single sign-on login attempts allowed per client address and minute, with bursts up to the same number. 0 switches this limit off."},
	{Key: "rate_limit.auth_failures_per_minute", Default: 30, Description: "Failed authentications (wrong password, unknown, expired or revoked token) allowed per client address and minute on the portal, the management API and the client protocol endpoints. Once exceeded, requests from that address that carry credentials get 429 until the budget refills, except tokens verified within the last 30 seconds. 0 switches this limit off."},
	{Key: "rate_limit.token_api_per_minute", Default: 60, Description: "Token management requests (list, create, revoke) allowed per client address and minute. 0 switches this limit off."},
	{Key: "rate_limit.exempt_networks", Default: []string{}, Description: "Addresses or CIDR ranges (comma-separated in the environment variable) never rate limited, such as the NAT address shared by many build agents."},
	{Key: "downloads.dir", Default: "", Description: "Directory with more builds of the packhouse binary for go-publish users, named packhouse-<os>-<arch> (packhouse-windows-<arch>.exe on Windows), such as the darwin and linux files of a release. They are served under /downloads/ next to the build of the running server, which is always available. Empty serves only the running build."},
	{Key: "monitoring.grafana_url", Default: "", Description: "Base URL of the Grafana instance with the Packhouse dashboards. When set, the admin overview page links to them. Empty hides the links."},
	{Key: "log.level", Default: "info", Description: "Log level: debug, info, warn or error."},
	{Key: "log.format", Default: "json", Description: "Log format: json or text."},
}

func Load(path string) (Config, error) {
	v := viper.New()
	for _, f := range Fields {
		v.SetDefault(f.Key, f.Default)
		if err := v.BindEnv(f.Key, f.EnvName()); err != nil {
			return Config{}, fmt.Errorf("bind env %s: %w", f.EnvName(), err)
		}
	}
	if path != "" {
		v.SetConfigFile(path)
		if err := v.ReadInConfig(); err != nil {
			return Config{}, fmt.Errorf("read config %s: %w", path, err)
		}
	}
	var c Config
	if err := v.Unmarshal(&c); err != nil {
		return Config{}, fmt.Errorf("decode config: %w", err)
	}
	if err := c.Validate(); err != nil {
		return Config{}, err
	}
	return c, nil
}

func (a Auth) validate(baseURL string) []error {
	var errs []error
	if !a.Local.Enabled && !a.OIDC.Enabled {
		errs = append(errs, errors.New("at least one of auth.local.enabled and auth.oidc.enabled must be true"))
	}
	if a.SessionIdle <= 0 || a.SessionMaxAge <= 0 {
		errs = append(errs, errors.New("auth.session_idle and auth.session_max_age must be positive"))
	}
	if a.EmergencyAdmin != "" && len(a.EmergencyNetworks) == 0 {
		errs = append(errs, errors.New("auth.emergency_networks must be set when auth.emergency_admin is set"))
	}
	for _, n := range a.EmergencyNetworks {
		if _, err := netip.ParsePrefix(strings.TrimSpace(n)); err != nil {
			errs = append(errs, fmt.Errorf("auth.emergency_networks: %q is not a CIDR range", n))
		}
	}
	if !a.OIDC.Enabled {
		return errs
	}
	o := a.OIDC
	if u, err := url.Parse(o.Issuer); err != nil || u.Scheme == "" || u.Host == "" {
		errs = append(errs, fmt.Errorf("auth.oidc.issuer must be an absolute URL, got %q", o.Issuer))
	}
	if o.ClientID == "" {
		errs = append(errs, errors.New("auth.oidc.client_id must be set"))
	}
	if u, err := url.Parse(o.CallbackURL(baseURL)); err != nil || u.Scheme == "" || u.Host == "" {
		errs = append(errs, fmt.Errorf("auth.oidc.redirect_url must be an absolute URL, got %q", o.RedirectURL))
	}
	if !slices.Contains(o.Scopes, "openid") {
		errs = append(errs, errors.New("auth.oidc.scopes must include openid"))
	}
	if o.UsernameClaim == "" || o.GroupsClaim == "" {
		errs = append(errs, errors.New("auth.oidc.username_claim and auth.oidc.groups_claim must not be empty"))
	}
	if o.Timeout <= 0 || o.PersonalTokenMax <= 0 || o.GroupMaxAge <= 0 {
		errs = append(errs, errors.New("auth.oidc.timeout, auth.oidc.personal_token_max and auth.oidc.group_max_age must be positive"))
	}
	return errs
}

func (c Config) Validate() error {
	var errs []error
	if c.HTTP.Listen == "" {
		errs = append(errs, errors.New("http.listen must not be empty"))
	}
	if c.HTTP.ShutdownTimeout < 0 || c.HTTP.DrainDelay < 0 {
		errs = append(errs, errors.New("http.shutdown_timeout and http.drain_delay must not be negative"))
	}
	if u, err := url.Parse(c.HTTP.BaseURL); err != nil || u.Scheme == "" || u.Host == "" {
		errs = append(errs, fmt.Errorf("http.base_url must be an absolute URL, got %q", c.HTTP.BaseURL))
	}
	if c.Database.Driver != "postgres" && c.Database.Driver != "mysql" {
		errs = append(errs, fmt.Errorf("database.driver must be postgres or mysql, got %q", c.Database.Driver))
	}
	if c.Database.DSN == "" {
		errs = append(errs, errors.New("database.dsn must be set"))
	}
	if c.S3.Endpoint == "" {
		errs = append(errs, errors.New("s3.endpoint must be set"))
	}
	if c.S3.BucketPrefix == "" {
		errs = append(errs, errors.New("s3.bucket_prefix must not be empty"))
	}
	if c.Auth.AdminGroup == "" {
		errs = append(errs, errors.New("auth.admin_group must not be empty"))
	}
	if c.Auth.PasswordMinLength < 8 {
		errs = append(errs, errors.New("auth.password_min_length must be at least 8"))
	}
	errs = append(errs, c.Auth.validate(c.HTTP.BaseURL)...)
	if c.Webhook.Interval <= 0 || c.Webhook.Timeout <= 0 || c.Webhook.BackoffBase <= 0 || c.Webhook.Retention <= 0 {
		errs = append(errs, errors.New("webhook.interval, webhook.timeout, webhook.backoff_base and webhook.retention must be positive"))
	}
	if c.Webhook.MaxAttempts < 1 {
		errs = append(errs, errors.New("webhook.max_attempts must be at least 1"))
	}
	if c.Webhook.BackoffMax < c.Webhook.BackoffBase {
		errs = append(errs, errors.New("webhook.backoff_max must not be shorter than webhook.backoff_base"))
	}
	if c.Migration.Interval <= 0 || c.Migration.Lease <= 0 || c.Migration.Timeout <= 0 {
		errs = append(errs, errors.New("migration.interval, migration.lease and migration.timeout must be positive"))
	}
	if g := c.Monitor.GrafanaURL; g != "" {
		if u, err := url.Parse(g); err != nil || u.Scheme == "" || u.Host == "" {
			errs = append(errs, fmt.Errorf("monitoring.grafana_url must be an absolute URL, got %q", g))
		}
	}
	errs = append(errs, c.validateJobs()...)
	errs = append(errs, c.validateNetwork()...)
	switch c.Log.Level {
	case "debug", "info", "warn", "error":
	default:
		errs = append(errs, fmt.Errorf("log.level must be debug, info, warn or error, got %q", c.Log.Level))
	}
	switch c.Log.Format {
	case "json", "text":
	default:
		errs = append(errs, fmt.Errorf("log.format must be json or text, got %q", c.Log.Format))
	}
	return errors.Join(errs...)
}

func (c Config) validateJobs() []error {
	var errs []error
	if c.Jobs.Interval <= 0 || c.Jobs.Lease <= 0 || c.Jobs.BatchPause < 0 {
		errs = append(errs, errors.New("jobs.interval and jobs.lease must be positive and jobs.batch_pause must not be negative"))
	}
	if c.Jobs.BatchSize < 1 || c.Jobs.BatchSize > 10000 {
		errs = append(errs, errors.New("jobs.batch_size must be between 1 and 10000"))
	}
	if _, err := c.Jobs.DailyOffset(); err != nil {
		errs = append(errs, err)
	}
	if _, err := c.Jobs.Location(); err != nil {
		errs = append(errs, fmt.Errorf("jobs.time_zone: %w", err))
	}
	if _, err := c.Jobs.Weekday(); err != nil {
		errs = append(errs, err)
	}
	if c.Recycle.Interval <= 0 || c.Recycle.Retention <= 0 || c.Recycle.PendingMaxAge <= 0 {
		errs = append(errs, errors.New("recycle.interval, recycle.retention and recycle.pending_max_age must be positive"))
	}
	if c.Cleanup.ProxyDefaultNotDownloaded < 0 {
		errs = append(errs, errors.New("cleanup.proxy_default_not_downloaded_days must not be negative"))
	}
	if c.Audit.Retention < 31*24*time.Hour || c.Audit.PartitionsAhead < 1 || c.Audit.PartitionsAhead > 24 {
		errs = append(errs, errors.New("audit.retention must be at least 31 days and audit.partitions_ahead between 1 and 24"))
	}
	if c.Export.Retention <= 0 || c.Orphans.MinAge <= 0 || c.Orphans.ReportLimit < 1 || c.Scrub.SampleSize < 1 {
		errs = append(errs, errors.New("metadata_export.retention, orphan_scan.min_age, orphan_scan.report_limit and scrub.sample_size must be positive"))
	}
	return errs
}

func (c Config) validateNetwork() []error {
	var errs []error
	for _, n := range c.HTTP.TrustedProxies {
		if err := checkAddressOrPrefix(n); err != nil {
			errs = append(errs, fmt.Errorf("http.trusted_proxies: %w", err))
		}
	}
	for _, n := range c.RateLimit.ExemptNetworks {
		if err := checkAddressOrPrefix(n); err != nil {
			errs = append(errs, fmt.Errorf("rate_limit.exempt_networks: %w", err))
		}
	}
	r := c.RateLimit
	if r.Replicas < 1 {
		errs = append(errs, errors.New("rate_limit.replicas must be at least 1"))
	}
	if r.LoginPerMinute < 0 || r.AuthFailuresPerMinute < 0 || r.TokenAPIPerMinute < 0 {
		errs = append(errs, errors.New("rate_limit.login_per_minute, rate_limit.auth_failures_per_minute and rate_limit.token_api_per_minute must not be negative"))
	}
	return errs
}

func checkAddressOrPrefix(s string) error {
	s = strings.TrimSpace(s)
	if _, err := netip.ParsePrefix(s); err == nil {
		return nil
	}
	if _, err := netip.ParseAddr(s); err == nil {
		return nil
	}
	return fmt.Errorf("%q is neither an address nor a CIDR range", s)
}
