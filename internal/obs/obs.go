package obs

import (
	"context"
	"io"
	"log/slog"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
)

const (
	FieldRequestID  = "request_id"
	FieldRepo       = "repo"
	FieldFormat     = "format"
	FieldPath       = "path"
	FieldUser       = "user"
	FieldStatus     = "status"
	FieldDurationMS = "duration_ms"
	FieldError      = "error"
	FieldMethod     = "method"
	FieldRemote     = "remote"
	FieldNamespace  = "namespace"
	FieldRule       = "rule"
	FieldPackage    = "package"
	FieldUpstream   = "upstream"
	FieldWebhook    = "webhook"
	FieldEvent      = "event"
	FieldEventID    = "event_id"
	FieldDelivery   = "delivery"
	FieldAttempt    = "attempt"
	FieldOffset     = "offset"
	FieldVersion    = "version"
	FieldCount      = "count"
	FieldDeny       = "deny"
	FieldLogin      = "login_method"
	FieldReason     = "reason"
	FieldSubject    = "subject"
	FieldUpdated    = "updated"
	FieldDisabled   = "disabled"
	FieldFailed     = "failed"
	FieldJob        = "job"
	FieldState      = "state"
)

func NewLogger(w io.Writer, level, format string) *slog.Logger {
	var lv slog.Level
	switch level {
	case "debug":
		lv = slog.LevelDebug
	case "warn":
		lv = slog.LevelWarn
	case "error":
		lv = slog.LevelError
	default:
		lv = slog.LevelInfo
	}
	opts := &slog.HandlerOptions{Level: lv}
	if format == "text" {
		return slog.New(slog.NewTextHandler(w, opts))
	}
	return slog.New(slog.NewJSONHandler(w, opts))
}

type requestIDKey struct{}

func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, id)
}

func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

type Metrics struct {
	Registry          *prometheus.Registry
	HTTPRequests      *prometheus.CounterVec
	HTTPDuration      *prometheus.HistogramVec
	UpstreamFetches   *prometheus.CounterVec
	CacheResults      *prometheus.CounterVec
	Publishes         *prometheus.CounterVec
	NamespaceRules    *prometheus.CounterVec
	WebhookDeliveries *prometheus.CounterVec
	Logins            *prometheus.CounterVec
	NexusRequests     *prometheus.CounterVec
	MigrationJobs     *prometheus.CounterVec
	MigrationFiles    *prometheus.CounterVec
	VersionDetails    *prometheus.CounterVec
	RepositoryStats   *prometheus.GaugeVec
}

func NewMetrics() *Metrics {
	reg := prometheus.NewRegistry()
	m := &Metrics{
		Registry: reg,
		HTTPRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "pkg_http_requests_total",
			Help: "HTTP requests by repository, format, status class and route kind.",
		}, []string{"repo", "format", "status_class", "kind"}),
		HTTPDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "pkg_http_request_duration_seconds",
			Help:    "HTTP request latency by repository, format and route kind.",
			Buckets: prometheus.DefBuckets,
		}, []string{"repo", "format", "kind"}),
		UpstreamFetches: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "pkg_upstream_fetches_total",
			Help: "Requests sent to proxy upstreams by repository and result.",
		}, []string{"repo", "result"}),
		CacheResults: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "pkg_proxy_cache_results_total",
			Help: "Proxy cache lookups by repository and result.",
		}, []string{"repo", "result"}),
		Publishes: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "pkg_publishes_total",
			Help: "Publish requests by repository, format, file kind and result.",
		}, []string{"repo", "format", "kind", "result"}),
		NamespaceRules: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "pkg_namespace_rule_hits_total",
			Help: "Dependency confusion rule hits by repository and rule.",
		}, []string{"repo", "rule"}),
		WebhookDeliveries: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "pkg_webhook_deliveries_total",
			Help: "Webhook delivery attempts by result: success, retry, failed or enqueue_error.",
		}, []string{"result"}),
		Logins: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "pkg_logins_total",
			Help: "Portal login attempts by method (password or oidc) and result (success or failure).",
		}, []string{"method", "result"}),
		NexusRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "pkg_nexus_requests_total",
			Help: "Requests forwarded to Nexus by repository, migration mode (passthrough or dual_read) and result.",
		}, []string{"repo", "mode", "result"}),
		MigrationJobs: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "pkg_migration_jobs_total",
			Help: "Finished migration job runs by result: succeeded, failed or cancelled.",
		}, []string{"result"}),
		MigrationFiles: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "pkg_migration_files_total",
			Help: "Files handled by migration jobs by target repository and result: imported, skipped, failed, derived or out_of_window.",
		}, []string{"repo", "result"}),
		VersionDetails: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "pkg_version_details_total",
			Help: "Extractions of package descriptions, licenses, links and READMEs by format and result: success or failure.",
		}, []string{"format", "result"}),
		RepositoryStats: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "pkg_repository_contents",
			Help: "Packages, files and bytes of hosted repositories from the last periodic summary, by repository and kind.",
		}, []string{"repo", "kind"}),
	}
	reg.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		m.HTTPRequests, m.HTTPDuration, m.UpstreamFetches, m.CacheResults, m.Publishes, m.NamespaceRules, m.WebhookDeliveries, m.Logins,
		m.NexusRequests, m.MigrationJobs, m.MigrationFiles, m.VersionDetails, m.RepositoryStats,
	)
	return m
}

func StatusClass(code int) string {
	switch {
	case code >= 500:
		return "5xx"
	case code >= 400:
		return "4xx"
	case code >= 300:
		return "3xx"
	default:
		return "2xx"
	}
}
