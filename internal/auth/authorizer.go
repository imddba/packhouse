package auth

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/obs"
)

const grantCacheTTL = 5 * time.Second

type Authorizer struct {
	svc        *Service
	namespaces *engine.Namespaces
	mu         sync.Mutex
	grants     []Grant
	loadedAt   time.Time
}

func NewAuthorizer(svc *Service, namespaces *engine.Namespaces) *Authorizer {
	return &Authorizer{svc: svc, namespaces: namespaces}
}

func (a *Authorizer) Invalidate() {
	a.mu.Lock()
	a.loadedAt = time.Time{}
	a.mu.Unlock()
}

func (a *Authorizer) current(ctx context.Context) []Grant {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.svc.clock.Now()
	if a.grants != nil && now.Sub(a.loadedAt) < grantCacheTTL {
		return a.grants
	}
	gs, err := a.svc.store.ListGrants(ctx)
	if err != nil {
		a.svc.log.WarnContext(ctx, "reload grants failed; using previous set", "error", err)
		if a.grants == nil {
			return []Grant{}
		}
		return a.grants
	}
	a.grants, a.loadedAt = gs, now
	return gs
}

func tokenAllows(p engine.Principal, repo engine.Repository, action engine.Action) bool {
	if !p.ViaToken {
		return true
	}
	if len(p.TokenRepos) > 0 && !slices.Contains(p.TokenRepos, repo.Name) {
		return false
	}
	if action == engine.ActionAdmin {
		return tokenAdministers(p)
	}
	if slices.Contains(p.TokenScopes, action) {
		return true
	}
	return action == engine.ActionRead && len(p.TokenScopes) > 0
}

func tokenAdministers(p engine.Principal) bool {
	return slices.Contains(p.TokenScopes, engine.ActionWrite) && slices.Contains(p.TokenScopes, engine.ActionDelete)
}

func ActsAsAdmin(p engine.Principal) bool {
	if !p.Admin {
		return false
	}
	return !p.ViaToken || (len(p.TokenRepos) == 0 && tokenAdministers(p))
}

func TokenPermitsMethod(p engine.Principal, method string) (engine.Action, bool) {
	if !p.ViaToken {
		return "", true
	}
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return engine.ActionRead, len(p.TokenScopes) > 0
	case http.MethodDelete:
		return engine.ActionDelete, slices.Contains(p.TokenScopes, engine.ActionDelete)
	}
	return engine.ActionWrite, slices.Contains(p.TokenScopes, engine.ActionWrite)
}

func implies(granted, wanted engine.Action) bool {
	if granted == wanted || granted == engine.ActionAdmin {
		return true
	}
	return wanted == engine.ActionRead && (granted == engine.ActionWrite || granted == engine.ActionDelete)
}

func (a *Authorizer) Can(ctx context.Context, p engine.Principal, repo engine.Repository, path string, action engine.Action) bool {
	if action == engine.ActionRead && repo.Config.Visibility != engine.VisibilityPrivate {
		return true
	}
	if p.Anonymous {
		return false
	}
	if !tokenAllows(p, repo, action) {
		return false
	}
	if p.Admin {
		return true
	}
	if action == engine.ActionWrite && repo.Type == engine.TypeHosted {
		if decided, allowed := a.namespaceWrite(ctx, p, repo, path); decided {
			return allowed
		}
	}
	for _, g := range a.current(ctx) {
		if !subjectMatches(g, p) || !repoMatches(g, repo) || !implies(g.Action, action) {
			continue
		}
		if g.PathPrefix == "" || strings.HasPrefix(path, g.PathPrefix) || (path == "" && action != engine.ActionAdmin) {
			return true
		}
	}
	return false
}

func (a *Authorizer) CanBrowse(ctx context.Context, p engine.Principal, repo engine.Repository, dir string) bool {
	if a.Can(ctx, p, repo, dir, engine.ActionRead) {
		return true
	}
	if p.Anonymous || !tokenAllows(p, repo, engine.ActionRead) {
		return false
	}
	for _, g := range a.current(ctx) {
		if subjectMatches(g, p) && repoMatches(g, repo) && implies(g.Action, engine.ActionRead) && strings.HasPrefix(g.PathPrefix, dir) {
			return true
		}
	}
	return false
}

