//go:build integration

package api_test

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/config"
	"example.com/packhouse/internal/testkit"
	"example.com/packhouse/internal/testkit/apptest"
)

type sessionView struct {
	Username             string   `json:"username"`
	Groups               []string `json:"groups"`
	Admin                bool     `json:"admin"`
	Source               string   `json:"source"`
	DisplayName          string   `json:"display_name"`
	PersonalTokenMaxDays int      `json:"personal_token_max_days"`
}

type loginMethods struct {
	Local bool `json:"local"`
	OIDC  bool `json:"oidc"`
}

type authSettings struct {
	LoginMethods   loginMethods `json:"login_methods"`
	OIDCConfigured bool         `json:"oidc_configured"`
	EmergencyAdmin string       `json:"emergency_admin"`
}

type systemInfo struct {
	LoginMethods    loginMethods `json:"login_methods"`
	OIDCDisplayName string       `json:"oidc_display_name"`
}

func newOIDCEnv(t *testing.T, configure ...func(*config.Config)) (*apptest.Env, *testkit.OIDCProvider, *clock.Fake) {
	t.Helper()
	clk := clock.NewFake(testkit.Epoch)
	p := testkit.NewOIDCProvider(t, clk)
	env := apptest.New(t, apptest.Options{Clock: clk, Configure: func(c *config.Config) {
		apptest.WithOIDC(p)(c)
		for _, fn := range configure {
			fn(c)
		}
	}})
	return env, p, clk
}

func itoa(n int64) string {
	return strconv.FormatInt(n, 10)
}

func loginErrorOf(t *testing.T, location string) string {
	t.Helper()
	u, err := url.Parse(location)
	if err != nil || u.Path != "/login" {
		t.Fatalf("expected a login page redirect, got %q", location)
	}
	return u.Query().Get("error")
}

