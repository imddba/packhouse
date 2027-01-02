package api

import (
	"net/http"
	"time"

	"example.com/packhouse/internal/api/gen"
	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/auth"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/jobs"
	"example.com/packhouse/internal/model"
)

func ptrIf[T comparable](v T) *T {
	var zero T
	if v == zero {
		return nil
	}
	return &v
}

func toRules(r model.CleanupRules) gen.CleanupRules {
	out := gen.CleanupRules{
		OlderThanDays: ptrIf(r.OlderThanDays), NotDownloadedDays: ptrIf(r.NotDownloadedDays), KeepLatest: ptrIf(r.KeepLatest),
		MaxCacheBytes: ptrIf(r.MaxCacheBytes), MinKeep: ptrIf(r.MinKeep),
	}
	if r.ReleaseType != model.ReleaseStable {
		t := string(r.ReleaseType)
		out.ReleaseType = &t
	}
	if len(r.ExcludeVersions) > 0 {
		ex := r.ExcludeVersions
		out.ExcludeVersions = &ex
	}
	return out
}

func fromRules(r gen.CleanupRules) model.CleanupRules {
	out := model.CleanupRules{
		OlderThanDays: deref(r.OlderThanDays), NotDownloadedDays: deref(r.NotDownloadedDays), KeepLatest: deref(r.KeepLatest),
		MaxCacheBytes: deref(r.MaxCacheBytes), MinKeep: deref(r.MinKeep), ExcludeVersions: deref(r.ExcludeVersions),
	}
	if r.ReleaseType != nil {
		out.ReleaseType = model.ReleaseType(*r.ReleaseType)
	}
	return out
}

func toPolicy(p model.CleanupPolicy) gen.CleanupPolicy {
	return gen.CleanupPolicy{
		Id: p.ID, Repository: p.Repository, Name: p.Name, Enabled: p.Enabled, Rules: toRules(p.Rules), CreatedBy: p.CreatedBy,
		PreviewedAt: timePtr(p.PreviewedAt), LastRunAt: timePtr(p.LastRunAt), LastRunDeleted: p.LastRunDeleted, LastRunBytes: p.LastRunBytes,
		CreatedAt: p.CreatedAt.UTC(), UpdatedAt: p.UpdatedAt.UTC(),
	}
}

func (s *Server) cleanupRepo(r *http.Request, name string) (engine.Principal, engine.Repository, error) {
	p, err := s.requireUser(r)
	if err != nil {
		return p, engine.Repository{}, err
	}
	repo, err := s.repos.Get(r.Context(), name)
	if err != nil {
		return p, engine.Repository{}, err
	}
	if !s.authz.IsRepoAdmin(r.Context(), p, repo) {
		return p, repo, apperr.New(apperr.Forbidden, "cleanup policies require the repository administrator or platform administrator role")
	}
	return p, repo, nil
}

func (s *Server) cleanupPolicy(r *http.Request, id int64) (engine.Principal, model.CleanupPolicy, error) {
	pol, err := s.jobs.GetPolicy(r.Context(), id)
	if err != nil {
		return engine.Principal{}, pol, err
	}
	p, _, err := s.cleanupRepo(r, pol.Repository)
	return p, pol, err
}

func (s *Server) auditPolicy(r *http.Request, actor, action string, p model.CleanupPolicy) {
	s.auth.Audit(r.Context(), auth.AuditEntry{
		Actor: actor, RemoteAddr: remoteAddr(r), Action: action, Repository: p.Repository, Result: "success",
		Details: map[string]any{"policy_id": p.ID, "name": p.Name, "rules": p.Rules, "enabled": p.Enabled},
	})
}

