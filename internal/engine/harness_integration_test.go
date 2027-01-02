//go:build integration

package engine_test

import (
	"bytes"
	"context"
	"io"
	"sync"
	"testing"
	"time"

	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
	"example.com/packhouse/internal/testkit"
)

type faultStore struct {
	engine.Store
	mu            sync.Mutex
	failures      map[string]error
	findProxyHook func(call int)
	findProxyN    int
	acquireHook   func() (bool, error, bool)
}

func (s *faultStore) fail(method string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failures == nil {
		s.failures = map[string]error{}
	}
	if err == nil {
		delete(s.failures, method)
		return
	}
	s.failures[method] = err
}

func (s *faultStore) injected(method string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.failures[method]
}

func (s *faultStore) onFindProxy(hook func(call int)) {
	s.mu.Lock()
	s.findProxyHook, s.findProxyN = hook, 0
	s.mu.Unlock()
}

func (s *faultStore) onAcquire(hook func() (bool, error, bool)) {
	s.mu.Lock()
	s.acquireHook = hook
	s.mu.Unlock()
}

func (s *faultStore) FindAsset(ctx context.Context, repoID int64, path string) (engine.Asset, error) {
	if err := s.injected("FindAsset"); err != nil {
		return engine.Asset{}, err
	}
	return s.Store.FindAsset(ctx, repoID, path)
}

func (s *faultStore) InsertPendingAsset(ctx context.Context, a engine.Asset) (engine.Asset, error) {
	if err := s.injected("InsertPendingAsset"); err != nil {
		return engine.Asset{}, err
	}
	return s.Store.InsertPendingAsset(ctx, a)
}

func (s *faultStore) CommitAsset(ctx context.Context, c engine.CommitAsset) (engine.Asset, error) {
	if err := s.injected("CommitAsset"); err != nil {
		return engine.Asset{}, err
	}
	return s.Store.CommitAsset(ctx, c)
}

func (s *faultStore) RemoveAssetRow(ctx context.Context, repoID, id int64) error {
	if err := s.injected("RemoveAssetRow"); err != nil {
		return err
	}
	return s.Store.RemoveAssetRow(ctx, repoID, id)
}

func (s *faultStore) MarkAssetDeleted(ctx context.Context, repoID, id int64, at time.Time, by string) error {
	if err := s.injected("MarkAssetDeleted"); err != nil {
		return err
	}
	return s.Store.MarkAssetDeleted(ctx, repoID, id, at, by)
}

func (s *faultStore) FindProxyEntry(ctx context.Context, repoID int64, path string) (engine.ProxyEntry, error) {
	s.mu.Lock()
	s.findProxyN++
	hook, n := s.findProxyHook, s.findProxyN
	s.mu.Unlock()
	if hook != nil {
		hook(n)
	}
	if err := s.injected("FindProxyEntry"); err != nil {
		return engine.ProxyEntry{}, err
	}
	return s.Store.FindProxyEntry(ctx, repoID, path)
}

func (s *faultStore) FindPackage(ctx context.Context, repoID int64, name string) (engine.Package, error) {
	if err := s.injected("FindPackage"); err != nil {
		return engine.Package{}, err
	}
	return s.Store.FindPackage(ctx, repoID, name)
}

func (s *faultStore) SaveProxyEntry(ctx context.Context, e engine.ProxyEntry) (engine.ProxyEntry, error) {
	if err := s.injected("SaveProxyEntry"); err != nil {
		return engine.ProxyEntry{}, err
	}
	return s.Store.SaveProxyEntry(ctx, e)
}

func (s *faultStore) AcquireFetchLease(ctx context.Context, repoID int64, path, owner string, now, until time.Time) (bool, error) {
	s.mu.Lock()
	hook := s.acquireHook
	s.mu.Unlock()
	if hook != nil {
		if got, err, handled := hook(); handled {
			return got, err
		}
	}
	return s.Store.AcquireFetchLease(ctx, repoID, path, owner, now, until)
}

func (s *faultStore) ReleaseFetchLease(ctx context.Context, repoID int64, path, owner string) error {
	if err := s.injected("ReleaseFetchLease"); err != nil {
		return err
	}
	return s.Store.ReleaseFetchLease(ctx, repoID, path, owner)
}

type faultBlobs struct {
	engine.Blobs
	mu       sync.Mutex
	failures map[string]error
}

func (b *faultBlobs) fail(method string, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.failures == nil {
		b.failures = map[string]error{}
	}
	if err == nil {
		delete(b.failures, method)
		return
	}
	b.failures[method] = err
}

func (b *faultBlobs) injected(method string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.failures[method]
}

func (b *faultBlobs) Put(ctx context.Context, bucket, key string, body io.Reader, contentType string) error {
	if err := b.injected("Put"); err != nil {
		return err
	}
	if err := b.injected("PutAfterRead"); err != nil {
		_, _ = io.Copy(io.Discard, body)
		return err
	}
	return b.Blobs.Put(ctx, bucket, key, body, contentType)
}

func (b *faultBlobs) Get(ctx context.Context, bucket, key string, rng *engine.ByteRange) (io.ReadCloser, engine.ObjectInfo, error) {
	if err := b.injected("Get"); err != nil {
		return nil, engine.ObjectInfo{}, err
	}
	return b.Blobs.Get(ctx, bucket, key, rng)
}

