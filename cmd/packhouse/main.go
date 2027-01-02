package main

import (
	"context"
	"fmt"
	"maps"
	"os"
	"os/signal"
	"slices"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"example.com/packhouse/internal/app"
	"example.com/packhouse/internal/buildinfo"
	"example.com/packhouse/internal/config"
	"example.com/packhouse/internal/jobs"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/store/sqlstore"
)

func main() {
	if err := root().Execute(); err != nil {
		os.Exit(1)
	}
}

func root() *cobra.Command {
	var configPath string
	cmd := &cobra.Command{
		Use:           "packhouse",
		Short:         "Packhouse internal package platform",
		Version:       buildinfo.Version + " (" + buildinfo.Commit + ")",
		SilenceUsage:  true,
		SilenceErrors: false,
	}
	cmd.PersistentFlags().StringVar(&configPath, "config", os.Getenv("PKG_CONFIG"), "path to the YAML configuration file")
	load := func() (config.Config, error) { return config.Load(configPath) }
	cmd.AddCommand(serveCmd(load), migrateCmd(load), bootstrapCmd(load), reindexCmd(load), restoreMetadataCmd(load), configCmd())
	cmd.AddCommand(app.FormatCommands()...)
	return cmd
}

func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

func serveCmd(load func() (config.Config, error)) *cobra.Command {
	return &cobra.Command{
		Use:   "serve",
		Short: "Run the HTTP server",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := load()
			if err != nil {
				return err
			}
			a, err := app.New(app.Options{Config: cfg})
			if err != nil {
				return err
			}
			defer func() { _ = a.Close() }()
			ctx, cancel := signalContext()
			defer cancel()
			return a.Serve(ctx)
		},
	}
}

func migrateCmd(load func() (config.Config, error)) *cobra.Command {
	var wait time.Duration
	var check bool
	cmd := &cobra.Command{
		Use:   "migrate",
		Short: "Apply database schema migrations; concurrent runs on other hosts wait for a database lock",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := load()
			if err != nil {
				return err
			}
			a, err := app.New(app.Options{Config: cfg})
			if err != nil {
				return err
			}
			defer func() { _ = a.Close() }()
			ctx, cancel := signalContext()
			defer cancel()
			if check {
				if err := sqlstore.CheckSchema(ctx, a.Store.DB(), a.Store.Driver()); err != nil {
					return err
				}
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "schema is up to date")
				return nil
			}
			res, err := a.MigrateWith(ctx, sqlstore.MigrateOptions{LockWait: wait, OnWait: func() {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "another packhouse migrate holds the migration lock, waiting up to %s\n", wait)
			}})
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if len(res.Applied) == 0 {
				_, _ = fmt.Fprintf(out, "schema is up to date at version %d\n", res.Version)
				return nil
			}
			_, _ = fmt.Fprintf(out, "applied %d migrations, schema version %d\n", len(res.Applied), res.Version)
			return nil
		},
	}
	cmd.Flags().BoolVar(&check, "check", false, "only check that the schema is as new as this binary requires; exits non-zero otherwise")
	cmd.Flags().DurationVar(&wait, "lock-wait", sqlstore.DefaultMigrationLockWait, "how long to wait for a migrate running on another host; 0 fails immediately")
	return cmd
}

func bootstrapCmd(load func() (config.Config, error)) *cobra.Command {
	var o app.BootstrapOptions
	params := map[string]*string{}
	cmd := &cobra.Command{
		Use:   "bootstrap",
		Short: "Create buckets, the first administrator and default repositories; safe to repeat",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := load()
			if err != nil {
				return err
			}
			if o.AdminPassword == "" {
				o.AdminPassword = os.Getenv("PKG_BOOTSTRAP_ADMIN_PASSWORD")
			}
			o.Params = map[string]string{}
			for k, v := range params {
				if *v != "" {
					o.Params[k] = *v
				}
			}
			a, err := app.New(app.Options{Config: cfg})
			if err != nil {
				return err
			}
			defer func() { _ = a.Close() }()
			if err := sqlstore.CheckSchema(cmd.Context(), a.Store.DB(), a.Store.Driver()); err != nil {
				return err
			}
			return a.Bootstrap(cmd.Context(), o)
		},
	}
	cmd.Flags().StringVar(&o.AdminUsername, "admin-username", "admin", "username of the first administrator")
	cmd.Flags().StringVar(&o.AdminPassword, "admin-password", "", "password of the first administrator; defaults to PKG_BOOTSTRAP_ADMIN_PASSWORD")
	cmd.Flags().BoolVar(&o.CreateBuckets, "create-buckets", false, "create missing buckets")
	cmd.Flags().BoolVar(&o.SampleRepos, "default-repositories", false, "create the default repositories of every format")
	for _, p := range app.BootstrapParams() {
		params[p.Key()] = cmd.Flags().String(p.Flag, "", p.Usage)
	}
	return cmd
}

