package app

import (
	"log/slog"
	"slices"

	"github.com/spf13/cobra"

	"example.com/packhouse/internal/adapter/gomod"
	"example.com/packhouse/internal/adapter/gomod/publishcli"
	"example.com/packhouse/internal/adapter/maven"
	"example.com/packhouse/internal/adapter/npm"
	"example.com/packhouse/internal/auth"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/format"
	"example.com/packhouse/internal/obs"
)

type formatDeps struct {
	engine  *engine.Engine
	repos   *engine.RepoCache
	authz   *auth.Authorizer
	logger  *slog.Logger
	metrics *obs.Metrics
	sumdb   gomod.SumDBPolicy
	baseURL string
}

func formatModules(d formatDeps) []format.Module {
	if d.sumdb == nil && d.engine != nil {
		d.sumdb = gomod.NamespaceSumDB(d.engine.Namespaces())
	}
	return []format.Module{
		maven.New(d.engine, d.repos, d.authz, d.logger),
		gomod.New(gomod.Options{Engine: d.engine, Repos: d.repos, Authz: d.authz, Logger: d.logger, Metrics: d.metrics, SumDBPolicy: d.sumdb}),
		npm.New(npm.Options{Engine: d.engine, Repos: d.repos, Authz: d.authz, Logger: d.logger, Metrics: d.metrics, BaseURL: d.baseURL}),
	}
}

func FormatCommands() []*cobra.Command {
	return []*cobra.Command{publishcli.Command()}
}

func BootstrapParams() []format.Param {
	return slices.Concat(maven.BootstrapParams, gomod.BootstrapParams, npm.BootstrapParams)
}