func (a *Authorizer) namespaceWrite(ctx context.Context, p engine.Principal, repo engine.Repository, path string) (decided, allowed bool) {
	if path == "" {
		owns, err := a.namespaces.OwnsAny(ctx, repo.Format, p.Groups)
		if err != nil {
			a.svc.log.WarnContext(ctx, "load namespaces failed", obs.FieldError, err)
		}
		return owns, owns
	}
	ns, ok, err := a.namespaces.Match(ctx, repo.Format, path)
	if err != nil {
		a.svc.log.WarnContext(ctx, "load namespaces failed; denying namespace write", obs.FieldRepo, repo.Name, obs.FieldPath, path, obs.FieldError, err)
		return true, false
	}
	if !ok {
		return false, false
	}
	if slices.Contains(p.Groups, ns.OwnerGroup) {
		return true, true
	}
	a.svc.log.InfoContext(ctx, "write to internal namespace denied for non-owner",
		obs.FieldRule, "namespace_owner", obs.FieldRepo, repo.Name, obs.FieldPath, path,
		obs.FieldUser, p.Name(), obs.FieldNamespace, ns.Prefix)
	return true, false
}

func (a *Authorizer) IsRepoAdmin(ctx context.Context, p engine.Principal, repo engine.Repository) bool {
	return a.Can(ctx, p, repo, "", engine.ActionAdmin)
}

func subjectMatches(g Grant, p engine.Principal) bool {
	switch g.SubjectType {
	case SubjectUser:
		return g.Subject == p.Username
	case SubjectGroup:
		return slices.Contains(p.Groups, g.Subject)
	}
	return false
}

func repoMatches(g Grant, repo engine.Repository) bool {
	if g.Repository != "" {
		return g.Repository == repo.Name
	}
	return g.RepositoryFormat == "" || g.RepositoryFormat == string(repo.Format)
}

type CreateGrantRequest struct {
	SubjectType      string
	Subject          string
	Repository       string
	RepositoryFormat string
	PathPrefix       string
	Action           engine.Action
}

func (a *Authorizer) CreateGrant(ctx context.Context, actor string, req CreateGrantRequest) (Grant, error) {
	if req.SubjectType != SubjectGroup && req.SubjectType != SubjectUser {
		return Grant{}, apperr.New(apperr.Invalid, "subject_type must be group or user")
	}
	if strings.TrimSpace(req.Subject) == "" {
		return Grant{}, apperr.New(apperr.Invalid, "subject is required")
	}
	switch req.Action {
	case engine.ActionRead, engine.ActionWrite, engine.ActionDelete, engine.ActionAdmin:
	default:
		return Grant{}, apperr.New(apperr.Invalid, "action must be read, write, delete or admin")
	}
	if strings.Contains(req.PathPrefix, "..") || strings.HasPrefix(req.PathPrefix, "/") {
		return Grant{}, apperr.New(apperr.Invalid, "path_prefix must be a relative path")
	}
	g, err := a.svc.store.CreateGrant(ctx, Grant{
		SubjectType: req.SubjectType, Subject: strings.TrimSpace(req.Subject), Repository: req.Repository,
		RepositoryFormat: req.RepositoryFormat, PathPrefix: req.PathPrefix, Action: req.Action, CreatedAt: a.svc.clock.Now(),
	})
	if err != nil {
		return Grant{}, err
	}
	a.Invalidate()
	a.svc.Audit(ctx, AuditEntry{
		Actor: actor, Action: "grant_create", Repository: req.Repository, Path: req.PathPrefix, Result: "success",
		Details: map[string]any{"grant_id": g.ID, "subject": g.Subject, "grant_action": string(g.Action)},
	})
	return g, nil
}

func (a *Authorizer) DeleteGrant(ctx context.Context, actor string, id int64) error {
	if err := a.svc.store.DeleteGrant(ctx, id); err != nil {
		return err
	}
	a.Invalidate()
	a.svc.Audit(ctx, AuditEntry{Actor: actor, Action: "grant_delete", Result: "success", Details: map[string]any{"grant_id": id}})
	return nil
}

func (a *Authorizer) ListGrants(ctx context.Context) ([]Grant, error) {
	return a.svc.store.ListGrants(ctx)
}
