package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"example.com/packhouse/internal/api"
	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/auth"
	"example.com/packhouse/internal/clientaddr"
	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/downloads"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/format"
	"example.com/packhouse/internal/obs"
)

type Nexus interface {
	Passthrough(ctx context.Context, repo engine.Repository, in engine.PassthroughRequest) (*http.Response, error)
	PassthroughResponseHeader(repo engine.Repository, localBase string, src http.Header) http.Header
}

type Pinger interface {
	Ping(ctx context.Context) error
}

type Deps struct {
	Logger     *slog.Logger
	Metrics    *obs.Metrics
	Clock      clock.Clock
	Repos      *engine.RepoCache
	Blobs      engine.Blobs
	DB         Pinger
	Auth       *auth.Service
	API        *api.Server
	Formats    *format.Registry
	Nexus      Nexus
	Portal     fs.FS
	Downloads  *downloads.Catalog
	ClientAddr clientaddr.Resolver
	Limits     Limits
	HSTS       bool
}

type Server struct {
	d        Deps
	draining atomic.Bool
}

func New(d Deps) *Server {
	return &Server{d: d}
}

func (s *Server) Drain() {
	s.draining.Store(true)
}

func (s *Server) Draining() bool {
	return s.draining.Load()
}

func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()
	r.Use(s.requestID, s.securityHeaders, s.clientAddress, s.recoverer, s.accessLog)
	r.Get("/healthz", s.healthz)
	r.Get("/readyz", s.readyz)
	r.Handle("/metrics", promhttp.HandlerFor(s.d.Metrics.Registry, promhttp.HandlerOpts{}))
	r.Handle("/repository/*", http.HandlerFunc(s.repository))
	r.Handle("/repository", http.RedirectHandler("/", http.StatusFound))
	r.Get("/downloads/{name}", s.download)
	r.Head("/downloads/{name}", s.download)
	apiHandler := s.d.API.Handler()
	r.Handle("/api/*", s.limitAPI(s.apiIdentity(apiHandler)))
	r.Handle("/*", s.portal())
	return r
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (w *statusRecorder) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusRecorder) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += int64(n)
	return n, err
}

func (w *statusRecorder) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *statusRecorder) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func newRequestID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Server) requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := newRequestID()
		w.Header().Set("X-Request-Id", id)
		next.ServeHTTP(w, r.WithContext(obs.WithRequestID(r.Context(), id)))
	})
}

func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			rec := recover()
			if rec == nil {
				return
			}
			if err, ok := rec.(error); ok && errors.Is(err, http.ErrAbortHandler) {
				panic(rec)
			}
			s.d.Logger.ErrorContext(r.Context(), "panic serving request", obs.FieldPath, r.URL.Path, obs.FieldError, rec)
			http.Error(w, "internal error", http.StatusInternalServerError)
		}()
		next.ServeHTTP(w, r)
	})
}

type routeInfo struct {
	repo   string
	format string
	kind   string
	user   string
}

type routeKey struct{}

func (s *Server) accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := s.d.Clock.Now()
		info := &routeInfo{kind: routeKind(r.URL.Path)}
		rec := &statusRecorder{ResponseWriter: w}
		defer func() {
			if rec.status == 0 {
				rec.status = http.StatusOK
			}
			elapsed := s.d.Clock.Now().Sub(start)
			s.d.Metrics.HTTPRequests.WithLabelValues(info.repo, info.format, obs.StatusClass(rec.status), info.kind).Inc()
			s.d.Metrics.HTTPDuration.WithLabelValues(info.repo, info.format, info.kind).Observe(elapsed.Seconds())
			if info.kind == "ops" {
				return
			}
			s.d.Logger.InfoContext(r.Context(), "request",
				obs.FieldRequestID, obs.RequestID(r.Context()), obs.FieldMethod, r.Method, obs.FieldPath, r.URL.Path,
				obs.FieldStatus, rec.status, obs.FieldDurationMS, elapsed.Milliseconds(), obs.FieldRepo, info.repo,
				obs.FieldUser, info.user, obs.FieldRemote, clientaddr.From(r), "bytes", rec.bytes)
		}()
		next.ServeHTTP(rec, r.WithContext(context.WithValue(r.Context(), routeKey{}, info)))
	})
}

