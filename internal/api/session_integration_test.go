//go:build integration

package api_test

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/config"
	"example.com/packhouse/internal/downloads"
	"example.com/packhouse/internal/testkit"
	"example.com/packhouse/internal/testkit/apptest"
)

func TestSystemInfoIsPublic(t *testing.T) {
	env, _ := newEnv(t)
	var info struct {
		Version           string   `json:"version"`
		BaseURL           string   `json:"base_url"`
		Formats           []string `json:"formats"`
		PasswordMinLength int      `json:"password_min_length"`
		Downloads         []struct {
			Name string `json:"name"`
			OS   string `json:"os"`
			Size int64  `json:"size"`
		} `json:"downloads"`
	}
	c := env.Client(t)
	if status := c.JSON(http.MethodGet, "/api/v1/system/info", nil, &info); status != http.StatusOK {
		t.Fatalf("system info: %d", status)
	}
	if info.BaseURL != env.Config.HTTP.BaseURL || strings.Join(info.Formats, ",") != "maven,go,npm" || info.PasswordMinLength != 12 {
		t.Fatalf("info = %+v", info)
	}
	if len(info.Downloads) != 1 || info.Downloads[0].Name != downloads.SelfName() || info.Downloads[0].Size == 0 {
		t.Fatalf("downloads = %+v", info.Downloads)
	}
	status, _, header := c.Do(http.MethodHead, "/downloads/"+downloads.SelfName(), nil, nil)
	if status != http.StatusOK || header.Get("Content-Length") != strconv.FormatInt(info.Downloads[0].Size, 10) {
		t.Fatalf("download head = %d %v", status, header)
	}
}

func TestSystemOverviewIsForAdministrators(t *testing.T) {
	env := apptest.New(t, apptest.Options{
		Clock: clock.NewFake(testkit.Epoch), NodeID: "replica-a",
		Configure: func(c *config.Config) { c.Monitor.GrafanaURL = "https://grafana.example.com/" },
	})
	admin := env.Admin(t)
	var out struct {
		Version    string `json:"version"`
		Replica    string `json:"replica"`
		GrafanaURL string `json:"grafana_url"`
	}
	if status := admin.JSON(http.MethodGet, "/api/v1/system/overview", nil, &out); status != http.StatusOK {
		t.Fatalf("overview: %d", status)
	}
	if out.Version == "" || out.Replica != "replica-a" || out.GrafanaURL != "https://grafana.example.com" {
		t.Fatalf("overview = %+v", out)
	}
	expectError(t, env.Client(t), http.MethodGet, "/api/v1/system/overview", nil, http.StatusUnauthorized, apperr.Unauthenticated)
	dev, _ := newUser(t, env, admin, "dev1", "team-a")
	expectError(t, dev, http.MethodGet, "/api/v1/system/overview", nil, http.StatusForbidden, apperr.Forbidden)
}

