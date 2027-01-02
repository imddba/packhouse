package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus/collectors"

	"example.com/packhouse/internal/adapter/gomod"
	"example.com/packhouse/internal/api"
	"example.com/packhouse/internal/auth"
	"example.com/packhouse/internal/buildinfo"
	"example.com/packhouse/internal/clientaddr"
	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/config"
	"example.com/packhouse/internal/downloads"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/format"
	"example.com/packhouse/internal/jobs"
	"example.com/packhouse/internal/migration"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
	"example.com/packhouse/internal/ratelimit"
	"example.com/packhouse/internal/server"
	"example.com/packhouse/internal/store/s3store"
	"example.com/packhouse/internal/store/sqlstore"
	"example.com/packhouse/internal/webhook"
	"example.com/packhouse/web"
)

const downloadFlushInterval = time.Minute

type App struct {
	Config     config.Config
	Logger     *slog.Logger
	Clock      clock.Clock
	Store      *sqlstore.Store
	Blobs      *s3store.Store
	Engine     *engine.Engine
	Repos      *engine.RepoCache
	Formats    *format.Registry
	Auth       *auth.Service
	Authz      *auth.Authorizer
	Webhooks   *webhook.Service
	Migrations *migration.Service
	Jobs       *jobs.Service
	Handler    http.Handler
	server     *server.Server
}

type Options struct {
	Config           config.Config
	Logger           *slog.Logger
	Clock            clock.Clock
	Transport        http.RoundTripper
	WebhookTransport http.RoundTripper
	Portal           fs.FS
	SumDBPolicy      gomod.SumDBPolicy
	OIDCTransport    http.RoundTripper
	Directory        auth.Directory
	NodeID           string
	QueryTrace       sqlstore.QueryTrace
}