func (s *Server) ListCleanupPolicies(w http.ResponseWriter, r *http.Request, name gen.RepositoryName) {
	_, repo, err := s.cleanupRepo(r, name)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	list, err := s.jobs.ListPolicies(r.Context(), repo)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := gen.CleanupPolicyList{Items: make([]gen.CleanupPolicy, 0, len(list.Policies))}
	for _, p := range list.Policies {
		out.Items = append(out.Items, toPolicy(p))
	}
	if list.Default != nil {
		d := toRules(*list.Default)
		out.DefaultRules = &d
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) CreateCleanupPolicy(w http.ResponseWriter, r *http.Request, name gen.RepositoryName) {
	p, repo, err := s.cleanupRepo(r, name)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in gen.CleanupPolicyInput
	if err := decode(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	pol, err := s.jobs.CreatePolicy(r.Context(), repo, in.Name, fromRules(in.Rules), p.Username)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.auditPolicy(r, p.Username, "cleanup_policy_create", pol)
	writeJSON(w, http.StatusCreated, toPolicy(pol))
}

func (s *Server) GetCleanupPolicy(w http.ResponseWriter, r *http.Request, id gen.ID) {
	_, pol, err := s.cleanupPolicy(r, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toPolicy(pol))
}

func (s *Server) UpdateCleanupPolicy(w http.ResponseWriter, r *http.Request, id gen.ID) {
	p, pol, err := s.cleanupPolicy(r, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in gen.CleanupPolicyInput
	if err := decode(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	pol, err = s.jobs.UpdatePolicy(r.Context(), pol, in.Name, fromRules(in.Rules))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.auditPolicy(r, p.Username, "cleanup_policy_update", pol)
	writeJSON(w, http.StatusOK, toPolicy(pol))
}

func (s *Server) DeleteCleanupPolicy(w http.ResponseWriter, r *http.Request, id gen.ID) {
	p, pol, err := s.cleanupPolicy(r, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.jobs.DeletePolicy(r.Context(), pol.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	s.auditPolicy(r, p.Username, "cleanup_policy_delete", pol)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) PreviewCleanupPolicy(w http.ResponseWriter, r *http.Request, id gen.ID) {
	_, pol, err := s.cleanupPolicy(r, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	pre, err := s.jobs.PreviewPolicy(r.Context(), pol)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := gen.CleanupPreview{Items: make([]gen.CleanupCandidate, 0, len(pre.Items)), Total: pre.Total, TotalBytes: pre.Bytes, Truncated: pre.Truncated}
	for _, c := range pre.Items {
		out.Items = append(out.Items, toCandidate(c.Package, c.Version, c.Path, c.Files, c.Size, c.Since, c.LastDownloaded))
	}
	writeJSON(w, http.StatusOK, out)
}

func toCandidate(pkg, version, path string, files int, size int64, since time.Time, last *time.Time) gen.CleanupCandidate {
	return gen.CleanupCandidate{
		Package: strPtr(pkg), Version: strPtr(version), Path: strPtr(path), Files: files, Size: size,
		Since: since.UTC(), LastDownloadedAt: timePtr(last),
	}
}

func toPreviewRun(st jobs.PreviewStatus) gen.CleanupPreviewRun {
	run := st.Run
	out := gen.CleanupPreviewRun{
		Status: gen.CleanupPreviewRunStatus(run.Status), Current: st.Current, RequestedBy: run.RequestedBy, RequestedAt: run.RequestedAt.UTC(),
		StartedAt: timePtr(run.StartedAt), FinishedAt: timePtr(run.FinishedAt), Found: run.Total, FoundBytes: run.Bytes, Error: strPtr(run.Error),
	}
	if run.Status == model.PreviewSucceeded {
		res := gen.CleanupPreview{Items: make([]gen.CleanupCandidate, 0, len(run.Items)), Total: run.Total, TotalBytes: run.Bytes, Truncated: run.Truncated}
		for _, c := range run.Items {
			res.Items = append(res.Items, toCandidate(c.Package, c.Version, c.Path, c.Files, c.Size, c.Since, c.LastDownloaded))
		}
		out.Result = &res
	}
	return out
}

func (s *Server) StartCleanupPreview(w http.ResponseWriter, r *http.Request, id gen.ID) {
	p, pol, err := s.cleanupPolicy(r, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	st, err := s.jobs.RequestPreview(r.Context(), pol, p.Username)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, toPreviewRun(st))
}

func (s *Server) GetCleanupPreview(w http.ResponseWriter, r *http.Request, id gen.ID) {
	_, pol, err := s.cleanupPolicy(r, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	st, err := s.jobs.PreviewStatus(r.Context(), pol)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toPreviewRun(st))
}

func (s *Server) setPolicyEnabled(w http.ResponseWriter, r *http.Request, id int64, enabled bool) {
	p, pol, err := s.cleanupPolicy(r, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	pol, err = s.jobs.SetPolicyEnabled(r.Context(), pol, enabled)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	action := "cleanup_policy_disable"
	if enabled {
		action = "cleanup_policy_enable"
	}
	s.auditPolicy(r, p.Username, action, pol)
	writeJSON(w, http.StatusOK, toPolicy(pol))
}

func (s *Server) EnableCleanupPolicy(w http.ResponseWriter, r *http.Request, id gen.ID) {
	s.setPolicyEnabled(w, r, id, true)
}

func (s *Server) DisableCleanupPolicy(w http.ResponseWriter, r *http.Request, id gen.ID) {
	s.setPolicyEnabled(w, r, id, false)
}
