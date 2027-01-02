//go:build integration

package auth_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/auth"
	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/store/sqlstore"
	"example.com/packhouse/internal/testkit"
)

const (
	adminGroup  = "pkg-admins"
	goodPass    = "a-good-password"
	otherPass   = "another-good-password"
	sessionIdle = time.Hour
	lockFor     = 15 * time.Minute
)

var errInjected = errors.New("injected failure")

type flakyStore struct {
	*sqlstore.Store
	fail map[string]error
}

func (f *flakyStore) err(op string) error {
	return f.fail[op]
}

func (f *flakyStore) ListGrants(ctx context.Context) ([]auth.Grant, error) {
	if err := f.err("ListGrants"); err != nil {
		return nil, err
	}
	return f.Store.ListGrants(ctx)
}

func (f *flakyStore) InsertAudit(ctx context.Context, e auth.AuditEntry) error {
	if err := f.err("InsertAudit"); err != nil {
		return err
	}
	return f.Store.InsertAudit(ctx, e)
}

func (f *flakyStore) GetUserByName(ctx context.Context, username string) (auth.User, error) {
	if err := f.err("GetUserByName"); err != nil {
		return auth.User{}, err
	}
	return f.Store.GetUserByName(ctx, username)
}

func (f *flakyStore) GetUser(ctx context.Context, id int64) (auth.User, error) {
	if err := f.err("GetUser"); err != nil {
		return auth.User{}, err
	}
	return f.Store.GetUser(ctx, id)
}

func (f *flakyStore) UpdateUser(ctx context.Context, u auth.User) error {
	if err := f.err("UpdateUser"); err != nil {
		return err
	}
	return f.Store.UpdateUser(ctx, u)
}

func (f *flakyStore) RecordLoginFailure(ctx context.Context, userID int64, threshold int, lockUntil, now time.Time) error {
	if err := f.err("RecordLoginFailure"); err != nil {
		return err
	}
	return f.Store.RecordLoginFailure(ctx, userID, threshold, lockUntil, now)
}

func (f *flakyStore) RecordLoginSuccess(ctx context.Context, userID int64, passwordHash string, now time.Time) (bool, error) {
	if err := f.err("RecordLoginSuccess"); err != nil {
		return false, err
	}
	return f.Store.RecordLoginSuccess(ctx, userID, passwordHash, now)
}

func (f *flakyStore) CreateUser(ctx context.Context, u auth.User) (auth.User, error) {
	if err := f.err("CreateUser"); err != nil {
		return auth.User{}, err
	}
	return f.Store.CreateUser(ctx, u)
}

func (f *flakyStore) SetUserGroups(ctx context.Context, id int64, groups []string) error {
	if err := f.err("SetUserGroups"); err != nil {
		return err
	}
	return f.Store.SetUserGroups(ctx, id, groups)
}

func (f *flakyStore) CountGroupMembers(ctx context.Context) (map[string]int64, error) {
	if err := f.err("CountGroupMembers"); err != nil {
		return nil, err
	}
	return f.Store.CountGroupMembers(ctx)
}

func (f *flakyStore) ListGroupNames(ctx context.Context) ([]string, error) {
	if err := f.err("ListGroupNames"); err != nil {
		return nil, err
	}
	return f.Store.ListGroupNames(ctx)
}

func (f *flakyStore) CreateSession(ctx context.Context, s auth.Session) error {
	if err := f.err("CreateSession"); err != nil {
		return err
	}
	return f.Store.CreateSession(ctx, s)
}

func (f *flakyStore) GetSession(ctx context.Context, h []byte) (auth.Session, error) {
	if err := f.err("GetSession"); err != nil {
		return auth.Session{}, err
	}
	return f.Store.GetSession(ctx, h)
}

func (f *flakyStore) TouchSession(ctx context.Context, h []byte, lastSeen, expires time.Time) error {
	if err := f.err("TouchSession"); err != nil {
		return err
	}
	return f.Store.TouchSession(ctx, h, lastSeen, expires)
}

func (f *flakyStore) DeleteUserSessions(ctx context.Context, id int64, keep []byte) error {
	if err := f.err("DeleteUserSessions"); err != nil {
		return err
	}
	return f.Store.DeleteUserSessions(ctx, id, keep)
}

func (f *flakyStore) CreateToken(ctx context.Context, t auth.Token) (auth.Token, error) {
	if err := f.err("CreateToken"); err != nil {
		return auth.Token{}, err
	}
	return f.Store.CreateToken(ctx, t)
}

func (f *flakyStore) FindTokenByHash(ctx context.Context, h []byte) (auth.Token, error) {
	if err := f.err("FindTokenByHash"); err != nil {
		return auth.Token{}, err
	}
	return f.Store.FindTokenByHash(ctx, h)
}

func (f *flakyStore) GetToken(ctx context.Context, id int64) (auth.Token, error) {
	if err := f.err("GetToken"); err != nil {
		return auth.Token{}, err
	}
	return f.Store.GetToken(ctx, id)
}

func (f *flakyStore) RevokeToken(ctx context.Context, id int64, at time.Time) error {
	if err := f.err("RevokeToken"); err != nil {
		return err
	}
	return f.Store.RevokeToken(ctx, id, at)
}

func (f *flakyStore) TouchToken(ctx context.Context, id int64, at time.Time) error {
	if err := f.err("TouchToken"); err != nil {
		return err
	}
	return f.Store.TouchToken(ctx, id, at)
}

func (f *flakyStore) CreateGrant(ctx context.Context, g auth.Grant) (auth.Grant, error) {
	if err := f.err("CreateGrant"); err != nil {
		return auth.Grant{}, err
	}
	return f.Store.CreateGrant(ctx, g)
}

func (f *flakyStore) GetSetting(ctx context.Context, key string) ([]byte, error) {
	if err := f.err("GetSetting"); err != nil {
		return nil, err
	}
	return f.Store.GetSetting(ctx, key)
}

func (f *flakyStore) PutSetting(ctx context.Context, key string, value []byte) error {
	if err := f.err("PutSetting"); err != nil {
		return err
	}
	return f.Store.PutSetting(ctx, key, value)
}

func (f *flakyStore) CountActiveGroupMembers(ctx context.Context, group string, sources []string) (int64, error) {
	if err := f.err("CountActiveGroupMembers"); err != nil {
		return 0, err
	}
	return f.Store.CountActiveGroupMembers(ctx, group, sources)
}

func (f *flakyStore) ListUsers(ctx context.Context, query, cursor string, limit int) (engine.Page[auth.User], error) {
	if err := f.err("ListUsers"); err != nil {
		return engine.Page[auth.User]{}, err
	}
	return f.Store.ListUsers(ctx, query, cursor, limit)
}

type fixture struct {
	svc   *auth.Service
	authz *auth.Authorizer
	store *flakyStore
	clk   *clock.Fake
	ctx   context.Context
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	return newFixtureWith(t, nil)
}