func routeKind(p string) string {
	switch {
	case strings.HasPrefix(p, "/repository/"):
		return "repository"
	case strings.HasPrefix(p, "/api/"):
		return "api"
	case p == "/healthz" || p == "/readyz" || p == "/metrics":
		return "ops"
	case strings.HasPrefix(p, "/downloads/"):
		return "downloads"
	}
	return "portal"
}

func annotate(r *http.Request, repo, format, user string) {
	if info, ok := r.Context().Value(routeKey{}).(*routeInfo); ok {
		info.repo, info.format, info.user = repo, format, user
	}
}

func (s *Server) download(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	f, info, err := s.d.Downloads.Open(name)
	if err != nil {
		if !errors.Is(err, downloads.ErrNotFound) {
			s.d.Logger.ErrorContext(r.Context(), "open download", obs.FieldPath, name, obs.FieldError, err)
		}
		http.Error(w, "no such download; the platform team can add it to downloads.dir", http.StatusNotFound)
		return
	}
	defer func() { _ = f.Close() }()
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", `attachment; filename="packhouse`+path.Ext(name)+`"`)
	h.Set("Cache-Control", "no-cache")
	http.ServeContent(w, r, "", info.ModTime, f)
}

func (s *Server) healthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("ok\n"))
}

func (s *Server) readyz(w http.ResponseWriter, r *http.Request) {
	if s.Draining() {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Connection", "close")
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "draining"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	result := map[string]any{}
	status := http.StatusOK
	if err := s.d.DB.Ping(ctx); err != nil {
		result["database"] = err.Error()
		status = http.StatusServiceUnavailable
		s.d.Metrics.Readiness.WithLabelValues("database").Set(0)
	} else {
		result["database"] = "ok"
		s.d.Metrics.Readiness.WithLabelValues("database").Set(1)
	}
	buckets := map[string]string{}
	if repos, err := s.d.Repos.List(ctx); err == nil {
		var mu sync.Mutex
		var wg sync.WaitGroup
		seen := map[string]bool{}
		for _, repo := range repos {
			if repo.Bucket == "" || seen[repo.Bucket] {
				continue
			}
			seen[repo.Bucket] = true
			wg.Add(1)
			go func(bucket string) {
				defer wg.Done()
				state, up := "ok", 1.0
				if err := s.d.Blobs.CheckBucket(ctx, bucket); err != nil {
					state, up = apperr.MessageOf(err), 0
				}
				s.d.Metrics.Readiness.WithLabelValues("bucket:" + bucket).Set(up)
				mu.Lock()
				buckets[bucket] = state
				mu.Unlock()
			}(repo.Bucket)
		}
		wg.Wait()
	}
	if len(buckets) > 0 && !slices.Contains(slices.Collect(maps.Values(buckets)), "ok") {
		status = http.StatusServiceUnavailable
	}
	result["buckets"] = buckets
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(result)
}

func (s *Server) sessionIdentity(r *http.Request) (auth.Identity, bool) {
	c, err := r.Cookie(s.d.API.SessionCookieName())
	if err != nil || c.Value == "" {
		return auth.Identity{}, false
	}
	u, p, err := s.d.Auth.SessionUser(r.Context(), c.Value)
	if err != nil {
		return auth.Identity{}, false
	}
	return auth.Identity{Principal: p, User: &u, SessionID: c.Value}, true
}

func (s *Server) apiIdentity(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := auth.Identity{Principal: engine.Anonymous()}
		if sid, ok := s.sessionIdentity(r); ok {
			id = sid
		} else if bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
			p, throttled, err := s.tokenPrincipal(r, strings.TrimSpace(bearer))
			if throttled != nil {
				writeThrottledAPI(w, r, throttled)
				return
			}
			if err != nil {
				writeAPIError(w, r, err)
				return
			}
			id = auth.Identity{Principal: p}
		}
		annotate(r, "", "", id.Principal.Name())
		next.ServeHTTP(w, r.WithContext(auth.WithIdentity(r.Context(), id)))
	})
}

func writeAPIError(w http.ResponseWriter, r *http.Request, err error) {
	code := apperr.CodeOf(err)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(apperr.HTTPStatus(code))
	_ = json.NewEncoder(w).Encode(map[string]string{"code": string(code), "message": apperr.MessageOf(err), "request_id": obs.RequestID(r.Context())})
}

