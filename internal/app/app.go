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

	"example.com/packhouse/internal/adapter/gomod"
	"example.com/packhouse/internal/api"
	"example.com/packhouse/internal/auth"
	"example.com/packhouse/internal/buildinfo"
	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/config"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/format"
	"example.com/packhouse/internal/migration"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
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
	Handler    http.Handler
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
	store, err := sqlstore.Open(sqlstore.Options{
		Driver: sqlstore.Driver(cfg.Database.Driver), DSN: cfg.Database.DSN, MaxOpenConns: cfg.Database.MaxOpenConns,
		QueryTimeout: cfg.Database.QueryTimeout, Clock: o.Clock, LegacySettings: formats,
	})
	if err != nil {
		return nil, err
	}
	blobs := s3store.New(s3store.Options{Endpoint: cfg.S3.Endpoint, Region: cfg.S3.Region, AccessKey: cfg.S3.AccessKey, SecretKey: cfg.S3.SecretKey})
	metrics := obs.NewMetrics()
	host, _ := os.Hostname()
	nodeID := fmt.Sprintf("%s-%d", host, os.Getpid())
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
		NodeID: nodeID, Upstreams: engine.NewUpstreams(o.Clock, o.Transport),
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
	apiServer := api.New(api.Deps{
		Config: api.Config{
			BaseURL: cfg.HTTP.BaseURL, BucketPrefix: cfg.S3.BucketPrefix, AutoCreateBuckets: cfg.S3.AutoCreateBuckets,
			SecureCookies: cfg.Auth.SecureCookies, Version: buildinfo.Version, Commit: buildinfo.Commit,
			OIDCDisplayName: cfg.Auth.OIDC.DisplayName, EmergencyAdmin: cfg.Auth.EmergencyAdmin,
		},
		Engine: eng, Repos: repos, Blobs: blobs, Auth: authSvc, OIDC: oidcClient, Authorizer: authz, Audit: store, Formats: formats,
		Webhooks: hooks, Migrations: migrations, Clock: o.Clock, Logger: o.Logger,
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
		API: apiServer, Formats: formats, Nexus: eng, Portal: portal,
	})
	return &App{
		Config: cfg, Logger: o.Logger, Clock: o.Clock, Store: store, Blobs: blobs, Engine: eng, Repos: repos, Formats: formats,
		Auth: authSvc, Authz: authz, Webhooks: hooks, Migrations: migrations, Handler: srv.Handler(),
	}, nil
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
		AdminGroup: cfg.Auth.AdminGroup, SessionIdle: cfg.Auth.SessionIdle, PasswordMinLength: cfg.Auth.PasswordMinLength,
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

func (a *App) Close() error {
	return a.Store.Close()
}

func (a *App) FlushDownloads(ctx context.Context) error {
	return a.Engine.Downloads().Flush(ctx, a.Store)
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
	go a.Webhooks.Run(ctx)
	go a.Auth.RunDirectorySync(ctx, auth.DirectorySyncInterval)
	go a.Migrations.Run(ctx)
	for {
		select {
		case err := <-errCh:
			if errors.Is(err, http.ErrServerClosed) {
				return nil
			}
			return err
		case <-ctx.Done():
			a.Logger.Info("shutting down")
			shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), a.Config.HTTP.ShutdownTimeout)
			defer cancel()
			err := hs.Shutdown(shutdownCtx)
			if ferr := a.FlushDownloads(shutdownCtx); ferr != nil {
				a.Logger.Warn("final flush of download counts failed", obs.FieldError, ferr)
			}
			return err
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