func newFixtureWith(t *testing.T, configure func(*auth.Config)) *fixture {
	t.Helper()
	clk := clock.NewFake(testkit.Epoch)
	st, _ := testkit.Store(t, clk)
	fs := &flakyStore{Store: st, fail: map[string]error{}}
	cfg := auth.Config{
		AdminGroup: adminGroup, SessionIdle: sessionIdle, PasswordMinLength: 12, LockoutThreshold: 3, LockoutDuration: lockFor,
	}
	if configure != nil {
		configure(&cfg)
	}
	svc := auth.NewService(fs, clk, cfg, testkit.Logger(t))
	return &fixture{svc: svc, authz: auth.NewAuthorizer(svc, nil), store: fs, clk: clk, ctx: context.Background()}
}

func (f *fixture) user(t *testing.T, name string, groups ...string) auth.User {
	t.Helper()
	u, err := f.svc.CreateUser(f.ctx, "tester", auth.CreateUserRequest{Username: name, Password: goodPass, Groups: groups})
	if err != nil {
		t.Fatalf("create user %s: %v", name, err)
	}
	return u
}

func (f *fixture) login(t *testing.T, name string) auth.LoginResult {
	t.Helper()
	res, err := f.svc.Login(f.ctx, name, goodPass, "10.0.0.1", "test-agent")
	if err != nil {
		t.Fatalf("login %s: %v", name, err)
	}
	return res
}

func (f *fixture) audit(t *testing.T) []model.AuditEntry {
	t.Helper()
	page, err := f.store.ListAudit(f.ctx, model.AuditQuery{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	return page.Items
}

func hasAudit(entries []model.AuditEntry, action, result, reason string) bool {
	for _, e := range entries {
		if e.Action != action || e.Result != result {
			continue
		}
		if reason == "" || e.Details["reason"] == reason {
			return true
		}
	}
	return false
}

func wantCode(t *testing.T, err error, code apperr.Code) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected %s error, got nil", code)
	}
	if got := apperr.CodeOf(err); got != code {
		t.Fatalf("error code = %s (%v), want %s", got, err, code)
	}
}

func TestLoginSuccessCreatesSessionAndRecordsLastLogin(t *testing.T) {
	f := newFixture(t)
	u := f.user(t, "alice", "devs")
	res, err := f.svc.Login(f.ctx, "alice", goodPass, "10.0.0.1", strings.Repeat("x", 600))
	if err != nil {
		t.Fatal(err)
	}
	if res.SessionID == "" || res.User.ID != u.ID || res.Principal.Username != "alice" || res.Principal.Admin {
		t.Fatalf("login result = %+v", res)
	}
	if res.User.LastLoginAt == nil || !res.User.LastLoginAt.Equal(testkit.Epoch) {
		t.Fatalf("last login = %v", res.User.LastLoginAt)
	}
	got, p, err := f.svc.SessionUser(f.ctx, res.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != u.ID || p.Username != "alice" || len(p.Groups) != 1 || p.Groups[0] != "devs" {
		t.Fatalf("session user = %+v %+v", got, p)
	}
	if f.svc.Config().SessionIdle != sessionIdle {
		t.Fatal("config not returned")
	}
	entries := f.audit(t)
	if !hasAudit(entries, "login", "success", "") || !hasAudit(entries, "user_create", "success", "") {
		t.Fatalf("missing audit entries: %+v", entries)
	}
}

func TestLoginRejectsUnknownWrongPasswordDisabledAndExternalUsers(t *testing.T) {
	f := newFixture(t)
	u := f.user(t, "bob")
	_, err := f.svc.Login(f.ctx, "nobody", goodPass, "", "")
	wantCode(t, err, apperr.Unauthenticated)
	_, err = f.svc.Login(f.ctx, "bob", "wrong-password", "", "")
	wantCode(t, err, apperr.Unauthenticated)
	disabled := true
	if _, err := f.svc.UpdateUser(f.ctx, "tester", u.ID, auth.UpdateUserRequest{Disabled: &disabled}); err != nil {
		t.Fatal(err)
	}
	_, err = f.svc.Login(f.ctx, "bob", goodPass, "", "")
	wantCode(t, err, apperr.Unauthenticated)
	if _, err := f.store.Store.CreateUser(f.ctx, auth.User{Username: "oidc-user", Source: auth.SourceOIDC, Status: auth.StatusActive, CreatedAt: testkit.Epoch, UpdatedAt: testkit.Epoch}); err != nil {
		t.Fatal(err)
	}
	_, err = f.svc.Login(f.ctx, "oidc-user", goodPass, "", "")
	wantCode(t, err, apperr.Unauthenticated)
	entries := f.audit(t)
	for _, reason := range []string{"unknown_user", "bad_password", "inactive"} {
		if !hasAudit(entries, "login", "failure", reason) {
			t.Errorf("no login failure audit with reason %s", reason)
		}
	}
}

func TestLoginLocksAccountAfterThresholdAndUnlocksAfterDuration(t *testing.T) {
	f := newFixture(t)
	f.user(t, "carol")
	for i := 0; i < 2; i++ {
		_, err := f.svc.Login(f.ctx, "carol", "wrong-password", "", "")
		wantCode(t, err, apperr.Unauthenticated)
	}
	u, err := f.svc.GetUser(f.ctx, mustUserID(t, f, "carol"))
	if err != nil {
		t.Fatal(err)
	}
	if u.FailedLogins != 2 || u.LockedUntil != nil {
		t.Fatalf("after two failures = %+v", u)
	}
	_, err = f.svc.Login(f.ctx, "carol", "wrong-password", "", "")
	wantCode(t, err, apperr.Unauthenticated)
	_, err = f.svc.Login(f.ctx, "carol", goodPass, "", "")
	wantCode(t, err, apperr.AccountLocked)
	f.clk.Advance(lockFor - time.Second)
	_, err = f.svc.Login(f.ctx, "carol", goodPass, "", "")
	wantCode(t, err, apperr.AccountLocked)
	f.clk.Advance(time.Second)
	res := f.login(t, "carol")
	if res.User.FailedLogins != 0 || res.User.LockedUntil != nil {
		t.Fatalf("lockout not cleared: %+v", res.User)
	}
}

func TestConcurrentWrongPasswordsStillLockTheAccount(t *testing.T) {
	f := newFixture(t)
	f.user(t, "cora")
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = f.svc.Login(f.ctx, "cora", "wrong-password", "", "")
		}()
	}
	wg.Wait()
	_, err := f.svc.Login(f.ctx, "cora", goodPass, "", "")
	wantCode(t, err, apperr.AccountLocked)
}