func New(o Options) (*App, error) {
	cfg := o.Config
	if o.Clock == nil {
		o.Clock = clock.Real{}
	}
	if o.Logger == nil {
		o.Logger = obs.NewLogger(os.Stdout, cfg.Log.Level, cfg.Log.Format)
	}
	formats, err := format.NewRegistry()
	if err != nil {
		return nil, err
	}
	metrics := obs.NewMetrics()
	metrics.SetBuildInfo(buildinfo.Version, buildinfo.Commit)
	store, err := sqlstore.Open(sqlstore.Options{
		Driver: sqlstore.Driver(cfg.Database.Driver), DSN: cfg.Database.DSN, MaxOpenConns: cfg.Database.MaxOpenConns,
		QueryTimeout: cfg.Database.QueryTimeout, Clock: o.Clock, LegacySettings: formats, Metrics: metrics, Trace: o.QueryTrace,
	})
	if err != nil {
		return nil, err
	}
	metrics.Registry.MustRegister(collectors.NewDBStatsCollector(store.DB(), cfg.Database.Driver))
	blobs := s3store.New(s3store.Options{
		Endpoint: cfg.S3.Endpoint, Region: cfg.S3.Region, AccessKey: cfg.S3.AccessKey, SecretKey: cfg.S3.SecretKey,
		ConnectTimeout: cfg.S3.ConnectTimeout, ResponseTimeout: cfg.S3.ResponseTimeout, MaxAttempts: cfg.S3.MaxAttempts,
		Clock: o.Clock, Metrics: metrics,
	})
	upstreams := engine.NewUpstreams(o.Clock, o.Transport)
	metrics.RegisterBreakers(upstreams.Breakers)
	network, err := newNetwork(cfg, o.Clock)
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	metrics.RegisterRateLimitKeys(network.limits.Tracked)
	nodeID := o.NodeID
	if nodeID == "" {
		host, _ := os.Hostname()
		nodeID = fmt.Sprintf("%s-%d", host, os.Getpid())
	}
	namespaces := engine.NewNamespaces(store, formats, o.Clock)
	hooks := webhook.New(webhook.Options{
		Store: store, Clock: o.Clock, Logger: o.Logger, Metrics: metrics, Transport: o.WebhookTransport, NodeID: nodeID,
		Config: webhook.Config{
			Interval: cfg.Webhook.Interval, Timeout: cfg.Webhook.Timeout, MaxAttempts: cfg.Webhook.MaxAttempts,
			BackoffBase: cfg.Webhook.BackoffBase, BackoffMax: cfg.Webhook.BackoffMax, Retention: cfg.Webhook.Retention,
		},
	})
	eng := engine.New(engine.Options{
		Store: store, Blobs: blobs, Clock: o.Clock, Logger: o.Logger, Metrics: metrics,
		NodeID: nodeID, Upstreams: upstreams,
		Namespaces: namespaces, Events: hooks,
	})
	repos := engine.NewRepoCache(store, o.Clock)
	authSvc, oidcClient, err := newAuth(cfg, o, store, metrics)
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	authz := auth.NewAuthorizer(authSvc, namespaces)
	if err := registerFormats(formats, formatDeps{engine: eng, repos: repos, authz: authz, logger: o.Logger, metrics: metrics, sumdb: o.SumDBPolicy, baseURL: cfg.HTTP.BaseURL}); err != nil {
		_ = store.Close()
		return nil, err
	}
	writer := api.NewRepositoryWriter(api.RepositoryWriterDeps{
		Store: store, Repos: repos, Blobs: blobs, Auth: authSvc, BucketPrefix: cfg.S3.BucketPrefix, AutoCreateBuckets: cfg.S3.AutoCreateBuckets,
	})
	migrations := migration.New(migration.Options{
		Store: store, Engine: eng, Repositories: writer, Formats: formats,
		Clock: o.Clock, Logger: o.Logger, Metrics: metrics, Audit: authSvc, Transport: o.Transport, NodeID: nodeID,
		Config: migration.Config{Interval: cfg.Migration.Interval, Lease: cfg.Migration.Lease, Timeout: cfg.Migration.Timeout},
	})
	background, err := newJobs(cfg, o, store, blobs, eng, formats, authSvc, metrics, nodeID)
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	self, err := os.Executable()
	if err != nil {
		o.Logger.Warn("cannot locate the running binary; /downloads serves only downloads.dir", obs.FieldError, err)
	}
	catalog := downloads.New(cfg.Downloads.Dir, self)
	apiServer := api.New(api.Deps{
		Config: api.Config{
			BaseURL: cfg.HTTP.BaseURL, BucketPrefix: cfg.S3.BucketPrefix, AutoCreateBuckets: cfg.S3.AutoCreateBuckets,
			SecureCookies: cfg.Auth.SecureCookies, Version: buildinfo.Version, Commit: buildinfo.Commit,
			OIDCDisplayName: cfg.Auth.OIDC.DisplayName, EmergencyAdmin: cfg.Auth.EmergencyAdmin,
			Replica: nodeID, GrafanaURL: cfg.Monitor.GrafanaURL,
		},
		Engine: eng, Repos: repos, Blobs: blobs, Auth: authSvc, OIDC: oidcClient, Authorizer: authz, Audit: store, Formats: formats,
		Webhooks: hooks, Migrations: migrations, Jobs: background, Downloads: catalog, Clock: o.Clock, Logger: o.Logger,
	})
	portal := o.Portal
	if portal == nil {
		sub, err := fs.Sub(web.Dist, "dist")
		if err != nil {
			return nil, err
		}
		portal = sub
	}
	srv := server.New(server.Deps{
		Logger: o.Logger, Metrics: metrics, Clock: o.Clock, Repos: repos, Blobs: blobs, DB: store, Auth: authSvc,
		API: apiServer, Formats: formats, Nexus: eng, Portal: portal, Downloads: catalog, ClientAddr: network.resolver, Limits: network.limits,
		HSTS: strings.HasPrefix(cfg.HTTP.BaseURL, "https://"),
	})
	return &App{
		Config: cfg, Logger: o.Logger, Clock: o.Clock, Store: store, Blobs: blobs, Engine: eng, Repos: repos, Formats: formats,
		Auth: authSvc, Authz: authz, Webhooks: hooks, Migrations: migrations, Jobs: background, Handler: srv.Handler(), server: srv,
	}, nil
}

