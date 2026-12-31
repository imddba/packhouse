package api

import (
	"net/http"

	"example.com/packhouse/internal/api/gen"
	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/auth"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/webhook"
)

func toWebhook(w model.Webhook) gen.Webhook {
	events := make([]gen.WebhookEventType, 0, len(w.Events))
	for _, e := range w.Events {
		events = append(events, gen.WebhookEventType(e))
	}
	return gen.Webhook{
		Id: w.ID, Name: w.Name, Url: w.URL, Events: events, Repository: strPtr(w.Repository),
		PackagePattern: strPtr(w.PackagePattern), Enabled: w.Enabled, CreatedBy: w.CreatedBy,
		CreatedAt: w.CreatedAt.UTC(), UpdatedAt: w.UpdatedAt.UTC(),
	}
}

func toDelivery(d model.Delivery) gen.WebhookDelivery {
	out := gen.WebhookDelivery{
		Id: d.ID, EventId: d.EventID, EventType: string(d.EventType), Status: gen.WebhookDeliveryStatus(d.Status),
		Attempts: d.Attempts, LastError: strPtr(d.LastError), CompletedAt: timePtr(d.CompletedAt), CreatedAt: d.CreatedAt.UTC(),
		Payload: strPtr(string(d.Payload)),
	}
	if d.LastStatusCode != 0 {
		code := d.LastStatusCode
		out.LastStatusCode = &code
	}
	if d.Status == model.DeliveryPending {
		out.NextAttemptAt = timePtr(&d.NextAttemptAt)
	}
	return out
}

func (s *Server) webhookInput(r *http.Request, in gen.WebhookInput) (webhook.Input, error) {
	events := make([]model.EventType, 0, len(in.Events))
	for _, e := range in.Events {
		events = append(events, model.EventType(e))
	}
	repo := deref(in.Repository)
	if repo != "" {
		if _, err := s.repos.Get(r.Context(), repo); err != nil {
			return webhook.Input{}, apperr.New(apperr.Invalid, "repository not found: "+repo)
		}
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	return webhook.Input{
		Name: in.Name, URL: in.Url, Secret: deref(in.Secret), Events: events, Repository: repo,
		PackagePattern: deref(in.PackagePattern), Enabled: enabled,
	}, nil
}

func (s *Server) auditWebhook(r *http.Request, actor, action string, w model.Webhook) {
	s.auth.Audit(r.Context(), auth.AuditEntry{
		Actor: actor, RemoteAddr: remoteAddr(r), Action: action, Repository: w.Repository, Result: "success",
		Details: map[string]any{"webhook_id": w.ID, "name": w.Name, "url": w.URL, "events": w.Events, "enabled": w.Enabled},
	})
}

func (s *Server) ListWebhooks(w http.ResponseWriter, r *http.Request) {
	if _, err := s.requireAdmin(r); err != nil {
		s.fail(w, r, err)
		return
	}
	hooks, err := s.webhooks.List(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := gen.WebhookList{Items: make([]gen.Webhook, 0, len(hooks))}
	for _, h := range hooks {
		out.Items = append(out.Items, toWebhook(h))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) CreateWebhook(w http.ResponseWriter, r *http.Request) {
	p, err := s.requireAdmin(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var body gen.WebhookInput
	if err := decode(r, &body); err != nil {
		s.fail(w, r, err)
		return
	}
	in, err := s.webhookInput(r, body)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	hook, secret, err := s.webhooks.Create(r.Context(), p.Username, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.auditWebhook(r, p.Username, "webhook_create", hook)
	writeJSON(w, http.StatusCreated, gen.CreatedWebhook{Webhook: toWebhook(hook), Secret: secret})
}

func (s *Server) GetWebhook(w http.ResponseWriter, r *http.Request, id gen.ID) {
	if _, err := s.requireAdmin(r); err != nil {
		s.fail(w, r, err)
		return
	}
	hook, err := s.webhooks.Get(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toWebhook(hook))
}

func (s *Server) UpdateWebhook(w http.ResponseWriter, r *http.Request, id gen.ID) {
	p, err := s.requireAdmin(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var body gen.WebhookInput
	if err := decode(r, &body); err != nil {
		s.fail(w, r, err)
		return
	}
	in, err := s.webhookInput(r, body)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	hook, err := s.webhooks.Update(r.Context(), id, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.auditWebhook(r, p.Username, "webhook_update", hook)
	writeJSON(w, http.StatusOK, toWebhook(hook))
}

func (s *Server) DeleteWebhook(w http.ResponseWriter, r *http.Request, id gen.ID) {
	p, err := s.requireAdmin(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	hook, err := s.webhooks.Get(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.webhooks.Delete(r.Context(), id); err != nil {
		s.fail(w, r, err)
		return
	}
	s.auditWebhook(r, p.Username, "webhook_delete", hook)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) TestWebhook(w http.ResponseWriter, r *http.Request, id gen.ID) {
	p, err := s.requireAdmin(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d, err := s.webhooks.Test(r.Context(), id, p.Username)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toDelivery(d))
}

func (s *Server) ListWebhookDeliveries(w http.ResponseWriter, r *http.Request, id gen.ID, params gen.ListWebhookDeliveriesParams) {
	if _, err := s.requireAdmin(r); err != nil {
		s.fail(w, r, err)
		return
	}
	page, err := s.webhooks.Deliveries(r.Context(), id, deref(params.Cursor), deref(params.Limit))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := gen.WebhookDeliveryPage{Items: make([]gen.WebhookDelivery, 0, len(page.Items)), NextCursor: strPtr(page.NextCursor)}
	for _, d := range page.Items {
		out.Items = append(out.Items, toDelivery(d))
	}
	writeJSON(w, http.StatusOK, out)
}