func TestLoginSuccessDoesNotUndoConcurrentChanges(t *testing.T) {
	f := newFixture(t)
	f.user(t, "cleo")
	u, err := f.store.Store.GetUserByName(f.ctx, "cleo")
	if err != nil {
		t.Fatal(err)
	}
	now := f.clk.Now()
	disabled := u
	disabled.Status = model.StatusDisabled
	if err := f.store.Store.UpdateUser(f.ctx, disabled); err != nil {
		t.Fatal(err)
	}
	ok, err := f.store.Store.RecordLoginSuccess(f.ctx, u.ID, u.PasswordHash, now)
	if err != nil || ok {
		t.Fatalf("disabled account recorded a login: %v %v", ok, err)
	}
	reset := u
	reset.PasswordHash = "other-hash"
	if err := f.store.Store.UpdateUser(f.ctx, reset); err != nil {
		t.Fatal(err)
	}
	ok, err = f.store.Store.RecordLoginSuccess(f.ctx, u.ID, u.PasswordHash, now)
	if err != nil || ok {
		t.Fatalf("stale password hash recorded a login: %v %v", ok, err)
	}
	after, err := f.store.Store.GetUserByName(f.ctx, "cleo")
	if err != nil {
		t.Fatal(err)
	}
	if after.PasswordHash != "other-hash" || after.LastLoginAt != nil {
		t.Fatalf("account overwritten: %+v", after)
	}
	if err := f.store.Store.RecordLoginFailure(f.ctx, 1<<40, 3, now, now); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("missing user = %v", err)
	}
}

func mustUserID(t *testing.T, f *fixture, name string) int64 {
	t.Helper()
	u, err := f.store.Store.GetUserByName(f.ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	return u.ID
}

func TestSessionTouchIdleExpiryAndLogout(t *testing.T) {
	f := newFixture(t)
	f.user(t, "dave")
	res := f.login(t, "dave")
	f.clk.Advance(30 * time.Second)
	if _, _, err := f.svc.SessionUser(f.ctx, res.SessionID); err != nil {
		t.Fatal(err)
	}
	f.clk.Advance(40 * time.Minute)
	if _, _, err := f.svc.SessionUser(f.ctx, res.SessionID); err != nil {
		t.Fatal(err)
	}
	f.clk.Advance(40 * time.Minute)
	if _, _, err := f.svc.SessionUser(f.ctx, res.SessionID); err != nil {
		t.Fatalf("touched session expired early: %v", err)
	}
	f.clk.Advance(sessionIdle)
	_, _, err := f.svc.SessionUser(f.ctx, res.SessionID)
	wantCode(t, err, apperr.Unauthenticated)
	_, _, err = f.svc.SessionUser(f.ctx, res.SessionID)
	wantCode(t, err, apperr.Unauthenticated)
	second := f.login(t, "dave")
	if err := f.svc.Logout(f.ctx, second.SessionID); err != nil {
		t.Fatal(err)
	}
	_, _, err = f.svc.SessionUser(f.ctx, second.SessionID)
	wantCode(t, err, apperr.Unauthenticated)
	_, _, err = f.svc.SessionUser(f.ctx, "unknown-session")
	wantCode(t, err, apperr.Unauthenticated)
}

func TestSessionAbsoluteLifetime(t *testing.T) {
	f := newFixtureWith(t, func(c *auth.Config) { c.SessionMaxAge = 3 * time.Hour })
	f.user(t, "maxine")
	res := f.login(t, "maxine")
	for range 5 {
		f.clk.Advance(35 * time.Minute)
		if _, _, err := f.svc.SessionUser(f.ctx, res.SessionID); err != nil {
			t.Fatalf("active session ended before its maximum age: %v", err)
		}
	}
	stored, err := f.store.Store.GetSession(f.ctx, auth.HashSecret(res.SessionID))
	testkit.NoErr(t, err, "get session")
	if want := stored.CreatedAt.Add(3 * time.Hour); !stored.ExpiresAt.Equal(want) {
		t.Fatalf("expiry = %v, want capped at %v", stored.ExpiresAt, want)
	}
	f.clk.Advance(30 * time.Minute)
	_, _, err = f.svc.SessionUser(f.ctx, res.SessionID)
	wantCode(t, err, apperr.Unauthenticated)
	if _, err := f.store.Store.GetSession(f.ctx, auth.HashSecret(res.SessionID)); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("expired session kept: %v", err)
	}
}

func TestSessionOfDisabledUserIsRejected(t *testing.T) {
	f := newFixture(t)
	u := f.user(t, "erin")
	res := f.login(t, "erin")
	stored, err := f.store.Store.GetUser(f.ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	stored.Status = auth.StatusDisabled
	if err := f.store.Store.UpdateUser(f.ctx, stored); err != nil {
		t.Fatal(err)
	}
	_, _, err = f.svc.SessionUser(f.ctx, res.SessionID)
	wantCode(t, err, apperr.Unauthenticated)
	if _, err := f.store.Store.GetSession(f.ctx, auth.HashSecret(res.SessionID)); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("sessions of disabled user kept: %v", err)
	}
}

func TestDisablingUserKillsSessionsAndReenableRestoresLogin(t *testing.T) {
	f := newFixture(t)
	u := f.user(t, "frank")
	res := f.login(t, "frank")
	yes, no := true, false
	got, err := f.svc.UpdateUser(f.ctx, "tester", u.ID, auth.UpdateUserRequest{Disabled: &yes})
	if err != nil || got.Status != auth.StatusDisabled {
		t.Fatalf("disable = %+v %v", got, err)
	}
	_, _, err = f.svc.SessionUser(f.ctx, res.SessionID)
	wantCode(t, err, apperr.Unauthenticated)
	if _, err := f.svc.UpdateUser(f.ctx, "tester", u.ID, auth.UpdateUserRequest{Disabled: &no}); err != nil {
		t.Fatal(err)
	}
	f.login(t, "frank")
	entries := f.audit(t)
	if !hasAudit(entries, "user_disable", "success", "") || !hasAudit(entries, "user_update", "success", "") {
		t.Fatal("missing user audit entries")
	}
}

