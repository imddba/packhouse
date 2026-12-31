//go:build integration

package auth_test

import (
	"context"
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/auth"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/testkit"
)

const day = 24 * time.Hour

func ssoConfig(c *auth.Config) {
	c.SSO = auth.SSOConfig{Enabled: true, PersonalTokenMax: 30 * day, GroupMaxAge: 7 * day}
}

func newSSOFixture(t *testing.T) *fixture {
	t.Helper()
	return newFixtureWith(t, ssoConfig)
}

func (f *fixture) sso(t *testing.T, name string, groups ...string) auth.LoginResult {
	t.Helper()
	res, err := f.svc.LoginSSO(f.ctx, auth.ExternalIdentity{Subject: "sub-" + name, Username: name, DisplayName: strings.ToUpper(name), Email: name + "@example.com", Groups: groups}, "10.0.0.9", "browser")
	if err != nil {
		t.Fatalf("sso login %s: %v", name, err)
	}
	return res
}

func TestSSOLoginCreatesAndRefreshesUser(t *testing.T) {
	f := newSSOFixture(t)
	res := f.sso(t, "alice", "team-b", "team-a", "team-a", " ", "has space", "/full/path", strings.Repeat("g", 130))
	u := res.User
	if u.Source != auth.SourceOIDC || u.DisplayName != "ALICE" || u.Email != "alice@example.com" || u.PasswordHash != "" {
		t.Fatalf("created user = %+v", u)
	}
	if !reflect.DeepEqual(res.Principal.Groups, []string{"team-a", "team-b"}) || res.Principal.Admin {
		t.Fatalf("principal = %+v", res.Principal)
	}
	if _, p, err := f.svc.SessionUser(f.ctx, res.SessionID); err != nil || p.Username != "alice" {
		t.Fatalf("session = %+v, %v", p, err)
	}
	f.clk.Advance(time.Hour)
	again, err := f.svc.LoginSSO(f.ctx, auth.ExternalIdentity{Username: "alice", DisplayName: "Alice L.", Email: "a@example.com", Groups: []string{adminGroup}}, "10.0.0.9", "browser")
	if err != nil {
		t.Fatal(err)
	}
	if again.User.ID != u.ID || again.User.DisplayName != "Alice L." || again.User.Email != "a@example.com" || !again.Principal.Admin {
		t.Fatalf("refreshed = %+v %+v", again.User, again.Principal)
	}
	stored, err := f.svc.GetUser(f.ctx, u.ID)
	if err != nil || !reflect.DeepEqual(stored.Groups, []string{adminGroup}) || !stored.LastLoginAt.Equal(f.clk.Now()) {
		t.Fatalf("stored = %+v, %v", stored, err)
	}
	entries := f.audit(t)
	var logins int
	for _, e := range entries {
		if e.Action == "login" && e.Result == "success" && e.Details["method"] == auth.MethodOIDC {
			logins++
		}
	}
	if logins != 2 || !hasAudit(entries, "user_create", "success", "") {
		t.Fatalf("audit = %+v", entries)
	}
}

func TestSSOLoginRejectsLocalAccountCollision(t *testing.T) {
	f := newSSOFixture(t)
	local := f.user(t, "bob", "devs")
	_, err := f.svc.LoginSSO(f.ctx, auth.ExternalIdentity{Username: "bob", Groups: []string{adminGroup}}, "10.0.0.9", "browser")
	wantCode(t, err, apperr.Conflict)
	if !hasAudit(f.audit(t), "login", "failure", auth.SSOReasonLocalConflict) {
		t.Fatal("collision not audited")
	}
	after, err := f.svc.GetUser(f.ctx, local.ID)
	if err != nil || after.Source != auth.SourceLocal || !reflect.DeepEqual(after.Groups, []string{"devs"}) {
		t.Fatalf("local account changed: %+v, %v", after, err)
	}
	f.login(t, "bob")
}

func TestLocalAccountsCannotUseSSONames(t *testing.T) {
	f := newSSOFixture(t)
	f.sso(t, "carol", "devs")
	_, err := f.svc.CreateUser(f.ctx, "admin", auth.CreateUserRequest{Username: "carol", Password: goodPass})
	wantCode(t, err, apperr.Conflict)
	_, err = f.svc.Login(f.ctx, "carol", goodPass, "10.0.0.1", "ua")
	wantCode(t, err, apperr.Unauthenticated)
	if !strings.Contains(apperr.MessageOf(err), "single sign-on") || !hasAudit(f.audit(t), "login", "failure", "sso_account") {
		t.Fatalf("password login for sso account: %v", err)
	}
}

