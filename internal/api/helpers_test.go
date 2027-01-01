package api

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"example.com/packhouse/internal/api/gen"
	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/auth"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/model"
)

func TestRemoteAddr(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"10.1.2.3:4567": "10.1.2.3",
		"[::1]:8080":    "::1",
		"plainhost":     "plainhost",
	}
	for in, want := range cases {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = in
		if got := remoteAddr(r); got != want {
			t.Errorf("remoteAddr(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPointerHelpers(t *testing.T) {
	t.Parallel()
	if intPtr(0) != nil || *intPtr(3) != 3 {
		t.Fatal("intPtr")
	}
	if strPtr("") != nil || *strPtr("x") != "x" {
		t.Fatal("strPtr")
	}
	if timePtr(nil) != nil || timePtr(&time.Time{}) != nil {
		t.Fatal("timePtr zero")
	}
	local := time.Date(2026, 1, 1, 10, 0, 0, 0, time.FixedZone("x", 3600))
	if got := timePtr(&local); got == nil || got.Location() != time.UTC || !got.Equal(local) {
		t.Fatalf("timePtr = %v", got)
	}
	var nilStr *string
	if deref(nilStr) != "" || deref(strPtr("y")) != "y" {
		t.Fatal("deref")
	}
}

func TestDecodeRejectsBadBodies(t *testing.T) {
	t.Parallel()
	type target struct {
		Name string `json:"name"`
	}
	cases := map[string]string{
		"empty":   "",
		"syntax":  "{",
		"unknown": `{"name":"a","x":1}`,
		"type":    `{"name":1}`,
	}
	for name, body := range cases {
		var v target
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		if err := decode(r, &v); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	var v target
	if err := decode(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"ok"}`)), &v); err != nil || v.Name != "ok" {
		t.Fatalf("valid body: %v %+v", err, v)
	}
}

func newBareServer() *Server {
	return New(Deps{Config: Config{BaseURL: "http://pkg.example/"}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
}

func TestFailHidesInternalErrors(t *testing.T) {
	t.Parallel()
	s := newBareServer()
	w := httptest.NewRecorder()
	s.fail(w, httptest.NewRequest(http.MethodGet, "/api/v1/x", nil), errors.New("database exploded"))
	if w.Code != http.StatusInternalServerError || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status %d headers %v", w.Code, w.Header())
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["code"] != "internal" || strings.Contains(w.Body.String(), "exploded") {
		t.Fatalf("body = %s", w.Body.String())
	}
}

func TestRepoURLTrimsTrailingSlash(t *testing.T) {
	t.Parallel()
	if got := newBareServer().repoURL("libs"); got != "http://pkg.example/repository/libs/" {
		t.Fatalf("repoURL = %s", got)
	}
}

func TestFormatSettingsRoundTrip(t *testing.T) {
	t.Parallel()
	if settingsOut(model.FormatMaven, nil) != nil || settingsOut("cargo", json.RawMessage(`{"a":1}`)) != nil {
		t.Fatal("empty or unknown settings must be omitted")
	}
	out := settingsOut(model.FormatMaven, json.RawMessage(`{"version_policy":"release"}`))
	if out == nil || out.Maven == nil || out.Maven.VersionPolicy == nil || *out.Maven.VersionPolicy != gen.Release {
		t.Fatalf("settingsOut = %+v", out)
	}
	raw, err := settingsIn(model.FormatMaven, out)
	if err != nil || string(raw) != `{"version_policy":"release"}` {
		t.Fatalf("settingsIn = %s %v", raw, err)
	}
	if raw, err := settingsIn(model.FormatGo, nil); raw != nil || err != nil {
		t.Fatalf("nil settings = %s %v", raw, err)
	}
	if _, err := settingsIn(model.FormatGo, out); !apperr.Is(err, apperr.Invalid) {
		t.Fatalf("foreign settings error = %v", err)
	}
}

func TestGuardBlocksMissingClientHeaderAndForcedPasswordChange(t *testing.T) {
	t.Parallel()
	s := newBareServer()
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	h := s.guard(next)
	serve := func(method, path string, id auth.Identity, header string) int {
		r := httptest.NewRequest(method, path, nil)
		if header != "" {
			r.Header.Set(ClientHeader, header)
		}
		r = r.WithContext(auth.WithIdentity(r.Context(), id))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	user := &auth.User{ID: 1, Username: "u"}
	sess := auth.Identity{Principal: engine.Principal{UserID: 1, Username: "u"}, User: user, SessionID: "sid"}
	if got := serve(http.MethodPost, "/api/v1/tokens", sess, ""); got != http.StatusForbidden {
		t.Fatalf("post without header = %d", got)
	}
	if got := serve(http.MethodPost, "/api/v1/tokens", sess, "portal"); got != http.StatusTeapot {
		t.Fatalf("post with header = %d", got)
	}
	if got := serve(http.MethodHead, "/api/v1/tokens", sess, ""); got != http.StatusTeapot {
		t.Fatalf("head without header = %d", got)
	}
	token := auth.Identity{Principal: engine.Principal{UserID: 1, Username: "u", ViaToken: true, TokenScopes: []engine.Action{engine.ActionDelete}}}
	if got := serve(http.MethodDelete, "/api/v1/tokens/1", token, ""); got != http.StatusTeapot {
		t.Fatalf("token delete without header = %d", got)
	}
	readOnly := auth.Identity{Principal: engine.Principal{UserID: 1, Username: "u", ViaToken: true, TokenScopes: []engine.Action{engine.ActionRead}}}
	if got := serve(http.MethodDelete, "/api/v1/tokens/1", readOnly, ""); got != http.StatusForbidden {
		t.Fatalf("read-only token delete = %d", got)
	}
	if got := serve(http.MethodGet, "/api/v1/tokens", readOnly, ""); got != http.StatusTeapot {
		t.Fatalf("read-only token get = %d", got)
	}
	forced := sess
	forced.User = &auth.User{ID: 1, Username: "u", MustChangePassword: true}
	if got := serve(http.MethodGet, "/api/v1/tokens", forced, ""); got != http.StatusForbidden {
		t.Fatalf("forced change on tokens = %d", got)
	}
	for _, ep := range [][2]string{{http.MethodGet, "/api/v1/session"}, {http.MethodDelete, "/api/v1/session"}, {http.MethodPut, "/api/v1/session/password"}, {http.MethodGet, "/api/v1/system/info"}} {
		if got := serve(ep[0], ep[1], forced, "portal"); got != http.StatusTeapot {
			t.Errorf("forced change on %s %s = %d", ep[0], ep[1], got)
		}
	}
}

func TestRequireAdminRejectsAnonymousAndNonAdmins(t *testing.T) {
	t.Parallel()
	s := newBareServer()
	req := func(p engine.Principal) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		return r.WithContext(auth.WithIdentity(r.Context(), auth.Identity{Principal: p}))
	}
	if _, err := s.requireAdmin(req(engine.Anonymous())); err == nil {
		t.Fatal("anonymous accepted")
	}
	if _, err := s.requireAdmin(req(engine.Principal{Username: "u"})); err == nil {
		t.Fatal("non admin accepted")
	}
	if p, err := s.requireAdmin(req(engine.Principal{Username: "a", Admin: true})); err != nil || p.Username != "a" {
		t.Fatalf("admin rejected: %v", err)
	}
}

func TestWithoutUserinfo(t *testing.T) {
	t.Parallel()
	cases := map[string]string{ //nolint:gosec
		"https://repo.example.com/m2/":         "https://repo.example.com/m2/",
		"https://u:p@repo.example.com/m2/":     "https://repo.example.com/m2/",
		"https://token@repo.example.com/m2/?x": "https://repo.example.com/m2/?x",
		"http://[::1]:namedport":               "",
	}
	for in, want := range cases {
		if got := withoutUserinfo(in); got != want {
			t.Errorf("withoutUserinfo(%q) = %q, want %q", in, got, want)
		}
	}
}