func TestOIDCLoginFlow(t *testing.T) {
	env, p, _ := newOIDCEnv(t)
	anon := env.Client(t)
	var info systemInfo
	if status := anon.JSON(http.MethodGet, "/api/v1/system/info", nil, &info); status != http.StatusOK || info.LoginMethods != (loginMethods{Local: true, OIDC: true}) || info.OIDCDisplayName != "Test SSO" {
		t.Fatalf("system info = %d %+v", status, info)
	}

	p.SetUser(map[string]any{"preferred_username": "alice", "name": "Alice", "email": "alice@example.com", "groups": []string{"team-a"}})
	c := env.Client(t)
	start := c.StartSSO("/tokens")
	if start.Status != http.StatusFound || !strings.HasPrefix(start.Location, p.URL+"/auth?") {
		t.Fatalf("start = %d %s", start.Status, start.Location)
	}
	var flowCookie *http.Cookie
	for _, ck := range start.Cookies {
		if ck.Name == "pkg_oidc" {
			flowCookie = ck
		}
	}
	if flowCookie == nil || !flowCookie.HttpOnly || flowCookie.SameSite != http.SameSiteLaxMode || flowCookie.Path != "/api/v1/auth/oidc/" || flowCookie.MaxAge != 600 {
		t.Fatalf("flow cookie = %+v", flowCookie)
	}
	callback := p.Authorize(t, start.Location)
	if !strings.HasPrefix(callback, env.Config.HTTP.BaseURL+"/api/v1/auth/oidc/callback?") {
		t.Fatalf("callback = %s", callback)
	}
	done := c.Callback(callback)
	if done.Status != http.StatusFound || done.Location != "/tokens" {
		t.Fatalf("callback = %d %s", done.Status, done.Location)
	}
	var session *http.Cookie
	for _, ck := range done.Cookies {
		if ck.Name == "pkg_session" {
			session = ck
		}
		if ck.Name == "pkg_oidc" && ck.MaxAge >= 0 {
			t.Fatalf("flow cookie not cleared: %+v", ck)
		}
	}
	if session == nil || !session.HttpOnly || session.SameSite != http.SameSiteStrictMode || session.Path != "/" {
		t.Fatalf("session cookie = %+v", session)
	}
	var sess sessionView
	if status := c.JSON(http.MethodGet, "/api/v1/session", nil, &sess); status != http.StatusOK {
		t.Fatalf("session: %d", status)
	}
	if sess.Username != "alice" || sess.Source != "oidc" || sess.Admin || strings.Join(sess.Groups, ",") != "team-a" || sess.DisplayName != "Alice" || sess.PersonalTokenMaxDays != 30 {
		t.Fatalf("session = %+v", sess)
	}
	replay := c.Callback(callback)
	if loginErrorOf(t, replay.Location) != "oidc_failed" {
		t.Fatalf("replayed callback = %s", replay.Location)
	}

	expectError(t, c, http.MethodPost, "/api/v1/tokens", map[string]any{"name": "long", "scopes": []string{"read"}, "expires_in_days": 90}, http.StatusBadRequest, apperr.Invalid)
	var created struct {
		Token struct {
			ExpiresAt time.Time `json:"expires_at"`
		} `json:"token"`
	}
	if status := c.JSON(http.MethodPost, "/api/v1/tokens", map[string]any{"name": "ok", "scopes": []string{"read"}}, &created); status != http.StatusCreated || !created.Token.ExpiresAt.Equal(testkit.Epoch.Add(30*24*time.Hour)) {
		t.Fatalf("token = %d %+v", status, created)
	}
	expectError(t, c, http.MethodGet, "/api/v1/users", nil, http.StatusForbidden, apperr.Forbidden)

	admin := env.SSOClient(t, p, map[string]any{"preferred_username": "alice", "groups": []string{"pkg-admins", "team-a"}})
	var users struct {
		Items []struct {
			ID       int64    `json:"id"`
			Username string   `json:"username"`
			Source   string   `json:"source"`
			Groups   []string `json:"groups"`
		} `json:"items"`
	}
	if status := admin.JSON(http.MethodGet, "/api/v1/users?q=alice", nil, &users); status != http.StatusOK || len(users.Items) != 1 || users.Items[0].Source != "oidc" || strings.Join(users.Items[0].Groups, ",") != "pkg-admins,team-a" {
		t.Fatalf("users = %+v", users)
	}
	id := users.Items[0].ID
	expectError(t, admin, http.MethodPatch, "/api/v1/users/"+itoa(id), map[string]any{"groups": []string{"x"}}, http.StatusBadRequest, apperr.Invalid)
	expectError(t, admin, http.MethodPut, "/api/v1/users/"+itoa(id)+"/password", map[string]any{"password": "long-enough-password"}, http.StatusBadRequest, apperr.Invalid)

	status, body := anon.Get("/metrics")
	if status != http.StatusOK || !strings.Contains(string(body), `pkg_logins_total{method="oidc",result="success"} 2`) {
		t.Fatalf("metrics missing sso logins: %d", status)
	}
}

