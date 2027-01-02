package api

import (
	"net/http"
	"slices"
	"time"

	"example.com/packhouse/internal/api/gen"
	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/auth"
	"example.com/packhouse/internal/engine"
)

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
	groups, err := s.auth.GroupSummaries(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	names := make([]string, 0, len(groups))
	summaries := make([]gen.GroupSummary, 0, len(groups))
	for _, g := range groups {
		names = append(names, g.Name)
		summaries = append(summaries, gen.GroupSummary{Name: g.Name, Members: g.Members, Admin: g.Admin})
	}
	writeJSON(w, http.StatusOK, gen.GroupList{Items: names, Summaries: &summaries})
}

func (s *Server) GetGroup(w http.ResponseWriter, r *http.Request, group string) {
	if _, err := s.requireAdmin(r); err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	members, truncated, err := s.auth.GroupMembers(ctx, group)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	grants, err := s.authz.ListGrants(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	namespaces, err := s.eng.Namespaces().List(ctx, engine.NamespaceFilter{})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := gen.GroupDetail{
		Name: group, Admin: s.auth.IsAdminGroup(group), MembersTruncated: truncated,
		Members: make([]gen.GroupMember, 0, len(members)), Grants: []gen.Grant{}, Namespaces: []gen.Namespace{},
	}
	for _, u := range members {
		out.Members = append(out.Members, gen.GroupMember{
			Id: u.ID, Username: u.Username, DisplayName: strPtr(u.DisplayName), Source: u.Source, Status: gen.GroupMemberStatus(u.Status),
		})
	}
	for _, g := range grants {
		if g.SubjectType == auth.SubjectGroup && g.Subject == group {
			out.Grants = append(out.Grants, toGrant(g))
		}
	}
	for _, n := range namespaces {
		if n.OwnerGroup == group {
			out.Namespaces = append(out.Namespaces, toNamespace(n))
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) AddGroupMember(w http.ResponseWriter, r *http.Request, group string, id gen.ID) {
	s.setGroupMember(w, r, group, id, true)
}

func (s *Server) RemoveGroupMember(w http.ResponseWriter, r *http.Request, group string, id gen.ID) {
	s.setGroupMember(w, r, group, id, false)
}

func (s *Server) setGroupMember(w http.ResponseWriter, r *http.Request, group string, id int64, member bool) {
	p, err := s.requireAdmin(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.auth.SetGroupMember(r.Context(), p, group, id, member); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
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
