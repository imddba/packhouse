package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"example.com/packhouse/internal/api/gen"
	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/auth"
	"example.com/packhouse/internal/clientaddr"
	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/downloads"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/format"
	"example.com/packhouse/internal/jobs"
	"example.com/packhouse/internal/migration"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
	"example.com/packhouse/internal/webhook"
)

const (
	SessionCookie = "pkg_session"
	hostPrefix    = "__Host-"
	ClientHeader  = "X-Pkg-Client"
	maxJSONBody   = 1 << 20
)

type AuditLister interface {
	ListAudit(ctx context.Context, q model.AuditQuery) (model.Page[model.AuditEntry], error)
}

type Config struct {
	BaseURL           string
	BucketPrefix      string
	AutoCreateBuckets bool
	SecureCookies     bool
	Version           string
	Commit            string
	OIDCDisplayName   string
	EmergencyAdmin    string
	Replica           string
	GrafanaURL        string
}

type Server struct {
	cfg        Config
	eng        *engine.Engine
	repos      *engine.RepoCache
	blobs      engine.Blobs
	auth       *auth.Service
	oidc       *auth.OIDC
	authz      *auth.Authorizer
	audit      AuditLister
	formats    *format.Registry
	webhooks   *webhook.Service
	migrations *migration.Service
	jobs       *jobs.Service
	downloads  *downloads.Catalog
	clock      clock.Clock
	log        *slog.Logger
}

type Deps struct {
	Config     Config
	Engine     *engine.Engine
	Repos      *engine.RepoCache
	Blobs      engine.Blobs
	Auth       *auth.Service
	OIDC       *auth.OIDC
	Authorizer *auth.Authorizer
	Audit      AuditLister
	Formats    *format.Registry
	Webhooks   *webhook.Service
	Migrations *migration.Service
	Jobs       *jobs.Service
	Downloads  *downloads.Catalog
	Clock      clock.Clock
	Logger     *slog.Logger
}

func New(d Deps) *Server {
	return &Server{
		cfg: d.Config, eng: d.Engine, repos: d.Repos, blobs: d.Blobs, auth: d.Auth, oidc: d.OIDC, authz: d.Authorizer,
		audit: d.Audit, formats: d.Formats, webhooks: d.Webhooks, migrations: d.Migrations, jobs: d.Jobs, downloads: d.Downloads,
		clock: d.Clock, log: d.Logger,
	}
}

var _ gen.ServerInterface = (*Server)(nil)

func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()
	r.Use(s.guard)
	r.Post(PurgePath, s.Purge)
	return gen.HandlerWithOptions(s, gen.ChiServerOptions{
		BaseURL:    "/api/v1",
		BaseRouter: r,
		ErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			s.fail(w, r, apperr.Wrap(apperr.Invalid, err.Error(), err))
		},
	})
}

var passwordChangeAllowed = map[string]bool{
	"GET /api/v1/session":            true,
	"DELETE /api/v1/session":         true,
	"POST /api/v1/session":           true,
	"PUT /api/v1/session/password":   true,
	"GET /api/v1/system/info":        true,
	"GET /api/v1/auth/oidc/login":    true,
	"GET /api/v1/auth/oidc/callback": true,
}

func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := auth.IdentityFrom(r.Context())
		if id.SessionID != "" && r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get(ClientHeader) == "" {
			s.fail(w, r, apperr.New(apperr.Forbidden, "missing "+ClientHeader+" header"))
			return
		}
		if action, ok := auth.TokenPermitsMethod(id.Principal, r.Method); !ok {
			s.fail(w, r, apperr.New(apperr.Forbidden, "this token does not have the "+string(action)+" scope"))
			return
		}
		if id.User != nil && id.User.MustChangePassword && !passwordChangeAllowed[r.Method+" "+r.URL.Path] {
			s.fail(w, r, apperr.New(apperr.PasswordChangeRequired, "password must be changed before continuing"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) identity(r *http.Request) auth.Identity {
	return auth.IdentityFrom(r.Context())
}

func (s *Server) requireUser(r *http.Request) (engine.Principal, error) {
	p := s.identity(r).Principal
	if p.Anonymous {
		return p, apperr.New(apperr.Unauthenticated, "authentication required")
	}
	return p, nil
}

func (s *Server) requireAdmin(r *http.Request) (engine.Principal, error) {
	p, err := s.requireUser(r)
	if err != nil {
		return p, err
	}
	if !auth.ActsAsAdmin(p) {
		if p.Admin {
			return p, apperr.New(apperr.Forbidden, "administrator endpoints need a token with the write and delete scopes and no repository restriction")
		}
		return p, apperr.New(apperr.Forbidden, "administrator role required")
	}
	return p, nil
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	code := apperr.CodeOf(err)
	status := apperr.HTTPStatus(code)
	if status >= 500 {
		s.log.ErrorContext(r.Context(), "api request failed", obs.FieldPath, r.URL.Path, obs.FieldStatus, status, obs.FieldError, err)
	}
	out := gen.Error{Code: string(code), Message: apperr.MessageOf(err), RequestId: obs.RequestID(r.Context())}
	if reason, details := apperr.ReasonOf(err); reason != "" {
		out.Reason = strPtr(string(reason))
		if len(details) > 0 {
			out.Details = &details
		}
	}
	writeJSON(w, status, out)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, maxJSONBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var se *json.SyntaxError
		if errors.As(err, &se) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return apperr.Wrap(apperr.Invalid, "request body is not valid JSON", err)
		}
		return apperr.Wrap(apperr.Invalid, "invalid request body: "+err.Error(), err)
	}
	return nil
}

