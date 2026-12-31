package engine

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/clock"
)

type memNamespaceStore struct {
	mu      sync.Mutex
	items   []Namespace
	nextID  int64
	lists   int
	listErr error
}

func (s *memNamespaceStore) ListNamespaces(_ context.Context, f NamespaceFilter) ([]Namespace, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lists++
	if s.listErr != nil {
		return nil, s.listErr
	}
	var out []Namespace
	for _, n := range s.items {
		if (f.Status == "" || n.Status == f.Status) && (f.Format == "" || n.Format == f.Format) {
			out = append(out, n)
		}
	}
	return out, nil
}

func (s *memNamespaceStore) GetNamespace(_ context.Context, id int64) (Namespace, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, n := range s.items {
		if n.ID == id {
			return n, nil
		}
	}
	return Namespace{}, apperr.New(apperr.NotFound, "namespace not found")
}

func (s *memNamespaceStore) CreateNamespace(_ context.Context, n Namespace) (Namespace, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, existing := range s.items {
		if existing.Format == n.Format && existing.Prefix == n.Prefix {
			return Namespace{}, apperr.New(apperr.Conflict, "namespace already exists")
		}
	}
	s.nextID++
	n.ID = s.nextID
	s.items = append(s.items, n)
	return n, nil
}

func (s *memNamespaceStore) ApproveNamespace(_ context.Context, id int64, reviewer string, at time.Time) (Namespace, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, n := range s.items {
		if n.ID == id {
			if n.Status != NamespacePending {
				return Namespace{}, apperr.New(apperr.Conflict, "not pending")
			}
			s.items[i].Status, s.items[i].ReviewedBy, s.items[i].UpdatedAt = NamespaceApproved, reviewer, at
			return s.items[i], nil
		}
	}
	return Namespace{}, apperr.New(apperr.NotFound, "namespace not found")
}

func (s *memNamespaceStore) DeleteNamespace(_ context.Context, id int64, status NamespaceStatus) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, n := range s.items {
		if n.ID == id {
			if status != "" && n.Status != status {
				return apperr.New(apperr.Conflict, "not pending")
			}
			s.items = append(s.items[:i], s.items[i+1:]...)
			return nil
		}
	}
	return apperr.New(apperr.NotFound, "namespace not found")
}

func (s *memNamespaceStore) setListErr(err error) {
	s.mu.Lock()
	s.listErr = err
	s.mu.Unlock()
}

func TestNormalizeNamespacePrefix(t *testing.T) {
	t.Parallel()
	valid := []struct {
		format Format
		in     string
		want   string
	}{
		{FormatMaven, " com.company ", "com.company"},
		{FormatMaven, "io.github.some-user", "io.github.some-user"},
		{FormatMaven, "com", "com"},
		{FormatGo, "git.example.com/", "git.example.com/"},
		{FormatGo, "github.com/Company/tools", "github.com/Company/tools"},
	}
	for _, c := range valid {
		got, err := NormalizeNamespacePrefix(c.format, c.in)
		if err != nil || got != c.want {
			t.Errorf("NormalizeNamespacePrefix(%s, %q) = %q, %v", c.format, c.in, got, err)
		}
	}
	invalid := []struct {
		format Format
		in     string
	}{
		{FormatMaven, ""},
		{FormatMaven, "com..company"},
		{FormatMaven, "com.company."},
		{FormatMaven, "com/company"},
		{FormatMaven, ".com"},
		{FormatGo, "/abs"},
		{FormatGo, ".hidden"},
		{FormatGo, "a//b"},
		{FormatGo, "a/../b"},
		{FormatGo, "a b"},
		{FormatGo, "a\tb"},
		{FormatGo, "mod@v1"},
		{FormatGo, `a\b`},
		{Format("npm"), "@company"},
		{FormatMaven, string(make([]byte, 256))},
	}
	for _, c := range invalid {
		if _, err := NormalizeNamespacePrefix(c.format, c.in); !apperr.Is(err, apperr.Invalid) {
			t.Errorf("NormalizeNamespacePrefix(%s, %q) error = %v, want invalid", c.format, c.in, err)
		}
	}
}

func TestNilNamespacesMatchNothing(t *testing.T) {
	t.Parallel()
	var n *Namespaces
	if _, ok, err := n.Match(context.Background(), FormatMaven, "com/a/b"); ok || err != nil {
		t.Fatalf("nil Match = %v, %v", ok, err)
	}
	if ok, err := n.OwnsAny(context.Background(), FormatMaven, []string{"a"}); ok || err != nil {
		t.Fatalf("nil OwnsAny = %v, %v", ok, err)
	}
}