func TestOIDCLoginFailures(t *testing.T) {
	env, p, _ := newOIDCEnv(t)
	admin := env.Admin(t)
	createUser(t, admin, "bob", "devs")

	p.SetUser(map[string]any{"preferred_username": "bob", "groups": []string{"pkg-admins"}})
	if got := loginErrorOf(t, env.Client(t).SSO(p, "/")); got != "account_conflict" {
		t.Fatalf("collision = %s", got)
	}

	p.SetUser(map[string]any{"preferred_username": "has space"})
	if got := loginErrorOf(t, env.Client(t).SSO(p, "/")); got != "oidc_failed" {
		t.Fatalf("bad username = %s", got)
	}

	p.SetUser(map[string]any{"preferred_username": "dave"})
	dave := env.SSOClient(t, p, map[string]any{"preferred_username": "dave"})
	var me struct {
		UserID int64 `json:"user_id"`
	}
	dave.JSON(http.MethodGet, "/api/v1/session", nil, &me)
	if status := admin.JSON(http.MethodPatch, "/api/v1/users/"+itoa(me.UserID), map[string]any{"disabled": true}, nil); status != http.StatusOK {
		t.Fatalf("disable: %d", status)
	}
	if got := loginErrorOf(t, env.Client(t).SSO(p, "/")); got != "account_disabled" {
		t.Fatalf("disabled = %s", got)
	}

	p.SetUser(map[string]any{"preferred_username": "erin"})
	p.SetDeny("access_denied")
	if got := env.Client(t).SSO(p, "/tokens"); got != "/login?error=oidc_denied&next=%2Ftokens" {
		t.Fatalf("denied = %s", got)
	}
	p.SetDeny("")

	p.SetWrongKey(true)
	if got := loginErrorOf(t, env.Client(t).SSO(p, "/")); got != "oidc_failed" {
		t.Fatalf("wrong key = %s", got)
	}
	p.SetWrongKey(false)

	p.SetTokenStatus(http.StatusBadGateway)
	if got := loginErrorOf(t, env.Client(t).SSO(p, "/")); got != "oidc_unavailable" {
		t.Fatalf("token endpoint down = %s", got)
	}
	p.SetTokenStatus(0)

	c := env.Client(t)
	start := c.StartSSO("/")
	callback, err := url.Parse(p.Authorize(t, start.Location))
	if err != nil {
		t.Fatal(err)
	}
	q := callback.Query()
	q.Set("state", "forged")
	callback.RawQuery = q.Encode()
	if got := loginErrorOf(t, c.Callback(callback.String()).Location); got != "oidc_failed" {
		t.Fatalf("forged state = %s", got)
	}
	if got := loginErrorOf(t, env.Client(t).Callback(env.URL+"/api/v1/auth/oidc/callback?code=x&state=y").Location); got != "oidc_failed" {
		t.Fatalf("missing cookie = %s", got)
	}

	if got := env.Client(t).SSO(p, "//evil.example/x"); got != "/" {
		t.Fatalf("unsafe redirect followed: %s", got)
	}

	var audit struct {
		Items []struct {
			Action  string         `json:"action"`
			Result  string         `json:"result"`
			Details map[string]any `json:"details"`
		} `json:"items"`
	}
	admin.JSON(http.MethodGet, "/api/v1/audit?limit=200", nil, &audit)
	reasons := map[string]bool{}
	for _, e := range audit.Items {
		if e.Action == "login" && e.Result == "failure" && e.Details["method"] == "oidc" {
			reasons[e.Details["reason"].(string)] = true
		}
	}
	for _, want := range []string{"local_account_conflict", "invalid_username", "inactive", "provider_error", "invalid_token", "provider_unavailable", "invalid_state"} {
		if !reasons[want] {
			t.Errorf("no audit entry for %s: %v", want, reasons)
		}
	}
}

