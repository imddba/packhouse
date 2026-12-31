//go:build integration

package sqlstore_test

import (
	"strings"
	"testing"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/testkit"
)

func TestProxyEntrySaveAndFind(t *testing.T) {
	t.Parallel()
	st, clk := newStore(t)
	ctx := t.Context()
	repo := hostedRepo(t, st, "central")

	_, err := st.FindProxyEntry(ctx, repo.ID, "org/a/maven-metadata.xml")
	wantCode(t, err, apperr.NotFound)

	fetched := clk.Now()
	saved, err := st.SaveProxyEntry(ctx, model.ProxyEntry{
		RepositoryID: repo.ID, Path: "org/a/maven-metadata.xml", Mutable: true, ETag: `"v1"`,
		LastModified: "Mon, 01 Jun 2026 12:00:00 GMT", ContentType: "text/xml", Size: 10,
		SHA256: sha('a', 64), SHA1: sha('b', 40), FetchedAt: fetched, ExpiresAt: fetched.Add(time.Minute),
	})
	testkit.NoErr(t, err, "save")
	if saved.ID == 0 || !saved.Mutable || saved.ETag != `"v1"` || saved.Size != 10 || !saved.FetchedAt.Equal(fetched) || !saved.ExpiresAt.Equal(fetched.Add(time.Minute)) {
		t.Fatalf("saved: %+v", saved)
	}

	clk.Advance(time.Hour)
	updated, err := st.SaveProxyEntry(ctx, model.ProxyEntry{
		RepositoryID: repo.ID, Path: "org/a/maven-metadata.xml", Negative: true, FetchedAt: clk.Now(), ExpiresAt: clk.Now().Add(time.Minute),
	})
	testkit.NoErr(t, err, "update")
	if updated.ID != saved.ID || !updated.Negative || updated.Mutable || updated.ETag != "" || !updated.FetchedAt.Equal(clk.Now()) {
		t.Fatalf("updated: %+v", updated)
	}

	found, err := st.FindProxyEntry(ctx, repo.ID, "org/a/maven-metadata.xml")
	testkit.NoErr(t, err, "find")
	if found.ID != saved.ID || !found.Negative {
		t.Fatalf("found: %+v", found)
	}

	_, err = st.SaveProxyEntry(ctx, model.ProxyEntry{RepositoryID: 999999, Path: "x", FetchedAt: clk.Now()})
	wantCode(t, err, apperr.Conflict)
}

func TestFetchLeaseLifecycle(t *testing.T) {
	t.Parallel()
	st, clk := newStore(t)
	ctx := t.Context()
	repo := hostedRepo(t, st, "central")
	const path = "org/a/1.0/a-1.0.jar"
	ttl := 30 * time.Second

	acquire := func(owner string) bool {
		t.Helper()
		ok, err := st.AcquireFetchLease(ctx, repo.ID, path, owner, clk.Now(), clk.Now().Add(ttl))
		testkit.NoErr(t, err, "acquire %s", owner)
		return ok
	}

	if !acquire("node-a") {
		t.Fatal("first acquire must succeed")
	}
	e, err := st.FindProxyEntry(ctx, repo.ID, path)
	testkit.NoErr(t, err, "find leased")
	if e.LeaseOwner != "node-a" || e.LeaseUntil == nil || !e.LeaseUntil.Equal(clk.Now().Add(ttl)) || !e.FetchedAt.IsZero() {
		t.Fatalf("leased entry: %+v", e)
	}
	if acquire("node-b") {
		t.Fatal("contended acquire must fail")
	}
	clk.Advance(10 * time.Second)
	if !acquire("node-a") {
		t.Fatal("owner must be able to renew")
	}
	clk.Advance(ttl - time.Second)
	if acquire("node-b") {
		t.Fatal("renewed lease must still block")
	}
	clk.Advance(2 * time.Second)
	if !acquire("node-b") {
		t.Fatal("expired lease must be taken over")
	}

	testkit.NoErr(t, st.ReleaseFetchLease(ctx, repo.ID, path, "node-a"), "release by stale owner")
	e, _ = st.FindProxyEntry(ctx, repo.ID, path)
	if e.LeaseOwner != "node-b" {
		t.Fatalf("stale release must not clear lease: %+v", e)
	}
	testkit.NoErr(t, st.ReleaseFetchLease(ctx, repo.ID, path, "node-b"), "release")
	e, _ = st.FindProxyEntry(ctx, repo.ID, path)
	if e.LeaseOwner != "" || e.LeaseUntil != nil {
		t.Fatalf("released entry: %+v", e)
	}
	if !acquire("node-c") {
		t.Fatal("acquire after release must succeed")
	}

	_, err = st.AcquireFetchLease(ctx, 999999, path, "x", clk.Now(), clk.Now())
	wantCode(t, err, apperr.Conflict)
}

func TestListProxyEntries(t *testing.T) {
	t.Parallel()
	st, clk := newStore(t)
	ctx := t.Context()
	repo := hostedRepo(t, st, "central")
	other := hostedRepo(t, st, "other")
	now := clk.Now()

	for _, p := range []string{"org/a/1.jar", "org/a/2.jar", "org/b/1.jar", "org/a/3.jar", "orgx/1.jar", "org_/1.jar"} {
		_, err := st.SaveProxyEntry(ctx, model.ProxyEntry{RepositoryID: repo.ID, Path: p, FetchedAt: now})
		testkit.NoErr(t, err, "save %s", p)
	}
	_, err := st.SaveProxyEntry(ctx, model.ProxyEntry{RepositoryID: other.ID, Path: "org/a/9.jar", FetchedAt: now})
	testkit.NoErr(t, err, "save other")
	_, err = st.AcquireFetchLease(ctx, repo.ID, "org/a/0-inflight.jar", "n", now, now.Add(time.Minute))
	testkit.NoErr(t, err, "lease only")

	collect := func(dir string, limit int) ([]string, int) {
		t.Helper()
		var out []string
		cursor := ""
		pages := 0
		for {
			p, err := st.ListProxyEntries(ctx, repo.ID, dir, cursor, limit)
			testkit.NoErr(t, err, "list %s", dir)
			pages++
			for _, e := range p.Items {
				out = append(out, e.Path)
			}
			if p.NextCursor == "" {
				return out, pages
			}
			cursor = p.NextCursor
		}
	}

	got, pages := collect("org/a", 2)
	if strings.Join(got, ",") != "org/a/1.jar,org/a/2.jar,org/a/3.jar" || pages != 2 {
		t.Fatalf("org/a: %v over %d pages", got, pages)
	}
	got, _ = collect("org", 0)
	if strings.Join(got, ",") != "org/a/1.jar,org/a/2.jar,org/a/3.jar,org/b/1.jar" {
		t.Fatalf("org: %v", got)
	}
	got, _ = collect("org_", 10)
	if strings.Join(got, ",") != "org_/1.jar" {
		t.Fatalf("org_: %v", got)
	}
	got, _ = collect("", 100)
	if len(got) != 6 {
		t.Fatalf("root: %v", got)
	}

	_, err = st.ListProxyEntries(ctx, repo.ID, "", "%%%", 10)
	wantCode(t, err, apperr.Invalid)
}