func TestSSOLoginRejections(t *testing.T) {
	f := newSSOFixture(t)
	_, err := f.svc.LoginSSO(f.ctx, auth.ExternalIdentity{Username: "bad name"}, "10.0.0.9", "ua")
	wantCode(t, err, apperr.Invalid)
	_, err = f.svc.LoginSSO(f.ctx, auth.ExternalIdentity{Username: strings.Repeat("x", 200)}, "10.0.0.9", "ua")
	wantCode(t, err, apperr.Invalid)
	res := f.sso(t, "dave", "devs")
	disabled := true
	if _, err := f.svc.UpdateUser(f.ctx, "admin", res.User.ID, auth.UpdateUserRequest{Disabled: &disabled}); err != nil {
		t.Fatal(err)
	}
	_, err = f.svc.LoginSSO(f.ctx, auth.ExternalIdentity{Username: "dave"}, "10.0.0.9", "ua")
	wantCode(t, err, apperr.Unauthenticated)
	groups := []string{"other"}
	_, err = f.svc.UpdateUser(f.ctx, "admin", res.User.ID, auth.UpdateUserRequest{Groups: &groups})
	wantCode(t, err, apperr.Invalid)
	entries := f.audit(t)
	for _, reason := range []string{auth.SSOReasonInvalidName, auth.SSOReasonInactive} {
		if !hasAudit(entries, "login", "failure", reason) {
			t.Errorf("missing failure audit %s", reason)
		}
	}
	f.svc.RecordSSOFailure(f.ctx, "", "10.0.0.9", auth.SSOReasonInvalidState, apperr.New(apperr.Unauthenticated, "boom"))
	if !hasAudit(f.audit(t), "login", "failure", auth.SSOReasonInvalidState) {
		t.Error("recorded failure missing")
	}

	plain := newFixture(t)
	_, err = plain.svc.LoginSSO(plain.ctx, auth.ExternalIdentity{Username: "erin"}, "10.0.0.9", "ua")
	wantCode(t, err, apperr.Forbidden)
	f.store.fail["GetUserByName"] = errInjected
	if _, err := f.svc.LoginSSO(f.ctx, auth.ExternalIdentity{Username: "frank"}, "10.0.0.9", "ua"); err == nil {
		t.Fatal("store failure hidden")
	}
	delete(f.store.fail, "GetUserByName")
	f.store.fail["CreateUser"] = errInjected
	if _, err := f.svc.LoginSSO(f.ctx, auth.ExternalIdentity{Username: "frank"}, "10.0.0.9", "ua"); err == nil {
		t.Fatal("create failure hidden")
	}
	delete(f.store.fail, "CreateUser")
	f.store.fail["SetUserGroups"] = errInjected
	if _, err := f.svc.LoginSSO(f.ctx, auth.ExternalIdentity{Username: "frank"}, "10.0.0.9", "ua"); err == nil {
		t.Fatal("group failure hidden")
	}
	delete(f.store.fail, "SetUserGroups")
	f.store.fail["UpdateUser"] = errInjected
	if _, err := f.svc.LoginSSO(f.ctx, auth.ExternalIdentity{Username: "frank"}, "10.0.0.9", "ua"); err == nil {
		t.Fatal("update failure hidden")
	}
}