func TestLoginMethodSettings(t *testing.T) {
	env, p, _ := newOIDCEnv(t, func(c *config.Config) {
		c.Auth.EmergencyAdmin = "rescue"
		c.Auth.EmergencyNetworks = []string{"127.0.0.0/8"}
	})
	admin := env.Admin(t)
	createUser(t, admin, "rescue", "pkg-admins")
	var got authSettings
	if status := admin.JSON(http.MethodGet, "/api/v1/settings/auth", nil, &got); status != http.StatusOK || got != (authSettings{LoginMethods: loginMethods{Local: true, OIDC: true}, OIDCConfigured: true, EmergencyAdmin: "rescue"}) {
		t.Fatalf("settings = %d %+v", status, got)
	}
	user := env.SSOClient(t, p, map[string]any{"preferred_username": "user", "groups": []string{"devs"}})
	expectError(t, user, http.MethodGet, "/api/v1/settings/auth", nil, http.StatusForbidden, apperr.Forbidden)
	expectError(t, user, http.MethodPut, "/api/v1/settings/auth", map[string]bool{"local": true, "oidc": true}, http.StatusForbidden, apperr.Forbidden)
	expectError(t, admin, http.MethodPut, "/api/v1/settings/auth", map[string]bool{"local": false}, http.StatusBadRequest, apperr.Invalid)
	expectError(t, admin, http.MethodPut, "/api/v1/settings/auth", map[string]bool{"local": false, "oidc": false}, http.StatusBadRequest, apperr.Invalid)
	expectError(t, admin, http.MethodPut, "/api/v1/settings/auth", map[string]bool{"local": false, "oidc": true}, http.StatusBadRequest, apperr.Invalid)

	ssoAdmin := env.SSOClient(t, p, map[string]any{"preferred_username": "boss", "groups": []string{"pkg-admins"}})
	if status := admin.JSON(http.MethodPut, "/api/v1/settings/auth", map[string]bool{"local": false, "oidc": true}, &got); status != http.StatusOK || got.LoginMethods != (loginMethods{OIDC: true}) {
		t.Fatalf("switch local off = %d %+v", status, got)
	}
	expectError(t, admin, http.MethodGet, "/api/v1/session", nil, http.StatusUnauthorized, apperr.Unauthenticated)
	expectError(t, env.Client(t), http.MethodPost, "/api/v1/session", map[string]string{"username": apptest.AdminUser, "password": apptest.AdminNewPass}, http.StatusForbidden, apperr.Forbidden)
	var info systemInfo
	env.Client(t).JSON(http.MethodGet, "/api/v1/system/info", nil, &info)
	if info.LoginMethods != (loginMethods{OIDC: true}) {
		t.Fatalf("system info = %+v", info)
	}
	rescue := env.Client(t)
	if status := rescue.JSON(http.MethodPost, "/api/v1/session", map[string]string{"username": "rescue", "password": userPass}, nil); status != http.StatusOK {
		t.Fatalf("emergency admin login: %d", status)
	}
	if status := rescue.JSON(http.MethodPut, "/api/v1/session/password", map[string]string{"current_password": userPass, "new_password": "rescue-new-password"}, nil); status != http.StatusNoContent {
		t.Fatalf("emergency admin password change: %d", status)
	}
	if status := ssoAdmin.JSON(http.MethodPut, "/api/v1/settings/auth", map[string]bool{"local": true, "oidc": false}, &got); status != http.StatusOK || got.LoginMethods != (loginMethods{Local: true}) {
		t.Fatalf("switch sso off = %d %+v", status, got)
	}
	expectError(t, ssoAdmin, http.MethodGet, "/api/v1/session", nil, http.StatusUnauthorized, apperr.Unauthenticated)
	if got := loginErrorOf(t, env.Client(t).StartSSO("/").Location); got != "oidc_disabled" {
		t.Fatalf("start with sso off = %s", got)
	}
	if got := loginErrorOf(t, env.Client(t).Callback(env.URL+"/api/v1/auth/oidc/callback?code=x&state=y").Location); got != "oidc_disabled" {
		t.Fatalf("callback with sso off = %s", got)
	}
	if status := rescue.JSON(http.MethodGet, "/api/v1/settings/auth", nil, &got); status != http.StatusOK || got.LoginMethods != (loginMethods{Local: true}) {
		t.Fatalf("settings after = %d %+v", status, got)
	}
}

func TestOIDCNotConfigured(t *testing.T) {
	env, _ := newEnv(t)
	c := env.Client(t)
	var info systemInfo
	if status := c.JSON(http.MethodGet, "/api/v1/system/info", nil, &info); status != http.StatusOK || info.LoginMethods != (loginMethods{Local: true}) || info.OIDCDisplayName != "" {
		t.Fatalf("system info = %+v", info)
	}
	if got := loginErrorOf(t, c.StartSSO("/tokens").Location); got != "oidc_disabled" {
		t.Fatalf("start = %s", got)
	}
	admin := env.Admin(t)
	expectError(t, admin, http.MethodPut, "/api/v1/settings/auth", map[string]bool{"local": true, "oidc": true}, http.StatusBadRequest, apperr.Invalid)
	var sess sessionView
	if admin.JSON(http.MethodGet, "/api/v1/session", nil, &sess); sess.PersonalTokenMaxDays != 365 || sess.Source != "local" {
		t.Fatalf("local session = %+v", sess)
	}
}

func TestOIDCProviderUnreachable(t *testing.T) {
	clk := clock.NewFake(testkit.Epoch)
	p := testkit.NewOIDCProvider(t, clk)
	env := apptest.New(t, apptest.Options{Clock: clk, SkipBootstrap: true, Configure: func(c *config.Config) {
		apptest.WithOIDC(p)(c)
		c.Auth.OIDC.Issuer = "http://127.0.0.1:1"
	}})
	if got := loginErrorOf(t, env.Client(t).StartSSO("/").Location); got != "oidc_unavailable" {
		t.Fatalf("start = %s", got)
	}
}