func newJobs(cfg config.Config, o Options, store *sqlstore.Store, blobs *s3store.Store, eng *engine.Engine, formats *format.Registry,
	audit *auth.Service, metrics *obs.Metrics, nodeID string,
) (*jobs.Service, error) {
	loc, err := cfg.Jobs.Location()
	if err != nil {
		return nil, fmt.Errorf("jobs.time_zone: %w", err)
	}
	at, err := cfg.Jobs.DailyOffset()
	if err != nil {
		return nil, err
	}
	weekday, err := cfg.Jobs.Weekday()
	if err != nil {
		return nil, err
	}
	runner := jobs.NewRunner(jobs.RunnerOptions{
		Store: store, Clock: o.Clock, Logger: o.Logger, Metrics: metrics, NodeID: nodeID,
		Config: jobs.Config{Interval: cfg.Jobs.Interval, Lease: cfg.Jobs.Lease, BatchSize: cfg.Jobs.BatchSize, BatchPause: cfg.Jobs.BatchPause},
	})
	svc := jobs.NewService(jobs.Options{
		Store: store, Blobs: blobs, Engine: eng, Formats: formats, Clock: o.Clock, Logger: o.Logger, Audit: audit, Runner: runner, Metrics: metrics,
		Settings: jobs.Settings{
			RecycleRetention: cfg.Recycle.Retention, PendingMaxAge: cfg.Recycle.PendingMaxAge, ProxyDefaultDays: cfg.Cleanup.ProxyDefaultNotDownloaded,
			AuditRetention: cfg.Audit.Retention, AuditMonthsAhead: cfg.Audit.PartitionsAhead, ExportRetention: cfg.Export.Retention,
			OrphanMinAge: cfg.Orphans.MinAge, OrphanReportLimit: cfg.Orphans.ReportLimit, ScrubSampleSize: cfg.Scrub.SampleSize,
			MetadataBucket: cfg.S3.BucketPrefix + engine.MetadataBucket, Version: buildinfo.Version,
		},
	})
	every := cfg.Recycle.Interval
	if every <= 0 {
		every = time.Hour
	}
	stats := cfg.Jobs.StatsEvery
	if stats <= 0 {
		stats = 15 * time.Minute
	}
	runner.Register(svc.Jobs(jobs.Schedules{
		Recycle: jobs.Schedule{Every: every},
		Stats:   jobs.Schedule{Every: stats, Eager: true},
		Daily:   jobs.Schedule{Daily: true, At: at, Loc: loc},
		Weekly:  jobs.Schedule{Weekly: true, Weekday: weekday, At: at, Loc: loc},
		Export:  cfg.Export.Enabled, OrphanScan: cfg.Orphans.Enabled, Scrub: cfg.Scrub.Enabled, AuditLog: true, CleanupJobs: cfg.Cleanup.Enabled,
	})...)
	return svc, nil
}

type network struct {
	resolver clientaddr.Resolver
	limits   server.Limits
}

func newNetwork(cfg config.Config, c clock.Clock) (network, error) {
	trusted, err := clientaddr.ParsePrefixes(cfg.HTTP.TrustedProxies)
	if err != nil {
		return network{}, fmt.Errorf("http.trusted_proxies: %w", err)
	}
	n := network{resolver: clientaddr.NewResolver(trusted)}
	rl := cfg.RateLimit
	if !rl.Enabled {
		return n, nil
	}
	exempt, err := clientaddr.ParsePrefixes(rl.ExemptNetworks)
	if err != nil {
		return network{}, fmt.Errorf("rate_limit.exempt_networks: %w", err)
	}
	n.limits = server.Limits{
		Login:    ratelimit.New(c, ratelimit.PerReplica(rl.LoginPerMinute, rl.Replicas), ratelimit.DefaultMaxKeys),
		Failures: ratelimit.New(c, ratelimit.PerReplica(rl.AuthFailuresPerMinute, rl.Replicas), ratelimit.DefaultMaxKeys),
		TokenAPI: ratelimit.New(c, ratelimit.PerReplica(rl.TokenAPIPerMinute, rl.Replicas), ratelimit.DefaultMaxKeys),
		Exempt:   exempt,
	}
	return n, nil
}

func registerFormats(r *format.Registry, d formatDeps) error {
	if err := r.Register(formatModules(d)...); err != nil {
		return err
	}
	return r.Check(model.Formats())
}

func newAuth(cfg config.Config, o Options, store *sqlstore.Store, metrics *obs.Metrics) (*auth.Service, *auth.OIDC, error) {
	networks := make([]netip.Prefix, 0, len(cfg.Auth.EmergencyNetworks))
	for _, n := range cfg.Auth.EmergencyNetworks {
		p, err := netip.ParsePrefix(strings.TrimSpace(n))
		if err != nil {
			return nil, nil, fmt.Errorf("auth.emergency_networks: %w", err)
		}
		networks = append(networks, p)
	}
	oc := cfg.Auth.OIDC
	svc := auth.NewService(store, o.Clock, auth.Config{
		AdminGroup: cfg.Auth.AdminGroup, SessionIdle: cfg.Auth.SessionIdle, SessionMaxAge: cfg.Auth.SessionMaxAge, PasswordMinLength: cfg.Auth.PasswordMinLength,
		LockoutThreshold: cfg.Auth.LockoutThreshold, LockoutDuration: cfg.Auth.LockoutDuration,
		PasswordLoginOff: !cfg.Auth.Local.Enabled, EmergencyAdmin: cfg.Auth.EmergencyAdmin, EmergencyNetworks: networks,
		SSO:       auth.SSOConfig{Enabled: oc.Enabled, PersonalTokenMax: oc.PersonalTokenMax, GroupMaxAge: oc.GroupMaxAge},
		Directory: o.Directory,
		OnLogin: func(method, result string) {
			metrics.Logins.WithLabelValues(method, result).Inc()
		},
	}, o.Logger)
	if !oc.Enabled {
		return svc, nil, nil
	}
	client := auth.NewOIDC(auth.OIDCConfig{
		Issuer: oc.Issuer, ClientID: oc.ClientID, ClientSecret: oc.ClientSecret, RedirectURL: oc.CallbackURL(cfg.HTTP.BaseURL),
		Scopes: oc.Scopes, UsernameClaim: oc.UsernameClaim, GroupsClaim: oc.GroupsClaim, Timeout: oc.Timeout, Transport: o.OIDCTransport,
	}, o.Clock)
	return svc, client, nil
}