func TestSessionLoginPasswordChangeAndLogout(t *testing.T) {
	env, _ := newEnv(t)
	c := env.Client(t)
	expectError(t, c, http.MethodGet, "/api/v1/session", nil, http.StatusUnauthorized, apperr.Unauthenticated)
	status, body, _ := c.Do(http.MethodPost, "/api/v1/session", []byte("{"), http.Header{"Content-Type": {"application/json"}})
	if status != http.StatusBadRequest {
		t.Fatalf("broken json: %d %s", status, body)
	}
	loginBody := []byte(`{"username":"` + apptest.AdminUser + `","password":"` + apptest.AdminPassword + `"}`)
	for _, ct := range []string{"text/plain", "application/x-www-form-urlencoded", ""} {
		status, body, _ = c.Do(http.MethodPost, "/api/v1/session", loginBody, http.Header{"Content-Type": {ct}})
		if status != http.StatusBadRequest || !strings.Contains(string(body), "application/json") {
			t.Fatalf("login as %q = %d %s, want 400", ct, status, body)
		}
	}
	expectError(t, c, http.MethodPost, "/api/v1/session", map[string]string{"username": "admin", "password": "x", "extra": "y"}, http.StatusBadRequest, apperr.Invalid)
	expectReason(t, c, http.MethodPost, "/api/v1/session", map[string]string{"username": "admin", "password": "wrong"}, http.StatusUnauthorized, apperr.Unauthenticated, apperr.InvalidCredentials)
	var sess struct {
		UserID             int64    `json:"user_id"`
		Username           string   `json:"username"`
		Groups             []string `json:"groups"`
		Admin              bool     `json:"admin"`
		MustChangePassword bool     `json:"must_change_password"`
		Source             string   `json:"source"`
	}
	resp := c.Request(http.MethodPost, "/api/v1/session", strings.NewReader(`{"username":"admin","password":"`+apptest.AdminPassword+`"}`), http.Header{"Content-Type": {"application/json"}})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login: %d", resp.StatusCode)
	}
	var cookie *http.Cookie
	for _, ck := range resp.Cookies() {
		if ck.Name == "pkg_session" {
			cookie = ck
		}
	}
	if cookie == nil || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Value == "" {
		t.Fatalf("session cookie = %+v", cookie)
	}
	if status := c.JSON(http.MethodGet, "/api/v1/session", nil, &sess); status != http.StatusOK {
		t.Fatalf("session: %d", status)
	}
	if sess.Username != "admin" || !sess.Admin || !sess.MustChangePassword || sess.Source != "local" || len(sess.Groups) != 1 {
		t.Fatalf("session = %+v", sess)
	}
	expectError(t, c, http.MethodGet, "/api/v1/repositories", nil, http.StatusForbidden, apperr.PasswordChangeRequired)
	expectError(t, c, http.MethodGet, "/api/v1/users", nil, http.StatusForbidden, apperr.PasswordChangeRequired)
	if status, _ := c.Get("/api/v1/system/info"); status != http.StatusOK {
		t.Fatalf("system info during forced change: %d", status)
	}
	expectReason(t, c, http.MethodPut, "/api/v1/session/password", map[string]string{"current_password": "wrong", "new_password": "another-long-password"}, http.StatusBadRequest, apperr.Invalid, apperr.PasswordIncorrect)
	if eb := expectReason(t, c, http.MethodPut, "/api/v1/session/password", map[string]string{"current_password": apptest.AdminPassword, "new_password": "short"}, http.StatusBadRequest, apperr.Invalid, apperr.PasswordTooShort); eb.Details["min_length"] == nil {
		t.Fatalf("too short details = %v", eb.Details)
	}
	expectError(t, c, http.MethodPut, "/api/v1/session/password", map[string]any{"current_password": 1}, http.StatusBadRequest, apperr.Invalid)
	if status := c.JSON(http.MethodPut, "/api/v1/session/password", map[string]string{"current_password": apptest.AdminPassword, "new_password": apptest.AdminNewPass}, nil); status != http.StatusNoContent {
		t.Fatalf("change password: %d", status)
	}
	if status, _ := c.Get("/api/v1/repositories"); status != http.StatusOK {
		t.Fatalf("repositories after change: %d", status)
	}
	if status := c.JSON(http.MethodDelete, "/api/v1/session", nil, nil); status != http.StatusNoContent {
		t.Fatalf("logout: %d", status)
	}
	expectError(t, c, http.MethodGet, "/api/v1/session", nil, http.StatusUnauthorized, apperr.Unauthenticated)
	if status := env.Client(t).JSON(http.MethodDelete, "/api/v1/session", nil, nil); status != http.StatusNoContent {
		t.Fatalf("anonymous logout: %d", status)
	}
	if status := login(t, env, "admin", apptest.AdminNewPass).JSON(http.MethodGet, "/api/v1/session", nil, &sess); status != http.StatusOK || sess.MustChangePassword {
		t.Fatalf("relogin: %d %+v", status, sess)
	}
}

func TestCookieSessionMutationsRequireClientHeader(t *testing.T) {
	env, _ := newEnv(t)
	admin := env.Admin(t)
	admin.Portal = false
	expectError(t, admin, http.MethodPost, "/api/v1/tokens", map[string]any{"name": "x", "scopes": []string{"read"}}, http.StatusForbidden, apperr.Forbidden)
	if status, _ := admin.Get("/api/v1/tokens"); status != http.StatusOK {
		t.Fatalf("get without header: %d", status)
	}
	admin.Portal = true
	secret := admin.CreateToken("admin-cli", []string{"read", "write", "delete"}, nil)
	tc := env.TokenClient(t, secret)
	body := map[string]any{"name": "via-token", "format": "maven", "type": "hosted"}
	if status := tc.JSON(http.MethodPost, "/api/v1/repositories", body, nil); status != http.StatusCreated {
		t.Fatalf("token client create repository: %d", status)
	}
	expectError(t, tc, http.MethodPut, "/api/v1/session/password", map[string]string{"current_password": apptest.AdminNewPass, "new_password": "brand-new-password"}, http.StatusUnauthorized, apperr.Unauthenticated)
	expectError(t, env.Client(t), http.MethodPut, "/api/v1/session/password", map[string]string{"current_password": "a", "new_password": "b"}, http.StatusUnauthorized, apperr.Unauthenticated)
	expectError(t, env.TokenClient(t, "pkg_notavalidtoken"), http.MethodGet, "/api/v1/tokens", nil, http.StatusUnauthorized, apperr.Unauthenticated)
}

