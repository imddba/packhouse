//go:build integration

package api_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/webhook"
)

type hookReceiver struct {
	mu     sync.Mutex
	events []map[string]any
	sigs   []string
	bodies [][]byte
	server *httptest.Server
}

func newHookReceiver(t *testing.T) *hookReceiver {
	t.Helper()
	h := &hookReceiver{}
	h.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var e map[string]any
		_ = json.Unmarshal(body, &e)
		h.mu.Lock()
		h.events = append(h.events, e)
		h.sigs = append(h.sigs, r.Header.Get(webhook.SignatureHeader))
		h.bodies = append(h.bodies, body)
		h.mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(h.server.Close)
	return h
}

func (h *hookReceiver) types() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := []string{}
	for _, e := range h.events {
		out = append(out, e["type"].(string))
	}
	return out
}

type webhookView struct {
	ID             int64    `json:"id"`
	Name           string   `json:"name"`
	URL            string   `json:"url"`
	Events         []string `json:"events"`
	Repository     string   `json:"repository"`
	PackagePattern string   `json:"package_pattern"`
	Enabled        bool     `json:"enabled"`
	CreatedBy      string   `json:"created_by"`
	Secret         *string  `json:"secret"`
}

type deliveryView struct {
	ID             int64  `json:"id"`
	EventType      string `json:"event_type"`
	Status         string `json:"status"`
	Attempts       int    `json:"attempts"`
	LastStatusCode int    `json:"last_status_code"`
	Payload        string `json:"payload"`
}

