//go:build integration

package engine_test

import (
	"bytes"
	"net/http"
	"testing"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
	"example.com/packhouse/internal/testkit"
)

func (h *harness) withNamespaces(approved ...string) (*engine.Engine, *engine.Namespaces) {
	h.t.Helper()
	nsStore, ok := h.raw.(engine.NamespaceStore)
	if !ok {
		h.t.Fatal("store does not implement NamespaceStore")
	}
	ns := engine.NewNamespaces(nsStore, testkit.NamespaceRules{}, h.clk)
	for _, p := range approved {
		must(ns.Request(h.ctx, engine.NamespaceRequest{Format: model.FormatMaven, Prefix: p, OwnerGroup: "owners", Actor: "admin", Approve: true}))(h.t)
	}
	eng := engine.New(engine.Options{
		Store: h.store, Blobs: h.blobs, Clock: h.clk, Logger: testkit.Logger(h.t), Metrics: obs.NewMetrics(),
		NodeID: "ns", Upstreams: h.ups, Namespaces: ns,
	})
	return eng, ns
}

func TestProxyNeverFetchesInternalNamespaces(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	up := testkit.NewUpstream(t)
	up.Put("com/internal/lib/1.0/lib-1.0.jar", []byte("public impostor"))
	up.Put("com/internalx/lib/1.0/lib-1.0.jar", []byte("public"))
	proxy := h.proxy(up.URL, nil)
	eng, _ := h.withNamespaces("com.internal")
	if eng.Namespaces() == nil {
		t.Fatal("engine must expose its namespaces")
	}

	_, err := eng.OpenProxy(h.ctx, proxy, "com/internal/lib/1.0/lib-1.0.jar", engine.ProxyOptions{})
	if !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("internal path error = %v, want not found", err)
	}
	if up.Hits("com/internal/lib/1.0/lib-1.0.jar") != 0 {
		t.Fatal("upstream contacted for an internal namespace")
	}
	if _, err := h.raw.FindProxyEntry(h.ctx, proxy.ID, "com/internal/lib/1.0/lib-1.0.jar"); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("negative cache entry written: %v", err)
	}
	c, err := eng.OpenProxy(h.ctx, proxy, "com/internalx/lib/1.0/lib-1.0.jar", engine.ProxyOptions{})
	if err != nil || readContent(t, c) != "public" {
		t.Fatalf("sibling prefix = %v", err)
	}
}