func (a *App) Migrate(ctx context.Context) error {
	return sqlstore.Migrate(ctx, a.Store.DB(), a.Store.Driver())
}

func (a *App) MigrateWith(ctx context.Context, o sqlstore.MigrateOptions) (sqlstore.MigrateResult, error) {
	return sqlstore.MigrateWith(ctx, a.Store.DB(), a.Store.Driver(), o)
}

func (a *App) Close() error {
	return a.Store.Close()
}

func (a *App) FlushDownloads(ctx context.Context) error {
	return errors.Join(a.Engine.Downloads().Flush(ctx, a.Store), a.Engine.CacheDownloads().FlushTo(ctx, a.Store.RecordProxyDownloads))
}

func (a *App) Serve(ctx context.Context) error {
	if err := sqlstore.CheckSchema(ctx, a.Store.DB(), a.Store.Driver()); err != nil {
		return err
	}
	ln, err := net.Listen("tcp", a.Config.HTTP.Listen)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", a.Config.HTTP.Listen, err)
	}
	hs := &http.Server{Handler: a.Handler, ReadHeaderTimeout: 30 * time.Second, IdleTimeout: 120 * time.Second}
	errCh := make(chan error, 1)
	go func() {
		a.Logger.Info("packhouse listening", "addr", ln.Addr().String(), "version", buildinfo.Version)
		errCh <- hs.Serve(ln)
	}()
	go a.flushLoop(ctx)
	go a.cacheIndexLoop(ctx)
	go a.Webhooks.Run(ctx)
	go a.Auth.RunDirectorySync(ctx, auth.DirectorySyncInterval)
	go a.Migrations.Run(ctx)
	if a.Config.Jobs.Enabled {
		go a.Jobs.Runner().Run(ctx)
	}
	for {
		select {
		case err := <-errCh:
			if errors.Is(err, http.ErrServerClosed) {
				return nil
			}
			return err
		case <-ctx.Done():
			base := context.WithoutCancel(ctx)
			err := gracefulShutdown(base, hs, a.server, a.Clock, a.Logger, a.Config.HTTP.DrainDelay, a.Config.HTTP.ShutdownTimeout)
			flushCtx, cancel := context.WithTimeout(base, a.Config.HTTP.ShutdownTimeout)
			defer cancel()
			if ferr := a.FlushDownloads(flushCtx); ferr != nil {
				a.Logger.Warn("final flush of download counts failed", obs.FieldError, ferr)
			}
			return err
		}
	}
}

type drainer interface {
	Drain()
}

func gracefulShutdown(ctx context.Context, hs *http.Server, d drainer, clk clock.Clock, logger *slog.Logger, delay, timeout time.Duration) error {
	d.Drain()
	hs.SetKeepAlivesEnabled(false)
	if delay > 0 {
		logger.Info("draining: readiness fails, still serving until the load balancer removes this node", obs.FieldDurationMS, delay.Milliseconds())
		_ = clk.Sleep(ctx, delay)
	}
	logger.Info("shutting down: waiting for in-flight requests", obs.FieldDurationMS, timeout.Milliseconds())
	shutdownCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := hs.Shutdown(shutdownCtx); err != nil {
		logger.Warn("in-flight requests did not finish before http.shutdown_timeout", obs.FieldError, err)
		return err
	}
	logger.Info("shutdown complete")
	return nil
}

func (a *App) cacheIndexLoop(ctx context.Context) {
	for a.Clock.Sleep(ctx, downloadFlushInterval) == nil {
		if _, err := a.Jobs.FlushCacheFills(ctx); err != nil && ctx.Err() == nil {
			a.Logger.Warn("index cached files failed", obs.FieldError, err)
		}
	}
}

func (a *App) flushLoop(ctx context.Context) {
	for a.Clock.Sleep(ctx, downloadFlushInterval) == nil {
		if err := a.FlushDownloads(ctx); err != nil {
			a.Logger.Warn("flush download counts failed", obs.FieldError, err)
		}
	}
}
