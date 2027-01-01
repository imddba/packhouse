package server

import "net/http"

const (
	PortalCSP     = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data: https:; font-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
	APICSP        = "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"
	RepositoryCSP = "sandbox"
	hstsValue     = "max-age=31536000"
)

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		if s.d.HSTS {
			h.Set("Strict-Transport-Security", hstsValue)
		}
		switch routeKind(r.URL.Path) {
		case "repository":
			h.Set("Content-Security-Policy", RepositoryCSP)
		case "portal":
			h.Set("Content-Security-Policy", PortalCSP)
			h.Set("X-Frame-Options", "DENY")
			h.Set("Cross-Origin-Opener-Policy", "same-origin")
			h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
		default:
			h.Set("Content-Security-Policy", APICSP)
			h.Set("X-Frame-Options", "DENY")
		}
		next.ServeHTTP(w, r)
	})
}
