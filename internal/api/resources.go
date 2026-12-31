package api

import (
	"net/http"
	"slices"
	"time"

	"golang.org/x/mod/semver"

	"example.com/packhouse/internal/adapter/maven"
	"example.com/packhouse/internal/api/gen"
	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/auth"
	"example.com/packhouse/internal/engine"
)

func (s *Server) SearchComponents(w http.ResponseWriter, r *http.Request, params gen.SearchComponentsParams) {
	ctx := r.Context()
	p := s.identity(r).Principal
	repos, err := s.repos.List(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ids := []int64{}
	want := deref(params.Repository)
	for _, repo := range repos {
		if repo.Type != engine.TypeHosted {
			continue
		}
		if want != "" && repo.Name != want {
			continue
		}
		if s.visibleTo(ctx, p, repo) {
			ids = append(ids, repo.ID)
		}
	}
	page, err := s.eng.Store().SearchPackages(ctx, engine.SearchQuery{
		Text: deref(params.Q), Checksum: deref(params.Checksum), Repositories: ids,
		Cursor: deref(params.Cursor), Limit: deref(params.Limit),
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := gen.ComponentPage{Items: make([]gen.ComponentSummary, 0, len(page.Items)), NextCursor: strPtr(page.NextCursor)}
	for _, it := range page.Items {
		out.Items = append(out.Items, gen.ComponentSummary{
			Id: it.ID, Repository: it.RepositoryName, Format: string(it.Format), Name: it.Name, Namespace: it.Namespace,
			LatestVersion: strPtr(it.LatestVersion), VersionCount: it.VersionCount, UpdatedAt: it.UpdatedAt.UTC(),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) GetComponent(w http.ResponseWriter, r *http.Request, id gen.ID) {
	ctx := r.Context()
	p := s.identity(r).Principal
	store := s.eng.Store()
	pkg, err := store.GetPackage(ctx, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	repo, err := store.GetRepositoryByID(ctx, pkg.RepositoryID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !s.authz.Can(ctx, p, repo, "", engine.ActionRead) {
		s.fail(w, r, apperr.New(apperr.NotFound, "package not found"))
		return
	}
	versions, err := store.ListVersions(ctx, pkg.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	switch repo.Format {
	case engine.FormatMaven:
		slices.SortStableFunc(versions, func(a, b engine.Version) int { return -maven.CompareVersions(a.Version, b.Version) })
	case engine.FormatGo:
		slices.SortStableFunc(versions, func(a, b engine.Version) int { return -semver.Compare(a.Version, b.Version) })
	}
	out := gen.ComponentDetail{
		Id: pkg.ID, Repository: repo.Name, Format: string(repo.Format), Name: pkg.Name, Namespace: pkg.Namespace,
		UpdatedAt: pkg.UpdatedAt.UTC(), VersionCount: len(versions), Versions: make([]gen.ComponentVersion, 0, len(versions)),
		CanDelete: s.authz.Can(ctx, p, repo, "", engine.ActionDelete),
	}
	var latest time.Time
	for _, v := range versions {
		assets, err := store.ListVersionAssets(ctx, v.ID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		cv := gen.ComponentVersion{Version: v.Version, Status: string(v.Status), PublishedBy: v.PublishedBy, PublishedAt: v.PublishedAt.UTC(), Assets: make([]gen.Asset, 0, len(assets))}
		for _, a := range assets {
			cv.Assets = append(cv.Assets, s.toAsset(repo.Name, a))
		}
		out.Versions = append(out.Versions, cv)
		if v.PublishedAt.After(latest) {
			latest = v.PublishedAt
			lv := v.Version
			out.LatestVersion = &lv
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func toToken(t auth.Token) gen.Token {
	scopes := make([]gen.TokenScope, 0, len(t.Scopes))
	for _, sc := range t.Scopes {
		scopes = append(scopes, gen.TokenScope(sc))
	}
	repos := t.Repositories
	if repos == nil {
		repos = []string{}
	}
	return gen.Token{
		Id: t.ID, Name: t.Name, DisplayPrefix: t.DisplayPrefix, Scopes: scopes, Repositories: repos,
		OwnerGroup: strPtr(t.OwnerGroup), ExpiresAt: t.ExpiresAt.UTC(), LastUsedAt: timePtr(t.LastUsedAt),
		CreatedBy: t.CreatedBy, CreatedAt: t.CreatedAt.UTC(),
	}
}

func (s *Server) ListTokens(w http.ResponseWriter, r *http.Request) {
	p, err := s.requireUser(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	tokens, err := s.auth.ListTokens(r.Context(), p)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := gen.TokenList{Items: make([]gen.Token, 0, len(tokens))}
	for _, t := range tokens {
		out.Items = append(out.Items, toToken(t))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) CreateToken(w http.ResponseWriter, r *http.Request) {
	p, err := s.requireUser(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in gen.TokenInput
	if err := decode(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	scopes := make([]engine.Action, 0, len(in.Scopes))
	for _, sc := range in.Scopes {
		scopes = append(scopes, engine.Action(sc))
	}
	days := deref(in.ExpiresInDays)
	if in.ExpiresInDays != nil && (days < 1 || days > 365) {
		s.fail(w, r, apperr.New(apperr.Invalid, "expires_in_days must be between 1 and 365"))
		return
	}
	secret, t, err := s.auth.CreateToken(r.Context(), p, auth.CreateTokenRequest{
		Name: in.Name, Scopes: scopes, Repositories: deref(in.Repositories),
		ExpiresIn: time.Duration(days) * 24 * time.Hour, OwnerGroup: deref(in.OwnerGroup),
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, gen.CreatedToken{Token: toToken(t), Secret: secret})
}

func (s *Server) RevokeToken(w http.ResponseWriter, r *http.Request, id gen.ID) {
	p, err := s.requireUser(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.auth.RevokeToken(r.Context(), p, id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func toUser(u auth.User) gen.User {
	groups := u.Groups
	if groups == nil {
		groups = []string{}
	}
	return gen.User{
		Id: u.ID, Username: u.Username, Source: u.Source, DisplayName: strPtr(u.DisplayName), Email: strPtr(u.Email),
		Status: gen.UserStatus(u.Status), Groups: groups, MustChangePassword: u.MustChangePassword,
		LockedUntil: timePtr(u.LockedUntil), LastLoginAt: timePtr(u.LastLoginAt), CreatedAt: u.CreatedAt.UTC(),
	}
}

func (s *Server) ListUsers(w http.ResponseWriter, r *http.Request, params gen.ListUsersParams) {
	if _, err := s.requireAdmin(r); err != nil {
		s.fail(w, r, err)
		return
	}
	page, err := s.auth.ListUsers(r.Context(), deref(params.Q), deref(params.Cursor), deref(params.Limit))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := gen.UserPage{Items: make([]gen.User, 0, len(page.Items)), NextCursor: strPtr(page.NextCursor)}
	for _, u := range page.Items {
		out.Items = append(out.Items, toUser(u))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) CreateUser(w http.ResponseWriter, r *http.Request) {
	p, err := s.requireAdmin(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in gen.UserInput
	if err := decode(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	u, err := s.auth.CreateUser(r.Context(), p.Username, auth.CreateUserRequest{
		Username: in.Username, Password: in.Password, DisplayName: deref(in.DisplayName), Email: deref(in.Email),
		Groups: deref(in.Groups), MustChangePassword: true,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toUser(u))
}

func (s *Server) UpdateUser(w http.ResponseWriter, r *http.Request, id gen.ID) {
	p, err := s.requireAdmin(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in gen.UserUpdate
	if err := decode(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	if id == p.UserID && deref(in.Disabled) {
		s.fail(w, r, apperr.New(apperr.Invalid, "you cannot disable your own account"))
		return
	}
	if id == p.UserID && in.Groups != nil && !slices.Contains(*in.Groups, s.auth.Config().AdminGroup) {
		s.fail(w, r, apperr.New(apperr.Invalid, "you cannot remove your own administrator role"))
		return
	}
	u, err := s.auth.UpdateUser(r.Context(), p.Username, id, auth.UpdateUserRequest{
		DisplayName: in.DisplayName, Email: in.Email, Disabled: in.Disabled, Groups: in.Groups,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toUser(u))
}

func (s *Server) ResetUserPassword(w http.ResponseWriter, r *http.Request, id gen.ID) {
	p, err := s.requireAdmin(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in gen.PasswordReset
	if err := decode(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.auth.ResetPassword(r.Context(), p.Username, id, in.Password); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) ListGroups(w http.ResponseWriter, r *http.Request) {
	if _, err := s.requireAdmin(r); err != nil {
		s.fail(w, r, err)
		return
	}
	names, err := s.auth.ListGroupNames(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if names == nil {
		names = []string{}
	}
	writeJSON(w, http.StatusOK, gen.GroupList{Items: names})
}

func toGrant(g auth.Grant) gen.Grant {
	return gen.Grant{
		Id: g.ID, SubjectType: gen.GrantSubjectType(g.SubjectType), Subject: g.Subject, Repository: strPtr(g.Repository),
		RepositoryFormat: strPtr(g.RepositoryFormat), PathPrefix: strPtr(g.PathPrefix), Action: gen.GrantAction(g.Action),
		CreatedAt: g.CreatedAt.UTC(),
	}
}

func (s *Server) ListGrants(w http.ResponseWriter, r *http.Request) {
	if _, err := s.requireAdmin(r); err != nil {
		s.fail(w, r, err)
		return
	}
	grants, err := s.authz.ListGrants(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := gen.GrantList{Items: make([]gen.Grant, 0, len(grants))}
	for _, g := range grants {
		out.Items = append(out.Items, toGrant(g))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) CreateGrant(w http.ResponseWriter, r *http.Request) {
	p, err := s.requireAdmin(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in gen.GrantInput
	if err := decode(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	repo := deref(in.Repository)
	if repo != "" {
		if _, err := s.repos.Get(r.Context(), repo); err != nil {
			s.fail(w, r, apperr.New(apperr.Invalid, "repository not found: "+repo))
			return
		}
	}
	g, err := s.authz.CreateGrant(r.Context(), p.Username, auth.CreateGrantRequest{
		SubjectType: string(in.SubjectType), Subject: in.Subject, Repository: repo,
		RepositoryFormat: deref(in.RepositoryFormat), PathPrefix: deref(in.PathPrefix), Action: engine.Action(in.Action),
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toGrant(g))
}

func (s *Server) DeleteGrant(w http.ResponseWriter, r *http.Request, id gen.ID) {
	p, err := s.requireAdmin(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.authz.DeleteGrant(r.Context(), p.Username, id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) ListAudit(w http.ResponseWriter, r *http.Request, params gen.ListAuditParams) {
	if _, err := s.requireAdmin(r); err != nil {
		s.fail(w, r, err)
		return
	}
	page, err := s.audit.ListAudit(r.Context(), deref(params.Cursor), deref(params.Limit))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := gen.AuditPage{Items: make([]gen.AuditEntry, 0, len(page.Items)), NextCursor: strPtr(page.NextCursor)}
	for _, e := range page.Items {
		entry := gen.AuditEntry{
			OccurredAt: e.OccurredAt.UTC(), Actor: e.Actor, Action: e.Action, Result: e.Result,
			RemoteAddr: strPtr(e.RemoteAddr), Repository: strPtr(e.Repository), Path: strPtr(e.Path),
		}
		if len(e.Details) > 0 {
			d := e.Details
			entry.Details = &d
		}
		out.Items = append(out.Items, entry)
	}
	writeJSON(w, http.StatusOK, out)
}