func TestUpstreamExistsProbes(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	up := testkit.NewUpstream(t)
	up.Put("org/a/lib/maven-metadata.xml", []byte("<metadata/>"))
	proxy := h.proxy(up.URL, nil)

	if found, err := h.eng.UpstreamExists(h.ctx, proxy, "org/a/lib/maven-metadata.xml"); err != nil || !found {
		t.Fatalf("existing = %v, %v", found, err)
	}
	if found, err := h.eng.UpstreamExists(h.ctx, proxy, "org/a/none/maven-metadata.xml"); err != nil || found {
		t.Fatalf("missing = %v, %v", found, err)
	}
	if _, err := h.raw.FindProxyEntry(h.ctx, proxy.ID, "org/a/none/maven-metadata.xml"); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("probe must not write cache entries: %v", err)
	}
	if _, err := h.eng.UpstreamExists(h.ctx, h.hosted(engine.WriteDenyRedeploy, nil), "x"); !apperr.Is(err, apperr.Invalid) {
		t.Fatalf("hosted probe error = %v", err)
	}
	up.FailWith(http.StatusForbidden)
	if _, err := h.eng.UpstreamExists(h.ctx, proxy, "org/a/lib/maven-metadata.xml"); !apperr.Is(err, apperr.Unavailable) {
		t.Fatalf("forbidden probe error = %v", err)
	}
	up.FailWith(http.StatusBadGateway)
	if _, err := h.eng.UpstreamExists(h.ctx, proxy, "org/a/lib/maven-metadata.xml"); !apperr.Is(err, apperr.Unavailable) {
		t.Fatalf("failing upstream error = %v", err)
	}

	cacheOnly := h.proxy(up.URL, func(pc *engine.ProxyConfig) { pc.Mode = engine.ProxyCacheOnly })
	if found, err := h.eng.UpstreamExists(h.ctx, cacheOnly, "org/a/lib/maven-metadata.xml"); err != nil || found {
		t.Fatalf("cache-only without entry = %v, %v", found, err)
	}
	must(h.raw.SaveProxyEntry(h.ctx, engine.ProxyEntry{RepositoryID: cacheOnly.ID, Path: "org/a/lib/maven-metadata.xml", FetchedAt: h.clk.Now(), ExpiresAt: h.clk.Now()}))(t)
	must(h.raw.SaveProxyEntry(h.ctx, engine.ProxyEntry{RepositoryID: cacheOnly.ID, Path: "org/a/gone/maven-metadata.xml", Negative: true, FetchedAt: h.clk.Now(), ExpiresAt: h.clk.Now()}))(t)
	if found, err := h.eng.UpstreamExists(h.ctx, cacheOnly, "org/a/lib/maven-metadata.xml"); err != nil || !found {
		t.Fatalf("cache-only with entry = %v, %v", found, err)
	}
	if found, err := h.eng.UpstreamExists(h.ctx, cacheOnly, "org/a/gone/maven-metadata.xml"); err != nil || found {
		t.Fatalf("cache-only negative entry = %v, %v", found, err)
	}
	if up.Hits("org/a/gone/maven-metadata.xml") != 0 {
		t.Fatal("cache-only proxy contacted upstream")
	}
	h.store.fail("FindProxyEntry", apperr.New(apperr.Unavailable, "db down"))
	if _, err := h.eng.UpstreamExists(h.ctx, cacheOnly, "org/a/lib/maven-metadata.xml"); !apperr.Is(err, apperr.Unavailable) {
		t.Fatalf("cache-only store error = %v", err)
	}
}

func TestCheckPackageName(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	up := testkit.NewUpstream(t)
	probe := "org/a/lib/maven-metadata.xml"
	up.Put(probe, []byte("<metadata/>"))
	up.Put("com/internal/lib/maven-metadata.xml", []byte("<metadata/>"))
	proxy := h.proxy(up.URL, nil)
	down := testkit.NewUpstream(t)
	down.FailWith(http.StatusServiceUnavailable)
	downProxy := h.proxy(down.URL, nil)
	hosted := h.hosted(engine.WriteDenyRedeploy, nil)
	eng, _ := h.withNamespaces("com.internal")
	check := func(repo engine.Repository, pkg, path, probe string, ups ...engine.Repository) error {
		return eng.CheckPackageName(h.ctx, engine.NameCheck{Repo: repo, Package: pkg, Path: path, Probe: probe, Upstreams: ups})
	}

	err := check(hosted, "org.a:lib", "org/a/lib/1/lib-1.jar", probe, proxy)
	if !apperr.Is(err, apperr.Conflict) {
		t.Fatalf("taken name error = %v", err)
	}
	if err := check(hosted, "org.a:free", "org/a/free/1/free-1.jar", "org/a/free/maven-metadata.xml", proxy); err != nil {
		t.Fatalf("free name error = %v", err)
	}
	if err := check(hosted, "com.internal:lib", "com/internal/lib/1/lib-1.jar", "com/internal/lib/maven-metadata.xml", proxy); err != nil {
		t.Fatalf("internal namespace error = %v", err)
	}
	if up.Hits("com/internal/lib/maven-metadata.xml") != 0 {
		t.Fatal("internal namespace probed upstream")
	}
	if err := check(hosted, "org.a:lib", "org/a/lib/1/lib-1.jar", probe); err != nil {
		t.Fatalf("no upstreams error = %v", err)
	}
	if err := check(hosted, "org.a:lib", "org/a/lib/1/lib-1.jar", "", proxy); err != nil {
		t.Fatalf("no probe error = %v", err)
	}
	if err := check(proxy, "org.a:lib", "org/a/lib/1/lib-1.jar", probe, proxy); err != nil {
		t.Fatalf("non-hosted error = %v", err)
	}
	off := false
	disabled := h.hosted(engine.WriteDenyRedeploy, func(c *engine.RepoConfig) { c.NameCheck = &off })
	if err := check(disabled, "org.a:lib", "org/a/lib/1/lib-1.jar", probe, proxy); err != nil {
		t.Fatalf("disabled check error = %v", err)
	}
	if err := check(hosted, "org.a:other", "org/a/other/1/other-1.jar", "org/a/other/maven-metadata.xml", downProxy, proxy); !apperr.Is(err, apperr.Unavailable) {
		t.Fatalf("unreachable upstream error = %v", err)
	}
	if err := check(hosted, "org.a:lib", "org/a/lib/1/lib-1.jar", probe, downProxy, proxy); !apperr.Is(err, apperr.Conflict) {
		t.Fatalf("found upstream wins over an unreachable one: %v", err)
	}

	must(eng.Put(h.ctx, engine.PutRequest{
		Repo: hosted, Path: "org/a/lib/0.1/lib-0.1.jar", Body: bytes.NewReader([]byte("x")),
		Coordinates: &engine.Coordinates{Package: "org.a:lib", Namespace: "org.a", Version: "0.1"}, Actor: "tester",
	}))(t)
	hits := up.Hits(probe)
	if err := check(hosted, "org.a:lib", "org/a/lib/1/lib-1.jar", probe, proxy); err != nil {
		t.Fatalf("existing package error = %v", err)
	}
	if up.Hits(probe) != hits {
		t.Fatal("existing package probed upstream")
	}
	h.store.fail("FindPackage", apperr.New(apperr.Unavailable, "db down"))
	if err := check(hosted, "org.a:new", "org/a/new/1/new-1.jar", probe, proxy); !apperr.Is(err, apperr.Unavailable) {
		t.Fatalf("store error = %v", err)
	}
}