func remoteAddr(r *http.Request) string {
	return clientaddr.From(r)
}

func (s *Server) GetSystemInfo(w http.ResponseWriter, r *http.Request) {
	m, err := s.auth.LoginMethods(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	info := gen.SystemInfo{
		Version: s.cfg.Version, Commit: s.cfg.Commit, BaseUrl: s.cfg.BaseURL,
		Formats: s.formatNames(), PasswordMinLength: s.auth.Config().PasswordMinLength,
		LoginMethods: gen.LoginMethods{Local: m.Local, Oidc: m.OIDC && s.oidc != nil},
	}
	if info.LoginMethods.Oidc {
		info.OidcDisplayName = strPtr(s.cfg.OIDCDisplayName)
	}
	files := []gen.Download{}
	for _, f := range s.downloads.List() {
		files = append(files, gen.Download{Name: f.Name, Os: f.OS, Arch: f.Arch, Size: f.Size})
	}
	info.Downloads = &files
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) GetSystemOverview(w http.ResponseWriter, r *http.Request) {
	if _, err := s.requireAdmin(r); err != nil {
		s.fail(w, r, err)
		return
	}
	out := gen.SystemOverview{Version: s.cfg.Version, Commit: s.cfg.Commit, Replica: s.cfg.Replica}
	if s.cfg.GrafanaURL != "" {
		out.GrafanaUrl = strPtr(strings.TrimSuffix(s.cfg.GrafanaURL, "/"))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) formatNames() []string {
	out := []string{}
	if s.formats == nil {
		return out
	}
	for _, f := range s.formats.Formats() {
		out = append(out, string(f))
	}
	return out
}

func (s *Server) sessionInfo(u auth.User, p engine.Principal) gen.SessionInfo {
	groups := u.Groups
	if groups == nil {
		groups = []string{}
	}
	return gen.SessionInfo{
		UserId: u.ID, Username: u.Username, DisplayName: strPtr(u.DisplayName), Groups: groups,
		Admin: p.Admin, MustChangePassword: u.MustChangePassword, Source: u.Source,
		PersonalTokenMaxDays: int(s.auth.PersonalTokenMaxFor(u) / (24 * time.Hour)),
	}
}

func (s *Server) SessionCookieName() string {
	return SessionCookieName(s.cfg.SecureCookies)
}

func SessionCookieName(secure bool) string {
	if secure {
		return hostPrefix + SessionCookie
	}
	return SessionCookie
}

func (s *Server) setSessionCookie(w http.ResponseWriter, id string) {
	http.SetCookie(w, &http.Cookie{ //nolint:gosec
		Name: s.SessionCookieName(), Value: id, Path: "/", HttpOnly: true, Secure: s.cfg.SecureCookies,
		SameSite: http.SameSiteStrictMode,
	})
	s.clearLegacyCookie(w)
}

func (s *Server) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: s.SessionCookieName(), Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: s.cfg.SecureCookies, SameSite: http.SameSiteStrictMode}) //nolint:gosec
	s.clearLegacyCookie(w)
}

func (s *Server) clearLegacyCookie(w http.ResponseWriter) {
	if s.cfg.SecureCookies {
		http.SetCookie(w, &http.Cookie{Name: SessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
	}
}

func (s *Server) GetSession(w http.ResponseWriter, r *http.Request) {
	id := s.identity(r)
	if id.User == nil {
		s.fail(w, r, apperr.New(apperr.Unauthenticated, "not logged in"))
		return
	}
	writeJSON(w, http.StatusOK, s.sessionInfo(*id.User, id.Principal))
}

func isJSON(r *http.Request) bool {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && media == "application/json"
}

func (s *Server) Login(w http.ResponseWriter, r *http.Request) {
	if !isJSON(r) {
		s.fail(w, r, apperr.New(apperr.Invalid, "the login request must be sent as application/json"))
		return
	}
	var req gen.LoginRequest
	if err := decode(r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.auth.Login(r.Context(), req.Username, req.Password, remoteAddr(r), r.UserAgent())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.setSessionCookie(w, res.SessionID)
	writeJSON(w, http.StatusOK, s.sessionInfo(res.User, res.Principal))
}

func (s *Server) Logout(w http.ResponseWriter, r *http.Request) {
	id := s.identity(r)
	if id.SessionID != "" {
		if err := s.auth.Logout(r.Context(), id.SessionID); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	s.clearSessionCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) ChangePassword(w http.ResponseWriter, r *http.Request) {
	id := s.identity(r)
	if id.User == nil || id.SessionID == "" {
		s.fail(w, r, apperr.New(apperr.Unauthenticated, "portal session required"))
		return
	}
	var req gen.ChangePasswordRequest
	if err := decode(r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.auth.ChangePassword(r.Context(), id.User.ID, id.SessionID, req.CurrentPassword, req.NewPassword); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func timePtr(t *time.Time) *time.Time {
	if t == nil || t.IsZero() {
		return nil
	}
	u := t.UTC()
	return &u
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}