func TestNamespacesLifecycleAndLongestMatch(t *testing.T) {
	t.Parallel()
	clk := clock.NewFake(unitEpoch)
	s := &memNamespaceStore{}
	n := NewNamespaces(s, clk)
	ctx := context.Background()

	pending, err := n.Request(ctx, NamespaceRequest{Format: FormatMaven, Prefix: "com.company", OwnerGroup: " platform ", Actor: "alice"})
	if err != nil || pending.Status != NamespacePending || pending.OwnerGroup != "platform" || pending.ReviewedBy != "" {
		t.Fatalf("request = %+v, %v", pending, err)
	}
	if _, ok, _ := n.Match(ctx, FormatMaven, "com/company/x/1/x-1.jar"); ok {
		t.Fatal("pending namespace must not match")
	}
	if _, err := n.Request(ctx, NamespaceRequest{Format: FormatMaven, Prefix: "com.company", OwnerGroup: "other", Actor: "bob"}); !apperr.Is(err, apperr.Conflict) {
		t.Fatalf("duplicate error = %v", err)
	}
	if _, err := n.Request(ctx, NamespaceRequest{Format: FormatMaven, Prefix: "com.x", OwnerGroup: " ", Actor: "bob"}); !apperr.Is(err, apperr.Invalid) {
		t.Fatalf("missing owner error = %v", err)
	}
	if _, err := n.Request(ctx, NamespaceRequest{Format: FormatMaven, Prefix: "bad..prefix", OwnerGroup: "g"}); !apperr.Is(err, apperr.Invalid) {
		t.Fatalf("bad prefix error = %v", err)
	}

	approved, err := n.Approve(ctx, pending.ID, "admin")
	if err != nil || approved.Status != NamespaceApproved || approved.ReviewedBy != "admin" || !approved.UpdatedAt.Equal(unitEpoch) {
		t.Fatalf("approve = %+v, %v", approved, err)
	}
	nested, err := n.Request(ctx, NamespaceRequest{Format: FormatMaven, Prefix: "com.company.team", OwnerGroup: "team", Actor: "admin", Approve: true})
	if err != nil || nested.Status != NamespaceApproved || nested.ReviewedBy != "admin" {
		t.Fatalf("admin request = %+v, %v", nested, err)
	}
	if ns, ok, err := n.Match(ctx, FormatMaven, "com/company/team/lib/1/lib-1.jar"); err != nil || !ok || ns.OwnerGroup != "team" {
		t.Fatalf("nested match = %+v %v %v", ns, ok, err)
	}
	if ns, ok, _ := n.Match(ctx, FormatMaven, "com/company/other/1/other-1.jar"); !ok || ns.OwnerGroup != "platform" {
		t.Fatalf("parent match = %+v %v", ns, ok)
	}
	if _, ok, _ := n.Match(ctx, FormatGo, "com/company/other/@v/list"); ok {
		t.Fatal("namespaces apply only to their own format")
	}
	if owns, _ := n.OwnsAny(ctx, FormatMaven, []string{"x", "team"}); !owns {
		t.Fatal("team owns a maven namespace")
	}
	if owns, _ := n.OwnsAny(ctx, FormatMaven, nil); owns {
		t.Fatal("no groups own nothing")
	}
	if owns, _ := n.OwnsAny(ctx, FormatMaven, []string{"x"}); owns {
		t.Fatal("x owns nothing")
	}

	toReject, _ := n.Request(ctx, NamespaceRequest{Format: FormatGo, Prefix: "git.example.com/", OwnerGroup: "g", Actor: "bob"})
	if _, err := n.Reject(ctx, approved.ID); !apperr.Is(err, apperr.Conflict) {
		t.Fatalf("reject approved error = %v", err)
	}
	if _, err := n.Reject(ctx, 999); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("reject missing error = %v", err)
	}
	if got, err := n.Reject(ctx, toReject.ID); err != nil || got.Prefix != "git.example.com/" {
		t.Fatalf("reject = %+v, %v", got, err)
	}
	if _, err := n.Approve(ctx, toReject.ID, "admin"); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("approve rejected error = %v", err)
	}
	all, err := n.List(ctx, NamespaceFilter{})
	if err != nil || len(all) != 2 {
		t.Fatalf("list = %+v, %v", all, err)
	}

	if got, err := n.Delete(ctx, nested.ID); err != nil || got.ID != nested.ID {
		t.Fatalf("delete = %+v, %v", got, err)
	}
	if ns, ok, _ := n.Match(ctx, FormatMaven, "com/company/team/lib/1/lib-1.jar"); !ok || ns.OwnerGroup != "platform" {
		t.Fatalf("after delete the parent applies again: %+v %v", ns, ok)
	}
	if _, err := n.Delete(ctx, nested.ID); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("delete twice error = %v", err)
	}
}

func TestNamespacesCacheRefreshAndStoreFailures(t *testing.T) {
	t.Parallel()
	clk := clock.NewFake(unitEpoch)
	s := &memNamespaceStore{}
	n := NewNamespaces(s, clk)
	ctx := context.Background()
	boom := errors.New("db down")

	s.setListErr(boom)
	if _, _, err := n.Match(ctx, FormatMaven, "a/b"); !errors.Is(err, boom) {
		t.Fatalf("cold cache error = %v", err)
	}
	if _, err := n.OwnsAny(ctx, FormatMaven, []string{"g"}); !errors.Is(err, boom) {
		t.Fatalf("cold cache OwnsAny error = %v", err)
	}
	s.setListErr(nil)
	if _, ok, err := n.Match(ctx, FormatMaven, "com/a/x"); ok || err != nil {
		t.Fatalf("empty match = %v %v", ok, err)
	}
	if _, err := s.CreateNamespace(ctx, Namespace{Format: FormatMaven, Prefix: "com.a", OwnerGroup: "g", Status: NamespaceApproved}); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := n.Match(ctx, FormatMaven, "com/a/x"); ok {
		t.Fatal("change by another replica is not visible before the ttl")
	}
	clk.Advance(namespaceCacheTTL)
	if _, ok, _ := n.Match(ctx, FormatMaven, "com/a/x"); !ok {
		t.Fatal("change must be visible after the ttl")
	}
	lists := s.lists
	s.setListErr(boom)
	clk.Advance(namespaceCacheTTL)
	if _, ok, err := n.Match(ctx, FormatMaven, "com/a/x"); !ok || err != nil {
		t.Fatalf("stale cache must be kept on reload failure: %v %v", ok, err)
	}
	if s.lists != lists+1 {
		t.Fatalf("reload attempts = %d", s.lists-lists)
	}
}
