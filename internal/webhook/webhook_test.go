package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
)

var epoch = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

type memStore struct {
	mu         sync.Mutex
	hooks      map[int64]model.Webhook
	deliveries map[int64]*model.Delivery
	nextID     int64
	failList   error
	failInsert error
	failClaim  error
	pruned     time.Time
}

func newMemStore() *memStore {
	return &memStore{hooks: map[int64]model.Webhook{}, deliveries: map[int64]*model.Delivery{}}
}

func (m *memStore) ListWebhooks(context.Context) ([]model.Webhook, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failList != nil {
		return nil, m.failList
	}
	out := []model.Webhook{}
	for i := int64(1); i <= m.nextID; i++ {
		if w, ok := m.hooks[i]; ok {
			out = append(out, w)
		}
	}
	return out, nil
}

func (m *memStore) GetWebhook(_ context.Context, id int64) (model.Webhook, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	w, ok := m.hooks[id]
	if !ok {
		return model.Webhook{}, apperr.New(apperr.NotFound, "webhook not found")
	}
	return w, nil
}

func (m *memStore) CreateWebhook(_ context.Context, w model.Webhook) (model.Webhook, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextID++
	w.ID, w.UpdatedAt = m.nextID, w.CreatedAt
	m.hooks[w.ID] = w
	return w, nil
}

func (m *memStore) UpdateWebhook(_ context.Context, w model.Webhook) (model.Webhook, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.hooks[w.ID]
	if !ok {
		return model.Webhook{}, apperr.New(apperr.NotFound, "webhook not found")
	}
	w.CreatedAt, w.CreatedBy = cur.CreatedAt, cur.CreatedBy
	m.hooks[w.ID] = w
	return w, nil
}

func (m *memStore) DeleteWebhook(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.hooks[id]; !ok {
		return apperr.New(apperr.NotFound, "webhook not found")
	}
	delete(m.hooks, id)
	return nil
}

func (m *memStore) InsertDeliveries(_ context.Context, ds []model.Delivery) ([]model.Delivery, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failInsert != nil {
		return nil, m.failInsert
	}
	out := make([]model.Delivery, 0, len(ds))
	for _, d := range ds {
		m.nextID++
		d.ID = m.nextID
		cp := d
		m.deliveries[d.ID] = &cp
		out = append(out, d)
	}
	return out, nil
}

func (m *memStore) ClaimDeliveries(_ context.Context, owner string, now, until time.Time, limit int) ([]model.Delivery, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failClaim != nil {
		return nil, m.failClaim
	}
	var out []model.Delivery
	for i := int64(1); i <= m.nextID && len(out) < limit; i++ {
		d, ok := m.deliveries[i]
		if !ok || d.Status != model.DeliveryPending || d.NextAttemptAt.After(now) || (d.LeaseUntil != nil && !d.LeaseUntil.Before(now)) {
			continue
		}
		u := until
		d.LeaseOwner, d.LeaseUntil = owner, &u
		out = append(out, *d)
	}
	return out, nil
}

func (m *memStore) CompleteDelivery(_ context.Context, r model.DeliveryResult) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.deliveries[r.ID]
	if !ok || d.LeaseOwner != r.Owner {
		return apperr.New(apperr.Conflict, "lease lost")
	}
	d.Status, d.Attempts, d.NextAttemptAt, d.LastStatusCode, d.LastError = r.Status, r.Attempts, r.NextAttemptAt, r.StatusCode, r.Error
	d.LeaseOwner, d.LeaseUntil = "", nil
	if r.Status != model.DeliveryPending {
		at := r.At
		d.CompletedAt = &at
	}
	return nil
}

func (m *memStore) GetDelivery(_ context.Context, id int64) (model.Delivery, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.deliveries[id]
	if !ok {
		return model.Delivery{}, apperr.New(apperr.NotFound, "delivery not found")
	}
	return *d, nil
}

func (m *memStore) ListDeliveries(_ context.Context, webhookID int64, _ string, _ int) (model.Page[model.Delivery], error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	page := model.Page[model.Delivery]{}
	for i := m.nextID; i > 0; i-- {
		if d, ok := m.deliveries[i]; ok && d.WebhookID == webhookID {
			page.Items = append(page.Items, *d)
		}
	}
	return page, nil
}

