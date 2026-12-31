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

func TestWebhookCRUD(t *testing.T) {
	t.Parallel()
	st, clk := newStore(t)
	ctx := t.Context()
	w, err := st.CreateWebhook(ctx, model.Webhook{
		Name: "ci", URL: "https://hooks.example/a", Secret: "s3cret-s3cret-123", Events: []model.EventType{model.EventAssetPublished, model.EventVersionPurged},
		Repository: "releases", PackagePattern: "com.*", Enabled: true, CreatedBy: "admin", CreatedAt: clk.Now(),
	})
	testkit.NoErr(t, err, "create")
	if w.ID == 0 || len(w.Events) != 2 || w.Secret != "s3cret-s3cret-123" || !w.CreatedAt.Equal(testkit.Epoch) || !w.UpdatedAt.Equal(testkit.Epoch) {
		t.Fatalf("created = %+v", w)
	}
	_, err = st.CreateWebhook(ctx, model.Webhook{Name: "ci", URL: "https://x/", Secret: "x", CreatedBy: "admin", CreatedAt: clk.Now()})
	wantCode(t, err, apperr.Conflict)
	other, err := st.CreateWebhook(ctx, model.Webhook{Name: "other", URL: "https://x/", Secret: "x", CreatedBy: "admin", CreatedAt: clk.Now()})
	testkit.NoErr(t, err, "create without events")
	if other.Events == nil || len(other.Events) != 0 || other.Enabled {
		t.Fatalf("other = %+v", other)
	}

	clk.Advance(time.Minute)
	w.Name, w.Enabled, w.Events, w.UpdatedAt = "ci-2", false, []model.EventType{model.EventAssetDeleted}, clk.Now()
	updated, err := st.UpdateWebhook(ctx, w)
	testkit.NoErr(t, err, "update")
	if updated.Name != "ci-2" || updated.Enabled || len(updated.Events) != 1 || !updated.UpdatedAt.Equal(clk.Now()) || !updated.CreatedAt.Equal(testkit.Epoch) {
		t.Fatalf("updated = %+v", updated)
	}
	_, err = st.UpdateWebhook(ctx, model.Webhook{ID: 999999, Name: "x", UpdatedAt: clk.Now()})
	wantCode(t, err, apperr.NotFound)

	list, err := st.ListWebhooks(ctx)
	testkit.NoErr(t, err, "list")
	if len(list) != 2 || list[0].ID != w.ID || list[1].ID != other.ID {
		t.Fatalf("list = %+v", list)
	}
	_, err = st.InsertDeliveries(ctx, []model.Delivery{{WebhookID: w.ID, EventID: "e1", EventType: model.EventAssetDeleted, Payload: []byte("{}"), NextAttemptAt: clk.Now(), CreatedAt: clk.Now()}})
	testkit.NoErr(t, err, "insert delivery")
	testkit.NoErr(t, st.DeleteWebhook(ctx, w.ID), "delete")
	wantCode(t, st.DeleteWebhook(ctx, w.ID), apperr.NotFound)
	_, err = st.GetWebhook(ctx, w.ID)
	wantCode(t, err, apperr.NotFound)
	page, err := st.ListDeliveries(ctx, w.ID, "", 10)
	testkit.NoErr(t, err, "list deliveries of deleted webhook")
	if len(page.Items) != 0 {
		t.Fatalf("deliveries survived: %+v", page.Items)
	}
}