func TestLoginMethodSwitches(t *testing.T) {
	f := newFixtureWith(t, func(c *auth.Config) {
		ssoConfig(c)
		c.EmergencyAdmin = "rescue"
		c.EmergencyNetworks = []netip.Prefix{netip.MustParsePrefix("192.168.10.0/24")}
	})
	m, err := f.svc.LoginMethods(f.ctx)
	if err != nil || m != (auth.LoginMethods{Local: true, OIDC: true}) || !f.svc.SSOConfigured() {
		t.Fatalf("defaults = %+v, %v", m, err)
	}
	f.user(t, "root", adminGroup)
	f.user(t, "rescue", adminGroup)
	f.user(t, "dev")
	localSession := f.login(t, "dev")
	ssoUser := f.sso(t, "sso-dev", "devs")

	_, err = f.svc.SetLoginMethods(f.ctx, "root", auth.LoginMethods{})
	wantCode(t, err, apperr.Invalid)
	_, err = f.svc.SetLoginMethods(f.ctx, "root", auth.LoginMethods{OIDC: true})
	wantCode(t, err, apperr.Invalid)
	if !hasAudit(f.audit(t), "login_methods_update", "failure", "no_admin_left") {
		t.Fatal("refusal not audited")
	}
	f.sso(t, "sso-admin", adminGroup)
	if _, err := f.svc.SetLoginMethods(f.ctx, "root", auth.LoginMethods{OIDC: true}); err != nil {
		t.Fatal(err)
	}
	if !hasAudit(f.audit(t), "login_methods_update", "success", "") {
		t.Fatal("switch not audited")
	}
	_, err = f.svc.Login(f.ctx, "dev", goodPass, "10.0.0.1", "ua")
	wantCode(t, err, apperr.Forbidden)
	_, _, err = f.svc.SessionUser(f.ctx, localSession.SessionID)
	wantCode(t, err, apperr.Unauthenticated)
	if _, _, err := f.svc.SessionUser(f.ctx, ssoUser.SessionID); err != nil {
		t.Fatalf("sso session ended: %v", err)
	}
	_, err = f.svc.Login(f.ctx, "rescue", goodPass, "10.0.0.1", "ua")
	wantCode(t, err, apperr.Forbidden)
	rescue, err := f.svc.Login(f.ctx, "rescue", goodPass, "192.168.10.7", "ua")
	if err != nil {
		t.Fatalf("emergency login: %v", err)
	}
	if _, _, err := f.svc.SessionUser(f.ctx, rescue.SessionID); err != nil {
		t.Fatalf("emergency session: %v", err)
	}
	_, err = f.svc.Login(f.ctx, "rescue", goodPass, "not-an-ip", "ua")
	wantCode(t, err, apperr.Forbidden)

	reloaded := auth.NewService(f.store, f.clk, auth.Config{AdminGroup: adminGroup, SSO: auth.SSOConfig{Enabled: true}}, testkit.Logger(t))
	if m, err := reloaded.LoginMethods(f.ctx); err != nil || m != (auth.LoginMethods{OIDC: true}) {
		t.Fatalf("persisted = %+v, %v", m, err)
	}
	unconfigured := auth.NewService(f.store, f.clk, auth.Config{AdminGroup: adminGroup}, testkit.Logger(t))
	if m, err := unconfigured.LoginMethods(f.ctx); err != nil || m != (auth.LoginMethods{Local: true}) {
		t.Fatalf("sso removed from config = %+v, %v", m, err)
	}
	_, err = unconfigured.SetLoginMethods(f.ctx, "root", auth.LoginMethods{Local: true, OIDC: true})
	wantCode(t, err, apperr.Invalid)

	if _, err := f.svc.SetLoginMethods(f.ctx, "root", auth.LoginMethods{Local: true}); err != nil {
		t.Fatal(err)
	}
	_, err = f.svc.LoginSSO(f.ctx, auth.ExternalIdentity{Username: "sso-dev"}, "10.0.0.9", "ua")
	wantCode(t, err, apperr.Forbidden)
	_, _, err = f.svc.SessionUser(f.ctx, ssoUser.SessionID)
	wantCode(t, err, apperr.Unauthenticated)
	f.login(t, "dev")
}