func (m *memStore) PruneDeliveries(_ context.Context, before time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruned = before
	var n int64
	for id, d := range m.deliveries {
		if d.CompletedAt != nil && d.CompletedAt.Before(before) {
			delete(m.deliveries, id)
			n++
		}
	}
	return n, nil
}

func (m *memStore) delivery(t *testing.T, id int64) model.Delivery {
	t.Helper()
	d, err := m.GetDelivery(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

type receiver struct {
	mu       sync.Mutex
	status   int
	requests []*http.Request
	bodies   [][]byte
	server   *httptest.Server
}

func newReceiver(t *testing.T) *receiver {
	t.Helper()
	r := &receiver{status: http.StatusNoContent}
	r.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.requests = append(r.requests, req)
		r.bodies = append(r.bodies, body)
		status := r.status
		r.mu.Unlock()
		w.WriteHeader(status)
	}))
	t.Cleanup(r.server.Close)
	return r
}

func (r *receiver) respond(status int) {
	r.mu.Lock()
	r.status = status
	r.mu.Unlock()
}

func (r *receiver) snapshot() ([]*http.Request, [][]byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]*http.Request(nil), r.requests...), append([][]byte(nil), r.bodies...)
}

func (r *receiver) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.requests)
}

type fixture struct {
	t       *testing.T
	ctx     context.Context
	store   *memStore
	clk     *clock.Fake
	metrics *obs.Metrics
	svc     *Service
}

func newFixture(t *testing.T, cfg Config) *fixture {
	t.Helper()
	f := &fixture{t: t, ctx: t.Context(), store: newMemStore(), clk: clock.NewFake(epoch), metrics: obs.NewMetrics()}
	f.svc = New(Options{
		Store: f.store, Clock: f.clk, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Metrics: f.metrics,
		NodeID: "node-a", Config: cfg,
	})
	return f
}

func (f *fixture) create(in Input) model.Webhook {
	f.t.Helper()
	w, _, err := f.svc.Create(f.ctx, "admin", in)
	if err != nil {
		f.t.Fatalf("create: %v", err)
	}
	return w
}

func (f *fixture) counter(result string) float64 {
	f.t.Helper()
	families, err := f.metrics.Registry.Gather()
	if err != nil {
		f.t.Fatal(err)
	}
	for _, fam := range families {
		if fam.GetName() != "pkg_webhook_deliveries_total" {
			continue
		}
		for _, m := range fam.GetMetric() {
			for _, l := range m.GetLabel() {
				if l.GetName() == "result" && l.GetValue() == result {
					return m.GetCounter().GetValue()
				}
			}
		}
	}
	return 0
}

func event(t model.EventType, repo, pkg string) model.Event {
	return model.Event{ID: "e-" + string(t), Type: t, OccurredAt: epoch, Repository: repo, Package: pkg, Assets: []model.EventAsset{{Path: "a/b.jar", SHA256: "ab"}}}
}

func TestSignAndVerify(t *testing.T) {
	t.Parallel()
	body := []byte("what do ya want for nothing?")
	sig := Sign("Jefe", body)
	if sig != "sha256=5bdcc146bf60754e6a042426089575c75a003f089d2739839dec58b964ec3843" {
		t.Fatalf("signature = %q", sig)
	}
	if !Verify("Jefe", body, sig) || Verify("jefe", body, sig) || Verify("Jefe", []byte("other"), sig) {
		t.Fatal("verify mismatch")
	}
}

func TestConfigDefaultsAndBackoff(t *testing.T) {
	t.Parallel()
	c := Config{}.withDefaults()
	if c.Interval != 5*time.Second || c.Timeout != 10*time.Second || c.MaxAttempts != 8 || c.BackoffBase != 30*time.Second ||
		c.BackoffMax != time.Hour || c.Retention != 30*24*time.Hour || c.BatchSize != 20 {
		t.Fatalf("defaults = %+v", c)
	}
	if got := (Config{BackoffBase: 2 * time.Hour}).withDefaults().BackoffMax; got != 2*time.Hour {
		t.Fatalf("backoff max below base = %v", got)
	}
	s := New(Options{Config: Config{BackoffBase: time.Minute, BackoffMax: 10 * time.Minute}})
	want := []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 10 * time.Minute, 10 * time.Minute}
	for i, w := range want {
		if got := s.Backoff(i + 1); got != w {
			t.Errorf("Backoff(%d) = %v, want %v", i+1, got, w)
		}
	}
	if s.Config().BackoffMax != 10*time.Minute {
		t.Fatal("Config not exposed")
	}
}

