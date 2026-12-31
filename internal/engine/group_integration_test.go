//go:build integration

package engine_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/testkit"
)

func TestGroupResolution(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	up := testkit.NewUpstream(t)
	proxy := h.proxy(up.URL, nil)
	first := h.hosted(engine.WriteDenyRedeploy, nil)
	second := h.hosted(engine.WriteDenyRedeploy, nil)
	group := h.group(proxy, second, first)
	cache := engine.NewRepoCache(h.raw, h.clk)
	members := must(cache.Members(h.ctx, group))(t)
	if len(members) != 3 || members[0].ID != second.ID || members[1].ID != first.ID || members[2].ID != proxy.ID {
		t.Fatalf("member order = %v", []string{members[0].Name, members[1].Name, members[2].Name})
	}
	h.put(first, "g/both/1/both-1.jar", []byte("from-first"))
	h.put(second, "g/both/1/both-1.jar", []byte("from-second"))
	h.put(first, "g/mixed/1/mixed-1.jar", []byte("hosted-copy"))
	up.Put("g/mixed/1/mixed-1.jar", []byte("proxy-copy"))
	up.Put("g/remote/1/remote-1.jar", []byte("remote"))

	open := func(p string, opt engine.OpenOptions) (engine.Content, error) {
		return h.eng.Open(h.ctx, group, members, p, opt)
	}

	t.Run("first member holding the file wins", func(t *testing.T) {
		c := must(open("g/both/1/both-1.jar", engine.OpenOptions{}))(t)
		if c.Source != second.Name || readContent(t, c) != "from-second" {
			t.Fatalf("served by %s", c.Source)
		}
	})

	t.Run("hosted members are consulted before proxies", func(t *testing.T) {
		c := must(open("g/mixed/1/mixed-1.jar", engine.OpenOptions{}))(t)
		if c.Source != first.Name || readContent(t, c) != "hosted-copy" {
			t.Fatalf("served by %s", c.Source)
		}
		if up.Hits("g/mixed/1/mixed-1.jar") != 0 {
			t.Fatal("proxy consulted although a hosted member had the file")
		}
	})

	t.Run("falls through to the proxy", func(t *testing.T) {
		var asked []int64
		c := must(open("g/remote/1/remote-1.jar", engine.OpenOptions{Expected: func(_ context.Context, m engine.Repository) (engine.Checksums, error) {
			asked = append(asked, m.ID)
			return engine.Checksums{}, nil
		}}))(t)
		if c.Source != proxy.Name || readContent(t, c) != "remote" {
			t.Fatalf("served by %s", c.Source)
		}
		if len(asked) != 1 || asked[0] != proxy.ID {
			t.Fatalf("expected checksums requested for %v", asked)
		}
	})

	t.Run("streams proxy content through the sink", func(t *testing.T) {
		up.Put("g/stream/1/stream-1.jar", []byte("streamed"))
		sink := &bufferSink{}
		c := must(open("g/stream/1/stream-1.jar", engine.OpenOptions{Sink: sink}))(t)
		if !c.Streamed || sink.buf.String() != "streamed" {
			t.Fatalf("streamed=%v sink=%q", c.Streamed, sink.buf.String())
		}
	})

	t.Run("skip proxy ignores proxy members", func(t *testing.T) {
		up.Put("g/skip/1/skip-1.jar", []byte("remote-only"))
		if _, err := open("g/skip/1/skip-1.jar", engine.OpenOptions{SkipProxy: true}); !apperr.Is(err, apperr.NotFound) {
			t.Fatalf("error = %v, want not found", err)
		}
		if up.Hits("g/skip/1/skip-1.jar") != 0 {
			t.Fatal("proxy contacted despite SkipProxy")
		}
	})

	t.Run("unreadable members are skipped", func(t *testing.T) {
		c := must(open("g/both/1/both-1.jar", engine.OpenOptions{CanRead: func(r engine.Repository) bool { return r.ID != second.ID }}))(t)
		if c.Source != first.Name || readContent(t, c) != "from-first" {
			t.Fatalf("served by %s", c.Source)
		}
	})

	t.Run("nested groups are ignored", func(t *testing.T) {
		withNested := append([]engine.Repository{group}, members...)
		c := must(h.eng.Open(h.ctx, group, withNested, "g/both/1/both-1.jar", engine.OpenOptions{}))(t)
		if c.Source != second.Name {
			t.Fatalf("served by %s", c.Source)
		}
		readContent(t, c)
	})

	t.Run("missing everywhere is not found", func(t *testing.T) {
		if _, err := open("g/none/1/none-1.jar", engine.OpenOptions{}); !apperr.Is(err, apperr.NotFound) {
			t.Fatalf("error = %v, want not found", err)
		}
	})

	t.Run("member failures surface when nothing is found", func(t *testing.T) {
		failing := testkit.NewUpstream(t)
		failing.FailWith(http.StatusForbidden)
		broken := h.proxy(failing.URL, nil)
		if _, err := h.eng.Open(h.ctx, group, []engine.Repository{first, broken, proxy}, "g/broken/1/broken-1.jar", engine.OpenOptions{}); !apperr.Is(err, apperr.BadGateway) {
			t.Fatalf("error = %v, want bad gateway", err)
		}
		c := must(h.eng.Open(h.ctx, group, []engine.Repository{broken, proxy}, "g/remote/1/remote-1.jar", engine.OpenOptions{}))(t)
		if c.Source != proxy.Name {
			t.Fatalf("served by %s", c.Source)
		}
		readContent(t, c)
	})
}

func TestRepoCacheAgainstStore(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	existing := h.hosted(engine.WriteDenyRedeploy, nil)
	cache := engine.NewRepoCache(h.raw, h.clk)
	got := must(cache.Get(h.ctx, existing.Name))(t)
	if got.ID != existing.ID || got.Config.WritePolicy != engine.WriteDenyRedeploy {
		t.Fatalf("cached repo = %+v", got)
	}
	added := h.hosted(engine.WriteAllowRedeploy, nil)
	if _, err := cache.Get(h.ctx, added.Name); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("new repo visible before ttl: %v", err)
	}
	cache.Invalidate()
	must(cache.Get(h.ctx, added.Name))(t)
	later := h.hosted(engine.WriteReadOnly, nil)
	h.clk.Advance(5 * time.Second)
	must(cache.Get(h.ctx, later.Name))(t)
	all := must(cache.List(h.ctx))(t)
	if len(all) != 3 {
		t.Fatalf("list = %d repos", len(all))
	}
}