func TestLoginLockoutAndSessionIdleExpiry(t *testing.T) {
	env, clk := newEnv(t)
	admin := env.Admin(t)
	createUser(t, admin, "locky")
	c := env.Client(t)
	for i := 0; i < 5; i++ {
		expectError(t, c, http.MethodPost, "/api/v1/session", map[string]string{"username": "locky", "password": "wrong-password"}, http.StatusUnauthorized, apperr.Unauthenticated)
	}
	expectError(t, c, http.MethodPost, "/api/v1/session", map[string]string{"username": "locky", "password": userPass}, http.StatusLocked, apperr.AccountLocked)
	var users struct {
		Items []struct {
			Username    string     `json:"username"`
			LockedUntil *time.Time `json:"locked_until"`
		} `json:"items"`
	}
	if status := admin.JSON(http.MethodGet, "/api/v1/users?q=locky", nil, &users); status != http.StatusOK || len(users.Items) != 1 || users.Items[0].LockedUntil == nil {
		t.Fatalf("locked user listing: %d %+v", status, users)
	}
	clk.Advance(15 * time.Minute)
	user := login(t, env, "locky", userPass)
	expectError(t, user, http.MethodGet, "/api/v1/tokens", nil, http.StatusForbidden, apperr.PasswordChangeRequired)
	clk.Advance(9 * time.Hour)
	expectError(t, user, http.MethodGet, "/api/v1/session", nil, http.StatusUnauthorized, apperr.Unauthenticated)
	expectError(t, admin, http.MethodGet, "/api/v1/users", nil, http.StatusUnauthorized, apperr.Unauthenticated)
}

func TestInvalidPathParameterIsRejected(t *testing.T) {
	env, _ := newEnv(t)
	admin := env.Admin(t)
	expectError(t, admin, http.MethodDelete, "/api/v1/tokens/abc", nil, http.StatusBadRequest, apperr.Invalid)
	expectError(t, admin, http.MethodGet, "/api/v1/components?limit=lots", nil, http.StatusBadRequest, apperr.Invalid)
}

func TestSecureSessionCookieUsesHostPrefix(t *testing.T) {
	env := apptest.New(t, apptest.Options{Clock: clock.NewFake(testkit.Epoch), Configure: func(c *config.Config) { c.Auth.SecureCookies = true }})
	c := env.Client(t)
	resp := c.Request(http.MethodPost, "/api/v1/session", strings.NewReader(`{"username":"admin","password":"`+apptest.AdminPassword+`"}`), http.Header{"Content-Type": {"application/json"}})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login: %d", resp.StatusCode)
	}
	cookies := map[string]*http.Cookie{}
	for _, ck := range resp.Cookies() {
		cookies[ck.Name] = ck
	}
	session := cookies["__Host-pkg_session"]
	if session == nil || session.Value == "" || !session.Secure || session.Path != "/" || session.Domain != "" || !session.HttpOnly {
		t.Fatalf("session cookie = %+v", session)
	}
	if legacy := cookies["pkg_session"]; legacy == nil || legacy.MaxAge >= 0 || legacy.Value != "" {
		t.Fatalf("legacy cookie not cleared: %+v", legacy)
	}
	get := func(cookie string) int {
		r := env.Client(t).Request(http.MethodGet, "/api/v1/session", nil, http.Header{"Cookie": {cookie}})
		_ = r.Body.Close()
		return r.StatusCode
	}
	if status := get("__Host-pkg_session=" + session.Value); status != http.StatusOK {
		t.Fatalf("prefixed cookie: %d", status)
	}
	if status := get("pkg_session=" + session.Value); status != http.StatusUnauthorized {
		t.Fatalf("unprefixed cookie accepted: %d", status)
	}
	out := env.Client(t).Request(http.MethodDelete, "/api/v1/session", nil, http.Header{"Cookie": {"__Host-pkg_session=" + session.Value}, "X-Pkg-Client": {"portal"}})
	_ = out.Body.Close()
	cleared := false
	for _, ck := range out.Cookies() {
		cleared = cleared || (ck.Name == "__Host-pkg_session" && ck.MaxAge < 0 && ck.Secure)
	}
	if out.StatusCode != http.StatusNoContent || !cleared {
		t.Fatalf("logout = %d %v", out.StatusCode, out.Cookies())
	}
}
