package config

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/spf13/viper"
)

type HTTP struct {
	Listen          string        `mapstructure:"listen"`
	BaseURL         string        `mapstructure:"base_url"`
	ShutdownTimeout time.Duration `mapstructure:"shutdown_timeout"`
}

type Database struct {
	Driver       string        `mapstructure:"driver"`
	DSN          string        `mapstructure:"dsn"`
	MaxOpenConns int           `mapstructure:"max_open_conns"`
	QueryTimeout time.Duration `mapstructure:"query_timeout"`
}

type S3 struct {
	Endpoint          string `mapstructure:"endpoint"`
	Region            string `mapstructure:"region"`
	AccessKey         string `mapstructure:"access_key"`
	SecretKey         string `mapstructure:"secret_key"`
	BucketPrefix      string `mapstructure:"bucket_prefix"`
	AutoCreateBuckets bool   `mapstructure:"auto_create_buckets"`
}

type Auth struct {
	AdminGroup        string        `mapstructure:"admin_group"`
	SessionIdle       time.Duration `mapstructure:"session_idle"`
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

type Log struct {
	Level  string `mapstructure:"level"`
	Format string `mapstructure:"format"`
}

type Config struct {
	HTTP      HTTP      `mapstructure:"http"`
	Database  Database  `mapstructure:"database"`
	S3        S3        `mapstructure:"s3"`
	Auth      Auth      `mapstructure:"auth"`
	Webhook   Webhook   `mapstructure:"webhook"`
	Migration Migration `mapstructure:"migration"`
	Log       Log       `mapstructure:"log"`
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
	{Key: "http.shutdown_timeout", Default: 30 * time.Second, Description: "Time allowed for in-flight requests to finish on shutdown."},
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
	{Key: "auth.admin_group", Default: "pkg-admins", Description: "Group whose members are platform administrators."},
	{Key: "auth.session_idle", Default: 8 * time.Hour, Description: "Portal session idle timeout."},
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
