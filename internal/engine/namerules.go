package engine

import (
	"context"
	"net/http"
	"strconv"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/obs"
)

const (
	RuleInternalNamespace  = "internal_namespace"
	RuleUpstreamNameExists = "upstream_name_exists"
	RuleSameNameShield     = "same_name_shield"
)

func (e *Engine) Namespaces() *Namespaces {
	return e.namespaces
}

func (e *Engine) internalNamespace(ctx context.Context, repo Repository, p string) error {
	ns, ok, err := e.namespaces.Match(ctx, repo.Format, p)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	e.countRule(repo, RuleInternalNamespace)
	e.log.InfoContext(ctx, "internal namespace is not fetched from upstream",
		obs.FieldRule, RuleInternalNamespace, obs.FieldRepo, repo.Name, obs.FieldFormat, string(repo.Format),
		obs.FieldPath, p, obs.FieldNamespace, ns.Prefix)
	return apperr.New(apperr.NotFound, "path belongs to an internal namespace and is not fetched from upstream")
}

func (e *Engine) UpstreamExists(ctx context.Context, repo Repository, p string) (bool, error) {
	if repo.Type != TypeProxy {
		return false, apperr.New(apperr.Invalid, "not a proxy repository")
	}
	if repo.Config.Proxy != nil && repo.Config.Proxy.Mode == ProxyCacheOnly {
		entry, err := e.store.FindProxyEntry(ctx, repo.ID, p)
		if err != nil {
			if apperr.Is(err, apperr.NotFound) {
				return false, nil
			}
			return false, err
		}
		return !entry.FetchedAt.IsZero() && !entry.Negative, nil
	}
	resp, err := e.upstreams.do(ctx, repo, upstreamRequest{path: p})
	if err != nil {
		e.countUpstream(repo, "error")
		return false, apperr.Wrap(apperr.Unavailable, "upstream "+repo.Name+" is unavailable", err)
	}
	_ = resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		e.countUpstream(repo, "probe_found")
		return true, nil
	case http.StatusNotFound, http.StatusGone:
		e.countUpstream(repo, "probe_missing")
		return false, nil
	}
	e.countUpstream(repo, "error")
	return false, apperr.New(apperr.Unavailable, "upstream "+repo.Name+" returned status "+strconv.Itoa(resp.StatusCode))
}

type NameCheck struct {
	Repo      Repository
	Package   string
	Path      string
	Probe     string
	Upstreams []Repository
}

func (e *Engine) CheckPackageName(ctx context.Context, c NameCheck) error {
	repo := c.Repo
	if repo.Type != TypeHosted || !repo.Config.UpstreamNameCheck() || c.Probe == "" || len(c.Upstreams) == 0 {
		return nil
	}
	if _, ok, err := e.namespaces.Match(ctx, repo.Format, c.Path); err != nil || ok {
		return err
	}
	if _, err := e.store.FindPackage(ctx, repo.ID, c.Package); err == nil || !apperr.Is(err, apperr.NotFound) {
		return err
	}
	var unavailable error
	for _, up := range c.Upstreams {
		found, err := e.UpstreamExists(ctx, up, c.Probe)
		if err != nil {
			if unavailable == nil {
				unavailable = err
			}
			continue
		}
		if found {
			e.countRule(repo, RuleUpstreamNameExists)
			e.log.InfoContext(ctx, "new package name already exists upstream",
				obs.FieldRule, RuleUpstreamNameExists, obs.FieldRepo, repo.Name, obs.FieldFormat, string(repo.Format),
				obs.FieldPackage, c.Package, obs.FieldUpstream, up.Name)
			return apperr.New(apperr.Conflict, "package "+c.Package+" already exists upstream in "+up.Name+
				"; register an internal namespace covering it before publishing").
				WithReason(apperr.ExistsUpstream, map[string]any{"repository": repo.Name, "package": c.Package, "upstream": up.Name})
		}
	}
	if unavailable != nil {
		e.log.WarnContext(ctx, "upstream name check could not reach an upstream",
			obs.FieldRepo, repo.Name, obs.FieldPackage, c.Package, obs.FieldError, unavailable)
		return apperr.Wrap(apperr.Unavailable, "cannot check whether package "+c.Package+" exists upstream; try again later", unavailable)
	}
	return nil
}

func (e *Engine) countRule(repo Repository, rule string) {
	if e.metrics != nil {
		e.metrics.NamespaceRules.WithLabelValues(repo.Name, rule).Inc()
	}
}

type ShieldCheck struct {
	Group         Repository
	Members       []Repository
	Package       string
	FormatDefault bool
}

func (e *Engine) Shielded(ctx context.Context, c ShieldCheck) (bool, error) {
	group := c.Group
	if group.Type != TypeGroup || c.Package == "" || !group.Config.Group.ShieldEnabled(c.FormatDefault) {
		return false, nil
	}
	if group.Config.Group != nil && len(group.Config.Group.ShieldExceptions) > 0 && NameAllowed(group.Config.Group.ShieldExceptions, c.Package) {
		return false, nil
	}
	for _, m := range c.Members {
		if m.Type != TypeHosted {
			continue
		}
		pkg, err := e.store.FindPackage(ctx, m.ID, c.Package)
		if apperr.Is(err, apperr.NotFound) {
			continue
		}
		if err != nil {
			return false, err
		}
		versions, err := e.store.ListVersions(ctx, pkg.ID)
		if err != nil {
			return false, err
		}
		if len(versions) == 0 {
			continue
		}
		e.countRule(group, RuleSameNameShield)
		e.log.InfoContext(ctx, "upstream versions hidden because a hosted member has the package",
			obs.FieldRule, RuleSameNameShield, obs.FieldRepo, group.Name, obs.FieldFormat, string(group.Format),
			obs.FieldPackage, c.Package, "hosted", m.Name)
		return true, nil
	}
	return false, nil
}

func WithoutProxies(members []Repository) []Repository {
	out := make([]Repository, 0, len(members))
	for _, m := range members {
		if m.Type != TypeProxy {
			out = append(out, m)
		}
	}
	return out
}
