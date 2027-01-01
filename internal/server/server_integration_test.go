//go:build integration

package server_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/config"
	"example.com/packhouse/internal/testkit"
	"example.com/packhouse/internal/testkit/apptest"
)

const jarPath = "/repository/maven-releases/org/example/lib/1.0/lib-1.0.jar"

type rawResponse struct {
	StatusCode int
	Header     http.Header
}

func rawRequest(t *testing.T, method, url string, body []byte, prepare func(*http.Request)) (rawResponse, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, url, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if prepare != nil {
		prepare(req)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return rawResponse{StatusCode: resp.StatusCode, Header: resp.Header}, data
}

func TestRepositoryAuthenticationSources(t *testing.T) {
	t.Parallel()
	env := apptest.New(t, apptest.Options{Clock: clock.NewFake(testkit.Epoch)})
	admin := env.Admin(t)
	secret := admin.CreateToken("deploy", []string{"read", "write"}, nil)

	resp, _ := rawRequest(t, http.MethodPut, env.URL+jarPath, []byte("jar"), func(r *http.Request) { r.SetBasicAuth("deploy", secret) })
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("basic token PUT = %d", resp.StatusCode)
	}
	resp, body := rawRequest(t, http.MethodGet, env.URL+jarPath, nil, func(r *http.Request) { r.SetBasicAuth("deploy", "pkg_wrong") })
	if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("WWW-Authenticate") != `Basic realm="packhouse"` {
		t.Fatalf("invalid token GET = %d %v %s", resp.StatusCode, resp.Header, body)
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" || resp.Header.Get("Content-Security-Policy") != "sandbox" {
		t.Errorf("repository security headers = %v", resp.Header)
	}
	resp, _ = rawRequest(t, http.MethodPut, env.URL+jarPath+".sha1", []byte("x"), func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+secret) })
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("bearer token checksum mismatch PUT = %d", resp.StatusCode)
	}

	status := admin.Put("/repository/maven-releases/org/example/lib/1.1/lib-1.1.jar", []byte("jar"))
	if status != http.StatusCreated {
		t.Errorf("session PUT = %d", status)
	}
	withoutClientHeader := *admin
	withoutClientHeader.Portal = false
	if status := withoutClientHeader.Put("/repository/maven-releases/org/example/lib/1.3/lib-1.3.jar", []byte("jar")); status != http.StatusUnauthorized {
		t.Errorf("session PUT without %s = %d, want the session ignored", "X-Pkg-Client", status)
	}
	if status, body := withoutClientHeader.Get("/repository/maven-releases/org/example/lib/1.1/lib-1.1.jar"); status != http.StatusOK || string(body) != "jar" {
		t.Errorf("session GET without client header = %d %q", status, body)
	}
	resp, _ = rawRequest(t, http.MethodPut, env.URL+"/repository/maven-releases/org/example/lib/1.2/lib-1.2.jar", []byte("jar"), func(r *http.Request) {
		r.Header.Set("Cookie", "pkg_session=forged")
	})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("forged session PUT = %d", resp.StatusCode)
	}
	if status, body := env.Client(t).Get("/repository/maven-releases/org/example/lib/1.1/lib-1.1.jar"); status != http.StatusOK || string(body) != "jar" {
		t.Errorf("anonymous GET = %d %q", status, body)
	}
}

func TestAPIBearerTokens(t *testing.T) {
	t.Parallel()
	env := apptest.New(t, apptest.Options{Clock: clock.NewFake(testkit.Epoch)})
	admin := env.Admin(t)
	secret := admin.CreateToken("api", []string{"read"}, nil)
	status, body, _ := env.TokenClient(t, secret).Do(http.MethodGet, "/api/v1/tokens", nil, nil)
	if status != http.StatusOK {
		t.Errorf("bearer GET tokens = %d %s", status, body)
	}
	readOnly := env.TokenClient(t, secret)
	if status, body, _ := readOnly.Do(http.MethodGet, "/api/v1/users", nil, nil); status != http.StatusForbidden || !strings.Contains(string(body), "write and delete scopes") {
		t.Errorf("read-only admin token GET users = %d %s", status, body)
	}
	newRepo := []byte(`{"name":"scoped","format":"maven","type":"hosted"}`)
	if status, body, _ := readOnly.Do(http.MethodPost, "/api/v1/repositories", newRepo, nil); status != http.StatusForbidden || !strings.Contains(string(body), "write scope") {
		t.Errorf("read-only admin token POST repositories = %d %s", status, body)
	}
	writer := env.TokenClient(t, admin.CreateToken("writer", []string{"read", "write"}, nil))
	if status, body, _ := writer.Do(http.MethodDelete, "/api/v1/repositories/maven-releases", nil, nil); status != http.StatusForbidden || !strings.Contains(string(body), "delete scope") {
		t.Errorf("write admin token DELETE repository = %d %s", status, body)
	}
	full := env.TokenClient(t, admin.CreateToken("full", []string{"read", "write", "delete"}, nil))
	if status, body, _ := full.Do(http.MethodGet, "/api/v1/users", nil, nil); status != http.StatusOK {
		t.Errorf("full admin token GET users = %d %s", status, body)
	}
	limited := env.TokenClient(t, admin.CreateToken("limited", []string{"read", "write", "delete"}, []string{"maven-releases"}))
	if status, body, _ := limited.Do(http.MethodGet, "/api/v1/users", nil, nil); status != http.StatusForbidden {
		t.Errorf("repository restricted admin token GET users = %d %s", status, body)
	}
	resp, data := rawRequest(t, http.MethodGet, env.URL+"/api/v1/tokens", nil, func(r *http.Request) { r.Header.Set("Authorization", "Bearer pkg_invalid") })
	if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("invalid bearer = %d %v %s", resp.StatusCode, resp.Header, data)
	}
	var e map[string]string
	if err := json.Unmarshal(data, &e); err != nil {
		t.Fatal(err)
	}
	if e["code"] == "" || e["request_id"] != resp.Header.Get("X-Request-Id") {
		t.Errorf("error body = %v, request id header %q", e, resp.Header.Get("X-Request-Id"))
	}
	resp, _ = rawRequest(t, http.MethodGet, env.URL+"/api/v1/tokens", nil, func(r *http.Request) {
		r.Header.Set("Cookie", "pkg_session=forged")
	})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("forged session api = %d", resp.StatusCode)
	}
}

