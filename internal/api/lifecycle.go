package api

import (
	"context"
	"net/http"
	"strings"
	"unicode/utf8"

	"example.com/packhouse/internal/api/gen"
	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/auth"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/format"
)

const maxDeprecationMessage = 1000

type versionTarget struct {
	principal engine.Principal
	repo      engine.Repository
	pkg       engine.Package
	version   engine.Version
}

func (s *Server) versionTarget(r *http.Request, id int64, version string, action engine.Action) (versionTarget, error) {
	ctx := r.Context()
	p, err := s.requireUser(r)
	if err != nil {
		return versionTarget{}, err
	}
	store := s.eng.Store()
	sum, err := store.GetPackageSummary(ctx, id)
	if err != nil {
		return versionTarget{}, err
	}
	repo, err := store.GetRepositoryByID(ctx, sum.RepositoryID)
	if err != nil {
		return versionTarget{}, err
	}
	if !s.packageAllows(ctx, p, repo, sum.Package, engine.ActionRead) {
		return versionTarget{}, apperr.New(apperr.NotFound, "package not found")
	}
	if !s.packageAllows(ctx, p, repo, sum.Package, action) {
		return versionTarget{}, apperr.New(apperr.Forbidden, "permission denied")
	}
	v, err := store.FindVersion(ctx, sum.ID, version)
	if err != nil {
		return versionTarget{}, notFoundAs(err, "version "+version+" not found")
	}
	return versionTarget{principal: p, repo: repo, pkg: sum.Package, version: v}, nil
}

func notFoundAs(err error, msg string) error {
	if apperr.Is(err, apperr.NotFound) {
		return apperr.New(apperr.NotFound, msg)
	}
	return err
}

func (t versionTarget) ref() engine.VersionRef {
	return engine.VersionRef{Repo: t.repo, Package: t.pkg, Version: t.version, Actor: t.principal.Username}
}

func (s *Server) auditVersion(r *http.Request, t versionTarget, action string, details map[string]any) {
	details["package"], details["version"] = t.pkg.Name, t.version.Version
	s.auth.Audit(r.Context(), auth.AuditEntry{
		Actor: t.principal.Username, RemoteAddr: remoteAddr(r), Action: action, Repository: t.repo.Name,
		Path: t.pkg.Name + "@" + t.version.Version, Result: "success", Details: details,
	})
}

func filePaths(assets []engine.Asset) []string {
	out := make([]string, 0, len(assets))
	for _, a := range assets {
		out = append(out, a.Path)
	}
	return out
}

func (s *Server) DeleteComponentVersion(w http.ResponseWriter, r *http.Request, id gen.ID, version string) {
	s.moveVersion(w, r, id, version, false)
}

func (s *Server) RestoreComponentVersion(w http.ResponseWriter, r *http.Request, id gen.ID, version gen.VersionName) {
	s.moveVersion(w, r, id, version, true)
}

func (s *Server) moveVersion(w http.ResponseWriter, r *http.Request, id int64, version string, restore bool) {
	t, err := s.versionTarget(r, id, version, engine.ActionDelete)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	action, move := "version_delete", s.eng.DeleteVersion
	if restore {
		action, move = "version_restore", s.eng.RestoreVersion
	}
	assets, err := move(r.Context(), t.ref())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.auditVersion(r, t, action, map[string]any{"files": filePaths(assets)})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) DeprecateComponentVersion(w http.ResponseWriter, r *http.Request, id gen.ID, version gen.VersionName) {
	var in gen.DeprecationInput
	if err := decode(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	msg := strings.TrimSpace(in.Message)
	if msg == "" || utf8.RuneCountInString(msg) > maxDeprecationMessage {
		s.fail(w, r, apperr.New(apperr.Invalid, "a deprecation message of at most 1000 characters is required"))
		return
	}
	s.setDeprecation(w, r, id, version, msg)
}

func (s *Server) UndeprecateComponentVersion(w http.ResponseWriter, r *http.Request, id gen.ID, version gen.VersionName) {
	s.setDeprecation(w, r, id, version, "")
}

func (s *Server) setDeprecation(w http.ResponseWriter, r *http.Request, id int64, version, msg string) {
	t, err := s.versionTarget(r, id, version, engine.ActionWrite)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d, ok := format.Capability[format.Deprecations](s.formats, t.repo.Format)
	if !ok {
		s.fail(w, r, apperr.New(apperr.Invalid, string(t.repo.Format)+" packages cannot be deprecated; delete the version or publish a fixed one instead"))
		return
	}
	if err := d.SetDeprecation(r.Context(), t.repo, t.pkg, t.version, msg, t.principal.Username); err != nil {
		s.fail(w, r, err)
		return
	}
	action := "version_deprecate"
	if msg == "" {
		action = "version_undeprecate"
	}
	s.auditVersion(r, t, action, map[string]any{"message": msg})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) canDelete(ctx context.Context, p engine.Principal, repo engine.Repository, pkg engine.Package) bool {
	return !p.Anonymous && repo.Type == engine.TypeHosted && s.packageAllows(ctx, p, repo, pkg, engine.ActionDelete)
}

func (s *Server) canDeprecate(ctx context.Context, p engine.Principal, repo engine.Repository, pkg engine.Package) bool {
	_, ok := format.Capability[format.Deprecations](s.formats, repo.Format)
	return ok && !p.Anonymous && repo.Type == engine.TypeHosted && s.packageAllows(ctx, p, repo, pkg, engine.ActionWrite)
}

func (s *Server) ListRecycleBin(w http.ResponseWriter, r *http.Request, params gen.ListRecycleBinParams) {
	ctx := r.Context()
	p, err := s.requireUser(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	repos, err := s.repos.List(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	byID := map[int64]engine.Repository{}
	ids := []int64{}
	for _, repo := range repos {
		if repo.Type != engine.TypeHosted || (params.Repository != nil && *params.Repository != repo.Name) || !s.visibleTo(ctx, p, repo) {
			continue
		}
		byID[repo.ID] = repo
		ids = append(ids, repo.ID)
	}
	page, err := s.eng.Store().ListRecycleBin(ctx, engine.RecycleBinQuery{
		Repositories: ids, Package: deref(params.Package), PackageID: deref(params.Component), Cursor: deref(params.Cursor), Limit: deref(params.Limit),
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	retention := s.jobs.Settings().RecycleRetention
	admin := map[int64]bool{}
	out := gen.RecycleBinPage{Items: make([]gen.RecycleBinEntry, 0, len(page.Items)), NextCursor: strPtr(page.NextCursor)}
	for _, it := range page.Items {
		repo, ok := byID[it.RepositoryID]
		if !ok || it.DeletedAt == nil || !s.authz.Can(ctx, p, repo, it.Path, engine.ActionDelete) {
			continue
		}
		canPurge, seen := admin[repo.ID]
		if !seen {
			canPurge = s.authz.IsRepoAdmin(ctx, p, repo) && !p.ViaToken
			admin[repo.ID] = canPurge
		}
		out.Items = append(out.Items, gen.RecycleBinEntry{
			Id: it.ID, Repository: repo.Name, Path: it.Path, Size: it.Size, ComponentId: it.PackageID,
			Package: strPtr(it.Package), Version: strPtr(it.Version), DeletedBy: it.DeletedBy,
			DeletedAt: it.DeletedAt.UTC(), ExpiresAt: it.DeletedAt.Add(retention).UTC(), CanPurge: canPurge,
		})
	}
	writeJSON(w, http.StatusOK, out)
}