func TestLoginMethodsStoreFailures(t *testing.T) {
	f := newSSOFixture(t)
	if err := f.store.PutSetting(f.ctx, "auth.login_methods", []byte(`[1]`)); err != nil {
		t.Fatal(err)
	}
	if m, err := f.svc.LoginMethods(f.ctx); err != nil || m != (auth.LoginMethods{Local: true, OIDC: true}) {
		t.Fatalf("malformed setting = %+v, %v", m, err)
	}
	f.user(t, "root", adminGroup)
	f.store.fail["CountActiveGroupMembers"] = errInjected
	if _, err := f.svc.SetLoginMethods(f.ctx, "root", auth.LoginMethods{Local: true}); err == nil {
		t.Fatal("count failure hidden")
	}
	delete(f.store.fail, "CountActiveGroupMembers")
	f.store.fail["PutSetting"] = errInjected
	if _, err := f.svc.SetLoginMethods(f.ctx, "root", auth.LoginMethods{Local: true}); err == nil {
		t.Fatal("put failure hidden")
	}
	f.store.fail["GetSetting"] = errInjected
	if _, err := f.svc.SetLoginMethods(f.ctx, "root", auth.LoginMethods{Local: true}); err == nil {
		t.Fatal("get failure hidden")
	}
	if _, err := f.svc.Login(f.ctx, "root", goodPass, "10.0.0.1", "ua"); err == nil {
		t.Fatal("login ignored settings failure")
	}
	if _, err := f.svc.LoginSSO(f.ctx, auth.ExternalIdentity{Username: "x"}, "10.0.0.1", "ua"); err == nil {
		t.Fatal("sso login ignored settings failure")
	}
	if err := f.store.Store.PutSetting(f.ctx, "k", nil); !apperr.Is(err, apperr.Invalid) {
		t.Fatalf("empty setting: %v", err)
	}
}

func TestSSOTokenLimitsAndGroupAge(t *testing.T) {
	f := newSSOFixture(t)
	res := f.sso(t, "gina", "team-a", "ci")
	if got := f.svc.PersonalTokenMaxFor(res.User); got != 30*day {
		t.Fatalf("sso personal max = %v", got)
	}
	if got := f.svc.PersonalTokenMaxFor(f.user(t, "local")); got != 365*day {
		t.Fatalf("local personal max = %v", got)
	}
	who := res.Principal
	secret, tok, err := f.svc.CreateToken(f.ctx, who, auth.CreateTokenRequest{Name: "build", Scopes: []engine.Action{engine.ActionRead}})
	if err != nil {
		t.Fatal(err)
	}
	if !tok.ExpiresAt.Equal(f.clk.Now().Add(30 * day)) {
		t.Fatalf("default lifetime ends %v", tok.ExpiresAt)
	}
	_, _, err = f.svc.CreateToken(f.ctx, who, auth.CreateTokenRequest{Name: "long", Scopes: []engine.Action{engine.ActionRead}, ExpiresIn: 31 * day})
	wantCode(t, err, apperr.Invalid)
	groupSecret, _, err := f.svc.CreateToken(f.ctx, who, auth.CreateTokenRequest{Name: "ci", Scopes: []engine.Action{engine.ActionRead}, OwnerGroup: "ci", ExpiresIn: 365 * day})
	if err != nil {
		t.Fatalf("group token: %v", err)
	}
	p, err := f.svc.TokenPrincipal(f.ctx, secret)
	if err != nil || !reflect.DeepEqual(p.Groups, []string{"ci", "team-a"}) {
		t.Fatalf("token principal = %+v, %v", p, err)
	}
	f.clk.Advance(time.Hour)
	f.sso(t, "gina", "team-a")
	if p, err := f.svc.TokenPrincipal(f.ctx, secret); err != nil || !reflect.DeepEqual(p.Groups, []string{"team-a"}) {
		t.Fatalf("token kept old groups: %+v, %v", p, err)
	}
	f.clk.Advance(7*day + time.Minute)
	_, err = f.svc.TokenPrincipal(f.ctx, secret)
	wantCode(t, err, apperr.Unauthenticated)
	_, _, err = f.svc.SessionUser(f.ctx, res.SessionID)
	wantCode(t, err, apperr.Unauthenticated)
	if _, err := f.svc.TokenPrincipal(f.ctx, groupSecret); err != nil {
		t.Fatalf("group token affected: %v", err)
	}
	f.sso(t, "gina", "team-a")
	if _, err := f.svc.TokenPrincipal(f.ctx, secret); err != nil {
		t.Fatalf("token after new login: %v", err)
	}
	f.store.fail["GetUser"] = errInjected
	_, _, err = f.svc.CreateToken(f.ctx, who, auth.CreateTokenRequest{Name: "x", Scopes: []engine.Action{engine.ActionRead}})
	if err == nil {
		t.Fatal("user lookup failure hidden")
	}
}

type fakeDirectory struct {
	users map[string]auth.DirectoryUser
	fail  map[string]error
}

func (d *fakeDirectory) Enabled() bool { return true }