func TestReadyzAgainstRealDependencies(t *testing.T) {
	t.Parallel()
	env := apptest.New(t, apptest.Options{Clock: clock.NewFake(testkit.Epoch)})
	status, body := env.Client(t).Get("/readyz")
	if status != http.StatusOK || !strings.Contains(string(body), `"database":"ok"`) || !strings.Contains(string(body), env.S3.Prefix+"maven-hosted") {
		t.Errorf("readyz = %d %s", status, body)
	}
	status, body = env.Client(t).Get("/metrics")
	if status != http.StatusOK || !strings.Contains(string(body), "pkg_http_requests_total") {
		t.Errorf("metrics = %d", status)
	}
}

func TestAuthenticationFailuresAreRateLimitedPerAddress(t *testing.T) {
	t.Parallel()
	env := apptest.New(t, apptest.Options{Clock: clock.NewFake(testkit.Epoch), Configure: func(c *config.Config) {
		c.RateLimit = config.RateLimit{Enabled: true, Replicas: 2, LoginPerMinute: 100, AuthFailuresPerMinute: 6, TokenAPIPerMinute: 100}
	}})
	admin := env.Admin(t)
	verified := admin.CreateToken("verified", []string{"read"}, nil)
	fresh := admin.CreateToken("fresh", []string{"read"}, nil)
	if status, _, _ := env.TokenClient(t, verified).Do(http.MethodGet, "/api/v1/tokens", nil, nil); status != http.StatusOK {
		t.Fatalf("verified token = %d", status)
	}
	bearer := func(secret string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+secret) }
	}
	for i := range 2 {
		if resp, _ := rawRequest(t, http.MethodGet, env.URL+"/api/v1/tokens", nil, bearer("pkg_invalid")); resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("bad bearer %d = %d", i, resp.StatusCode)
		}
	}
	if resp, _ := rawRequest(t, http.MethodGet, env.URL+jarPath, nil, func(r *http.Request) { r.SetBasicAuth("x", "pkg_wrong") }); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad repository token = %d", resp.StatusCode)
	}
	resp, body := rawRequest(t, http.MethodGet, env.URL+"/api/v1/tokens", nil, bearer("pkg_invalid"))
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") == "" || !strings.Contains(string(body), `"rate_limited"`) {
		t.Fatalf("throttled bearer = %d %v %s", resp.StatusCode, resp.Header, body)
	}
	if resp, _ := rawRequest(t, http.MethodGet, env.URL+jarPath, nil, func(r *http.Request) { r.SetBasicAuth("x", fresh) }); resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("unverified token from a throttled address = %d", resp.StatusCode)
	}
	if status, _, _ := env.TokenClient(t, verified).Do(http.MethodGet, "/api/v1/tokens", nil, nil); status != http.StatusOK {
		t.Fatalf("recently verified token from a throttled address = %d", status)
	}
	if status := env.Client(t).JSON(http.MethodPost, "/api/v1/session", map[string]string{"username": apptest.AdminUser, "password": apptest.AdminNewPass}, nil); status != http.StatusTooManyRequests {
		t.Fatalf("login from a throttled address = %d", status)
	}
	if status, _ := env.Client(t).Get("/repository/maven-releases/"); status == http.StatusTooManyRequests {
		t.Fatal("anonymous requests must not be throttled")
	}
	var audit struct {
		Items []struct {
			Action     string         `json:"action"`
			RemoteAddr string         `json:"remote_addr"`
			Details    map[string]any `json:"details"`
		} `json:"items"`
	}
	admin.JSON(http.MethodGet, "/api/v1/audit?limit=200", nil, &audit)
	found := 0
	for _, e := range audit.Items {
		if e.Action == "rate_limited" && e.Details["limit"] == "auth_failure" && e.RemoteAddr == "127.0.0.1" {
			found++
		}
	}
	if found != 1 {
		t.Errorf("rate_limited audit entries = %d, want 1: %+v", found, audit.Items)
	}
}
