//go:build integration

package webhook_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
	"example.com/packhouse/internal/testkit"
	"example.com/packhouse/internal/webhook"
)

func TestTwoDispatchersNeverDeliverTheSameRowTwice(t *testing.T) {
	t.Parallel()
	clk := clock.NewFake(testkit.Epoch)
	st, _ := testkit.Store(t, clk)
	var mu sync.Mutex
	seen := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		seen[r.Header.Get(webhook.DeliveryHeader)]++
		mu.Unlock()
		if len(body) == 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	newService := func(node string) *webhook.Service {
		return webhook.New(webhook.Options{Store: st, Clock: clk, Logger: testkit.Logger(t), Metrics: obs.NewMetrics(), NodeID: node, Config: webhook.Config{BatchSize: 7}})
	}
	a, b := newService("node-a"), newService("node-b")
	if _, _, err := a.Create(t.Context(), "admin", webhook.Input{Name: "w", URL: srv.URL, Events: model.EventTypes, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	const events = 60
	for i := 0; i < events; i++ {
		a.Notify(t.Context(), model.Event{ID: testkit.RandomName("e"), Type: model.EventAssetPublished, OccurredAt: clk.Now(), Repository: "r"})
	}
	var wg sync.WaitGroup
	for _, svc := range []*webhook.Service{a, b, a, b} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				n, err := svc.DispatchOnce(t.Context())
				if err != nil {
					t.Errorf("dispatch: %v", err)
					return
				}
				if n == 0 {
					return
				}
			}
		}()
	}
	wg.Wait()
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != events {
		t.Fatalf("delivered %d distinct deliveries, want %d", len(seen), events)
	}
	for id, n := range seen {
		if n != 1 {
			t.Fatalf("delivery %s sent %d times", id, n)
		}
	}
	hooks, err := st.ListWebhooks(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	page, err := st.ListDeliveries(t.Context(), hooks[0].ID, "", 200)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range page.Items {
		if d.Status != model.DeliverySucceeded || d.Attempts != 1 {
			t.Fatalf("delivery = %+v", d)
		}
	}
}