func TestValidation(t *testing.T) {
	t.Parallel()
	ok := Input{Name: "ci", URL: "https://hooks.example/x", Events: []model.EventType{model.EventAssetPublished}}
	cases := map[string]func(*Input){
		"empty name":     func(in *Input) { in.Name = " " },
		"long name":      func(in *Input) { in.Name = strings.Repeat("n", 129) },
		"ftp url":        func(in *Input) { in.URL = "ftp://x/y" },
		"relative url":   func(in *Input) { in.URL = "/hook" },
		"credentials":    func(in *Input) { in.URL = "https://u:p@hooks.example/" },
		"short secret":   func(in *Input) { in.Secret = "short" },
		"no events":      func(in *Input) { in.Events = nil },
		"unknown event":  func(in *Input) { in.Events = []model.EventType{"ping"} },
		"bad pattern":    func(in *Input) { in.PackagePattern = "[" },
		"long pattern":   func(in *Input) { in.PackagePattern = strings.Repeat("p", 513) },
		"too long url":   func(in *Input) { in.URL = "https://h/" + strings.Repeat("u", 2048) },
		"unparsable url": func(in *Input) { in.URL = "http://%zz" },
	}
	for name, mutate := range cases {
		in := ok
		mutate(&in)
		if _, err := validate(in); !apperr.Is(err, apperr.Invalid) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	in := ok
	in.Events = []model.EventType{model.EventAssetPublished, model.EventAssetPublished, model.EventVersionPurged}
	in.Name = "  spaced "
	got, err := validate(in)
	if err != nil || got.Name != "spaced" || len(got.Events) != 2 {
		t.Fatalf("validate = %+v, %v", got, err)
	}
}

func TestCRUDGeneratesAndKeepsSecret(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Config{})
	w, secret, err := f.svc.Create(f.ctx, "admin", Input{Name: "a", URL: "http://h/x", Events: []model.EventType{model.EventAssetDeleted}, Enabled: true})
	if err != nil || len(secret) != 32 || w.Secret != secret || w.CreatedBy != "admin" {
		t.Fatalf("create = %+v %q %v", w, secret, err)
	}
	if _, _, err := f.svc.Create(f.ctx, "admin", Input{Name: ""}); !apperr.Is(err, apperr.Invalid) {
		t.Fatalf("invalid create: %v", err)
	}
	updated, err := f.svc.Update(f.ctx, w.ID, Input{Name: "b", URL: "http://h/y", Events: []model.EventType{model.EventAssetRestored}})
	if err != nil || updated.Secret != secret || updated.Name != "b" || updated.Enabled {
		t.Fatalf("update = %+v %v", updated, err)
	}
	rotated, err := f.svc.Update(f.ctx, w.ID, Input{Name: "b", URL: "http://h/y", Secret: "a-new-secret-value", Events: []model.EventType{model.EventAssetRestored}})
	if err != nil || rotated.Secret != "a-new-secret-value" {
		t.Fatalf("rotate = %+v %v", rotated, err)
	}
	if _, err := f.svc.Update(f.ctx, 999, Input{}); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("update missing: %v", err)
	}
	if _, err := f.svc.Update(f.ctx, w.ID, Input{Name: "b"}); !apperr.Is(err, apperr.Invalid) {
		t.Fatalf("update invalid: %v", err)
	}
	list, err := f.svc.List(f.ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %+v %v", list, err)
	}
	if got, err := f.svc.Get(f.ctx, w.ID); err != nil || got.Name != "b" {
		t.Fatalf("get = %+v %v", got, err)
	}
	if _, err := f.svc.Deliveries(f.ctx, 999, "", 10); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("deliveries of missing webhook: %v", err)
	}
	if err := f.svc.Delete(f.ctx, w.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Delete(f.ctx, w.ID); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("second delete: %v", err)
	}
}

