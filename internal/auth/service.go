package auth

import (
	"context"
	"log/slog"
	"maps"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/obs"
)

const (
	tokenCacheTTL        = 30 * time.Second
	sessionTouchInterval = time.Minute
	personalTokenDefault = 90 * 24 * time.Hour
	personalTokenMax     = 365 * 24 * time.Hour
	groupTokenDefault    = 365 * 24 * time.Hour
	groupTokenMax        = 365 * 24 * time.Hour
	maxUsernameLength    = 128
)

type Config struct {
	AdminGroup        string
	SessionIdle       time.Duration
	SessionMaxAge     time.Duration
	PasswordMinLength int
	LockoutThreshold  int
	LockoutDuration   time.Duration
	PasswordLoginOff  bool
	EmergencyAdmin    string
	EmergencyNetworks []netip.Prefix
	SSO               SSOConfig
	Directory         Directory
	OnLogin           func(method, result string)
}

type SSOConfig struct {
	Enabled          bool
	PersonalTokenMax time.Duration
	GroupMaxAge      time.Duration
}

const (
	MethodPassword = "password"
	MethodOIDC     = "oidc"
	resultSuccess  = "success"
	resultFailure  = "failure"
)

type Service struct {
	store   Store
	clock   clock.Clock
	cfg     Config
	log     *slog.Logger
	mu      sync.Mutex
	tokens  map[string]cachedToken
	methods cachedMethods
}

type cachedToken struct {
	principal engine.Principal
	tokenID   int64
	until     time.Time
}

func NewService(s Store, c clock.Clock, cfg Config, log *slog.Logger) *Service {
	if cfg.Directory == nil {
		cfg.Directory = NoDirectory{}
	}
	return &Service{store: s, clock: c, cfg: cfg, log: log, tokens: map[string]cachedToken{}}
}

func (s *Service) observeLogin(method, result string) {
	if s.cfg.OnLogin != nil {
		s.cfg.OnLogin(method, result)
	}
}

func (s *Service) loginFailure(ctx context.Context, method, username, remote, reason string, extra map[string]any) {
	details := map[string]any{"method": method, "reason": reason}
	for k, v := range extra {
		details[k] = v
	}
	s.Audit(ctx, AuditEntry{Actor: username, RemoteAddr: remote, Action: "login", Result: resultFailure, Details: details})
	s.observeLogin(method, resultFailure)
}

func (s *Service) Config() Config {
	return s.cfg
}

func (s *Service) principalFor(u User) engine.Principal {
	return engine.Principal{
		UserID:   u.ID,
		Username: u.Username,
		Groups:   u.Groups,
		Admin:    slices.Contains(u.Groups, s.cfg.AdminGroup),
	}
}

func (s *Service) Audit(ctx context.Context, e AuditEntry) {
	if e.OccurredAt.IsZero() {
		e.OccurredAt = s.clock.Now()
	}
	if id := obs.RequestID(ctx); id != "" {
		if _, set := e.Details["request_id"]; !set {
			details := make(map[string]any, len(e.Details)+1)
			maps.Copy(details, e.Details)
			details["request_id"] = id
			e.Details = details
		}
	}
	if err := s.store.InsertAudit(context.WithoutCancel(ctx), e); err != nil {
		s.log.ErrorContext(ctx, "write audit entry failed", obs.FieldError, err, "action", e.Action)
	}
}

func invalidCredentials() error {
	return apperr.New(apperr.Unauthenticated, "invalid username or password").WithReason(apperr.InvalidCredentials, nil)
}

func (s *Service) ValidatePassword(p string) error {
	if len([]rune(p)) < s.cfg.PasswordMinLength {
		return apperr.New(apperr.Invalid, "password is too short").WithReason(apperr.PasswordTooShort, map[string]any{"min_length": s.cfg.PasswordMinLength})
	}
	return nil
}

type LoginResult struct {
	SessionID string
	User      User
	Principal engine.Principal
}

