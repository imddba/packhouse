package auth

import (
	"context"
	"encoding/json"
	"net/netip"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/obs"
)

const (
	loginMethodsKey = "auth.login_methods"
	methodsCacheTTL = 5 * time.Second
)

type LoginMethods struct {
	Local bool `json:"local"`
	OIDC  bool `json:"oidc"`
}

type cachedMethods struct {
	value LoginMethods
	until time.Time
}

func (s *Service) SSOConfigured() bool {
	return s.cfg.SSO.Enabled
}

func (s *Service) defaultMethods() LoginMethods {
	return LoginMethods{Local: !s.cfg.PasswordLoginOff, OIDC: s.cfg.SSO.Enabled}
}

func (s *Service) LoginMethods(ctx context.Context) (LoginMethods, error) {
	now := s.clock.Now()
	s.mu.Lock()
	cached := s.methods
	s.mu.Unlock()
	if now.Before(cached.until) {
		return cached.value, nil
	}
	m := s.defaultMethods()
	raw, err := s.store.GetSetting(ctx, loginMethodsKey)
	switch {
	case err == nil:
		if err := json.Unmarshal(raw, &m); err != nil {
			s.log.ErrorContext(ctx, "stored login methods are not valid JSON; using configured defaults", obs.FieldError, err)
			m = s.defaultMethods()
		}
	case apperr.Is(err, apperr.NotFound):
	default:
		return LoginMethods{}, err
	}
	m.OIDC = m.OIDC && s.cfg.SSO.Enabled
	if !m.Local && !m.OIDC {
		m.Local = true
	}
	s.mu.Lock()
	s.methods = cachedMethods{value: m, until: now.Add(methodsCacheTTL)}
	s.mu.Unlock()
	return m, nil
}

func (s *Service) SetLoginMethods(ctx context.Context, actor string, next LoginMethods) (LoginMethods, error) {
	if !next.Local && !next.OIDC {
		return LoginMethods{}, apperr.New(apperr.Invalid, "at least one login method must stay switched on")
	}
	if next.OIDC && !s.cfg.SSO.Enabled {
		return LoginMethods{}, apperr.New(apperr.Invalid, "single sign-on is not configured on this server")
	}
	s.forgetMethods()
	current, err := s.LoginMethods(ctx)
	if err != nil {
		return LoginMethods{}, err
	}
	if (current.Local && !next.Local) || (current.OIDC && !next.OIDC) {
		var sources []string
		if next.Local {
			sources = append(sources, SourceLocal)
		}
		if next.OIDC {
			sources = append(sources, SourceOIDC)
		}
		n, err := s.store.CountActiveGroupMembers(ctx, s.cfg.AdminGroup, sources)
		if err != nil {
			return LoginMethods{}, err
		}
		if n == 0 {
			s.Audit(ctx, AuditEntry{Actor: actor, Action: "login_methods_update", Result: resultFailure, Details: map[string]any{"local": next.Local, "oidc": next.OIDC, "reason": "no_admin_left"}})
			return LoginMethods{}, apperr.New(apperr.Invalid, "no active platform administrator could log in with the remaining login methods")
		}
	}
	raw, err := json.Marshal(next)
	if err != nil {
		return LoginMethods{}, apperr.Wrap(apperr.Internal, "encode login methods", err)
	}
	if err := s.store.PutSetting(ctx, loginMethodsKey, raw); err != nil {
		return LoginMethods{}, err
	}
	s.forgetMethods()
	s.Audit(ctx, AuditEntry{Actor: actor, Action: "login_methods_update", Result: resultSuccess, Details: map[string]any{
		"local": next.Local, "oidc": next.OIDC, "previous_local": current.Local, "previous_oidc": current.OIDC,
	}})
	return next, nil
}

func (s *Service) forgetMethods() {
	s.mu.Lock()
	s.methods = cachedMethods{}
	s.mu.Unlock()
}

func (s *Service) isEmergencyAdmin(username string) bool {
	return s.cfg.EmergencyAdmin != "" && username == s.cfg.EmergencyAdmin
}

func (s *Service) fromEmergencyNetwork(remote string) bool {
	addr, err := netip.ParseAddr(remote)
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	for _, p := range s.cfg.EmergencyNetworks {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

func (s *Service) checkSessionAllowed(ctx context.Context, u User) error {
	methods, err := s.LoginMethods(ctx)
	if err != nil {
		return err
	}
	switch u.Source {
	case SourceOIDC:
		if !methods.OIDC {
			return apperr.New(apperr.Unauthenticated, "single sign-on is switched off")
		}
		if s.ssoDataExpired(u) {
			return apperr.New(apperr.Unauthenticated, "please log in again")
		}
	default:
		if !methods.Local && !s.isEmergencyAdmin(u.Username) {
			return apperr.New(apperr.Unauthenticated, "password login is switched off")
		}
	}
	return nil
}

func (s *Service) ssoDataExpired(u User) bool {
	if u.Source != SourceOIDC || s.cfg.Directory.Enabled() {
		return false
	}
	if u.LastLoginAt == nil {
		return true
	}
	return s.clock.Now().Sub(*u.LastLoginAt) > s.cfg.SSO.GroupMaxAge
}

func (s *Service) PersonalTokenMaxFor(u User) time.Duration {
	if u.Source == SourceOIDC && !s.cfg.Directory.Enabled() && s.cfg.SSO.PersonalTokenMax > 0 {
		return min(personalTokenMax, s.cfg.SSO.PersonalTokenMax)
	}
	return personalTokenMax
}

func (s *Service) PersonalTokenMax(ctx context.Context, userID int64) (time.Duration, error) {
	u, err := s.store.GetUser(ctx, userID)
	if err != nil {
		return 0, err
	}
	return s.PersonalTokenMaxFor(u), nil
}