func TestNotifyFiltersAndDispatchSigns(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Config{})
	rcv := newReceiver(t)
	all := f.create(Input{Name: "all", URL: rcv.server.URL, Secret: "secret-for-all-hooks", Events: model.EventTypes, Enabled: true})
	f.create(Input{Name: "repo", URL: rcv.server.URL, Events: []model.EventType{model.EventAssetPublished}, Repository: "other", Enabled: true})
	f.create(Input{Name: "pattern", URL: rcv.server.URL, Events: []model.EventType{model.EventAssetPublished}, PackagePattern: "com.acme:*", Enabled: true})
	f.create(Input{Name: "off", URL: rcv.server.URL, Events: model.EventTypes, Enabled: false})

	f.svc.Notify(f.ctx, event(model.EventAssetPublished, "releases", "org.x:y"))
	f.svc.Notify(f.ctx, event(model.EventVersionPurged, "releases", "com.acme:lib"))
	f.svc.Notify(f.ctx, event(model.EventAssetPublished, "releases", "com.acme:lib"))
	if got := len(f.store.deliveries); got != 4 {
		t.Fatalf("deliveries = %d", got)
	}
	n, err := f.svc.DispatchOnce(f.ctx)
	if err != nil || n != 4 || rcv.count() != 4 {
		t.Fatalf("dispatch = %d %v, received %d", n, err, rcv.count())
	}
	requests, bodies := rcv.snapshot()
	for i, req := range requests {
		if req.Header.Get("Content-Type") != "application/json" || req.Header.Get(EventHeader) == "" || req.Header.Get(DeliveryHeader) == "" ||
			req.Header.Get(EventIDHeader) == "" || req.Header.Get("User-Agent") != userAgent {
			t.Fatalf("headers = %v", req.Header)
		}
		var e model.Event
		if err := json.Unmarshal(bodies[i], &e); err != nil || e.Repository != "releases" {
			t.Fatalf("body %s: %v", bodies[i], err)
		}
	}
	verified := 0
	for i, req := range requests {
		if Verify(all.Secret, bodies[i], req.Header.Get(SignatureHeader)) {
			verified++
		}
	}
	if verified != 3 {
		t.Fatalf("%d of the deliveries to the hook with a known secret verify, want 3", verified)
	}
	for id := range f.store.deliveries {
		if d := f.store.delivery(t, id); d.Status != model.DeliverySucceeded || d.Attempts != 1 || d.LastStatusCode != http.StatusNoContent || d.CompletedAt == nil {
			t.Fatalf("delivery = %+v", d)
		}
	}
	if f.counter("success") != 4 {
		t.Fatalf("success counter = %v", f.counter("success"))
	}
	if n, err := f.svc.DispatchOnce(f.ctx); n != 0 || err != nil {
		t.Fatalf("second dispatch = %d %v", n, err)
	}
	page, err := f.svc.Deliveries(f.ctx, all.ID, "", 10)
	if err != nil || len(page.Items) != 3 {
		t.Fatalf("deliveries of all = %+v %v", page, err)
	}
}

func TestRetryBackoffAndGiveUp(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Config{MaxAttempts: 3, BackoffBase: time.Minute, BackoffMax: time.Hour})
	rcv := newReceiver(t)
	rcv.respond(http.StatusInternalServerError)
	f.create(Input{Name: "flaky", URL: rcv.server.URL, Events: model.EventTypes, Enabled: true})
	f.svc.Notify(f.ctx, event(model.EventAssetDeleted, "r", "p"))
	var id int64
	for k := range f.store.deliveries {
		id = k
	}

	if _, err := f.svc.DispatchOnce(f.ctx); err != nil {
		t.Fatal(err)
	}
	d := f.store.delivery(t, id)
	if d.Status != model.DeliveryPending || d.Attempts != 1 || d.LastStatusCode != 500 || !d.NextAttemptAt.Equal(epoch.Add(time.Minute)) ||
		!strings.Contains(d.LastError, "HTTP 500") || d.LeaseOwner != "" {
		t.Fatalf("after first failure: %+v", d)
	}
	if n, _ := f.svc.DispatchOnce(f.ctx); n != 0 {
		t.Fatal("delivery retried before its backoff elapsed")
	}
	f.clk.Advance(time.Minute)
	if _, err := f.svc.DispatchOnce(f.ctx); err != nil {
		t.Fatal(err)
	}
	d = f.store.delivery(t, id)
	if d.Attempts != 2 || !d.NextAttemptAt.Equal(epoch.Add(3*time.Minute)) {
		t.Fatalf("after second failure: %+v", d)
	}
	f.clk.Advance(2 * time.Minute)
	if _, err := f.svc.DispatchOnce(f.ctx); err != nil {
		t.Fatal(err)
	}
	d = f.store.delivery(t, id)
	if d.Status != model.DeliveryFailed || d.Attempts != 3 || d.CompletedAt == nil {
		t.Fatalf("after giving up: %+v", d)
	}
	if rcv.count() != 3 || f.counter("retry") != 2 || f.counter("failed") != 1 {
		t.Fatalf("received %d retry %v failed %v", rcv.count(), f.counter("retry"), f.counter("failed"))
	}
}