func (s *Service) Login(ctx context.Context, username, password, remote, userAgent string) (LoginResult, error) {
	now := s.clock.Now()
	methods, err := s.LoginMethods(ctx)
	if err != nil {
		return LoginResult{}, err
	}
	emergency := s.isEmergencyAdmin(username)
	if emergency && !s.fromEmergencyNetwork(remote) {
		VerifyPassword(dummyHash, password)
		s.loginFailure(ctx, MethodPassword, username, remote, "emergency_network", nil)
		return LoginResult{}, apperr.New(apperr.Forbidden, "this account may only log in from the management network").WithReason(apperr.ManagementNetworkOnly, nil)
	}
	if !methods.Local && !emergency {
		s.loginFailure(ctx, MethodPassword, username, remote, "method_disabled", nil)
		return LoginResult{}, apperr.New(apperr.Forbidden, "password login is switched off").WithReason(apperr.PasswordLoginOff, nil)
	}
	u, err := s.store.GetUserByName(ctx, username)
	if err != nil {
		if apperr.Is(err, apperr.NotFound) {
			VerifyPassword(dummyHash, password)
			s.loginFailure(ctx, MethodPassword, username, remote, "unknown_user", nil)
			return LoginResult{}, invalidCredentials()
		}
		return LoginResult{}, err
	}
	if u.Source != SourceLocal {
		VerifyPassword(dummyHash, password)
		s.loginFailure(ctx, MethodPassword, username, remote, "sso_account", nil)
		return LoginResult{}, apperr.New(apperr.Unauthenticated, "this account logs in with single sign-on").WithReason(apperr.SingleSignOnAccount, nil)
	}
	if u.Status != StatusActive {
		VerifyPassword(dummyHash, password)
		s.loginFailure(ctx, MethodPassword, username, remote, "inactive", nil)
		return LoginResult{}, invalidCredentials()
	}
	if u.LockedUntil != nil && now.Before(*u.LockedUntil) {
		s.observeLogin(MethodPassword, resultFailure)
		return LoginResult{}, apperr.New(apperr.AccountLocked, "account is temporarily locked after repeated failures")
	}
	if !VerifyPassword(u.PasswordHash, password) {
		if err := s.store.RecordLoginFailure(ctx, u.ID, s.cfg.LockoutThreshold, now.Add(s.cfg.LockoutDuration), now); err != nil {
			return LoginResult{}, err
		}
		s.loginFailure(ctx, MethodPassword, username, remote, "bad_password", nil)
		return LoginResult{}, invalidCredentials()
	}
	current, err := s.store.RecordLoginSuccess(ctx, u.ID, u.PasswordHash, now)
	if err != nil {
		return LoginResult{}, err
	}
	if !current {
		s.loginFailure(ctx, MethodPassword, username, remote, "changed_concurrently", nil)
		return LoginResult{}, invalidCredentials()
	}
	u.FailedLogins = 0
	u.LockedUntil = nil
	u.LastLoginAt = &now
	u.UpdatedAt = now
	return s.startSession(ctx, u, MethodPassword, remote, userAgent, nil)
}

func (s *Service) startSession(ctx context.Context, u User, method, remote, userAgent string, details map[string]any) (LoginResult, error) {
	now := s.clock.Now()
	id, err := NewSessionID()
	if err != nil {
		return LoginResult{}, apperr.Wrap(apperr.Internal, "generate session", err)
	}
	if err := s.store.CreateSession(ctx, Session{
		IDHash: HashSecret(id), UserID: u.ID, RemoteAddr: remote, UserAgent: truncate(userAgent, 512),
		LastSeenAt: now, ExpiresAt: s.sessionExpiry(now, now), CreatedAt: now,
	}); err != nil {
		return LoginResult{}, err
	}
	if details == nil {
		details = map[string]any{}
	}
	details["method"] = method
	s.Audit(ctx, AuditEntry{Actor: u.Username, RemoteAddr: remote, Action: "login", Result: resultSuccess, Details: details})
	s.observeLogin(method, resultSuccess)
	return LoginResult{SessionID: id, User: u, Principal: s.principalFor(u)}, nil
}

var dummyHash = func() string {
	h, err := HashPassword("packhouse-timing-equalizer")
	if err != nil {
		return ""
	}
	return h
}()

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func (s *Service) sessionExpiry(created, now time.Time) time.Time {
	idle := now.Add(s.cfg.SessionIdle)
	if s.cfg.SessionMaxAge <= 0 {
		return idle
	}
	if limit := created.Add(s.cfg.SessionMaxAge); limit.Before(idle) {
		return limit
	}
	return idle
}

func (s *Service) Logout(ctx context.Context, sessionID string) error {
	return s.store.DeleteSession(ctx, HashSecret(sessionID))
}

