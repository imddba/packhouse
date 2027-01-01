package webhook

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/netguard"
	"example.com/packhouse/internal/obs"
)

const (
	SignatureHeader = "X-Pkg-Signature"
	EventHeader     = "X-Pkg-Event"
	EventIDHeader   = "X-Pkg-Event-Id"
	DeliveryHeader  = "X-Pkg-Delivery"
	userAgent       = "Packhouse-Webhook/1"
	cacheTTL        = 5 * time.Second
	pruneEvery      = time.Hour
	maxResponseRead = 64 << 10
	maxNameLength   = 128
	maxURLLength    = 2048
	maxSecretLength = 255
	minSecretLength = 16
	maxPattern      = 512
	generatedSecret = 32
)

type Store interface {
	ListWebhooks(ctx context.Context) ([]model.Webhook, error)
	GetWebhook(ctx context.Context, id int64) (model.Webhook, error)
	CreateWebhook(ctx context.Context, w model.Webhook) (model.Webhook, error)
	UpdateWebhook(ctx context.Context, w model.Webhook) (model.Webhook, error)
	DeleteWebhook(ctx context.Context, id int64) error
	InsertDeliveries(ctx context.Context, ds []model.Delivery) ([]model.Delivery, error)
	ClaimDeliveries(ctx context.Context, owner string, now, until time.Time, limit int) ([]model.Delivery, error)
	CompleteDelivery(ctx context.Context, r model.DeliveryResult) error
	GetDelivery(ctx context.Context, id int64) (model.Delivery, error)
	ListDeliveries(ctx context.Context, webhookID int64, cursor string, limit int) (model.Page[model.Delivery], error)
	PruneDeliveries(ctx context.Context, before time.Time) (int64, error)
}

type Config struct {
	Interval    time.Duration
	Timeout     time.Duration
	MaxAttempts int
	BackoffBase time.Duration
	BackoffMax  time.Duration
	Retention   time.Duration
	BatchSize   int
}

func (c Config) withDefaults() Config {
	if c.Interval <= 0 {
		c.Interval = 5 * time.Second
	}
	if c.Timeout <= 0 {
		c.Timeout = 10 * time.Second
	}
	if c.MaxAttempts <= 0 {
		c.MaxAttempts = 8
	}
	if c.BackoffBase <= 0 {
		c.BackoffBase = 30 * time.Second
	}
	if c.BackoffMax < c.BackoffBase {
		c.BackoffMax = max(time.Hour, c.BackoffBase)
	}
	if c.Retention <= 0 {
		c.Retention = 30 * 24 * time.Hour
	}
	if c.BatchSize <= 0 {
		c.BatchSize = 20
	}
	return c
}

type Options struct {
	Store     Store
	Clock     clock.Clock
	Logger    *slog.Logger
	Metrics   *obs.Metrics
	Transport http.RoundTripper
	NodeID    string
	Config    Config
}

type Service struct {
	store     Store
	clock     clock.Clock
	log       *slog.Logger
	metrics   *obs.Metrics
	client    *http.Client
	node      string
	cfg       Config
	mu        sync.Mutex
	hooks     []model.Webhook
	loadedAt  time.Time
	lastPrune time.Time
}

