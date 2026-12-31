package api

import (
	"net/http"
	"strings"
	"unicode/utf8"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/auth"
	"example.com/packhouse/internal/engine"
)

const (
	PurgePath       = "/api/internal/purge"
	PortalClient    = "portal"
	maxPurgeReason  = 1000
	PurgeTargetFile = "file"
	PurgeTargetVer  = "version"
)

type PurgeRequest struct {
	Repository string `json:"repository"`
	Target     string `json:"target"`
	Path       string `json:"path,omitempty"`
	Package    string `json:"package,omitempty"`
	Version    string `json:"version,omitempty"`
	Reason     string `json:"reason"`
	Deny       bool   `json:"deny,omitempty"`
}

type PurgedFile struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256,omitempty"`
	Size   int64  `json:"size,omitempty"`
}

type PurgeResponse struct {
	Repository    string       `json:"repository"`
	Files         []PurgedFile `json:"files"`
	Package       string       `json:"package,omitempty"`
	Version       string       `json:"version,omitempty"`
	VersionPurged bool         `json:"version_purged"`
	Denied        bool         `json:"denied"`
}

func (s *Server) portalAdminSession(r *http.Request) (engine.Principal, error) {
	id := s.identity(r)
	if id.Principal.ViaToken || r.Header.Get("Authorization") != "" {
		return id.Principal, apperr.New(apperr.Forbidden, "immediate purge is only available to administrators signed in to the portal; tokens are not accepted")
	}
	if id.SessionID == "" || id.User == nil {
		return id.Principal, apperr.New(apperr.Unauthenticated, "sign in to the portal to purge")
	}
	if r.Header.Get(ClientHeader) != PortalClient {
		return id.Principal, apperr.New(apperr.Forbidden, "immediate purge is only available from the portal")
	}
	return id.Principal, nil
}

func (s *Server) Purge(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, err := s.portalAdminSession(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in PurgeRequest
	if err := decode(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if in.Reason == "" || utf8.RuneCountInString(in.Reason) > maxPurgeReason {
		s.fail(w, r, apperr.New(apperr.Invalid, "a reason of at most 1000 characters is required"))
		return
	}
	repo, err := s.repos.Get(ctx, in.Repository)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !s.authz.IsRepoAdmin(ctx, p, repo) {
		s.fail(w, r, apperr.New(apperr.Forbidden, "immediate purge requires the repository administrator or platform administrator role"))
		return
	}
	req := engine.PurgeRequest{
		Repo: repo, Path: in.Path, Package: strings.TrimSpace(in.Package), Version: strings.TrimSpace(in.Version),
		Actor: p.Username, Reason: in.Reason, Deny: in.Deny,
	}
	var res engine.PurgeResult
	switch {
	case in.Target != PurgeTargetFile && in.Target != PurgeTargetVer:
		err = apperr.New(apperr.Invalid, "target must be file or version")
	case in.Deny && repo.Type != engine.TypeProxy:
		err = apperr.New(apperr.Invalid, "deny is only available for proxy repositories")
	case in.Target == PurgeTargetVer && repo.Type == engine.TypeHosted:
		res, err = s.eng.PurgeVersion(ctx, req)
	case in.Target == PurgeTargetFile && repo.Type == engine.TypeHosted:
		res, err = s.eng.PurgeAsset(ctx, req)
	case in.Target == PurgeTargetFile && repo.Type == engine.TypeProxy:
		res, err = s.eng.PurgeCache(ctx, req)
		if res.Denied {
			s.repos.Invalidate()
		}
	default:
		err = apperr.New(apperr.Invalid, "purge files in a hosted or proxy member repository; proxy repositories only support single files")
	}
	s.auditPurge(r, p, repo, in, res, err)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := PurgeResponse{
		Repository: repo.Name, Files: make([]PurgedFile, 0, len(res.Assets)), Package: res.Package, Version: res.Version,
		VersionPurged: res.VersionPurged, Denied: res.Denied,
	}
	for _, a := range res.Assets {
		out.Files = append(out.Files, PurgedFile{Path: a.Path, SHA256: a.SHA256, Size: a.Size})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) auditPurge(r *http.Request, p engine.Principal, repo engine.Repository, in PurgeRequest, res engine.PurgeResult, err error) {
	files := make([]map[string]any, 0, len(res.Assets))
	for _, a := range res.Assets {
		files = append(files, map[string]any{"path": a.Path, "sha256": a.SHA256})
	}
	details := map[string]any{"target": in.Target, "reason": in.Reason, "files": files}
	if in.Package != "" || res.Package != "" {
		details["package"], details["version"] = firstNonEmpty(res.Package, in.Package), firstNonEmpty(res.Version, in.Version)
	}
	if in.Deny {
		details["deny"] = true
	}
	result := "success"
	if err != nil {
		result = "failure"
		details["error"] = apperr.MessageOf(err)
	}
	path := in.Path
	if in.Target == PurgeTargetVer {
		path = in.Package + "@" + in.Version
	}
	s.auth.Audit(r.Context(), auth.AuditEntry{
		Actor: p.Username, RemoteAddr: remoteAddr(r), Action: "purge", Repository: repo.Name, Path: path, Result: result, Details: details,
	})
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
