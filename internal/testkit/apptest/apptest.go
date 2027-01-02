package apptest

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"example.com/packhouse/internal/app"
	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/config"
	"example.com/packhouse/internal/store/sqlstore"
	"example.com/packhouse/internal/testkit"
)

const (
	AdminUser     = "admin"
	AdminPassword = "initial-admin-password"
	AdminNewPass  = "changed-admin-password"
)

type Options struct {
	Clock         clock.Clock
	Upstream      string
	Transport     http.RoundTripper
	Configure     func(*config.Config)
	SkipBootstrap bool
	Share         *Env
	NodeID        string
	QueryTrace    sqlstore.QueryTrace
}

type Env struct {
	App    *app.App
	Server *httptest.Server
	URL    string
	S3     testkit.S3Env
	Config config.Config
	Clock  clock.Clock
}

func Portal() fs.FS {
	return fstest.MapFS{
		"index.html":    {Data: []byte("<!doctype html><title>portal</title>")},
		"assets/app.js": {Data: []byte("console.log(1)")},
	}
}

func New(t testing.TB, o Options) *Env {
	t.Helper()
	if o.Clock == nil && o.Share != nil {
		o.Clock = o.Share.Clock
	}
	if o.Clock == nil {
		o.Clock = clock.Real{}
	}
	var dsn string
	var s3env testkit.S3Env
	if o.Share != nil {
		dsn, s3env = o.Share.Config.Database.DSN, o.Share.S3
	} else {
		dsn, s3env = testkit.Database(t), testkit.S3(t)
	}
	cfg := config.Config{
		HTTP:     config.HTTP{Listen: "127.0.0.1:0", ShutdownTimeout: 5 * time.Second},
		Database: config.Database{Driver: string(testkit.Driver()), DSN: dsn, MaxOpenConns: 8, QueryTimeout: 10 * time.Second},
		S3:       config.S3{Endpoint: s3env.Endpoint, Region: "us-east-1", AccessKey: s3env.AccessKey, SecretKey: s3env.SecretKey, BucketPrefix: s3env.Prefix, AutoCreateBuckets: true},
		Auth:     config.Auth{AdminGroup: "pkg-admins", SessionIdle: 8 * time.Hour, SessionMaxAge: 7 * 24 * time.Hour, PasswordMinLength: 12, LockoutThreshold: 5, LockoutDuration: 15 * time.Minute, Local: config.Local{Enabled: true}},
		Webhook:  config.Webhook{Interval: time.Second, Timeout: 5 * time.Second, MaxAttempts: 3, BackoffBase: time.Minute, BackoffMax: time.Hour, Retention: 24 * time.Hour},
		Log:      config.Log{Level: "error", Format: "text"},
	}
	if o.Configure != nil {
		o.Configure(&cfg)
	}
	srv := httptest.NewUnstartedServer(nil)
	cfg.HTTP.BaseURL = "http://" + srv.Listener.Addr().String()
	a, err := app.New(app.Options{Config: cfg, Logger: testkit.Logger(t), Clock: o.Clock, Transport: o.Transport, Portal: Portal(), NodeID: o.NodeID, QueryTrace: o.QueryTrace})
	if err != nil {
		t.Fatalf("build app: %v", err)
	}
	t.Cleanup(func() { _ = a.Close() })
	ctx := context.Background()
	if o.Share == nil {
		if err := a.Migrate(ctx); err != nil {
			t.Fatalf("migrate: %v", err)
		}
	}
	if !o.SkipBootstrap && o.Share == nil {
		upstream := o.Upstream
		if upstream == "" {
			upstream = testkit.NewUpstream(t).URL
		}
		if err := a.Bootstrap(ctx, app.BootstrapOptions{AdminUsername: AdminUser, AdminPassword: AdminPassword, CreateBuckets: true, SampleRepos: true, Params: map[string]string{"maven.upstream": upstream, "go.upstream": upstream, "go.sumdb_url": upstream + "sumdb/", "npm.upstream": upstream}}); err != nil {
			t.Fatalf("bootstrap: %v", err)
		}
	}
	srv.Config.Handler = a.Handler
	srv.Start()
	t.Cleanup(srv.Close)
	return &Env{App: a, Server: srv, URL: srv.URL, S3: s3env, Config: cfg, Clock: o.Clock}
}

type Client struct {
	t      testing.TB
	Base   string
	HTTP   *http.Client
	Token  string
	Portal bool
}

func (e *Env) Client(t testing.TB) *Client {
	jar, _ := cookiejar.New(nil)
	return &Client{t: t, Base: e.URL, HTTP: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, Portal: true}
}

func (e *Env) Admin(t testing.TB) *Client {
	t.Helper()
	c := e.Client(t)
	if status := c.JSON(http.MethodPost, "/api/v1/session", map[string]string{"username": AdminUser, "password": AdminPassword}, nil); status != http.StatusOK {
		t.Fatalf("admin login: status %d", status)
	}
	if status := c.JSON(http.MethodPut, "/api/v1/session/password", map[string]string{"current_password": AdminPassword, "new_password": AdminNewPass}, nil); status != http.StatusNoContent {
		t.Fatalf("change admin password: status %d", status)
	}
	return c
}