func TestRetrySucceedsAfterRecovery(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Config{BackoffBase: time.Second})
	rcv := newReceiver(t)
	rcv.respond(http.StatusBadGateway)
	f.create(Input{Name: "x", URL: rcv.server.URL, Events: model.EventTypes, Enabled: true})
	f.svc.Notify(f.ctx, event(model.EventAssetRestored, "r", "p"))
	if _, err := f.svc.DispatchOnce(f.ctx); err != nil {
		t.Fatal(err)
	}
	rcv.respond(http.StatusOK)
	f.clk.Advance(time.Second)
	if _, err := f.svc.DispatchOnce(f.ctx); err != nil {
		t.Fatal(err)
	}
	for id := range f.store.deliveries {
		if d := f.store.delivery(t, id); d.Status != model.DeliverySucceeded || d.Attempts != 2 || d.LastError != "" {
			t.Fatalf("delivery = %+v", d)
		}
	}
}

func TestNetworkErrorsRedirectsAndDisabledHooks(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Config{MaxAttempts: 1})
	redirect := httptest.NewServer(http.RedirectHandler("http://example.invalid/", http.StatusFound))
	t.Cleanup(redirect.Close)
	closed := httptest.NewServer(http.NotFoundHandler())
	closedURL := closed.URL
	closed.Close()
	f.create(Input{Name: "redirect", URL: redirect.URL, Events: model.EventTypes, Enabled: true})
	f.create(Input{Name: "down", URL: closedURL, Events: model.EventTypes, Enabled: true})
	f.svc.Notify(f.ctx, event(model.EventAssetPurged, "r", "p"))
	if _, err := f.svc.DispatchOnce(f.ctx); err != nil {
		t.Fatal(err)
	}
	for id := range f.store.deliveries {
		d := f.store.delivery(t, id)
		if d.Status != model.DeliveryFailed {
			t.Fatalf("delivery = %+v", d)
		}
		if d.WebhookID == 1 && d.LastStatusCode != http.StatusFound {
			t.Fatalf("redirect delivery = %+v", d)
		}
		if d.WebhookID == 2 && (d.LastStatusCode != 0 || d.LastError == "" || strings.Contains(d.LastError, closedURL)) {
			t.Fatalf("network delivery = %+v", d)
		}
	}

	g := newFixture(t, Config{})
	rcv := newReceiver(t)
	w := g.create(Input{Name: "x", URL: rcv.server.URL, Events: model.EventTypes, Enabled: true})
	g.svc.Notify(g.ctx, event(model.EventAssetPurged, "r", "p"))
	if _, err := g.svc.Update(g.ctx, w.ID, Input{Name: "x", URL: rcv.server.URL, Events: model.EventTypes, Enabled: false}); err != nil {
		t.Fatal(err)
	}
	if _, err := g.svc.DispatchOnce(g.ctx); err != nil {
		t.Fatal(err)
	}
	for id := range g.store.deliveries {
		if d := g.store.delivery(t, id); d.Status != model.DeliveryFailed || d.LastError != "webhook is disabled" {
			t.Fatalf("disabled delivery = %+v", d)
		}
	}
	if rcv.count() != 0 {
		t.Fatal("disabled webhook received a request")
	}
}

