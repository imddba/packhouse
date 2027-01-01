package engine

import (
	"context"
	"errors"
	"sync"
	"testing"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/model"
)

type listingRepoStore struct {
	RepositoryStore
	mu    sync.Mutex
	repos []Repository
	err   error
	lists int
}

func (s *listingRepoStore) ListRepositories(context.Context) ([]Repository, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lists++
	if s.err != nil {
		return nil, s.err
	}
	return append([]Repository(nil), s.repos...), nil
}

func (s *listingRepoStore) set(repos []Repository, err error) {
	s.mu.Lock()
	s.repos, s.err = repos, err
	s.mu.Unlock()
}

func (s *listingRepoStore) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lists
}

func TestRepoCacheServesWithinTTLAndReloadsAfter(t *testing.T) {
	t.Parallel()
	clk := clock.NewFake(unitEpoch)
	s := &listingRepoStore{repos: []Repository{{ID: 1, Name: "a"}}}
	c := NewRepoCache(s, clk)
	ctx := context.Background()
	if r, err := c.Get(ctx, "a"); err != nil || r.ID != 1 {
		t.Fatalf("Get = %+v, %v", r, err)
	}
	s.set([]Repository{{ID: 1, Name: "a"}, {ID: 2, Name: "b"}}, nil)
	if _, err := c.Get(ctx, "b"); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("cached Get(b) error = %v, want not found", err)
	}
	clk.Advance(repoCacheTTL)
	if r, err := c.Get(ctx, "b"); err != nil || r.ID != 2 {
		t.Fatalf("Get after ttl = %+v, %v", r, err)
	}
	if s.count() != 2 {
		t.Fatalf("lists = %d", s.count())
	}
}

func TestRepoCacheInvalidateForcesReload(t *testing.T) {
	t.Parallel()
	s := &listingRepoStore{repos: []Repository{{ID: 1, Name: "a"}}}
	c := NewRepoCache(s, clock.NewFake(unitEpoch))
	ctx := context.Background()
	list, err := c.List(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("List = %v, %v", list, err)
	}
	s.set([]Repository{{ID: 1, Name: "a"}, {ID: 2, Name: "b"}}, nil)
	c.Invalidate()
	list, err = c.List(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("List after invalidate = %v, %v", list, err)
	}
}

func TestRepoCacheErrorsOnlyBeforeFirstLoad(t *testing.T) {
	t.Parallel()
	boom := errors.New("db down")
	s := &listingRepoStore{err: boom}
	clk := clock.NewFake(unitEpoch)
	c := NewRepoCache(s, clk)
	ctx := context.Background()
	if _, err := c.Get(ctx, "a"); !errors.Is(err, boom) {
		t.Fatalf("Get error = %v", err)
	}
	if _, err := c.List(ctx); !errors.Is(err, boom) {
		t.Fatalf("List error = %v", err)
	}
	if _, err := c.Members(ctx, Repository{}); !errors.Is(err, boom) {
		t.Fatalf("Members error = %v", err)
	}
	s.set([]Repository{{ID: 1, Name: "a"}}, nil)
	if _, err := c.Get(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	s.set(nil, boom)
	clk.Advance(repoCacheTTL)
	if r, err := c.Get(ctx, "a"); err != nil || r.ID != 1 {
		t.Fatalf("stale Get = %+v, %v", r, err)
	}
}

func TestRepoCacheMembersSortedAndFiltered(t *testing.T) {
	t.Parallel()
	s := &listingRepoStore{repos: []Repository{
		{ID: 1, Name: "proxy", Type: TypeProxy},
		{ID: 2, Name: "hosted-b", Type: TypeHosted},
		{ID: 3, Name: "hosted-a", Type: TypeHosted},
	}}
	c := NewRepoCache(s, clock.NewFake(unitEpoch))
	group := Repository{Type: TypeGroup, Members: []Member{
		{RepositoryID: 1, Type: TypeProxy, Priority: 1},
		{RepositoryID: 2, Type: TypeHosted, Priority: 20},
		{RepositoryID: 99, Type: TypeHosted, Priority: 5},
		{RepositoryID: 3, Type: TypeHosted, Priority: 10},
	}}
	ms, err := c.Members(context.Background(), group)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, m := range ms {
		names = append(names, m.Name)
	}
	if len(names) != 3 || names[0] != "hosted-a" || names[1] != "hosted-b" || names[2] != "proxy" {
		t.Fatalf("members = %v", names)
	}
}

func TestRepoCacheUpstreamProxies(t *testing.T) {
	t.Parallel()
	hosted := Repository{ID: 1, Name: "releases", Format: model.FormatMaven, Type: TypeHosted}
	central := Repository{ID: 2, Name: "central", Format: model.FormatMaven, Type: TypeProxy}
	mirror := Repository{ID: 3, Name: "mirror", Format: model.FormatMaven, Type: TypeProxy}
	goProxy := Repository{ID: 4, Name: "goproxy", Format: model.FormatGo, Type: TypeProxy}
	other := Repository{ID: 5, Name: "other", Format: model.FormatMaven, Type: TypeHosted}
	members := func(rs ...Repository) []Member {
		out := make([]Member, 0, len(rs))
		for i, r := range rs {
			out = append(out, Member{RepositoryID: r.ID, Name: r.Name, Type: r.Type, Priority: i})
		}
		return out
	}
	public := Repository{ID: 6, Name: "public", Format: model.FormatMaven, Type: TypeGroup, Members: members(hosted, mirror, central, goProxy)}
	second := Repository{ID: 7, Name: "second", Format: model.FormatMaven, Type: TypeGroup, Members: members(hosted, central)}
	unrelated := Repository{ID: 8, Name: "unrelated", Format: model.FormatMaven, Type: TypeGroup, Members: members(other, central)}
	s := &listingRepoStore{repos: []Repository{hosted, central, mirror, goProxy, other, public, second, unrelated}}
	c := NewRepoCache(s, clock.NewFake(unitEpoch))
	got, err := c.UpstreamProxies(context.Background(), hosted)
	if err != nil || len(got) != 2 || got[0].Name != "mirror" || got[1].Name != "central" {
		t.Fatalf("UpstreamProxies = %+v, %v", got, err)
	}
	if got, _ := c.UpstreamProxies(context.Background(), Repository{ID: 99, Format: model.FormatMaven}); len(got) != 0 {
		t.Fatalf("repository in no group = %+v", got)
	}
	s.set(nil, errors.New("boom"))
	if _, err := NewRepoCache(s, clock.NewFake(unitEpoch)).UpstreamProxies(context.Background(), hosted); err == nil {
		t.Fatal("cold cache must report store errors")
	}
}
