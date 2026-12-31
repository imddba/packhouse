package engine

import (
	"context"
	"slices"
	"sort"
	"sync"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/clock"
)

const repoCacheTTL = 5 * time.Second

type RepoCache struct {
	store    RepositoryStore
	clock    clock.Clock
	mu       sync.Mutex
	loadedAt time.Time
	byName   map[string]Repository
	byID     map[int64]Repository
}

func NewRepoCache(s RepositoryStore, c clock.Clock) *RepoCache {
	return &RepoCache{store: s, clock: c}
}

func (c *RepoCache) Invalidate() {
	c.mu.Lock()
	c.loadedAt = time.Time{}
	c.mu.Unlock()
}

func (c *RepoCache) refresh(ctx context.Context) error {
	now := c.clock.Now()
	if c.byName != nil && now.Sub(c.loadedAt) < repoCacheTTL {
		return nil
	}
	repos, err := c.store.ListRepositories(ctx)
	if err != nil {
		if c.byName != nil {
			return nil
		}
		return err
	}
	byName := make(map[string]Repository, len(repos))
	byID := make(map[int64]Repository, len(repos))
	for _, r := range repos {
		byName[r.Name] = r
		byID[r.ID] = r
	}
	c.byName, c.byID, c.loadedAt = byName, byID, now
	return nil
}

func (c *RepoCache) Get(ctx context.Context, name string) (Repository, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.refresh(ctx); err != nil {
		return Repository{}, err
	}
	r, ok := c.byName[name]
	if !ok {
		return Repository{}, apperr.New(apperr.NotFound, "repository not found")
	}
	return r, nil
}

func (c *RepoCache) List(ctx context.Context) ([]Repository, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.refresh(ctx); err != nil {
		return nil, err
	}
	out := make([]Repository, 0, len(c.byName))
	for _, r := range c.byName {
		out = append(out, r)
	}
	return out, nil
}

func (c *RepoCache) Members(ctx context.Context, group Repository) ([]Repository, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.refresh(ctx); err != nil {
		return nil, err
	}
	out := make([]Repository, 0, len(group.Members))
	for _, m := range SortMembers(group.Members) {
		if r, ok := c.byID[m.RepositoryID]; ok {
			out = append(out, r)
		}
	}
	return out, nil
}

func (c *RepoCache) UpstreamProxies(ctx context.Context, hosted Repository) ([]Repository, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.refresh(ctx); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(c.byName))
	for name, r := range c.byName {
		if r.Type == TypeGroup {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	seen := map[int64]bool{}
	var out []Repository
	for _, name := range names {
		group := c.byName[name]
		if !slices.ContainsFunc(group.Members, func(m Member) bool { return m.RepositoryID == hosted.ID }) {
			continue
		}
		for _, m := range SortMembers(group.Members) {
			r, ok := c.byID[m.RepositoryID]
			if ok && r.Type == TypeProxy && r.Format == hosted.Format && !seen[r.ID] {
				seen[r.ID] = true
				out = append(out, r)
			}
		}
	}
	return out, nil
}
