package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"example.com/packhouse/internal/app"
	"example.com/packhouse/internal/buildinfo"
	"example.com/packhouse/internal/config"
	"example.com/packhouse/internal/gopublish"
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
	cmd.AddCommand(serveCmd(load), migrateCmd(load), bootstrapCmd(load), configCmd(), goPublishCmd())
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
	return &cobra.Command{
		Use:   "migrate",
		Short: "Apply database schema migrations",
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
			if err := a.Migrate(cmd.Context()); err != nil {
				return err
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "migrations applied")
			return nil
		},
	}
}

func bootstrapCmd(load func() (config.Config, error)) *cobra.Command {
	var o app.BootstrapOptions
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
	cmd.Flags().BoolVar(&o.SampleRepos, "default-repositories", false, "create the default Maven and Go repositories")
	cmd.Flags().StringVar(&o.MavenUpstream, "maven-upstream", "", "upstream URL for maven-central")
	cmd.Flags().StringVar(&o.GoUpstream, "go-upstream", "", "upstream GOPROXY URL for go-proxy (default https://proxy.golang.org)")
	cmd.Flags().StringVar(&o.GoSumDBURL, "go-sumdb-url", "", "checksum database URL for go-proxy (default https://sum.golang.org)")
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

func goPublishCmd() *cobra.Command {
	var o gopublish.Options
	cmd := &cobra.Command{
		Use:   "go-publish",
		Short: "Package a Go module directory and publish it to a Go hosted repository",
		Long: "Builds the module zip of --dir at --version (or the Git tag pointing at HEAD) and uploads the .mod and .zip " +
			"files to --repository with the token from PKG_TOKEN.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			o.Token = os.Getenv("PKG_TOKEN")
			res, err := gopublish.Run(cmd.Context(), o)
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "published %s@%s (%d bytes)\n%s\n", res.Module, res.Version, res.ZipSize, res.ZipURL)
			return nil
		},
	}
	cmd.Flags().StringVar(&o.Repository, "repository", os.Getenv("PKG_GO_REPOSITORY"), "URL of the Go hosted repository or a group with a write member; defaults to PKG_GO_REPOSITORY")
	cmd.Flags().StringVar(&o.Dir, "dir", ".", "module root directory containing go.mod")
	cmd.Flags().StringVar(&o.Version, "version", "", "version to publish; defaults to the semver Git tag pointing at HEAD")
	return cmd
}