func TestWebhookAdministrationAndDelivery(t *testing.T) {
	t.Parallel()
	env, _ := newEnv(t)
	admin := env.Admin(t)
	dev, _ := newUser(t, env, admin, "dev")
	rcv := newHookReceiver(t)

	expectError(t, dev, http.MethodGet, "/api/v1/webhooks", nil, http.StatusForbidden, apperr.Forbidden)
	expectError(t, dev, http.MethodPost, "/api/v1/webhooks", map[string]any{"name": "x", "url": rcv.server.URL, "events": []string{"asset.published"}}, http.StatusForbidden, apperr.Forbidden)
	expectError(t, admin, http.MethodPost, "/api/v1/webhooks", map[string]any{"name": "x", "url": "ftp://x", "events": []string{"asset.published"}}, http.StatusBadRequest, apperr.Invalid)
	expectError(t, admin, http.MethodPost, "/api/v1/webhooks", map[string]any{"name": "x", "url": rcv.server.URL, "events": []string{"asset.published"}, "repository": "nope"}, http.StatusBadRequest, apperr.Invalid)
	expectError(t, admin, http.MethodPost, "/api/v1/webhooks", map[string]any{"name": "x", "url": rcv.server.URL, "events": []string{"bogus"}}, http.StatusBadRequest, apperr.Invalid)

	var created struct {
		Webhook webhookView `json:"webhook"`
		Secret  string      `json:"secret"`
	}
	in := map[string]any{"name": "ci", "url": rcv.server.URL, "events": []string{"asset.published", "asset.deleted", "asset.purged", "version.purged"}, "repository": "maven-releases", "package_pattern": "com.acme:*"}
	if status := admin.JSON(http.MethodPost, "/api/v1/webhooks", in, &created); status != http.StatusCreated {
		t.Fatalf("create: %d", status)
	}
	hook := created.Webhook
	if len(created.Secret) != 32 || !hook.Enabled || hook.CreatedBy != "admin" || hook.Repository != "maven-releases" || len(hook.Events) != 4 {
		t.Fatalf("created = %+v", created)
	}
	expectError(t, admin, http.MethodPost, "/api/v1/webhooks", in, http.StatusConflict, apperr.Conflict)
	id := strconv.FormatInt(hook.ID, 10)
	var list struct {
		Items []webhookView `json:"items"`
	}
	if status := admin.JSON(http.MethodGet, "/api/v1/webhooks", nil, &list); status != http.StatusOK || len(list.Items) != 1 || list.Items[0].Secret != nil {
		t.Fatalf("list: %d %+v", status, list)
	}
	var got webhookView
	if status := admin.JSON(http.MethodGet, "/api/v1/webhooks/"+id, nil, &got); status != http.StatusOK || got.Name != "ci" {
		t.Fatalf("get: %d %+v", status, got)
	}
	expectError(t, admin, http.MethodGet, "/api/v1/webhooks/999999", nil, http.StatusNotFound, apperr.NotFound)

	var ping deliveryView
	if status := admin.JSON(http.MethodPost, "/api/v1/webhooks/"+id+"/test", nil, &ping); status != http.StatusOK || ping.Status != "succeeded" || ping.EventType != "ping" || ping.LastStatusCode != http.StatusAccepted {
		t.Fatalf("test: %d %+v", status, ping)
	}
	rcv.mu.Lock()
	if !webhook.Verify(created.Secret, rcv.bodies[0], rcv.sigs[0]) {
		t.Fatalf("ping signature %q does not verify", rcv.sigs[0])
	}
	rcv.mu.Unlock()

	uploadJar(t, admin, "maven-releases", "com.acme", "lib", "1.0", "jar")
	uploadJar(t, admin, "maven-releases", "org.other", "lib", "1.0", "other")
	assets := uploadJar(t, admin, "maven-releases", "com.acme", "tool", "2.0", "tool").Assets
	status, _, _ := admin.Do(http.MethodDelete, "/api/v1/repositories/maven-releases/assets/"+strconv.FormatInt(assets[0].ID, 10), nil, nil)
	if status != http.StatusNoContent {
		t.Fatalf("delete asset: %d", status)
	}
	if status, _, eb := purge(t, admin, map[string]any{"repository": "maven-releases", "target": "version", "package": "com.acme:lib", "version": "1.0", "reason": "bad"}, portalHeader); status != http.StatusOK {
		t.Fatalf("purge: %d %+v", status, eb)
	}
	for {
		n, err := env.App.Webhooks.DispatchOnce(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
	}
	types := rcv.types()
	counts := map[string]int{}
	for _, ty := range types {
		counts[ty]++
	}
	if counts["ping"] != 1 || counts["asset.published"] != 4 || counts["asset.deleted"] != 1 || counts["version.purged"] != 1 || len(types) != 7 {
		t.Fatalf("received %v", types)
	}
	rcv.mu.Lock()
	for i, e := range rcv.events {
		if e["type"] == "version.purged" && (e["reason"] != "bad" || e["package"] != "com.acme:lib" || e["actor"] != "admin" || e["repository"] != "maven-releases") {
			t.Fatalf("version.purged payload = %v", e)
		}
		if !webhook.Verify(created.Secret, rcv.bodies[i], rcv.sigs[i]) {
			t.Fatalf("event %d signature does not verify", i)
		}
	}
	rcv.mu.Unlock()

	var page struct {
		Items      []deliveryView `json:"items"`
		NextCursor string         `json:"next_cursor"`
	}
	if status := admin.JSON(http.MethodGet, "/api/v1/webhooks/"+id+"/deliveries?limit=5", nil, &page); status != http.StatusOK || len(page.Items) != 5 || page.NextCursor == "" || page.Items[0].Payload == "" {
		t.Fatalf("deliveries: %d %+v", status, page)
	}
	expectError(t, admin, http.MethodGet, "/api/v1/webhooks/999999/deliveries", nil, http.StatusNotFound, apperr.NotFound)

	update := map[string]any{"name": "ci", "url": rcv.server.URL, "events": []string{"asset.restored"}, "enabled": false, "secret": "a-brand-new-secret"} //nolint:gosec
	var updated webhookView
	if status := admin.JSON(http.MethodPut, "/api/v1/webhooks/"+id, update, &updated); status != http.StatusOK || updated.Enabled || len(updated.Events) != 1 || updated.Repository != "" {
		t.Fatalf("update: %d %+v", status, updated)
	}
	expectError(t, admin, http.MethodPut, "/api/v1/webhooks/"+id, map[string]any{"name": "", "url": rcv.server.URL, "events": []string{"asset.restored"}}, http.StatusBadRequest, apperr.Invalid)
	expectError(t, admin, http.MethodPut, "/api/v1/webhooks/999999", update, http.StatusNotFound, apperr.NotFound)
	if status := admin.JSON(http.MethodPost, "/api/v1/webhooks/"+id+"/test", nil, &ping); status != http.StatusOK || ping.Status != "succeeded" {
		t.Fatalf("test of disabled webhook: %d %+v", status, ping)
	}
	rcv.mu.Lock()
	last := len(rcv.bodies) - 1
	if !webhook.Verify("a-brand-new-secret", rcv.bodies[last], rcv.sigs[last]) {
		t.Fatal("rotated secret not used")
	}
	rcv.mu.Unlock()

	if status, _, _ := admin.Do(http.MethodDelete, "/api/v1/webhooks/"+id, nil, nil); status != http.StatusNoContent {
		t.Fatalf("delete: %d", status)
	}
	expectError(t, admin, http.MethodDelete, "/api/v1/webhooks/"+id, nil, http.StatusNotFound, apperr.NotFound)
	expectError(t, admin, http.MethodPost, "/api/v1/webhooks/"+id+"/test", nil, http.StatusNotFound, apperr.NotFound)

	var audit auditView
	admin.JSON(http.MethodGet, "/api/v1/audit", nil, &audit)
	actions := map[string]bool{}
	for _, e := range audit.Items {
		actions[e.Action] = true
	}
	for _, a := range []string{"webhook_create", "webhook_update", "webhook_delete", "purge"} {
		if !actions[a] {
			t.Errorf("audit has no %s entry", a)
		}
	}
}