func TestDeliveryClaimCompleteAndPrune(t *testing.T) {
	t.Parallel()
	st, clk := newStore(t)
	ctx := t.Context()
	w, err := st.CreateWebhook(ctx, model.Webhook{Name: "w", URL: "https://x/", Secret: "x", Enabled: true, CreatedBy: "admin", CreatedAt: clk.Now()})
	testkit.NoErr(t, err, "create")
	now := clk.Now()
	payload := []byte(`{"id":"e","type":"asset.published","assets":[{"path":"日本/語.jar"}]}`)
	var ds []model.Delivery
	for i := 0; i < 3; i++ {
		ds = append(ds, model.Delivery{WebhookID: w.ID, EventID: "e", EventType: model.EventAssetPublished, Payload: payload, NextAttemptAt: now.Add(time.Duration(i) * time.Second), CreatedAt: now})
	}
	until := now.Add(time.Hour)
	ds = append(ds, model.Delivery{WebhookID: w.ID, EventID: "p", EventType: model.EventPing, Payload: payload, NextAttemptAt: now, LeaseOwner: "tester", LeaseUntil: &until, CreatedAt: now})
	inserted, err := st.InsertDeliveries(ctx, ds)
	testkit.NoErr(t, err, "insert")
	if len(inserted) != 4 || inserted[0].ID == 0 || inserted[0].Status != model.DeliveryPending || string(inserted[0].Payload) != string(payload) {
		t.Fatalf("inserted = %+v", inserted)
	}
	if empty, err := st.InsertDeliveries(ctx, nil); err != nil || empty != nil {
		t.Fatalf("empty insert = %v %v", empty, err)
	}

	claimed, err := st.ClaimDeliveries(ctx, "a", now.Add(time.Second), now.Add(time.Minute), 10)
	testkit.NoErr(t, err, "claim")
	if len(claimed) != 2 || claimed[0].ID != inserted[0].ID || claimed[1].ID != inserted[1].ID || claimed[0].LeaseOwner != "a" {
		t.Fatalf("claimed = %+v", claimed)
	}
	again, err := st.ClaimDeliveries(ctx, "b", now.Add(time.Second), now.Add(time.Minute), 10)
	testkit.NoErr(t, err, "claim by b")
	if len(again) != 0 {
		t.Fatalf("b claimed leased rows: %+v", again)
	}
	expired, err := st.ClaimDeliveries(ctx, "b", now.Add(2*time.Minute), now.Add(3*time.Minute), 1)
	testkit.NoErr(t, err, "claim after lease expiry")
	if len(expired) != 1 || expired[0].ID != inserted[0].ID {
		t.Fatalf("expired claim = %+v", expired)
	}
	wantCode(t, st.CompleteDelivery(ctx, model.DeliveryResult{ID: inserted[0].ID, Owner: "a", Status: model.DeliverySucceeded, At: now}), apperr.Conflict)

	clk.Advance(3 * time.Minute)
	at := clk.Now()
	testkit.NoErr(t, st.CompleteDelivery(ctx, model.DeliveryResult{
		ID: inserted[0].ID, Owner: "b", Status: model.DeliveryPending, Attempts: 1, NextAttemptAt: at.Add(time.Minute),
		StatusCode: 503, Error: strings.Repeat("é", 700), At: at,
	}), "complete retry")
	d, err := st.GetDelivery(ctx, inserted[0].ID)
	testkit.NoErr(t, err, "get")
	if d.Status != model.DeliveryPending || d.Attempts != 1 || d.LastStatusCode != 503 || len(d.LastError) > 1024 || d.LeaseOwner != "" || d.LeaseUntil != nil ||
		d.CompletedAt != nil || !d.NextAttemptAt.Equal(at.Add(time.Minute)) {
		t.Fatalf("after retry = %+v (error length %d)", d, len(d.LastError))
	}
	testkit.NoErr(t, st.CompleteDelivery(ctx, model.DeliveryResult{ID: inserted[1].ID, Owner: "a", Status: model.DeliverySucceeded, Attempts: 1, StatusCode: 200, NextAttemptAt: now, At: at}), "complete success")
	_, err = st.GetDelivery(ctx, 999999)
	wantCode(t, err, apperr.NotFound)

	page, err := st.ListDeliveries(ctx, w.ID, "", 2)
	testkit.NoErr(t, err, "list page 1")
	if len(page.Items) != 2 || page.Items[0].ID != inserted[3].ID || page.NextCursor == "" {
		t.Fatalf("page 1 = %+v", page)
	}
	page2, err := st.ListDeliveries(ctx, w.ID, page.NextCursor, 2)
	testkit.NoErr(t, err, "list page 2")
	if len(page2.Items) != 2 || page2.Items[1].ID != inserted[0].ID || page2.NextCursor != "" {
		t.Fatalf("page 2 = %+v", page2)
	}
	_, err = st.ListDeliveries(ctx, w.ID, "!!", 2)
	wantCode(t, err, apperr.Invalid)
	_, err = st.ListDeliveries(ctx, w.ID, "YWJj", 2)
	wantCode(t, err, apperr.Invalid)

	n, err := st.PruneDeliveries(ctx, at)
	testkit.NoErr(t, err, "prune nothing")
	if n != 0 {
		t.Fatalf("pruned %d deliveries completed at the cutoff", n)
	}
	n, err = st.PruneDeliveries(ctx, at.Add(time.Second))
	testkit.NoErr(t, err, "prune")
	if n != 1 {
		t.Fatalf("pruned %d, want 1", n)
	}
}
