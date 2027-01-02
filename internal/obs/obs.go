package obs

import (
	"context"
	"io"
	"log/slog"
	"runtime"
	"time"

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
	FieldBucket     = "bucket"
	FieldKey        = "key"
	FieldPolicy     = "policy"
	FieldBytes      = "bytes"
	FieldNode       = "node"
	FieldPartitions = "partitions"
	FieldExpected   = "expected_sha256"
	FieldActual     = "actual_sha256"
	FieldLimit      = "limit"
	FieldRetryAfter = "retry_after_seconds"
)

const (
	ResultOK       = "ok"
	ResultNotFound = "not_found"
	ResultError    = "error"
	ResultCanceled = "canceled"
)

type BreakerState struct {
	Repo     string
	Upstream string
	Open     bool
}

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
	CacheIndex        *prometheus.CounterVec
	RepositoryStats   *prometheus.GaugeVec
	JobRuns           *prometheus.CounterVec
	JobDuration       *prometheus.HistogramVec
	JobItems          *prometheus.CounterVec
	JobLastSuccess    *prometheus.GaugeVec
	JobBacklog        *prometheus.GaugeVec
	RateLimited       *prometheus.CounterVec
	RateLimitStarts   *prometheus.CounterVec
	S3Duration        *prometheus.HistogramVec
	S3Requests        *prometheus.CounterVec
	DBDuration        *prometheus.HistogramVec
	DBErrors          *prometheus.CounterVec
	Readiness         *prometheus.GaugeVec
	BuildInfo         *prometheus.GaugeVec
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
		CacheIndex: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "pkg_cache_index_total",
			Help: "Proxy cache fills recorded as package versions for search and package pages, by result: indexed, present, skipped, failed or dropped.",
		}, []string{"result"}),
		RepositoryStats: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "pkg_repository_contents",
			Help: "Packages, files and bytes of hosted repositories from the last periodic summary, by repository and kind.",
		}, []string{"repo", "kind"}),
		JobRuns: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "pkg_job_runs_total",
			Help: "Background job runs by job and result: succeeded, failed or stopped.",
		}, []string{"job_name", "result"}),
		JobDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "pkg_job_duration_seconds",
			Help:    "Duration of background job runs by job.",
			Buckets: []float64{0.1, 1, 10, 60, 300, 900, 3600, 4 * 3600, 12 * 3600},
		}, []string{"job_name"}),
		JobItems: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "pkg_job_items_total",
			Help: "Items handled by background jobs by job and kind, such as deleted, failed or mismatch.",
		}, []string{"job_name", "kind"}),
		JobLastSuccess: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "pkg_job_last_success_timestamp_seconds",
			Help: "Unix time at which the last successful run of a background job finished on this replica.",
		}, []string{"job_name"}),
		JobBacklog: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "pkg_job_backlog",
			Help: "Work a background job left for later at the end of its last run on this replica, such as expired files still in the recycle bin.",
		}, []string{"job_name"}),
		RateLimited: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "pkg_rate_limit_rejections_total",
			Help: "Requests rejected with 429 by the per-address rate limits, by limit: login, auth_failure or token_api.",
		}, []string{"limit"}),
		RateLimitStarts: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "pkg_rate_limit_throttled_total",
			Help: "Times a client address went from allowed to throttled, by limit: login, auth_failure or token_api.",
		}, []string{"limit"}),
		S3Duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "pkg_s3_request_duration_seconds",
			Help:    "Latency of S3 operations by operation. For get it is the time until the response headers arrive; for put it includes sending the body.",
			Buckets: []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60},
		}, []string{"operation"}),
		S3Requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "pkg_s3_requests_total",
			Help: "S3 operations by operation, bucket and result: ok, not_found, canceled or error.",
		}, []string{"operation", "bucket", "result"}),
		DBDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "pkg_db_query_duration_seconds",
			Help:    "Latency of database statements issued through the ORM by operation (query, create, update, delete, row or raw) and table.",
			Buckets: []float64{0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5},
		}, []string{"operation", "table"}),
		DBErrors: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "pkg_db_query_errors_total",
			Help: "Database statements that failed, by operation. Rows not found are not errors.",
		}, []string{"operation"}),
		Readiness: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "pkg_readiness",
			Help: "Result of the last /readyz check on this replica by target (database or bucket:<name>): 1 ready, 0 failing.",
		}, []string{"target"}),
		BuildInfo: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "pkg_build_info",
			Help: "Always 1; the labels carry the version, commit and Go version of the running binary.",
		}, []string{"version", "commit", "go_version"}),
	}
	reg.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		m.HTTPRequests, m.HTTPDuration, m.UpstreamFetches, m.CacheResults, m.Publishes, m.NamespaceRules, m.WebhookDeliveries, m.Logins,
		m.NexusRequests, m.MigrationJobs, m.MigrationFiles, m.VersionDetails, m.CacheIndex, m.RepositoryStats,
		m.JobRuns, m.JobDuration, m.JobItems, m.JobLastSuccess, m.JobBacklog,
		m.RateLimited, m.RateLimitStarts, m.S3Duration, m.S3Requests, m.DBDuration, m.DBErrors, m.Readiness, m.BuildInfo,
	)
	return m
}

func (m *Metrics) SetBuildInfo(version, commit string) {
	m.BuildInfo.Reset()
	m.BuildInfo.WithLabelValues(version, commit, runtime.Version()).Set(1)
}

func (m *Metrics) ObserveS3(operation, bucket, result string, elapsed time.Duration) {
	if m == nil {
		return
	}
	m.S3Duration.WithLabelValues(operation).Observe(elapsed.Seconds())
	m.S3Requests.WithLabelValues(operation, bucket, result).Inc()
}

func (m *Metrics) ObserveDB(operation, table, result string, elapsed time.Duration) {
	if m == nil {
		return
	}
	m.DBDuration.WithLabelValues(operation, table).Observe(elapsed.Seconds())
	if result == ResultError {
		m.DBErrors.WithLabelValues(operation).Inc()
	}
}

var breakerDesc = prometheus.NewDesc("pkg_upstream_circuit_open",
	"State of the circuit breaker of each proxy upstream on this replica: 1 open or probing after repeated failures, 0 closed.",
	[]string{"repo", "upstream"}, nil)

type breakerCollector struct {
	states func() []BreakerState
}

func (c breakerCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- breakerDesc
}

func (c breakerCollector) Collect(ch chan<- prometheus.Metric) {
	for _, s := range c.states() {
		v := 0.0
		if s.Open {
			v = 1
		}
		ch <- prometheus.MustNewConstMetric(breakerDesc, prometheus.GaugeValue, v, s.Repo, s.Upstream)
	}
}

func (m *Metrics) RegisterBreakers(states func() []BreakerState) {
	m.Registry.MustRegister(breakerCollector{states: states})
}

func (m *Metrics) RegisterRateLimitKeys(tracked func() float64) {
	m.Registry.MustRegister(prometheus.NewGaugeFunc(prometheus.GaugeOpts{
		Name: "pkg_rate_limit_tracked_keys",
		Help: "Client address entries the in-memory rate limiters of this replica currently hold.",
	}, tracked))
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