func (b *faultBlobs) Delete(ctx context.Context, bucket, key string) error {
	if err := b.injected("Delete"); err != nil {
		return err
	}
	return b.Blobs.Delete(ctx, bucket, key)
}

func (b *faultBlobs) Copy(ctx context.Context, bucket, from, to string) error {
	if err := b.injected("Copy"); err != nil {
		return err
	}
	return b.Blobs.Copy(ctx, bucket, from, to)
}

type harness struct {
	t      *testing.T
	ctx    context.Context
	clk    *clock.Fake
	raw    engine.Store
	store  *faultStore
	blobs  *faultBlobs
	bucket string
	eng    *engine.Engine
	ups    *engine.Upstreams
	events *eventRecorder
}

type eventRecorder struct {
	mu     sync.Mutex
	events []engine.Event
}

func (r *eventRecorder) Notify(_ context.Context, e engine.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
}

func (r *eventRecorder) ofType(t engine.EventType) []engine.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []engine.Event
	for _, e := range r.events {
		if e.Type == t {
			out = append(out, e)
		}
	}
	return out
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	clk := clock.NewFake(testkit.Epoch)
	st, _ := testkit.Store(t, clk)
	s3 := testkit.S3(t)
	h := &harness{
		t:      t,
		ctx:    t.Context(),
		clk:    clk,
		raw:    st,
		store:  &faultStore{Store: st},
		blobs:  &faultBlobs{Blobs: s3.Blobs()},
		bucket: s3.Bucket(t, "engine"),
		ups:    engine.NewUpstreams(clk, nil),
		events: &eventRecorder{},
	}
	h.eng = h.engine("n1")
	return h
}

func (h *harness) engine(node string) *engine.Engine {
	return engine.New(engine.Options{
		Store:     h.store,
		Blobs:     h.blobs,
		Clock:     h.clk,
		Logger:    testkit.Logger(h.t),
		Metrics:   obs.NewMetrics(),
		NodeID:    node,
		Upstreams: h.ups,
		Events:    h.events,
	})
}

func (h *harness) name(prefix string) string {
	return testkit.RandomName(prefix + "-")
}

func (h *harness) create(r engine.Repository) engine.Repository {
	h.t.Helper()
	r.Format = model.FormatMaven
	if r.Bucket == "" {
		r.Bucket = h.bucket
	}
	if r.Config.Visibility == "" {
		r.Config.Visibility = engine.VisibilityPublic
	}
	return must(h.raw.CreateRepository(h.ctx, r))(h.t)
}

func (h *harness) hosted(policy engine.WritePolicy, mutate func(*engine.RepoConfig)) engine.Repository {
	h.t.Helper()
	cfg := engine.RepoConfig{WritePolicy: policy}
	if mutate != nil {
		mutate(&cfg)
	}
	return h.create(engine.Repository{Name: h.name("hosted"), Type: engine.TypeHosted, Config: cfg})
}

func (h *harness) proxy(upstreamURL string, mutate func(*engine.ProxyConfig)) engine.Repository {
	h.t.Helper()
	pc := engine.ProxyConfig{UpstreamURL: upstreamURL, Mode: engine.ProxyOnline}
	if mutate != nil {
		mutate(&pc)
	}
	return h.create(engine.Repository{Name: h.name("proxy"), Type: engine.TypeProxy, Config: engine.RepoConfig{Proxy: &pc}})
}

func (h *harness) group(members ...engine.Repository) engine.Repository {
	h.t.Helper()
	g := engine.Repository{Name: h.name("group"), Type: engine.TypeGroup}
	for i, m := range members {
		g.Members = append(g.Members, engine.Member{RepositoryID: m.ID, Name: m.Name, Type: m.Type, Priority: (i + 1) * 10})
	}
	return h.create(g)
}

func (h *harness) put(repo engine.Repository, path string, body []byte) engine.Asset {
	h.t.Helper()
	return must(h.eng.Put(h.ctx, engine.PutRequest{Repo: repo, Path: path, Body: bytes.NewReader(body), ContentType: "application/java-archive", Actor: "tester"}))(h.t)
}

func (h *harness) seedBlob(repo engine.Repository, path string, body []byte) {
	h.t.Helper()
	testkit.NoErr(h.t, h.blobs.Blobs.Put(h.ctx, repo.Bucket, repo.ObjectKey(path), bytes.NewReader(body), ""), "seed blob %s", path)
}

func must[T any](v T, err error) func(testing.TB) T {
	return func(t testing.TB) T {
		t.Helper()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		return v
	}
}

func readContent(t *testing.T, c engine.Content) string {
	t.Helper()
	if c.Body == nil {
		t.Fatal("content has no body")
	}
	defer func() { _ = c.Body.Close() }()
	b, err := io.ReadAll(c.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return string(b)
}

type bufferSink struct {
	mu      sync.Mutex
	begun   bool
	info    engine.ObjectInfo
	buf     bytes.Buffer
	aborted bool
	failErr error
}

func (s *bufferSink) Begin(info engine.ObjectInfo) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.begun, s.info = true, info
	return nil
}

func (s *bufferSink) Write(p []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failErr != nil {
		return s.failErr
	}
	s.buf.Write(p)
	return nil
}

func (s *bufferSink) Abort() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.aborted = true
}