func (e *Env) TokenClient(t testing.TB, secret string) *Client {
	c := e.Client(t)
	c.Token = secret
	c.Portal = false
	return c
}

func (c *Client) CreateToken(name string, scopes []string, repos []string) string {
	c.t.Helper()
	var out struct {
		Secret string `json:"secret"`
	}
	body := map[string]any{"name": name, "scopes": scopes, "repositories": repos}
	if status := c.JSON(http.MethodPost, "/api/v1/tokens", body, &out); status != http.StatusCreated {
		c.t.Fatalf("create token: status %d", status)
	}
	return out.Secret
}

func (c *Client) Request(method, path string, body io.Reader, header http.Header) *http.Response {
	c.t.Helper()
	req, err := http.NewRequest(method, c.Base+path, body)
	if err != nil {
		c.t.Fatalf("build request: %v", err)
	}
	for k, v := range header {
		req.Header[k] = v
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	if c.Portal && req.Header.Get("X-Pkg-Client") == "" {
		req.Header.Set("X-Pkg-Client", "test")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, path, err)
	}
	return resp
}

func (c *Client) Do(method, path string, body []byte, header http.Header) (int, []byte, http.Header) {
	c.t.Helper()
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	resp := c.Request(method, path, r, header)
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		c.t.Fatalf("read body: %v", err)
	}
	return resp.StatusCode, data, resp.Header
}

func (c *Client) Get(path string) (int, []byte) {
	c.t.Helper()
	status, body, _ := c.Do(http.MethodGet, path, nil, nil)
	return status, body
}

func (c *Client) Put(path string, content []byte) int {
	c.t.Helper()
	status, _, _ := c.Do(http.MethodPut, path, content, nil)
	return status
}

func (c *Client) JSON(method, path string, in, out any) int {
	c.t.Helper()
	var body []byte
	header := http.Header{}
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			c.t.Fatalf("marshal: %v", err)
		}
		body = b
		header.Set("Content-Type", "application/json")
	}
	status, data, _ := c.Do(method, path, body, header)
	if out != nil && len(data) > 0 && status < 300 {
		if err := json.Unmarshal(data, out); err != nil {
			c.t.Fatalf("decode %s %s: %v: %s", method, path, err, data)
		}
	}
	if out != nil && status >= 300 {
		if e, ok := out.(*ErrorBody); ok {
			_ = json.Unmarshal(data, e)
		}
	}
	return status
}

type ErrorBody struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Reason  string         `json:"reason"`
	Details map[string]any `json:"details"`
}

func Contains(t testing.TB, body []byte, want string) {
	t.Helper()
	if !strings.Contains(string(body), want) {
		t.Fatalf("body does not contain %q:\n%s", want, body)
	}
}

func WithOIDC(p *testkit.OIDCProvider) func(*config.Config) {
	return func(c *config.Config) {
		c.Auth.OIDC = config.OIDC{
			Enabled: true, Issuer: p.URL, ClientID: p.ClientID, ClientSecret: p.ClientSecret,
			Scopes: []string{"openid", "profile", "email"}, UsernameClaim: "preferred_username", GroupsClaim: "groups",
			DisplayName: "Test SSO", Timeout: 5 * time.Second, PersonalTokenMax: 30 * 24 * time.Hour, GroupMaxAge: 7 * 24 * time.Hour,
		}
	}
}

type Redirect struct {
	Status   int
	Location string
	Cookies  []*http.Cookie
}

func redirectOf(resp *http.Response) Redirect {
	return Redirect{Status: resp.StatusCode, Location: resp.Header.Get("Location"), Cookies: resp.Cookies()}
}

func (c *Client) StartSSO(redirect string) Redirect {
	c.t.Helper()
	resp := c.Request(http.MethodGet, "/api/v1/auth/oidc/login?redirect="+url.QueryEscape(redirect), nil, nil)
	defer func() { _ = resp.Body.Close() }()
	return redirectOf(resp)
}

func (c *Client) Callback(callbackURL string) Redirect {
	c.t.Helper()
	resp, err := c.HTTP.Get(callbackURL)
	if err != nil {
		c.t.Fatalf("callback: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	return redirectOf(resp)
}

func (c *Client) SSO(p *testkit.OIDCProvider, redirect string) string {
	c.t.Helper()
	start := c.StartSSO(redirect)
	if start.Status != http.StatusFound {
		c.t.Fatalf("start sso: status %d", start.Status)
	}
	if !strings.HasPrefix(start.Location, p.URL) {
		return start.Location
	}
	done := c.Callback(p.Authorize(c.t, start.Location))
	if done.Status != http.StatusFound {
		c.t.Fatalf("sso callback: status %d", done.Status)
	}
	return done.Location
}

func (e *Env) SSOClient(t testing.TB, p *testkit.OIDCProvider, claims map[string]any) *Client {
	t.Helper()
	p.SetUser(claims)
	c := e.Client(t)
	if got := c.SSO(p, "/"); got != "/" {
		t.Fatalf("sso login ended at %s", got)
	}
	return c
}