func (s *Service) SessionUser(ctx context.Context, sessionID string) (User, engine.Principal, error) {
	now := s.clock.Now()
	h := HashSecret(sessionID)
	sess, err := s.store.GetSession(ctx, h)
	if err != nil {
		if apperr.Is(err, apperr.NotFound) {
			return User{}, engine.Principal{}, apperr.New(apperr.Unauthenticated, "session expired")
		}
		return User{}, engine.Principal{}, err
	}
	if !now.Before(sess.ExpiresAt) || !now.Before(s.sessionExpiry(sess.CreatedAt, now)) {
		_ = s.store.DeleteSession(ctx, h)
		return User{}, engine.Principal{}, apperr.New(apperr.Unauthenticated, "session expired")
	}
	u, err := s.store.GetUser(ctx, sess.UserID)
	if err != nil {
		return User{}, engine.Principal{}, err
	}
	if u.Status != StatusActive {
		_ = s.store.DeleteUserSessions(ctx, u.ID, nil)
		return User{}, engine.Principal{}, apperr.New(apperr.Unauthenticated, "account disabled")
	}
	if err := s.checkSessionAllowed(ctx, u); err != nil {
		_ = s.store.DeleteSession(ctx, h)
		return User{}, engine.Principal{}, err
	}
	if now.Sub(sess.LastSeenAt) >= sessionTouchInterval {
		if err := s.store.TouchSession(ctx, h, now, s.sessionExpiry(sess.CreatedAt, now)); err != nil {
			s.log.WarnContext(ctx, "touch session failed", obs.FieldError, err)
		}
	}
	return u, s.principalFor(u), nil
}

func (s *Service) TokenPrincipal(ctx context.Context, secret string) (engine.Principal, error) {
	if !LooksLikeToken(secret) {
		return engine.Principal{}, apperr.New(apperr.Unauthenticated, "invalid token")
	}
	now := s.clock.Now()
	key := string(HashSecret(secret))
	s.mu.Lock()
	cached, ok := s.tokens[key]
	s.mu.Unlock()
	if ok && now.Before(cached.until) {
		return cached.principal, nil
	}
	t, err := s.store.FindTokenByHash(ctx, HashSecret(secret))
	if err != nil {
		if apperr.Is(err, apperr.NotFound) {
			return engine.Principal{}, apperr.New(apperr.Unauthenticated, "invalid token")
		}
		return engine.Principal{}, err
	}
	if t.RevokedAt != nil || !now.Before(t.ExpiresAt) {
		return engine.Principal{}, apperr.New(apperr.Unauthenticated, "token expired or revoked")
	}
	var p engine.Principal
	if t.OwnerUserID != nil {
		u, err := s.store.GetUser(ctx, *t.OwnerUserID)
		if err != nil {
			return engine.Principal{}, err
		}
		if u.Status != StatusActive {
			return engine.Principal{}, apperr.New(apperr.Unauthenticated, "token owner is disabled")
		}
		if s.ssoDataExpired(u) {
			return engine.Principal{}, apperr.New(apperr.Unauthenticated, "token owner must log in to the portal again")
		}
		p = s.principalFor(u)
	} else {
		p = engine.Principal{Username: "group:" + t.OwnerGroup, Groups: []string{t.OwnerGroup}, Admin: t.OwnerGroup == s.cfg.AdminGroup}
	}
	p.ViaToken = true
	p.TokenScopes = t.Scopes
	p.TokenRepos = t.Repositories
	s.mu.Lock()
	s.tokens[key] = cachedToken{principal: p, tokenID: t.ID, until: now.Add(tokenCacheTTL)}
	s.mu.Unlock()
	if t.LastUsedAt == nil || now.Sub(*t.LastUsedAt) > time.Hour {
		if err := s.store.TouchToken(ctx, t.ID, now); err != nil {
			s.log.WarnContext(ctx, "touch token failed", obs.FieldError, err)
		}
	}
	return p, nil
}

func (s *Service) RecentlyVerifiedToken(secret string) bool {
	if !LooksLikeToken(secret) {
		return false
	}
	hash := HashSecret(secret)
	s.mu.Lock()
	cached, ok := s.tokens[string(hash)]
	s.mu.Unlock()
	return ok && s.clock.Now().Before(cached.until)
}

func (s *Service) forgetTokens() {
	s.mu.Lock()
	s.tokens = map[string]cachedToken{}
	s.mu.Unlock()
}

func (s *Service) ChangePassword(ctx context.Context, userID int64, keepSession, current, next string) error {
	u, err := s.store.GetUser(ctx, userID)
	if err != nil {
		return err
	}
	if u.Source != SourceLocal {
		return apperr.New(apperr.Invalid, "only local accounts have passwords")
	}
	if !VerifyPassword(u.PasswordHash, current) {
		return apperr.New(apperr.Invalid, "current password is incorrect").WithReason(apperr.PasswordIncorrect, nil)
	}
	if current == next {
		return apperr.New(apperr.Invalid, "new password must differ from the current one").WithReason(apperr.PasswordUnchanged, nil)
	}
	if err := s.ValidatePassword(next); err != nil {
		return err
	}
	hash, err := HashPassword(next)
	if err != nil {
		return apperr.Wrap(apperr.Internal, "hash password", err)
	}
	u.PasswordHash = hash
	u.MustChangePassword = false
	u.UpdatedAt = s.clock.Now()
	if err := s.store.UpdateUser(ctx, u); err != nil {
		return err
	}
	var keep []byte
	if keepSession != "" {
		keep = HashSecret(keepSession)
	}
	if err := s.store.DeleteUserSessions(ctx, u.ID, keep); err != nil {
		return err
	}
	s.Audit(ctx, AuditEntry{Actor: u.Username, Action: "password_change", Result: "success"})
	return nil
}