func (d *fakeDirectory) LookupUser(_ context.Context, username string) (auth.DirectoryUser, error) {
	if err := d.fail[username]; err != nil {
		return auth.DirectoryUser{}, err
	}
	u, ok := d.users[username]
	if !ok {
		return auth.DirectoryUser{}, apperr.New(apperr.NotFound, "no such user")
	}
	return u, nil
}

func TestDirectorySync(t *testing.T) {
	dir := &fakeDirectory{users: map[string]auth.DirectoryUser{}, fail: map[string]error{}}
	f := newFixtureWith(t, func(c *auth.Config) {
		ssoConfig(c)
		c.Directory = dir
	})
	stay := f.sso(t, "stay", "team-a")
	moved := f.sso(t, "moved", "team-a")
	gone := f.sso(t, "gone", "team-a")
	inactive := f.sso(t, "inactive", "team-a")
	f.sso(t, "flaky", "team-a")
	f.user(t, "local-user")
	dir.users["stay"] = auth.DirectoryUser{Active: true, Groups: []string{"team-a"}}
	dir.users["moved"] = auth.DirectoryUser{Active: true, Groups: []string{"team-b", "bad name"}}
	dir.users["inactive"] = auth.DirectoryUser{Active: false}
	dir.fail["flaky"] = apperr.New(apperr.Unavailable, "directory down")
	if got := f.svc.PersonalTokenMaxFor(stay.User); got != 365*day {
		t.Fatalf("personal max with directory = %v", got)
	}
	res, err := f.svc.SyncDirectory(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res != (auth.DirectorySyncResult{Checked: 5, Updated: 1, Disabled: 2, Failed: 1}) {
		t.Fatalf("sync result = %+v", res)
	}
	for id, want := range map[int64]string{gone.User.ID: auth.StatusDisabled, inactive.User.ID: auth.StatusDisabled, stay.User.ID: auth.StatusActive} {
		if u, _ := f.svc.GetUser(f.ctx, id); u.Status != want {
			t.Errorf("user %s status = %s, want %s", u.Username, u.Status, want)
		}
	}
	if u, _ := f.svc.GetUser(f.ctx, moved.User.ID); !reflect.DeepEqual(u.Groups, []string{"team-b"}) {
		t.Fatalf("moved groups = %v", u.Groups)
	}
	_, _, err = f.svc.SessionUser(f.ctx, gone.SessionID)
	wantCode(t, err, apperr.Unauthenticated)
	secret, _, err := f.svc.CreateToken(f.ctx, stay.Principal, auth.CreateTokenRequest{Name: "t", Scopes: []engine.Action{engine.ActionRead}, ExpiresIn: 200 * day})
	if err != nil {
		t.Fatal(err)
	}
	f.clk.Advance(60 * day)
	if _, err := f.svc.TokenPrincipal(f.ctx, secret); err != nil {
		t.Fatalf("token with directory after 60 days: %v", err)
	}
	if !hasAudit(f.audit(t), "user_disable", "success", "") || !hasAudit(f.audit(t), "user_groups_sync", "success", "") {
		t.Fatal("sync not audited")
	}
	f.store.fail["UpdateUser"] = errInjected
	f.store.fail["SetUserGroups"] = errInjected
	delete(dir.fail, "flaky")
	dir.users["stay"] = auth.DirectoryUser{Active: true, Groups: []string{"team-c"}}
	if res, err := f.svc.SyncDirectory(f.ctx); err != nil || res.Failed != 2 {
		t.Fatalf("failing writes = %+v, %v", res, err)
	}
	f.store.fail["ListUsers"] = errInjected
	ctx, cancel := context.WithCancel(f.ctx)
	cancel()
	f.svc.RunDirectorySync(ctx, time.Hour)

	plain := newFixture(t)
	if res, err := plain.svc.SyncDirectory(plain.ctx); err != nil || res != (auth.DirectorySyncResult{}) {
		t.Fatalf("no directory = %+v, %v", res, err)
	}
	plain.svc.RunDirectorySync(plain.ctx, time.Hour)
	if _, err := (auth.NoDirectory{}).LookupUser(plain.ctx, "x"); !apperr.Is(err, apperr.Unavailable) {
		t.Fatalf("no directory lookup: %v", err)
	}
}