func New(o Options) *Service {
	cfg := o.Config.withDefaults()
	transport := o.Transport
	if transport == nil {
		transport = netguard.Transport(cfg.Timeout, cfg.Timeout, 4)
	}
	return &Service{
		store: o.Store, clock: o.Clock, log: o.Logger, metrics: o.Metrics, node: o.NodeID, cfg: cfg,
		client: &http.Client{
			Transport:     transport,
			Timeout:       cfg.Timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func (s *Service) Config() Config {
	return s.cfg
}

func Sign(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func Verify(secret string, body []byte, signature string) bool {
	return hmac.Equal([]byte(Sign(secret, body)), []byte(signature))
}

func (s *Service) Backoff(attempts int) time.Duration {
	d := s.cfg.BackoffBase
	for i := 1; i < attempts && d < s.cfg.BackoffMax; i++ {
		d *= 2
	}
	return min(d, s.cfg.BackoffMax)
}

type Input struct {
	Name           string
	URL            string
	Secret         string
	Events         []model.EventType
	Repository     string
	PackagePattern string
	Enabled        bool
}

func newSecret() (string, error) {
	b := make([]byte, generatedSecret/2)
	if _, err := rand.Read(b); err != nil {
		return "", apperr.Wrap(apperr.Internal, "generate secret", err)
	}
	return hex.EncodeToString(b), nil
}

func validate(in Input) (Input, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.URL = strings.TrimSpace(in.URL)
	in.Repository = strings.TrimSpace(in.Repository)
	in.PackagePattern = strings.TrimSpace(in.PackagePattern)
	if in.Name == "" || len(in.Name) > maxNameLength {
		return in, apperr.New(apperr.Invalid, "name must be 1 to 128 characters")
	}
	u, err := url.Parse(in.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(in.URL) > maxURLLength {
		return in, apperr.New(apperr.Invalid, "url must be an absolute http or https URL")
	}
	if u.User != nil {
		return in, apperr.New(apperr.Invalid, "url must not contain credentials; use the secret to authenticate deliveries")
	}
	if in.Secret != "" && (len(in.Secret) < minSecretLength || len(in.Secret) > maxSecretLength) {
		return in, apperr.New(apperr.Invalid, "secret must be 16 to 255 characters")
	}
	if len(in.Events) == 0 {
		return in, apperr.New(apperr.Invalid, "at least one event type is required")
	}
	events := make([]model.EventType, 0, len(in.Events))
	for _, e := range in.Events {
		if !model.ValidEventType(e) {
			return in, apperr.New(apperr.Invalid, "unknown event type: "+string(e))
		}
		if !slices.Contains(events, e) {
			events = append(events, e)
		}
	}
	in.Events = events
	if len(in.PackagePattern) > maxPattern {
		return in, apperr.New(apperr.Invalid, "package_pattern is too long")
	}
	if _, err := path.Match(in.PackagePattern, ""); err != nil {
		return in, apperr.New(apperr.Invalid, "package_pattern is not a valid glob pattern")
	}
	return in, nil
}

func (s *Service) Invalidate() {
	s.mu.Lock()
	s.loadedAt = time.Time{}
	s.mu.Unlock()
}

func (s *Service) List(ctx context.Context) ([]model.Webhook, error) {
	return s.store.ListWebhooks(ctx)
}

func (s *Service) Get(ctx context.Context, id int64) (model.Webhook, error) {
	return s.store.GetWebhook(ctx, id)
}

func (s *Service) Create(ctx context.Context, actor string, in Input) (model.Webhook, string, error) {
	in, err := validate(in)
	if err != nil {
		return model.Webhook{}, "", err
	}
	if in.Secret == "" {
		if in.Secret, err = newSecret(); err != nil {
			return model.Webhook{}, "", err
		}
	}
	w, err := s.store.CreateWebhook(ctx, model.Webhook{
		Name: in.Name, URL: in.URL, Secret: in.Secret, Events: in.Events, Repository: in.Repository,
		PackagePattern: in.PackagePattern, Enabled: in.Enabled, CreatedBy: actor, CreatedAt: s.clock.Now(),
	})
	if err != nil {
		return model.Webhook{}, "", err
	}
	s.Invalidate()
	return w, in.Secret, nil
}

func (s *Service) Update(ctx context.Context, id int64, in Input) (model.Webhook, error) {
	current, err := s.store.GetWebhook(ctx, id)
	if err != nil {
		return model.Webhook{}, err
	}
	in, err = validate(in)
	if err != nil {
		return model.Webhook{}, err
	}
	if in.Secret == "" {
		in.Secret = current.Secret
	}
	w, err := s.store.UpdateWebhook(ctx, model.Webhook{
		ID: id, Name: in.Name, URL: in.URL, Secret: in.Secret, Events: in.Events, Repository: in.Repository,
		PackagePattern: in.PackagePattern, Enabled: in.Enabled, UpdatedAt: s.clock.Now(),
	})
	if err != nil {
		return model.Webhook{}, err
	}
	s.Invalidate()
	return w, nil
}

func (s *Service) Delete(ctx context.Context, id int64) error {
	if err := s.store.DeleteWebhook(ctx, id); err != nil {
		return err
	}
	s.Invalidate()
	return nil
}

func (s *Service) Deliveries(ctx context.Context, id int64, cursor string, limit int) (model.Page[model.Delivery], error) {
	if _, err := s.store.GetWebhook(ctx, id); err != nil {
		return model.Page[model.Delivery]{}, err
	}
	return s.store.ListDeliveries(ctx, id, cursor, limit)
}

func (s *Service) active(ctx context.Context) ([]model.Webhook, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock.Now()
	if s.hooks != nil && now.Sub(s.loadedAt) < cacheTTL {
		return s.hooks, nil
	}
	all, err := s.store.ListWebhooks(ctx)
	if err != nil {
		if s.hooks != nil {
			return s.hooks, nil
		}
		return nil, err
	}
	enabled := make([]model.Webhook, 0, len(all))
	for _, w := range all {
		if w.Enabled {
			enabled = append(enabled, w)
		}
	}
	s.hooks, s.loadedAt = enabled, now
	return enabled, nil
}

func (s *Service) count(result string) {
	if s.metrics != nil {
		s.metrics.WebhookDeliveries.WithLabelValues(result).Inc()
	}
}

func (s *Service) Notify(ctx context.Context, e model.Event) {
	hooks, err := s.active(ctx)
	if err != nil {
		s.count("enqueue_error")
		s.log.ErrorContext(ctx, "load webhooks failed; event not delivered", obs.FieldEvent, string(e.Type), obs.FieldEventID, e.ID, obs.FieldError, err)
		return
	}
	var matched []model.Webhook
	for _, w := range hooks {
		if w.Matches(e) {
			matched = append(matched, w)
		}
	}
	if len(matched) == 0 {
		return
	}
	payload, err := json.Marshal(e)
	if err != nil {
		s.count("enqueue_error")
		s.log.ErrorContext(ctx, "encode webhook event failed", obs.FieldEvent, string(e.Type), obs.FieldError, err)
		return
	}
	now := s.clock.Now()
	ds := make([]model.Delivery, 0, len(matched))
	for _, w := range matched {
		ds = append(ds, model.Delivery{
			WebhookID: w.ID, EventID: e.ID, EventType: e.Type, Payload: payload, Status: model.DeliveryPending,
			NextAttemptAt: now, CreatedAt: now,
		})
	}
	if _, err := s.store.InsertDeliveries(ctx, ds); err != nil {
		s.count("enqueue_error")
		s.log.ErrorContext(ctx, "enqueue webhook deliveries failed; event not delivered", obs.FieldEvent, string(e.Type), obs.FieldEventID, e.ID, obs.FieldError, err)
	}
}

func (s *Service) Test(ctx context.Context, id int64, actor string) (model.Delivery, error) {
	w, err := s.store.GetWebhook(ctx, id)
	if err != nil {
		return model.Delivery{}, err
	}
	now := s.clock.Now()
	e := model.Event{ID: newEventID(), Type: model.EventPing, OccurredAt: now, Actor: actor}
	payload, err := json.Marshal(e)
	if err != nil {
		return model.Delivery{}, apperr.Wrap(apperr.Internal, "encode test event", err)
	}
	until := now.Add(s.lease())
	inserted, err := s.store.InsertDeliveries(ctx, []model.Delivery{{
		WebhookID: w.ID, EventID: e.ID, EventType: e.Type, Payload: payload, Status: model.DeliveryPending,
		NextAttemptAt: now, LeaseOwner: s.node, LeaseUntil: &until, CreatedAt: now,
	}})
	if err != nil {
		return model.Delivery{}, err
	}
	d := inserted[0]
	s.attempt(context.WithoutCancel(ctx), w, d, false)
	return s.store.GetDelivery(ctx, d.ID)
}

func newEventID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Service) lease() time.Duration {
	return 2*s.cfg.Timeout + 30*time.Second
}

func (s *Service) DispatchOnce(ctx context.Context) (int, error) {
	now := s.clock.Now()
	claimed, err := s.store.ClaimDeliveries(ctx, s.node, now, now.Add(s.lease()), s.cfg.BatchSize)
	if err != nil || len(claimed) == 0 {
		return 0, err
	}
	hooks := map[int64]model.Webhook{}
	var wg sync.WaitGroup
	for _, d := range claimed {
		w, ok := hooks[d.WebhookID]
		if !ok {
			w, err = s.store.GetWebhook(ctx, d.WebhookID)
			if err != nil {
				s.log.WarnContext(ctx, "load webhook for delivery failed", obs.FieldDelivery, d.ID, obs.FieldError, err)
				continue
			}
			hooks[d.WebhookID] = w
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.attempt(ctx, w, d, true)
		}()
	}
	wg.Wait()
	return len(claimed), nil
}

func (s *Service) attempt(ctx context.Context, w model.Webhook, d model.Delivery, retry bool) {
	status, sendErr := s.send(ctx, w, d)
	now := s.clock.Now()
	res := model.DeliveryResult{ID: d.ID, Owner: s.node, Attempts: d.Attempts + 1, NextAttemptAt: d.NextAttemptAt, StatusCode: status, At: now}
	logArgs := []any{obs.FieldWebhook, w.Name, obs.FieldDelivery, d.ID, obs.FieldEvent, string(d.EventType), obs.FieldAttempt, res.Attempts, obs.FieldStatus, status}
	switch {
	case sendErr == nil:
		res.Status = model.DeliverySucceeded
		s.count("success")
		s.log.InfoContext(ctx, "webhook delivered", logArgs...)
	case retry && w.Enabled && res.Attempts < s.cfg.MaxAttempts:
		res.Status = model.DeliveryPending
		res.Error = sendErr.Error()
		res.NextAttemptAt = now.Add(s.Backoff(res.Attempts))
		s.count("retry")
		s.log.WarnContext(ctx, "webhook delivery failed; will retry", append(logArgs, obs.FieldError, sendErr)...)
	default:
		res.Status = model.DeliveryFailed
		res.Error = sendErr.Error()
		s.count("failed")
		s.log.WarnContext(ctx, "webhook delivery failed; giving up", append(logArgs, obs.FieldError, sendErr)...)
	}
	if err := s.store.CompleteDelivery(context.WithoutCancel(ctx), res); err != nil {
		s.log.WarnContext(ctx, "record webhook delivery failed", obs.FieldDelivery, d.ID, obs.FieldError, err)
	}
}

func (s *Service) send(ctx context.Context, w model.Webhook, d model.Delivery) (int, error) {
	if !w.Enabled && d.EventType != model.EventPing {
		return 0, errors.New("webhook is disabled")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.URL, strings.NewReader(string(d.Payload)))
	if err != nil {
		return 0, errors.New("invalid webhook url")
	}
	h := req.Header
	h.Set("Content-Type", "application/json")
	h.Set("User-Agent", userAgent)
	h.Set(EventHeader, string(d.EventType))
	h.Set(EventIDHeader, d.EventID)
	h.Set(DeliveryHeader, strconv.FormatInt(d.ID, 10))
	h.Set(SignatureHeader, Sign(w.Secret, d.Payload))
	resp, err := s.client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponseRead))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return resp.StatusCode, errors.New("endpoint returned HTTP " + strconv.Itoa(resp.StatusCode))
	}
	return resp.StatusCode, nil
}

func (s *Service) prune(ctx context.Context) {
	now := s.clock.Now()
	if now.Sub(s.lastPrune) < pruneEvery {
		return
	}
	s.lastPrune = now
	n, err := s.store.PruneDeliveries(ctx, now.Add(-s.cfg.Retention))
	if err != nil {
		s.log.WarnContext(ctx, "prune webhook deliveries failed", obs.FieldError, err)
		return
	}
	if n > 0 {
		s.log.InfoContext(ctx, "pruned webhook deliveries", obs.FieldCount, n)
	}
}

func (s *Service) Run(ctx context.Context) {
	for ctx.Err() == nil {
		n, err := s.DispatchOnce(ctx)
		if err != nil {
			s.log.WarnContext(ctx, "claim webhook deliveries failed", obs.FieldError, err)
		}
		s.prune(ctx)
		if err == nil && n >= s.cfg.BatchSize {
			continue
		}
		if s.clock.Sleep(ctx, s.cfg.Interval) != nil {
			return
		}
	}
}
