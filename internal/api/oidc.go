package api

import (
	"net/http"
	"net/url"

	"example.com/packhouse/internal/api/gen"
	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/auth"
	"example.com/packhouse/internal/obs"
)

const (
	OIDCFlowCookie = "pkg_oidc"
	oidcCookiePath = "/api/v1/auth/oidc/"

	LoginErrorOIDCDisabled    = "oidc_disabled"
	LoginErrorOIDCUnavailable = "oidc_unavailable"
	LoginErrorOIDCDenied      = "oidc_denied"
	LoginErrorOIDCFailed      = "oidc_failed"
	LoginErrorConflict        = "account_conflict"
	LoginErrorAccountDisabled = "account_disabled"
)

func loginErrorURL(reason, next string) string {
	q := url.Values{"error": {reason}}
	if next != "" && next != "/" {
		q.Set("next", next)
	}
	return "/login?" + q.Encode()
}

func (s *Server) oidcEnabled(r *http.Request) (bool, error) {
	if s.oidc == nil {
		return false, nil
	}
	m, err := s.auth.LoginMethods(r.Context())
	if err != nil {
		return false, err
	}
	return m.OIDC, nil
}

func (s *Server) setFlowCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{ //nolint:gosec
		Name: OIDCFlowCookie, Value: value, Path: oidcCookiePath, MaxAge: maxAge, HttpOnly: true,
		Secure: s.cfg.SecureCookies, SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) StartOidcLogin(w http.ResponseWriter, r *http.Request, params gen.StartOidcLoginParams) {
	next := auth.SafeRedirect(deref(params.Redirect))
	on, err := s.oidcEnabled(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !on {
		http.Redirect(w, r, loginErrorURL(LoginErrorOIDCDisabled, next), http.StatusFound)
		return
	}
	flow, err := s.oidc.NewFlow(next)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	target, err := s.oidc.AuthCodeURL(r.Context(), flow)
	if err != nil {
		s.log.ErrorContext(r.Context(), "identity provider is not reachable", obs.FieldError, err)
		http.Redirect(w, r, loginErrorURL(LoginErrorOIDCUnavailable, next), http.StatusFound)
		return
	}
	s.setFlowCookie(w, flow.Encode(), int(auth.OIDCFlowLifetime.Seconds()))
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, target, http.StatusFound)
}

func (s *Server) OidcCallback(w http.ResponseWriter, r *http.Request, params gen.OidcCallbackParams) {
	ctx := r.Context()
	remote := remoteAddr(r)
	s.setFlowCookie(w, "", -1)
	w.Header().Set("Cache-Control", "no-store")
	redirect := func(reason, next string) {
		http.Redirect(w, r, loginErrorURL(reason, next), http.StatusFound)
	}
	on, err := s.oidcEnabled(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !on {
		s.auth.RecordSSOFailure(ctx, "", remote, auth.SSOReasonDisabled, nil)
		redirect(LoginErrorOIDCDisabled, "")
		return
	}
	var flow auth.OIDCFlow
	c, err := r.Cookie(OIDCFlowCookie)
	if err == nil {
		flow, err = s.oidc.DecodeFlow(c.Value)
	}
	if err != nil || !flow.MatchState(deref(params.State)) {
		s.auth.RecordSSOFailure(ctx, "", remote, auth.SSOReasonInvalidState, err)
		redirect(LoginErrorOIDCFailed, "")
		return
	}
	if providerErr := deref(params.Error); providerErr != "" {
		s.auth.RecordSSOFailure(ctx, "", remote, auth.SSOReasonProviderError, apperr.New(apperr.Unauthenticated, providerErr+": "+deref(params.ErrorDescription)))
		redirect(LoginErrorOIDCDenied, flow.Redirect)
		return
	}
	id, err := s.oidc.Exchange(ctx, flow, deref(params.Code))
	if err != nil {
		reason, code := auth.SSOReasonInvalidToken, LoginErrorOIDCFailed
		if apperr.Is(err, apperr.Unavailable) {
			reason, code = auth.SSOReasonUnavailable, LoginErrorOIDCUnavailable
		}
		s.auth.RecordSSOFailure(ctx, "", remote, reason, err)
		redirect(code, flow.Redirect)
		return
	}
	res, err := s.auth.LoginSSO(ctx, id, remote, r.UserAgent())
	if err != nil {
		switch apperr.CodeOf(err) {
		case apperr.Conflict:
			redirect(LoginErrorConflict, flow.Redirect)
		case apperr.Forbidden:
			redirect(LoginErrorOIDCDisabled, flow.Redirect)
		case apperr.Unauthenticated:
			redirect(LoginErrorAccountDisabled, flow.Redirect)
		case apperr.Invalid:
			redirect(LoginErrorOIDCFailed, flow.Redirect)
		default:
			s.fail(w, r, err)
		}
		return
	}
	s.setSessionCookie(w, res.SessionID)
	http.Redirect(w, r, flow.Redirect, http.StatusFound)
}

func (s *Server) authSettings(m auth.LoginMethods) gen.AuthSettings {
	return gen.AuthSettings{
		LoginMethods:   gen.LoginMethods{Local: m.Local, Oidc: m.OIDC},
		OidcConfigured: s.auth.SSOConfigured(),
		EmergencyAdmin: strPtr(s.cfg.EmergencyAdmin),
	}
}

func (s *Server) GetAuthSettings(w http.ResponseWriter, r *http.Request) {
	if _, err := s.requireAdmin(r); err != nil {
		s.fail(w, r, err)
		return
	}
	m, err := s.auth.LoginMethods(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s.authSettings(m))
}

func (s *Server) UpdateAuthSettings(w http.ResponseWriter, r *http.Request) {
	p, err := s.requireAdmin(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in struct {
		Local *bool `json:"local"`
		OIDC  *bool `json:"oidc"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	if in.Local == nil || in.OIDC == nil {
		s.fail(w, r, apperr.New(apperr.Invalid, "local and oidc are required"))
		return
	}
	m, err := s.auth.SetLoginMethods(r.Context(), p.Username, auth.LoginMethods{Local: *in.Local, OIDC: *in.OIDC})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s.authSettings(m))
}
