package engine

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/clock"
)

const (
	namespaceCacheTTL  = 5 * time.Second
	maxNamespacePrefix = 255
	maxOwnerGroup      = 128
)

var mavenNamespacePattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]*(\.[A-Za-z0-9_][A-Za-z0-9_-]*)*$`)

type NamespaceStore interface {
	ListNamespaces(ctx context.Context, f NamespaceFilter) ([]Namespace, error)
	GetNamespace(ctx context.Context, id int64) (Namespace, error)
	CreateNamespace(ctx context.Context, n Namespace) (Namespace, error)
	ApproveNamespace(ctx context.Context, id int64, reviewer string, at time.Time) (Namespace, error)
	DeleteNamespace(ctx context.Context, id int64, status NamespaceStatus) error
}

type Namespaces struct {
	store    NamespaceStore
	clock    clock.Clock
	mu       sync.Mutex
	loadedAt time.Time
	byFormat map[Format][]Namespace
}

func NewNamespaces(s NamespaceStore, c clock.Clock) *Namespaces {
	return &Namespaces{store: s, clock: c}
}

func (n *Namespaces) Invalidate() {
	n.mu.Lock()
	n.loadedAt = time.Time{}
	n.mu.Unlock()
}

func (n *Namespaces) approved(ctx context.Context, f Format) ([]Namespace, error) {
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
	byFormat := map[Format][]Namespace{}
	for _, ns := range all {
		byFormat[ns.Format] = append(byFormat[ns.Format], ns)
	}
	for _, list := range byFormat {
		slices.SortStableFunc(list, func(a, b Namespace) int { return len(b.PathPrefix()) - len(a.PathPrefix()) })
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
	for _, ns := range list {
		if ns.Covers(f, path) {
			return ns, true, nil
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
	for _, ns := range list {
		if slices.Contains(groups, ns.OwnerGroup) {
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
	prefix, err := NormalizeNamespacePrefix(r.Format, r.Prefix)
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
			return Namespace{}, apperr.Wrap(apperr.Conflict, "namespace "+prefix+" is already registered or requested", err)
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

func NormalizeNamespacePrefix(f Format, prefix string) (string, error) {
	prefix = strings.TrimSpace(prefix)
	if prefix == "" || len(prefix) > maxNamespacePrefix {
		return "", apperr.New(apperr.Invalid, "prefix is required and must be at most 255 characters")
	}
	switch f {
	case FormatMaven:
		if !mavenNamespacePattern.MatchString(prefix) {
			return "", apperr.New(apperr.Invalid, "prefix must be a groupId prefix such as com.company")
		}
		return prefix, nil
	case FormatGo:
		if !validGoPrefix(prefix) {
			return "", apperr.New(apperr.Invalid, "prefix must be a module path prefix such as git.example.com/")
		}
		return prefix, nil
	}
	return "", apperr.New(apperr.Invalid, "namespaces are supported for the maven and go formats")
}

func validGoPrefix(p string) bool {
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, ".") || strings.ContainsAny(p, `\@`) {
		return false
	}
	for _, r := range p {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	for _, seg := range strings.Split(strings.TrimSuffix(p, "/"), "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}