func (s *Server) repository(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/repository/")
	name, p, hasSlash := strings.Cut(rest, "/")
	h := w.Header()
	if name == "" {
		http.NotFound(w, r)
		return
	}
	if !hasSlash {
		http.Redirect(w, r, "/repository/"+url.PathEscape(name)+"/", http.StatusMovedPermanently)
		return
	}
	repo, err := s.d.Repos.Get(r.Context(), name)
	if err != nil {
		status := apperr.HTTPStatus(apperr.CodeOf(err))
		http.Error(w, apperr.MessageOf(err), status)
		return
	}
	clean, err := engine.CleanPath(p)
	if err != nil {
		http.Error(w, apperr.MessageOf(err), http.StatusBadRequest)
		return
	}
	if repo.MigrationState() == engine.MigrationPassthrough && s.d.Nexus != nil {
		if strings.Contains(clean, ";") {
			http.Error(w, "path parameters are not allowed", http.StatusBadRequest)
			return
		}
		annotate(r, repo.Name, string(repo.Format), "")
		s.passthrough(w, r, repo)
		return
	}
	adapter, ok := format.Capability[format.Protocol](s.d.Formats, repo.Format)
	if !ok {
		http.Error(w, "format not supported", http.StatusNotImplemented)
		return
	}
	who := engine.Anonymous()
	if token := adapter.ExtractToken(r); token != "" {
		principal, throttled, err := s.tokenPrincipal(r, token)
		if throttled != nil {
			writeThrottledRepository(w, throttled)
			return
		}
		if err != nil {
			h.Set("WWW-Authenticate", `Basic realm="packhouse"`)
			http.Error(w, apperr.MessageOf(err), http.StatusUnauthorized)
			return
		}
		who = principal
	} else if sid, ok := s.sessionIdentity(r); ok && sessionUsable(r, sid) {
		who = sid.Principal
	}
	annotate(r, repo.Name, string(repo.Format), who.Name())
	adapter.ServeRepository(w, r, repo, clean, who)
}

func sessionUsable(r *http.Request, id auth.Identity) bool {
	if id.User != nil && id.User.MustChangePassword {
		return false
	}
	return r.Method == http.MethodGet || r.Method == http.MethodHead || r.Header.Get(api.ClientHeader) != ""
}

func (s *Server) passthrough(w http.ResponseWriter, r *http.Request, repo engine.Repository) {
	_, rawPath, _ := strings.Cut(strings.TrimPrefix(r.URL.EscapedPath(), "/repository/"), "/")
	resp, err := s.d.Nexus.Passthrough(r.Context(), repo, engine.PassthroughRequest{
		Method: r.Method, RawPath: rawPath, RawQuery: r.URL.RawQuery, Header: r.Header, Body: r.Body, ContentLength: r.ContentLength,
	})
	if err != nil {
		http.Error(w, apperr.MessageOf(err), apperr.HTTPStatus(apperr.CodeOf(err)))
		return
	}
	defer func() { _ = resp.Body.Close() }()
	h := w.Header()
	for k, vs := range s.d.Nexus.PassthroughResponseHeader(repo, "/repository/"+url.PathEscape(repo.Name)+"/", resp.Header) {
		h[k] = vs
	}
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", RepositoryCSP)
	h.Del("Strict-Transport-Security")
	if s.d.HSTS {
		h.Set("Strict-Transport-Security", hstsValue)
	}
	w.WriteHeader(resp.StatusCode)
	if r.Method == http.MethodHead {
		return
	}
	if _, err := io.Copy(w, resp.Body); err != nil {
		s.d.Logger.DebugContext(r.Context(), "nexus passthrough response interrupted", obs.FieldRepo, repo.Name, obs.FieldPath, rawPath, obs.FieldError, err)
	}
}

func (s *Server) portal() http.Handler {
	files := http.FileServer(http.FS(s.d.Portal))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		clean := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if clean != "" {
			if st, err := fs.Stat(s.d.Portal, clean); err == nil && !st.IsDir() {
				if strings.HasPrefix(clean, "assets/") {
					h.Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				files.ServeHTTP(w, r)
				return
			}
		}
		index, err := fs.ReadFile(s.d.Portal, "index.html")
		if err != nil {
			http.Error(w, "portal is not built; run `make build`", http.StatusNotFound)
			return
		}
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("Cache-Control", "no-cache")
		_, _ = w.Write(index)
	})
}
