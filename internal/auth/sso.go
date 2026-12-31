package auth

import (
	"context"
	"strings"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/obs"
)

type ExternalIdentity struct {
	Subject     string
	Username    string
	DisplayName string
	Email       string
	Groups      []string
}

const (
	SSOReasonDisabled       = "method_disabled"
	SSOReasonInvalidName    = "invalid_username"
	SSOReasonLocalConflict  = "local_account_conflict"
	SSOReasonInactive       = "inactive"
	SSOReasonInvalidState   = "invalid_state"
	SSOReasonProviderError  = "provider_error"
	SSOReasonInvalidToken   = "invalid_token"
	SSOReasonUnavailable    = "provider_unavailable"
	maxSSODisplayNameLength = 255
	maxSSOEmailLength       = 255
)

func (s *Service) RecordSSOFailure(ctx context.Context, username, remote, reason string, err error) {
	extra := map[string]any{}
	if err != nil {
		extra["error"] = truncate(err.Error(), 500)
	}
	s.log.WarnContext(ctx, "single sign-on login failed", obs.FieldUser, username, obs.FieldRemote, remote, obs.FieldReason, reason, obs.FieldError, err)
	s.loginFailure(ctx, MethodOIDC, username, remote, reason, extra)
}

func (s *Service) LoginSSO(ctx context.Context, id ExternalIdentity, remote, userAgent string) (LoginResult, error) {
	methods, err := s.LoginMethods(ctx)
	if err != nil {
		return LoginResult{}, err
	}
	if !methods.OIDC {
		s.RecordSSOFailure(ctx, id.Username, remote, SSOReasonDisabled, nil)
		return LoginResult{}, apperr.New(apperr.Forbidden, "single sign-on is switched off")
	}
	username := strings.TrimSpace(id.Username)
	if len(username) == 0 || len(username) > maxUsernameLength || !usernamePattern.MatchString(username) {
		s.RecordSSOFailure(ctx, id.Username, remote, SSOReasonInvalidName, nil)
		return LoginResult{}, apperr.New(apperr.Invalid, "the identity provider returned a username the platform cannot use")
	}
	groups := s.ssoGroups(ctx, username, id.Groups)
	now := s.clock.Now()
	u, err := s.store.GetUserByName(ctx, username)
	created := false
	switch {
	case apperr.Is(err, apperr.NotFound):
		u, err = s.store.CreateUser(ctx, User{
			Username: username, Source: SourceOIDC, DisplayName: truncate(id.DisplayName, maxSSODisplayNameLength),
			Email: truncate(id.Email, maxSSOEmailLength), Status: StatusActive, LastLoginAt: &now, CreatedAt: now, UpdatedAt: now,
		})
		if apperr.Is(err, apperr.Conflict) {
			u, err = s.store.GetUserByName(ctx, username)
		} else {
			created = err == nil
		}
		if err != nil {
			return LoginResult{}, err
		}
	case err != nil:
		return LoginResult{}, err
	}
	if u.Source != SourceOIDC {
		s.RecordSSOFailure(ctx, username, remote, SSOReasonLocalConflict, nil)
		return LoginResult{}, apperr.New(apperr.Conflict, "a local account with this username already exists")
	}
	if u.Status != StatusActive {
		s.RecordSSOFailure(ctx, username, remote, SSOReasonInactive, nil)
		return LoginResult{}, apperr.New(apperr.Unauthenticated, "account disabled")
	}
	u.DisplayName = truncate(id.DisplayName, maxSSODisplayNameLength)
	u.Email = truncate(id.Email, maxSSOEmailLength)
	u.LastLoginAt = &now
	u.UpdatedAt = now
	if err := s.store.UpdateUser(ctx, u); err != nil {
		return LoginResult{}, err
	}
	if err := s.store.SetUserGroups(ctx, u.ID, groups); err != nil {
		return LoginResult{}, err
	}
	u.Groups = groups
	s.forgetTokens()
	if created {
		s.Audit(ctx, AuditEntry{Actor: username, RemoteAddr: remote, Action: "user_create", Result: resultSuccess, Details: map[string]any{"username": username, "source": SourceOIDC}})
	}
	return s.startSession(ctx, u, MethodOIDC, remote, userAgent, map[string]any{"subject": id.Subject, "groups": groups})
}

func (s *Service) ssoGroups(ctx context.Context, username string, in []string) []string {
	kept := make([]string, 0, len(in))
	var dropped []string
	for _, g := range in {
		g = strings.TrimSpace(g)
		if g == "" {
			continue
		}
		if len(g) > 128 || !groupPattern.MatchString(g) {
			dropped = append(dropped, g)
			continue
		}
		kept = append(kept, g)
	}
	if len(dropped) > 0 {
		s.log.WarnContext(ctx, "ignored group names the platform cannot use", obs.FieldUser, username, obs.FieldCount, len(dropped))
	}
	out, _ := normalizeGroups(kept)
	return out
}
