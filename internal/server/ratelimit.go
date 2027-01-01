package server

import (
	"math"
	"net/http"
	"net/netip"
	"strconv"
	"strings"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/auth"
	"example.com/packhouse/internal/clientaddr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/obs"
	"example.com/packhouse/internal/ratelimit"
)

const (
	LimitLogin       = "login"
	LimitAuthFailure = "auth_failure"
	LimitTokenAPI    = "token_api"
	loginPath        = "/api/v1/session"
	tokensPath       = "/api/v1/tokens" //nolint:gosec
)

type Limits struct {
	Login    *ratelimit.Limiter
	Failures *ratelimit.Limiter
	TokenAPI *ratelimit.Limiter
	Exempt   []netip.Prefix
}

func (l Limits) Tracked() float64 {
	return float64(l.Login.Len() + l.Failures.Len() + l.TokenAPI.Len())
}

func (l Limits) exempt(addr string) bool {
	a, err := netip.ParseAddr(addr)
	if err != nil {
		return false
	}
	for _, p := range l.Exempt {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

func (s *Server) clientAddress(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(clientaddr.With(r.Context(), s.d.ClientAddr.Resolve(r))))
	})
}

func (s *Server) throttle(r *http.Request, limit string, d ratelimit.Decision) *ratelimit.Decision {
	if d.Allowed {
		return nil
	}
	addr := clientaddr.From(r)
	if s.d.Metrics != nil {
		s.d.Metrics.RateLimited.WithLabelValues(limit).Inc()
	}
	if d.Started {
		if s.d.Metrics != nil {
			s.d.Metrics.RateLimitStarts.WithLabelValues(limit).Inc()
		}
		s.d.Logger.WarnContext(r.Context(), "client address throttled", obs.FieldRemote, addr, obs.FieldLimit, limit,
			obs.FieldRetryAfter, retryAfterSeconds(d), obs.FieldPath, r.URL.Path)
		if s.d.Auth != nil {
			s.d.Auth.Audit(r.Context(), auth.AuditEntry{
				Actor: engine.Anonymous().Name(), RemoteAddr: addr, Action: "rate_limited", Result: "failure",
				Details: map[string]any{"limit": limit, "path": r.URL.Path},
			})
		}
	}
	return &d
}

func retryAfterSeconds(d ratelimit.Decision) int {
	return max(1, int(math.Ceil(d.RetryAfter.Seconds())))
}

func rateLimitedError() error {
	return apperr.New(apperr.RateLimited, "too many requests from this address, retry later")
}

func writeThrottledAPI(w http.ResponseWriter, r *http.Request, d *ratelimit.Decision) {
	w.Header().Set("Retry-After", strconv.Itoa(retryAfterSeconds(*d)))
	writeAPIError(w, r, rateLimitedError())
}

func writeThrottledRepository(w http.ResponseWriter, d *ratelimit.Decision) {
	w.Header().Set("Retry-After", strconv.Itoa(retryAfterSeconds(*d)))
	http.Error(w, apperr.MessageOf(rateLimitedError()), http.StatusTooManyRequests)
}

func (s *Server) limitAPI(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		addr := clientaddr.From(r)
		if s.d.Limits.exempt(addr) {
			next.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == tokensPath || strings.HasPrefix(r.URL.Path, tokensPath+"/") {
			if d := s.throttle(r, LimitTokenAPI, s.d.Limits.TokenAPI.Take(addr)); d != nil {
				writeThrottledAPI(w, r, d)
				return
			}
		}
		if r.Method != http.MethodPost || r.URL.Path != loginPath {
			next.ServeHTTP(w, r)
			return
		}
		if d := s.throttle(r, LimitAuthFailure, s.d.Limits.Failures.Check(addr)); d != nil {
			writeThrottledAPI(w, r, d)
			return
		}
		if d := s.throttle(r, LimitLogin, s.d.Limits.Login.Take(addr)); d != nil {
			writeThrottledAPI(w, r, d)
			return
		}
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		switch rec.status {
		case http.StatusUnauthorized, http.StatusForbidden, http.StatusLocked:
			s.d.Limits.Failures.Record(addr)
		}
	})
}

func (s *Server) tokenPrincipal(r *http.Request, secret string) (engine.Principal, *ratelimit.Decision, error) {
	addr := clientaddr.From(r)
	exempt := s.d.Limits.exempt(addr)
	if !exempt && !s.d.Auth.RecentlyVerifiedToken(secret) {
		if d := s.throttle(r, LimitAuthFailure, s.d.Limits.Failures.Check(addr)); d != nil {
			return engine.Principal{}, d, nil
		}
	}
	p, err := s.d.Auth.TokenPrincipal(r.Context(), secret)
	if err != nil && !exempt && apperr.Is(err, apperr.Unauthenticated) {
		s.d.Limits.Failures.Record(addr)
	}
	return p, nil, err
}
