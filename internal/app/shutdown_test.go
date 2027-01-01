package app

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"example.com/packhouse/internal/testkit"
)

type gateClock struct {
	slept   chan time.Duration
	release chan struct{}
	now     time.Time
}

func newGateClock() *gateClock {
	return &gateClock{slept: make(chan time.Duration, 1), release: make(chan struct{}), now: testkit.Epoch}
}

func (c *gateClock) Now() time.Time {
	return c.now
}

func (c *gateClock) Sleep(ctx context.Context, d time.Duration) error {
	c.slept <- d
	select {
	case <-c.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type flagDrainer struct{ on atomic.Bool }

func (f *flagDrainer) Drain() {
	f.on.Store(true)
}

type shutdownHarness struct {
	hs       *http.Server
	url      string
	drainer  *flagDrainer
	entered  chan struct{}
	finish   chan struct{}
	served   chan error
	shutdown chan error
}

func startShutdownHarness(t *testing.T) *shutdownHarness {
	t.Helper()
	h := &shutdownHarness{
		drainer: &flagDrainer{}, entered: make(chan struct{}), finish: make(chan struct{}),
		served: make(chan error, 1), shutdown: make(chan error, 1),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/ready", func(w http.ResponseWriter, _ *http.Request) {
		if h.drainer.on.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})
	mux.HandleFunc("/slow", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("first "))
		w.(http.Flusher).Flush()
		close(h.entered)
		<-h.finish
		_, _ = w.Write([]byte("last"))
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	h.hs = &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	h.url = "http://" + ln.Addr().String()
	go func() { h.served <- h.hs.Serve(ln) }()
	t.Cleanup(func() { _ = h.hs.Close() })
	return h
}

func (h *shutdownHarness) status(t *testing.T, path string) int {
	t.Helper()
	resp, err := http.Get(h.url + path)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func TestGracefulShutdownDrainsThenWaitsForInFlightRequests(t *testing.T) {
	t.Parallel()
	h := startShutdownHarness(t)
	if got := h.status(t, "/ready"); got != http.StatusOK {
		t.Fatalf("ready before shutdown = %d", got)
	}
	body := make(chan string, 1)
	go func() {
		resp, err := http.Get(h.url + "/slow")
		if err != nil {
			body <- "error: " + err.Error()
			return
		}
		defer func() { _ = resp.Body.Close() }()
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			body <- "error: " + err.Error()
			return
		}
		body <- string(b)
	}()
	<-h.entered

	clk := newGateClock()
	go func() {
		h.shutdown <- gracefulShutdown(t.Context(), h.hs, h.drainer, clk, testkit.Logger(t), 7*time.Second, 5*time.Second)
	}()
	if d := <-clk.slept; d != 7*time.Second {
		t.Fatalf("drain delay = %v", d)
	}
	if got := h.status(t, "/ready"); got != http.StatusServiceUnavailable {
		t.Fatalf("new requests during the drain delay must still be served with failing readiness, got %d", got)
	}
	close(clk.release)

	select {
	case err := <-h.shutdown:
		t.Fatalf("shutdown returned before the in-flight request finished: %v", err)
	case serveErr := <-h.served:
		if !errors.Is(serveErr, http.ErrServerClosed) {
			t.Fatalf("serve = %v", serveErr)
		}
	}
	close(h.finish)
	if got := <-body; got != "first last" {
		t.Fatalf("in-flight response = %q", got)
	}
	if err := <-h.shutdown; err != nil {
		t.Fatalf("shutdown: %v", err)
	}
}

func TestGracefulShutdownWithoutDrainDelayReportsTimeout(t *testing.T) {
	t.Parallel()
	h := startShutdownHarness(t)
	go func() {
		resp, err := http.Get(h.url + "/slow")
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
		}
	}()
	<-h.entered
	defer close(h.finish)
	clk := newGateClock()
	err := gracefulShutdown(t.Context(), h.hs, h.drainer, clk, testkit.Logger(t), 0, time.Millisecond)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("shutdown with a stuck request = %v, want deadline exceeded", err)
	}
	if !h.drainer.on.Load() {
		t.Error("shutdown must mark the server as draining")
	}
	select {
	case d := <-clk.slept:
		t.Errorf("zero drain delay slept %v", d)
	default:
	}
}