func reindexCmd(load func() (config.Config, error)) *cobra.Command {
	var req jobs.ReindexRequest
	var formatName string
	var skipRestore bool
	cmd := &cobra.Command{
		Use:   "reindex",
		Short: "Rebuild the index of hosted repositories from the objects in their buckets, then restore metadata from the latest export",
		Long: "Scans <repository>/ in the bucket of each repository and indexes every file that has no index row yet, " +
			"then restores dist-tags, version states and publish times from the newest export in the pkg-meta bucket. " +
			"Runs in the foreground under the same lease as the reindex job, so it never runs twice at the same time.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := load()
			if err != nil {
				return err
			}
			a, err := app.New(app.Options{Config: cfg})
			if err != nil {
				return err
			}
			defer func() { _ = a.Close() }()
			ctx, cancel := signalContext()
			defer cancel()
			if err := sqlstore.CheckSchema(ctx, a.Store.DB(), a.Store.Driver()); err != nil {
				return err
			}
			req.Format, req.Restore = model.Format(formatName), !skipRestore
			lease, err := a.Jobs.ReindexNow(ctx, req)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "reindex %s in %dms\n", lease.LastResult, lease.LastDurationMS)
			for _, k := range slices.Sorted(maps.Keys(lease.LastSummary)) {
				_, _ = fmt.Fprintf(out, "  %s: %d\n", k, lease.LastSummary[k])
			}
			if lease.LastResult != model.JobResultSucceeded {
				return fmt.Errorf("reindex %s: %s", lease.LastResult, lease.LastError)
			}
			return nil
		},
	}
	cmd.Flags().StringSliceVar(&req.Repositories, "repository", nil, "hosted repository to rebuild; repeat or separate with commas")
	cmd.Flags().StringVar(&formatName, "format", "", "rebuild every hosted repository of this format")
	cmd.Flags().BoolVar(&skipRestore, "no-restore", false, "do not restore metadata from the latest export")
	return cmd
}

func restoreMetadataCmd(load func() (config.Config, error)) *cobra.Command {
	var from string
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "restore-metadata",
		Short: "Recreate repositories, namespaces, accounts, tokens, grants, webhooks, cleanup policies and settings from a metadata export",
		Long: "Reads a metadata export (the newest one in the pkg-meta bucket, a key in that bucket or a local file) and creates what is missing. " +
			"Existing objects are kept, so it is safe to repeat. Run it on a migrated database before reindex. " +
			"Local accounts get no password until an administrator resets it; webhooks and cleanup policies are restored disabled; " +
			"proxy credentials, Nexus passwords and webhook secrets are not in the export and must be entered again.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := load()
			if err != nil {
				return err
			}
			a, err := app.New(app.Options{Config: cfg})
			if err != nil {
				return err
			}
			defer func() { _ = a.Close() }()
			ctx, cancel := signalContext()
			defer cancel()
			if err := sqlstore.CheckSchema(ctx, a.Store.DB(), a.Store.Driver()); err != nil {
				return err
			}
			r, source, err := a.Jobs.OpenExportFrom(ctx, from)
			if err != nil {
				return err
			}
			defer func() { _ = r.Close() }()
			report, err := a.Jobs.RestoreMetadata(ctx, r.Header, dryRun)
			out := cmd.OutOrStdout()
			verb := "restored"
			if dryRun {
				verb = "would restore (dry run)"
			}
			_, _ = fmt.Fprintf(out, "%s from %s, exported at %s by packhouse %s\n", verb, source, r.Header.ExportedAt.Format(time.RFC3339), r.Header.Version)
			for _, k := range slices.Sorted(maps.Keys(report.Counts)) {
				c := report.Counts[k]
				_, _ = fmt.Fprintf(out, "  %s: %d created, %d already present\n", k, c.Created, c.Skipped)
			}
			for _, w := range report.Warnings {
				_, _ = fmt.Fprintf(out, "  warning: %s\n", w)
			}
			return err
		},
	}
	cmd.Flags().StringVar(&from, "from", jobs.LatestExportName, "metadata export to read: latest, a key in the pkg-meta bucket, or a local .json.gz file")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "only report what would be created")
	return cmd
}

func configCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "config-reference",
		Short: "Print every configuration key with its environment variable, default and description",
		Run: func(cmd *cobra.Command, _ []string) {
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintln(out, "| Key | Environment variable | Default | Description |")
			_, _ = fmt.Fprintln(out, "| --- | --- | --- | --- |")
			for _, f := range config.Fields {
				def := fmt.Sprint(f.Default)
				if f.Secret {
					def = "(secret)"
				}
				_, _ = fmt.Fprintf(out, "| `%s` | `%s` | `%s` | %s |\n", f.Key, f.EnvName(), def, f.Description)
			}
		},
	}
}