func TestNotifyFailuresAreCounted(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Config{})
	f.store.failList = errors.New("db down")
	f.svc.Notify(f.ctx, event(model.EventAssetPublished, "r", "p"))
	if f.counter("enqueue_error") != 1 {
		t.Fatal("list failure not counted")
	}
	f.store.failList = nil
	f.create(Input{Name: "x", URL: "http://h/x", Events: model.EventTypes, Enabled: true})
	f.store.failInsert = errors.New("db down")
	f.svc.Notify(f.ctx, event(model.EventAssetPublished, "r", "p"))
	if f.counter("enqueue_error") != 2 {
		t.Fatal("insert failure not counted")
	}
	f.store.failInsert = nil
	f.store.failList = errors.New("db down again")
	f.svc.Notify(f.ctx, event(model.EventAssetPublished, "r", "p"))
	if len(f.store.deliveries) != 1 {
		t.Fatalf("cached webhooks not used when reload fails: %d", len(f.store.deliveries))
	}
	f.clk.Advance(cacheTTL)
	f.svc.Notify(f.ctx, event(model.EventAssetPublished, "r", "p"))
	if len(f.store.deliveries) != 2 {
		t.Fatalf("stale cache not reused: %d", len(f.store.deliveries))
	}
}

func TestTestDeliveryIsSynchronousAndNotRetried(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Config{})
	rcv := newReceiver(t)
	w := f.create(Input{Name: "x", URL: rcv.server.URL, Events: []model.EventType{model.EventAssetPublished}, Enabled: false})
	d, err := f.svc.Test(f.ctx, w.ID, "admin")
	if err != nil || d.Status != model.DeliverySucceeded || d.EventType != model.EventPing || d.Attempts != 1 || rcv.count() != 1 {
		t.Fatalf("test = %+v %v (received %d)", d, err, rcv.count())
	}
	_, bodies := rcv.snapshot()
	var e model.Event
	if err := json.Unmarshal(bodies[0], &e); err != nil || e.Type != model.EventPing || e.Actor != "admin" {
		t.Fatalf("ping body %s", bodies[0])
	}
	rcv.respond(http.StatusForbidden)
	d, err = f.svc.Test(f.ctx, w.ID, "admin")
	if err != nil || d.Status != model.DeliveryFailed || d.LastStatusCode != http.StatusForbidden {
		t.Fatalf("failed test = %+v %v", d, err)
	}
	if n, _ := f.svc.DispatchOnce(f.ctx); n != 0 {
		t.Fatal("test delivery picked up by the dispatcher")
	}
	if _, err := f.svc.Test(f.ctx, 999, "admin"); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("test missing: %v", err)
	}
	f.store.failInsert = errors.New("db down")
	if _, err := f.svc.Test(f.ctx, w.ID, "admin"); err == nil {
		t.Fatal("insert failure not reported")
	}
}

func TestRunDispatchesAndPrunes(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Config{Interval: time.Second, Retention: time.Hour})
	rcv := newReceiver(t)
	f.create(Input{Name: "x", URL: rcv.server.URL, Events: model.EventTypes, Enabled: true})
	f.svc.Notify(f.ctx, event(model.EventAssetPublished, "r", "p"))
	ctx, cancel := context.WithCancel(f.ctx)
	done := make(chan struct{})
	go func() {
		f.svc.Run(ctx)
		close(done)
	}()
	for rcv.count() == 0 {
		select {
		case <-t.Context().Done():
			t.Fatal("Run never delivered")
		default:
			runtime.Gosched()
		}
	}
	cancel()
	<-done
	f.store.mu.Lock()
	pruned := f.store.pruned
	f.store.mu.Unlock()
	if pruned.IsZero() {
		t.Fatal("Run did not prune")
	}

	g := newFixture(t, Config{})
	g.store.failClaim = errors.New("db down")
	ctx2, cancel2 := context.WithCancel(g.ctx)
	cancel2()
	g.svc.Run(ctx2)
	n, err := g.svc.DispatchOnce(g.ctx)
	if n != 0 || err == nil {
		t.Fatalf("claim failure = %d %v", n, err)
	}
}