func TestChangePasswordRules(t *testing.T) {
	f := newFixture(t)
	u, err := f.svc.CreateUser(f.ctx, "tester", auth.CreateUserRequest{Username: "gina", Password: goodPass, MustChangePassword: true})
	if err != nil {
		t.Fatal(err)
	}
	res := f.login(t, "gina")
	if !res.User.MustChangePassword {
		t.Fatal("must change password not reported at login")
	}
	wantCode(t, f.svc.ChangePassword(f.ctx, u.ID, "", "not-the-password", otherPass), apperr.Invalid)
	wantCode(t, f.svc.ChangePassword(f.ctx, u.ID, "", goodPass, goodPass), apperr.Invalid)
	wantCode(t, f.svc.ChangePassword(f.ctx, u.ID, "", goodPass, "short"), apperr.Invalid)
	wantCode(t, f.svc.ChangePassword(f.ctx, 999999, "", goodPass, otherPass), apperr.NotFound)
	other := f.login(t, "gina")
	if err := f.svc.ChangePassword(f.ctx, u.ID, res.SessionID, goodPass, otherPass); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.svc.SessionUser(f.ctx, res.SessionID); err != nil {
		t.Fatalf("current session was ended: %v", err)
	}
	if _, _, err := f.svc.SessionUser(f.ctx, other.SessionID); err == nil {
		t.Fatal("other session survived the password change")
	}
	after, err := f.svc.Login(f.ctx, "gina", otherPass, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if after.User.MustChangePassword {
		t.Fatal("must change password flag kept")
	}
	ext, err := f.store.Store.CreateUser(f.ctx, auth.User{Username: "ext", Source: auth.SourceOIDC, Status: auth.StatusActive, CreatedAt: testkit.Epoch, UpdatedAt: testkit.Epoch})
	if err != nil {
		t.Fatal(err)
	}
	wantCode(t, f.svc.ChangePassword(f.ctx, ext.ID, "", goodPass, otherPass), apperr.Invalid)
	if !hasAudit(f.audit(t), "password_change", "success", "") {
		t.Fatal("password change not audited")
	}
}

func TestCreateTokenValidation(t *testing.T) {
	f := newFixture(t)
	u := f.user(t, "hank", "devs")
	who := f.login(t, "hank").Principal
	read := []engine.Action{engine.ActionRead}
	cases := map[string]struct {
		who  engine.Principal
		req  auth.CreateTokenRequest
		code apperr.Code
	}{
		"anonymous":      {engine.Anonymous(), auth.CreateTokenRequest{Name: "t", Scopes: read}, apperr.Forbidden},
		"via token":      {engine.Principal{UserID: u.ID, Username: "hank", ViaToken: true}, auth.CreateTokenRequest{Name: "t", Scopes: read}, apperr.Forbidden},
		"blank name":     {who, auth.CreateTokenRequest{Name: "  ", Scopes: read}, apperr.Invalid},
		"long name":      {who, auth.CreateTokenRequest{Name: strings.Repeat("n", 129), Scopes: read}, apperr.Invalid},
		"no scopes":      {who, auth.CreateTokenRequest{Name: "t"}, apperr.Invalid},
		"admin scope":    {who, auth.CreateTokenRequest{Name: "t", Scopes: []engine.Action{engine.ActionAdmin}}, apperr.Invalid},
		"too long":       {who, auth.CreateTokenRequest{Name: "t", Scopes: read, ExpiresIn: 366 * 24 * time.Hour}, apperr.Invalid},
		"foreign group":  {who, auth.CreateTokenRequest{Name: "t", Scopes: read, OwnerGroup: "ops"}, apperr.Forbidden},
		"group too long": {who, auth.CreateTokenRequest{Name: "t", Scopes: read, OwnerGroup: "devs", ExpiresIn: 400 * 24 * time.Hour}, apperr.Invalid},
	}
	for name, c := range cases {
		_, _, err := f.svc.CreateToken(f.ctx, c.who, c.req)
		if apperr.CodeOf(err) != c.code {
			t.Errorf("%s: got %v, want %s", name, err, c.code)
		}
	}
}

func TestCreateTokenDefaultsAndLimits(t *testing.T) {
	f := newFixture(t)
	f.user(t, "ivy", "devs")
	who := f.login(t, "ivy").Principal
	secret, tok, err := f.svc.CreateToken(f.ctx, who, auth.CreateTokenRequest{
		Name: " ci ", Scopes: []engine.Action{engine.ActionWrite, engine.ActionRead, engine.ActionWrite}, Repositories: []string{"r1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !auth.LooksLikeToken(secret) || tok.DisplayPrefix != secret[:8] || tok.Name != "ci" {
		t.Fatalf("token = %+v secret %q", tok, secret)
	}
	if len(tok.Scopes) != 2 || tok.Scopes[0] != engine.ActionRead || tok.Scopes[1] != engine.ActionWrite {
		t.Fatalf("scopes = %v", tok.Scopes)
	}
	if !tok.ExpiresAt.Equal(testkit.Epoch.Add(90*24*time.Hour)) || tok.OwnerUserID == nil || *tok.OwnerUserID != who.UserID || tok.CreatedBy != "ivy" {
		t.Fatalf("personal token = %+v", tok)
	}
	_, maxTok, err := f.svc.CreateToken(f.ctx, who, auth.CreateTokenRequest{Name: "max", Scopes: []engine.Action{engine.ActionRead}, ExpiresIn: 365 * 24 * time.Hour})
	if err != nil || !maxTok.ExpiresAt.Equal(testkit.Epoch.Add(365*24*time.Hour)) {
		t.Fatalf("max token = %+v %v", maxTok, err)
	}
	_, groupTok, err := f.svc.CreateToken(f.ctx, who, auth.CreateTokenRequest{Name: "grp", Scopes: []engine.Action{engine.ActionRead}, OwnerGroup: "devs"})
	if err != nil {
		t.Fatal(err)
	}
	if groupTok.OwnerGroup != "devs" || groupTok.OwnerUserID != nil || !groupTok.ExpiresAt.Equal(testkit.Epoch.Add(365*24*time.Hour)) {
		t.Fatalf("group token = %+v", groupTok)
	}
	list, err := f.svc.ListTokens(f.ctx, who)
	if err != nil || len(list) != 3 {
		t.Fatalf("list = %d %v", len(list), err)
	}
	if !hasAudit(f.audit(t), "token_create", "success", "") {
		t.Fatal("token creation not audited")
	}
}

func TestTokenPrincipalLifecycleAndCache(t *testing.T) {
	f := newFixture(t)
	f.user(t, "jack", "devs")
	who := f.login(t, "jack").Principal
	_, err := f.svc.TokenPrincipal(f.ctx, "not-a-token")
	wantCode(t, err, apperr.Unauthenticated)
	unknown, err := auth.NewTokenSecret()
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.svc.TokenPrincipal(f.ctx, unknown)
	wantCode(t, err, apperr.Unauthenticated)
	secret, tok, err := f.svc.CreateToken(f.ctx, who, auth.CreateTokenRequest{
		Name: "ci", Scopes: []engine.Action{engine.ActionWrite}, Repositories: []string{"r1"}, ExpiresIn: 24 * time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.svc.TokenPrincipal(f.ctx, secret)
	if err != nil {
		t.Fatal(err)
	}
	if !p.ViaToken || p.Username != "jack" || len(p.TokenScopes) != 1 || p.TokenScopes[0] != engine.ActionWrite || len(p.TokenRepos) != 1 {
		t.Fatalf("principal = %+v", p)
	}
	stored, err := f.store.Store.GetToken(f.ctx, tok.ID)
	if err != nil || stored.LastUsedAt == nil {
		t.Fatalf("last used not recorded: %+v %v", stored, err)
	}
	if err := f.store.Store.RevokeToken(f.ctx, tok.ID, f.clk.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.TokenPrincipal(f.ctx, secret); err != nil {
		t.Fatalf("cached principal not used: %v", err)
	}
	f.clk.Advance(31 * time.Second)
	_, err = f.svc.TokenPrincipal(f.ctx, secret)
	wantCode(t, err, apperr.Unauthenticated)
	expiring, _, err := f.svc.CreateToken(f.ctx, who, auth.CreateTokenRequest{Name: "short", Scopes: []engine.Action{engine.ActionRead}, ExpiresIn: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.TokenPrincipal(f.ctx, expiring); err != nil {
		t.Fatal(err)
	}
	f.clk.Advance(2 * time.Hour)
	_, err = f.svc.TokenPrincipal(f.ctx, expiring)
	wantCode(t, err, apperr.Unauthenticated)
}

func TestTokenPrincipalForGroupTokensAndDisabledOwners(t *testing.T) {
	f := newFixture(t)
	owner := f.user(t, "kate", "devs", adminGroup)
	who := f.login(t, "kate").Principal
	if !who.Admin {
		t.Fatal("admin group member is not admin")
	}
	devSecret, _, err := f.svc.CreateToken(f.ctx, who, auth.CreateTokenRequest{Name: "dev", Scopes: []engine.Action{engine.ActionRead}, OwnerGroup: "devs"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.svc.TokenPrincipal(f.ctx, devSecret)
	if err != nil {
		t.Fatal(err)
	}
	if p.Username != "group:devs" || p.Admin || len(p.Groups) != 1 || p.Groups[0] != "devs" || !p.ViaToken {
		t.Fatalf("group principal = %+v", p)
	}
	adminSecret, _, err := f.svc.CreateToken(f.ctx, who, auth.CreateTokenRequest{Name: "adm", Scopes: []engine.Action{engine.ActionRead}, OwnerGroup: adminGroup})
	if err != nil {
		t.Fatal(err)
	}
	if p, err := f.svc.TokenPrincipal(f.ctx, adminSecret); err != nil || !p.Admin {
		t.Fatalf("admin group token = %+v %v", p, err)
	}
	personal, _, err := f.svc.CreateToken(f.ctx, who, auth.CreateTokenRequest{Name: "me", Scopes: []engine.Action{engine.ActionRead}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.TokenPrincipal(f.ctx, personal); err != nil {
		t.Fatal(err)
	}
	yes := true
	if _, err := f.svc.UpdateUser(f.ctx, "tester", owner.ID, auth.UpdateUserRequest{Disabled: &yes}); err != nil {
		t.Fatal(err)
	}
	_, err = f.svc.TokenPrincipal(f.ctx, personal)
	wantCode(t, err, apperr.Unauthenticated)
}

func TestRevokeTokenOwnership(t *testing.T) {
	f := newFixture(t)
	f.user(t, "liam", "devs")
	f.user(t, "mia", "devs")
	f.user(t, "noah")
	f.user(t, "root", adminGroup)
	liam := f.login(t, "liam").Principal
	mia := f.login(t, "mia").Principal
	noah := f.login(t, "noah").Principal
	root := f.login(t, "root").Principal
	read := []engine.Action{engine.ActionRead}
	secret, personal, err := f.svc.CreateToken(f.ctx, liam, auth.CreateTokenRequest{Name: "p", Scopes: read})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.TokenPrincipal(f.ctx, secret); err != nil {
		t.Fatal(err)
	}
	_, group, err := f.svc.CreateToken(f.ctx, liam, auth.CreateTokenRequest{Name: "g", Scopes: read, OwnerGroup: "devs"})
	if err != nil {
		t.Fatal(err)
	}
	_, other, err := f.svc.CreateToken(f.ctx, liam, auth.CreateTokenRequest{Name: "o", Scopes: read})
	if err != nil {
		t.Fatal(err)
	}
	wantCode(t, f.svc.RevokeToken(f.ctx, noah, personal.ID), apperr.NotFound)
	wantCode(t, f.svc.RevokeToken(f.ctx, mia, personal.ID), apperr.NotFound)
	if err := f.svc.RevokeToken(f.ctx, liam, personal.ID); err != nil {
		t.Fatal(err)
	}
	_, err = f.svc.TokenPrincipal(f.ctx, secret)
	wantCode(t, err, apperr.Unauthenticated)
	wantCode(t, f.svc.RevokeToken(f.ctx, liam, personal.ID), apperr.NotFound)
	if err := f.svc.RevokeToken(f.ctx, mia, group.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.RevokeToken(f.ctx, root, other.ID); err != nil {
		t.Fatal(err)
	}
	wantCode(t, f.svc.RevokeToken(f.ctx, root, 999999), apperr.NotFound)
	if !hasAudit(f.audit(t), "token_revoke", "success", "") {
		t.Fatal("revocation not audited")
	}
}

func TestCreateUserValidation(t *testing.T) {
	f := newFixture(t)
	cases := map[string]auth.CreateUserRequest{
		"empty username": {Username: " ", Password: goodPass},
		"bad characters": {Username: "bad name", Password: goodPass},
		"leading dot":    {Username: ".alice", Password: goodPass},
		"long username":  {Username: strings.Repeat("u", 129), Password: goodPass},
		"short password": {Username: "alice", Password: "short"},
		"bad group":      {Username: "alice", Password: goodPass, Groups: []string{"bad group"}},
	}
	for name, req := range cases {
		_, err := f.svc.CreateUser(f.ctx, "tester", req)
		if !apperr.Is(err, apperr.Invalid) {
			t.Errorf("%s: got %v", name, err)
		}
	}
	u, err := f.svc.CreateUser(f.ctx, "tester", auth.CreateUserRequest{
		Username: " olivia ", Password: goodPass, DisplayName: "Olivia", Email: "o@example.com", Groups: []string{"ops", "devs", "ops"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if u.Username != "olivia" || u.Source != auth.SourceLocal || u.Status != auth.StatusActive || strings.Join(u.Groups, ",") != "devs,ops" {
		t.Fatalf("created = %+v", u)
	}
	_, err = f.svc.CreateUser(f.ctx, "tester", auth.CreateUserRequest{Username: "olivia", Password: goodPass})
	wantCode(t, err, apperr.Conflict)
	if !hasAudit(f.audit(t), "user_create", "failure", "duplicate") {
		t.Fatal("duplicate not audited")
	}
}

func TestUpdateUserFieldsAndGroups(t *testing.T) {
	f := newFixture(t)
	u := f.user(t, "paul", "devs")
	name, email := "Paul P", "paul@example.com"
	groups := []string{"ops", " qa "}
	got, err := f.svc.UpdateUser(f.ctx, "tester", u.ID, auth.UpdateUserRequest{DisplayName: &name, Email: &email, Groups: &groups})
	if err != nil {
		t.Fatal(err)
	}
	if got.DisplayName != name || got.Email != email || strings.Join(got.Groups, ",") != "ops,qa" {
		t.Fatalf("updated = %+v", got)
	}
	reloaded, err := f.svc.GetUser(f.ctx, u.ID)
	if err != nil || strings.Join(reloaded.Groups, ",") != "ops,qa" || reloaded.Email != email {
		t.Fatalf("reloaded = %+v %v", reloaded, err)
	}
	bad := []string{"no spaces allowed"}
	_, err = f.svc.UpdateUser(f.ctx, "tester", u.ID, auth.UpdateUserRequest{Groups: &bad})
	wantCode(t, err, apperr.Invalid)
	_, err = f.svc.UpdateUser(f.ctx, "tester", 999999, auth.UpdateUserRequest{})
	wantCode(t, err, apperr.NotFound)
}

func TestResetPasswordKillsSessionsAndClearsLockout(t *testing.T) {
	f := newFixture(t)
	u := f.user(t, "quinn")
	res := f.login(t, "quinn")
	for i := 0; i < 3; i++ {
		_, _ = f.svc.Login(f.ctx, "quinn", "wrong-password", "", "")
	}
	wantCode(t, f.svc.ResetPassword(f.ctx, "tester", u.ID, "short"), apperr.Invalid)
	wantCode(t, f.svc.ResetPassword(f.ctx, "tester", 999999, otherPass), apperr.NotFound)
	if err := f.svc.ResetPassword(f.ctx, "tester", u.ID, otherPass); err != nil {
		t.Fatal(err)
	}
	_, _, err := f.svc.SessionUser(f.ctx, res.SessionID)
	wantCode(t, err, apperr.Unauthenticated)
	after, err := f.svc.Login(f.ctx, "quinn", otherPass, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !after.User.MustChangePassword {
		t.Fatal("reset must require a password change")
	}
	ext, err := f.store.Store.CreateUser(f.ctx, auth.User{Username: "ext", Source: auth.SourceOIDC, Status: auth.StatusActive, CreatedAt: testkit.Epoch, UpdatedAt: testkit.Epoch})
	if err != nil {
		t.Fatal(err)
	}
	wantCode(t, f.svc.ResetPassword(f.ctx, "tester", ext.ID, otherPass), apperr.Invalid)
	if !hasAudit(f.audit(t), "password_reset", "success", "") {
		t.Fatal("reset not audited")
	}
}

func TestListUsersAndGroupNames(t *testing.T) {
	f := newFixture(t)
	f.user(t, "ann", "devs")
	f.user(t, "ben", "ops")
	f.user(t, "cid")
	names, err := f.svc.ListGroupNames(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(names, ",") != "devs,ops,pkg-admins" {
		t.Fatalf("groups = %v", names)
	}
	f.user(t, "dan", adminGroup)
	names, err = f.svc.ListGroupNames(f.ctx)
	if err != nil || strings.Join(names, ",") != "devs,ops,pkg-admins" {
		t.Fatalf("groups with admin member = %v %v", names, err)
	}
	page, err := f.svc.ListUsers(f.ctx, "", "", 2)
	if err != nil || len(page.Items) != 2 || page.NextCursor == "" {
		t.Fatalf("first page = %+v %v", page, err)
	}
	next, err := f.svc.ListUsers(f.ctx, "", page.NextCursor, 2)
	if err != nil || len(next.Items) != 2 || next.Items[0].Username != "cid" {
		t.Fatalf("second page = %+v %v", next, err)
	}
	filtered, err := f.svc.ListUsers(f.ctx, "BE", "", 0)
	if err != nil || len(filtered.Items) != 1 || filtered.Items[0].Username != "ben" {
		t.Fatalf("filtered = %+v %v", filtered, err)
	}
}

func TestGroupMembership(t *testing.T) {
	f := newFixture(t)
	ann := f.user(t, "ann", "devs")
	ben := f.user(t, "ben")
	me := f.user(t, "me", adminGroup)
	ext, err := f.store.Store.CreateUser(f.ctx, auth.User{Username: "ext", Source: auth.SourceOIDC, Status: auth.StatusActive, CreatedAt: testkit.Epoch, UpdatedAt: testkit.Epoch})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.Store.SetUserGroups(f.ctx, ext.ID, []string{"devs"}); err != nil {
		t.Fatal(err)
	}
	actor := model.Principal{UserID: me.ID, Username: "me", Admin: true}
	for range 2 {
		if err := f.svc.SetGroupMember(f.ctx, actor, " devs ", ben.ID, true); err != nil {
			t.Fatal(err)
		}
	}
	members, truncated, err := f.svc.GroupMembers(f.ctx, "devs")
	if err != nil || truncated || len(members) != 3 || members[0].Username != "ann" || members[1].Username != "ben" || members[2].Source != auth.SourceOIDC {
		t.Fatalf("members = %+v %v %v", members, truncated, err)
	}
	summaries, err := f.svc.GroupSummaries(f.ctx)
	if err != nil || len(summaries) != 2 || summaries[0] != (auth.GroupSummary{Name: "devs", Members: 3}) || summaries[1] != (auth.GroupSummary{Name: adminGroup, Members: 1, Admin: true}) {
		t.Fatalf("summaries = %+v %v", summaries, err)
	}
	wantCode(t, f.svc.SetGroupMember(f.ctx, actor, "devs", ext.ID, false), apperr.Invalid)
	wantCode(t, f.svc.SetGroupMember(f.ctx, actor, adminGroup, me.ID, false), apperr.Invalid)
	wantCode(t, f.svc.SetGroupMember(f.ctx, actor, "bad group", ann.ID, true), apperr.Invalid)
	wantCode(t, f.svc.SetGroupMember(f.ctx, actor, "", ann.ID, true), apperr.Invalid)
	wantCode(t, f.svc.SetGroupMember(f.ctx, actor, "devs", 999999, true), apperr.NotFound)
	for range 2 {
		if err := f.svc.SetGroupMember(f.ctx, actor, "devs", ann.ID, false); err != nil {
			t.Fatal(err)
		}
	}
	got, err := f.svc.GetUser(f.ctx, ann.ID)
	if err != nil || len(got.Groups) != 0 {
		t.Fatalf("ann = %+v %v", got, err)
	}
	if !hasAudit(f.audit(t), "group_member_add", "success", "") || !hasAudit(f.audit(t), "group_member_remove", "success", "") {
		t.Fatal("membership changes not audited")
	}
	f.store.fail["CountGroupMembers"] = errors.New("boom")
	if _, err := f.svc.GroupSummaries(f.ctx); err == nil {
		t.Fatal("summaries ignored a store error")
	}
	f.store.fail["ListGroupNames"] = errors.New("boom")
	if _, err := f.svc.GroupSummaries(f.ctx); err == nil {
		t.Fatal("summaries ignored a store error")
	}
}

func TestEnsureAdminIsIdempotent(t *testing.T) {
	f := newFixture(t)
	created, err := f.svc.EnsureAdmin(f.ctx, "admin", goodPass)
	if err != nil || !created {
		t.Fatalf("first ensure = %v %v", created, err)
	}
	created, err = f.svc.EnsureAdmin(f.ctx, "admin", otherPass)
	if err != nil || created {
		t.Fatalf("second ensure = %v %v", created, err)
	}
	res := f.login(t, "admin")
	if !res.Principal.Admin || !res.User.MustChangePassword {
		t.Fatalf("bootstrapped admin = %+v", res)
	}
	f.store.fail["GetUserByName"] = errInjected
	if _, err := f.svc.EnsureAdmin(f.ctx, "other", goodPass); !errors.Is(err, errInjected) {
		t.Fatalf("store failure hidden: %v", err)
	}
}

func repo(name string, vis engine.Visibility) engine.Repository {
	return engine.Repository{Name: name, Format: model.FormatMaven, Type: engine.TypeHosted, Config: engine.RepoConfig{Visibility: vis}}
}

func TestAuthorizerVisibilityAndAnonymous(t *testing.T) {
	f := newFixture(t)
	pub, hidden, priv := repo("pub", engine.VisibilityPublic), repo("hid", engine.VisibilityHidden), repo("priv", engine.VisibilityPrivate)
	anon := engine.Anonymous()
	user := engine.Principal{UserID: 1, Username: "u"}
	admin := engine.Principal{UserID: 2, Username: "a", Admin: true}
	if !f.authz.Can(f.ctx, anon, pub, "x", engine.ActionRead) || !f.authz.Can(f.ctx, anon, hidden, "x", engine.ActionRead) {
		t.Fatal("public and hidden repositories must be readable")
	}
	if f.authz.Can(f.ctx, anon, priv, "x", engine.ActionRead) || f.authz.Can(f.ctx, anon, pub, "x", engine.ActionWrite) {
		t.Fatal("anonymous must not read private or write")
	}
	if f.authz.Can(f.ctx, user, priv, "x", engine.ActionRead) || f.authz.Can(f.ctx, user, pub, "x", engine.ActionWrite) {
		t.Fatal("user without grants allowed")
	}
	if !f.authz.Can(f.ctx, admin, priv, "x", engine.ActionDelete) || !f.authz.IsRepoAdmin(f.ctx, admin, priv) {
		t.Fatal("admin denied")
	}
	if f.authz.IsRepoAdmin(f.ctx, user, pub) {
		t.Fatal("user is repo admin")
	}
	adminToken := admin
	adminToken.ViaToken = true
	adminToken.TokenScopes = []engine.Action{engine.ActionRead}
	if f.authz.Can(f.ctx, adminToken, priv, "x", engine.ActionWrite) {
		t.Fatal("read scoped admin token allowed to write")
	}
	if !f.authz.Can(f.ctx, adminToken, priv, "x", engine.ActionRead) {
		t.Fatal("read scoped admin token denied read")
	}
	if f.authz.IsRepoAdmin(f.ctx, adminToken, priv) || auth.ActsAsAdmin(adminToken) {
		t.Fatal("read scoped admin token administers")
	}
	fullToken := adminToken
	fullToken.TokenScopes = []engine.Action{engine.ActionRead, engine.ActionWrite, engine.ActionDelete}
	if !f.authz.IsRepoAdmin(f.ctx, fullToken, priv) || !auth.ActsAsAdmin(fullToken) {
		t.Fatal("full admin token does not administer")
	}
	fullToken.TokenRepos = []string{"priv"}
	if !f.authz.IsRepoAdmin(f.ctx, fullToken, priv) || f.authz.IsRepoAdmin(f.ctx, fullToken, pub) || auth.ActsAsAdmin(fullToken) {
		t.Fatal("repository restricted admin token administers outside its repositories or the platform")
	}
	adminToken.TokenRepos = []string{"pub"}
	if f.authz.Can(f.ctx, adminToken, priv, "x", engine.ActionRead) {
		t.Fatal("repository restricted token allowed on other repository")
	}
}

func TestAuthorizerGrants(t *testing.T) {
	f := newFixture(t)
	priv := repo("priv", engine.VisibilityPrivate)
	other := repo("other", engine.VisibilityPrivate)
	alice := engine.Principal{UserID: 1, Username: "alice", Groups: []string{"devs"}}
	bob := engine.Principal{UserID: 2, Username: "bob"}
	mustGrant := func(req auth.CreateGrantRequest) auth.Grant {
		g, err := f.authz.CreateGrant(f.ctx, "root", req)
		if err != nil {
			t.Fatalf("grant %+v: %v", req, err)
		}
		return g
	}
	mustGrant(auth.CreateGrantRequest{SubjectType: auth.SubjectGroup, Subject: "devs", Repository: "priv", Action: engine.ActionWrite})
	mustGrant(auth.CreateGrantRequest{SubjectType: auth.SubjectUser, Subject: " bob ", RepositoryFormat: "maven", PathPrefix: "com/acme/", Action: engine.ActionDelete})
	if !f.authz.Can(f.ctx, alice, priv, "a/b", engine.ActionWrite) || !f.authz.Can(f.ctx, alice, priv, "a/b", engine.ActionRead) {
		t.Fatal("group write grant must allow write and read")
	}
	if f.authz.Can(f.ctx, alice, priv, "a/b", engine.ActionDelete) || f.authz.Can(f.ctx, alice, other, "a/b", engine.ActionWrite) {
		t.Fatal("group grant too broad")
	}
	if !f.authz.Can(f.ctx, bob, other, "com/acme/lib/1.0/x.jar", engine.ActionDelete) || !f.authz.Can(f.ctx, bob, priv, "com/acme/x", engine.ActionRead) {
		t.Fatal("user path grant denied inside prefix")
	}
	if f.authz.Can(f.ctx, bob, priv, "org/other/x", engine.ActionDelete) {
		t.Fatal("user path grant allowed outside prefix")
	}
	if !f.authz.Can(f.ctx, bob, priv, "", engine.ActionDelete) {
		t.Fatal("empty path must match a prefix grant")
	}
	if f.authz.Can(f.ctx, bob, priv, "com/acme/x", engine.ActionWrite) {
		t.Fatal("delete grant must not imply write")
	}
	carol := engine.Principal{UserID: 3, Username: "carol"}
	mustGrant(auth.CreateGrantRequest{SubjectType: auth.SubjectUser, Subject: "carol", Repository: "priv", PathPrefix: "com/carol/", Action: engine.ActionAdmin})
	if f.authz.IsRepoAdmin(f.ctx, carol, priv) || !f.authz.Can(f.ctx, carol, priv, "com/carol/x", engine.ActionAdmin) {
		t.Fatal("a path-limited admin grant must not make a repository administrator")
	}
	tokenAlice := alice
	tokenAlice.ViaToken = true
	tokenAlice.TokenScopes = []engine.Action{engine.ActionRead}
	if f.authz.Can(f.ctx, tokenAlice, priv, "a", engine.ActionWrite) || !f.authz.Can(f.ctx, tokenAlice, priv, "a", engine.ActionRead) {
		t.Fatal("token scope not applied on top of grants")
	}
	grants, err := f.authz.ListGrants(f.ctx)
	if err != nil || len(grants) != 3 || grants[1].Subject != "bob" {
		t.Fatalf("grants = %+v %v", grants, err)
	}
	if err := f.authz.DeleteGrant(f.ctx, "root", grants[0].ID); err != nil {
		t.Fatal(err)
	}
	if f.authz.Can(f.ctx, alice, priv, "a/b", engine.ActionWrite) {
		t.Fatal("deleted grant still effective")
	}
	wantCode(t, f.authz.DeleteGrant(f.ctx, "root", grants[0].ID), apperr.NotFound)
	entries := f.audit(t)
	if !hasAudit(entries, "grant_create", "success", "") || !hasAudit(entries, "grant_delete", "success", "") {
		t.Fatal("grant changes not audited")
	}
}

func TestCreateGrantValidation(t *testing.T) {
	f := newFixture(t)
	cases := map[string]auth.CreateGrantRequest{
		"subject type":     {SubjectType: "role", Subject: "x", Action: engine.ActionRead},
		"blank subject":    {SubjectType: auth.SubjectUser, Subject: " ", Action: engine.ActionRead},
		"bad action":       {SubjectType: auth.SubjectUser, Subject: "x", Action: "publish"},
		"absolute prefix":  {SubjectType: auth.SubjectUser, Subject: "x", Action: engine.ActionRead, PathPrefix: "/com"},
		"traversal prefix": {SubjectType: auth.SubjectUser, Subject: "x", Action: engine.ActionRead, PathPrefix: "com/../x"},
	}
	for name, req := range cases {
		if _, err := f.authz.CreateGrant(f.ctx, "root", req); !apperr.Is(err, apperr.Invalid) {
			t.Errorf("%s: got %v", name, err)
		}
	}
	f.store.fail["CreateGrant"] = errInjected
	if _, err := f.authz.CreateGrant(f.ctx, "root", auth.CreateGrantRequest{SubjectType: auth.SubjectUser, Subject: "x", Action: engine.ActionAdmin}); !errors.Is(err, errInjected) {
		t.Fatalf("store failure hidden: %v", err)
	}
}

func TestAuthorizerGrantCache(t *testing.T) {
	f := newFixture(t)
	priv := repo("priv", engine.VisibilityPrivate)
	carl := engine.Principal{UserID: 3, Username: "carl"}
	if f.authz.Can(f.ctx, carl, priv, "", engine.ActionRead) {
		t.Fatal("allowed without grants")
	}
	if _, err := f.store.Store.CreateGrant(f.ctx, auth.Grant{SubjectType: auth.SubjectUser, Subject: "carl", Repository: "priv", Action: engine.ActionRead, CreatedAt: testkit.Epoch}); err != nil {
		t.Fatal(err)
	}
	if f.authz.Can(f.ctx, carl, priv, "", engine.ActionRead) {
		t.Fatal("grant cache bypassed")
	}
	f.clk.Advance(5 * time.Second)
	if !f.authz.Can(f.ctx, carl, priv, "", engine.ActionRead) {
		t.Fatal("grant cache not refreshed after ttl")
	}
	f.store.fail["ListGrants"] = errInjected
	f.authz.Invalidate()
	if !f.authz.Can(f.ctx, carl, priv, "", engine.ActionRead) {
		t.Fatal("previous grants must be used when reload fails")
	}
	fresh := auth.NewAuthorizer(f.svc, nil)
	if fresh.Can(f.ctx, carl, priv, "", engine.ActionRead) {
		t.Fatal("failed initial load must deny")
	}
}

func TestStoreFailuresPropagate(t *testing.T) {
	f := newFixture(t)
	u := f.user(t, "sam", "devs")
	res := f.login(t, "sam")
	who := res.Principal
	secret, tok, err := f.svc.CreateToken(f.ctx, who, auth.CreateTokenRequest{Name: "t", Scopes: []engine.Action{engine.ActionRead}})
	if err != nil {
		t.Fatal(err)
	}
	expect := func(op string, call func() error) {
		t.Helper()
		f.store.fail[op] = errInjected
		defer delete(f.store.fail, op)
		if err := call(); !errors.Is(err, errInjected) {
			t.Errorf("%s failure: got %v", op, err)
		}
	}
	login := func() error {
		_, err := f.svc.Login(f.ctx, "sam", goodPass, "", "")
		return err
	}
	expect("GetUserByName", login)
	expect("RecordLoginSuccess", login)
	expect("RecordLoginFailure", func() error {
		_, err := f.svc.Login(f.ctx, "sam", "wrong-password", "", "")
		return err
	})
	expect("CreateSession", login)
	expect("GetSession", func() error {
		_, _, err := f.svc.SessionUser(f.ctx, res.SessionID)
		return err
	})
	expect("GetUser", func() error {
		_, _, err := f.svc.SessionUser(f.ctx, res.SessionID)
		return err
	})
	expect("FindTokenByHash", func() error {
		_, err := f.svc.TokenPrincipal(f.ctx, secret)
		return err
	})
	expect("GetUser", func() error {
		_, err := f.svc.TokenPrincipal(f.ctx, secret)
		return err
	})
	expect("CreateToken", func() error {
		_, _, err := f.svc.CreateToken(f.ctx, who, auth.CreateTokenRequest{Name: "x", Scopes: []engine.Action{engine.ActionRead}})
		return err
	})
	expect("GetToken", func() error { return f.svc.RevokeToken(f.ctx, who, tok.ID) })
	expect("RevokeToken", func() error { return f.svc.RevokeToken(f.ctx, who, tok.ID) })
	expect("GetUser", func() error { return f.svc.ChangePassword(f.ctx, u.ID, "", goodPass, otherPass) })
	expect("UpdateUser", func() error { return f.svc.ChangePassword(f.ctx, u.ID, "", goodPass, otherPass) })
	expect("CreateUser", func() error {
		_, err := f.svc.CreateUser(f.ctx, "tester", auth.CreateUserRequest{Username: "new", Password: goodPass})
		return err
	})
	expect("SetUserGroups", func() error {
		_, err := f.svc.CreateUser(f.ctx, "tester", auth.CreateUserRequest{Username: "new2", Password: goodPass})
		return err
	})
	groups := []string{"ops"}
	yes := true
	expect("UpdateUser", func() error {
		_, err := f.svc.UpdateUser(f.ctx, "tester", u.ID, auth.UpdateUserRequest{})
		return err
	})
	expect("SetUserGroups", func() error {
		_, err := f.svc.UpdateUser(f.ctx, "tester", u.ID, auth.UpdateUserRequest{Groups: &groups})
		return err
	})
	expect("DeleteUserSessions", func() error {
		_, err := f.svc.UpdateUser(f.ctx, "tester", u.ID, auth.UpdateUserRequest{Disabled: &yes})
		return err
	})
	expect("UpdateUser", func() error { return f.svc.ResetPassword(f.ctx, "tester", u.ID, otherPass) })
	expect("DeleteUserSessions", func() error { return f.svc.ResetPassword(f.ctx, "tester", u.ID, otherPass) })
	expect("ListGroupNames", func() error {
		_, err := f.svc.ListGroupNames(f.ctx)
		return err
	})
}

func TestBestEffortWritesDoNotFailRequests(t *testing.T) {
	f := newFixture(t)
	f.user(t, "tia")
	res := f.login(t, "tia")
	secret, _, err := f.svc.CreateToken(f.ctx, res.Principal, auth.CreateTokenRequest{Name: "t", Scopes: []engine.Action{engine.ActionRead}})
	if err != nil {
		t.Fatal(err)
	}
	f.store.fail["InsertAudit"] = errInjected
	f.store.fail["TouchSession"] = errInjected
	f.store.fail["TouchToken"] = errInjected
	f.clk.Advance(2 * time.Minute)
	if _, _, err := f.svc.SessionUser(f.ctx, res.SessionID); err != nil {
		t.Fatalf("touch failure surfaced: %v", err)
	}
	if _, err := f.svc.TokenPrincipal(f.ctx, secret); err != nil {
		t.Fatalf("token touch failure surfaced: %v", err)
	}
	if _, err := f.svc.Login(f.ctx, "tia", goodPass, "", ""); err != nil {
		t.Fatalf("audit failure surfaced: %v", err)
	}
}
