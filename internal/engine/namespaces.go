package engine

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/clock"
)

const (
	namespaceCacheTTL  = 5 * time.Second
	maxNamespacePrefix = 255
	maxOwnerGroup      = 128
)

type NamespaceStore interface {
	ListNamespaces(ctx context.Context, f NamespaceFilter) ([]Namespace, error)
	GetNamespace(ctx context.Context, id int64) (Namespace, error)
	CreateNamespace(ctx context.Context, n Namespace) (Namespace, error)
	ApproveNamespace(ctx context.Context, id int64, reviewer string, at time.Time) (Namespace, error)
	DeleteNamespace(ctx context.Context, id int64, status NamespaceStatus) error
}

type NamespaceRules interface {
	NormalizeNamespacePrefix(f Format, prefix string) (string, error)
	NamespacePathPrefix(f Format, prefix string) string
}

type namespaceEntry struct {
	ns         Namespace
	pathPrefix string
}

type Namespaces struct {
	store    NamespaceStore
	rules    NamespaceRules
	clock    clock.Clock
	mu       sync.Mutex
	loadedAt time.Time
	byFormat map[Format][]namespaceEntry
}

func NewNamespaces(s NamespaceStore, rules NamespaceRules, c clock.Clock) *Namespaces {
	return &Namespaces{store: s, rules: rules, clock: c}
}

func (n *Namespaces) Invalidate() {
	n.mu.Lock()
	n.loadedAt = time.Time{}
	n.mu.Unlock()
}

func (n *Namespaces) approved(ctx context.Context, f Format) ([]namespaceEntry, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	now := n.clock.Now()
	if n.byFormat != nil && now.Sub(n.loadedAt) < namespaceCacheTTL {
		return n.byFormat[f], nil
	}
	all, err := n.store.ListNamespaces(ctx, NamespaceFilter{Status: NamespaceApproved})
	if err != nil {
		if n.byFormat != nil {
			return n.byFormat[f], nil
		}
		return nil, err
	}
	byFormat := map[Format][]namespaceEntry{}
	for _, ns := range all {
		if ns.Status != NamespaceApproved {
			continue
		}
		pp := n.rules.NamespacePathPrefix(ns.Format, ns.Prefix)
		if pp == "" {
			continue
		}
		byFormat[ns.Format] = append(byFormat[ns.Format], namespaceEntry{ns: ns, pathPrefix: pp})
	}
	for _, list := range byFormat {
		slices.SortStableFunc(list, func(a, b namespaceEntry) int { return len(b.pathPrefix) - len(a.pathPrefix) })
	}
	n.byFormat, n.loadedAt = byFormat, now
	return byFormat[f], nil
}

func (n *Namespaces) Match(ctx context.Context, f Format, path string) (Namespace, bool, error) {
	if n == nil {
		return Namespace{}, false, nil
	}
	list, err := n.approved(ctx, f)
	if err != nil {
		return Namespace{}, false, err
	}
	for _, e := range list {
		if strings.HasPrefix(path, e.pathPrefix) {
			return e.ns, true, nil
		}
	}
	return Namespace{}, false, nil
}

func (n *Namespaces) OwnsAny(ctx context.Context, f Format, groups []string) (bool, error) {
	if n == nil || len(groups) == 0 {
		return false, nil
	}
	list, err := n.approved(ctx, f)
	if err != nil {
		return false, err
	}
	for _, e := range list {
		if slices.Contains(groups, e.ns.OwnerGroup) {
			return true, nil
		}
	}
	return false, nil
}

func (n *Namespaces) List(ctx context.Context, f NamespaceFilter) ([]Namespace, error) {
	return n.store.ListNamespaces(ctx, f)
}

type NamespaceRequest struct {
	Format     Format
	Prefix     string
	OwnerGroup string
	Actor      string
	Approve    bool
}

func (n *Namespaces) Request(ctx context.Context, r NamespaceRequest) (Namespace, error) {
	prefix, err := n.normalizePrefix(r.Format, r.Prefix)
	if err != nil {
		return Namespace{}, err
	}
	owner := strings.TrimSpace(r.OwnerGroup)
	if owner == "" || len(owner) > maxOwnerGroup {
		return Namespace{}, apperr.New(apperr.Invalid, "owner_group is required and must be at most 128 characters")
	}
	ns := Namespace{Format: r.Format, Prefix: prefix, OwnerGroup: owner, Status: NamespacePending, RequestedBy: r.Actor}
	if r.Approve {
		ns.Status, ns.ReviewedBy = NamespaceApproved, r.Actor
	}
	created, err := n.store.CreateNamespace(ctx, ns)
	if err != nil {
		if apperr.Is(err, apperr.Conflict) {
			return Namespace{}, apperr.Wrap(apperr.Conflict, "namespace "+prefix+" is already registered or requested", err).
				WithReason(apperr.NamespaceTaken, map[string]any{"prefix": prefix})
		}
		return Namespace{}, err
	}
	if created.Status == NamespaceApproved {
		n.Invalidate()
	}
	return created, nil
}

func (n *Namespaces) Approve(ctx context.Context, id int64, actor string) (Namespace, error) {
	ns, err := n.store.ApproveNamespace(ctx, id, actor, n.clock.Now())
	if err != nil {
		return Namespace{}, err
	}
	n.Invalidate()
	return ns, nil
}

func (n *Namespaces) Reject(ctx context.Context, id int64) (Namespace, error) {
	ns, err := n.store.GetNamespace(ctx, id)
	if err != nil {
		return Namespace{}, err
	}
	if err := n.store.DeleteNamespace(ctx, id, NamespacePending); err != nil {
		return Namespace{}, err
	}
	return ns, nil
}

func (n *Namespaces) Delete(ctx context.Context, id int64) (Namespace, error) {
	ns, err := n.store.GetNamespace(ctx, id)
	if err != nil {
		return Namespace{}, err
	}
	if err := n.store.DeleteNamespace(ctx, id, ""); err != nil {
		return Namespace{}, err
	}
	n.Invalidate()
	return ns, nil
}

func (n *Namespaces) normalizePrefix(f Format, prefix string) (string, error) {
	prefix = strings.TrimSpace(prefix)
	if prefix == "" || len(prefix) > maxNamespacePrefix {
		return "", apperr.New(apperr.Invalid, "prefix is required and must be at most 255 characters")
	}
	return n.rules.NormalizeNamespacePrefix(f, prefix)
}