func TestSameNameShield(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	hosted := h.hosted(engine.WriteDenyRedeploy, nil)
	proxy := h.proxy(testkit.NewUpstream(t).URL, nil)
	must(h.eng.Put(h.ctx, engine.PutRequest{Repo: hosted, Path: "lib/-/lib-1.0.0.tgz", Body: bytes.NewReader([]byte("x")), Coordinates: &engine.Coordinates{Package: "lib", Version: "1.0.0"}, Actor: "tester"}))(t)
	group := h.group(hosted, proxy)
	members := []engine.Repository{hosted, proxy}
	check := func(g engine.Repository, pkg string, def bool) bool {
		t.Helper()
		return must(h.eng.Shielded(h.ctx, engine.ShieldCheck{Group: g, Members: members, Package: pkg, FormatDefault: def}))(t)
	}
	if !check(group, "lib", true) {
		t.Fatal("a hosted package name must shield the upstream when the format default is on")
	}
	if check(group, "lib", false) || check(group, "other", true) || check(hosted, "lib", true) || check(group, "", true) {
		t.Fatal("shield applied outside its conditions")
	}
	on := true
	group.Config.Group = &engine.GroupConfig{SameNameShield: &on}
	if !check(group, "lib", false) {
		t.Fatal("an explicit shield must override a format default that is off")
	}
	group.Config.Group.ShieldExceptions = []string{"li*"}
	if check(group, "lib", true) {
		t.Fatal("an exception pattern must disable the shield for matching names")
	}
	if got := engine.WithoutProxies(members); len(got) != 1 || got[0].ID != hosted.ID {
		t.Fatalf("WithoutProxies = %+v", got)
	}
	must(h.eng.DeleteAsset(h.ctx, hosted, "lib/-/lib-1.0.0.tgz", "tester"))(t)
	group.Config.Group = nil
	if check(group, "lib", true) {
		t.Fatal("a package without visible versions must not shield the upstream")
	}
	h.store.fail("FindPackage", apperr.New(apperr.Unavailable, "db down"))
	if _, err := h.eng.Shielded(h.ctx, engine.ShieldCheck{Group: h.group(hosted), Members: members, Package: "lib", FormatDefault: true}); err == nil {
		t.Fatal("store errors must be reported")
	}
}