type CreateTokenRequest struct {
	Name         string
	Scopes       []engine.Action
	Repositories []string
	ExpiresIn    time.Duration
	OwnerGroup   string
}

func (s *Service) CreateToken(ctx context.Context, who engine.Principal, req CreateTokenRequest) (string, Token, error) {
	if who.Anonymous || who.ViaToken {
		return "", Token{}, apperr.New(apperr.Forbidden, "tokens can only be created from a portal session")
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > 128 {
		return "", Token{}, apperr.New(apperr.Invalid, "token name must be 1 to 128 characters")
	}
	if len(req.Scopes) == 0 {
		return "", Token{}, apperr.New(apperr.Invalid, "at least one scope is required")
	}
	for _, sc := range req.Scopes {
		if sc != engine.ActionRead && sc != engine.ActionWrite && sc != engine.ActionDelete {
			return "", Token{}, apperr.New(apperr.Invalid, "scope must be read, write or delete")
		}
	}
	def, max := groupTokenDefault, groupTokenMax
	if req.OwnerGroup == "" {
		limit, err := s.PersonalTokenMax(ctx, who.UserID)
		if err != nil {
			return "", Token{}, err
		}
		def, max = min(personalTokenDefault, limit), limit
	} else if !slices.Contains(who.Groups, req.OwnerGroup) {
		return "", Token{}, apperr.New(apperr.Forbidden, "you can only create tokens for groups you belong to")
	}
	if req.ExpiresIn <= 0 {
		req.ExpiresIn = def
	}
	if req.ExpiresIn > max {
		return "", Token{}, apperr.New(apperr.Invalid, "token lifetime exceeds the allowed maximum").
			WithReason(apperr.TokenLifetime, map[string]any{"max_days": int(max / (24 * time.Hour))})
	}
	secret, err := NewTokenSecret()
	if err != nil {
		return "", Token{}, apperr.Wrap(apperr.Internal, "generate token", err)
	}
	now := s.clock.Now()
	t := Token{
		Name: req.Name, Hash: HashSecret(secret), DisplayPrefix: secret[:len(TokenPrefix)+4],
		Scopes: dedupeActions(req.Scopes), Repositories: req.Repositories,
		ExpiresAt: now.Add(req.ExpiresIn), CreatedBy: who.Username, CreatedAt: now,
	}
	if req.OwnerGroup != "" {
		t.OwnerGroup = req.OwnerGroup
	} else {
		uid := who.UserID
		t.OwnerUserID = &uid
	}
	created, err := s.store.CreateToken(ctx, t)
	if err != nil {
		return "", Token{}, err
	}
	s.Audit(ctx, AuditEntry{Actor: who.Username, Action: "token_create", Result: "success", Details: map[string]any{"token_id": created.ID, "name": created.Name}})
	return secret, created, nil
}

func dedupeActions(in []engine.Action) []engine.Action {
	out := make([]engine.Action, 0, len(in))
	for _, a := range in {
		if !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	slices.Sort(out)
	return out
}

func (s *Service) ListTokens(ctx context.Context, who engine.Principal) ([]Token, error) {
	return s.store.ListTokens(ctx, who.UserID, who.Groups)
}

func (s *Service) RevokeToken(ctx context.Context, who engine.Principal, id int64) error {
	t, err := s.store.GetToken(ctx, id)
	if err != nil {
		return err
	}
	owns := (t.OwnerUserID != nil && *t.OwnerUserID == who.UserID) || (t.OwnerGroup != "" && slices.Contains(who.Groups, t.OwnerGroup))
	if !owns && !ActsAsAdmin(who) {
		return apperr.New(apperr.NotFound, "token not found")
	}
	if err := s.store.RevokeToken(ctx, id, s.clock.Now()); err != nil {
		return err
	}
	s.forgetTokens()
	s.Audit(ctx, AuditEntry{Actor: who.Username, Action: "token_revoke", Result: "success", Details: map[string]any{"token_id": id}})
	return nil
}
