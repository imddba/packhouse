package auth

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/testkit"
)

type grantOnlyStore struct {
	Store
	grants []Grant
}

func (s *grantOnlyStore) ListGrants(context.Context) ([]Grant, error) {
	return s.grants, nil
}

type fixedNamespaces struct {
	engine.NamespaceStore
	items []engine.Namespace
	err   error
}

func (s *fixedNamespaces) ListNamespaces(context.Context, engine.NamespaceFilter) ([]engine.Namespace, error) {
	return s.items, s.err
}

func namespaceAuthorizer(ns engine.NamespaceStore, grants ...Grant) *Authorizer {
	clk := clock.NewFake(time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC))
	svc := NewService(&grantOnlyStore{grants: grants}, clk, Config{AdminGroup: "admins"}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return NewAuthorizer(svc, engine.NewNamespaces(ns, testkit.NamespaceRules{}, clk))
}

func TestNamespaceOwnershipOverridesWriteGrants(t *testing.T) {
	t.Parallel()
	ns := &fixedNamespaces{items: []engine.Namespace{
		{Format: model.FormatMaven, Prefix: "com.company", OwnerGroup: "platform", Status: engine.NamespaceApproved},
		{Format: model.FormatMaven, Prefix: "com.company.team", OwnerGroup: "team", Status: engine.NamespaceApproved},
	}}
	a := namespaceAuthorizer(ns,
		Grant{SubjectType: SubjectGroup, Subject: "devs", Repository: "releases", Action: engine.ActionWrite},
		Grant{SubjectType: SubjectGroup, Subject: "platform", Repository: "releases", Action: engine.ActionDelete},
	)
	ctx := context.Background()
	releases := engine.Repository{Name: "releases", Format: model.FormatMaven, Type: engine.TypeHosted, Config: engine.RepoConfig{Visibility: engine.VisibilityPublic}}
	group := engine.Repository{Name: "public", Format: model.FormatMaven, Type: engine.TypeGroup, Config: engine.RepoConfig{Visibility: engine.VisibilityPublic}}
	goHosted := engine.Repository{Name: "go-hosted", Format: model.FormatGo, Type: engine.TypeHosted, Config: engine.RepoConfig{Visibility: engine.VisibilityPublic}}
	dev := engine.Principal{Username: "dev", Groups: []string{"devs"}}
	owner := engine.Principal{Username: "owner", Groups: []string{"platform"}}
	teamToken := engine.Principal{Username: "group:team", Groups: []string{"team"}, ViaToken: true, TokenScopes: []engine.Action{engine.ActionWrite}}
	readToken := engine.Principal{Username: "group:platform", Groups: []string{"platform"}, ViaToken: true, TokenScopes: []engine.Action{engine.ActionRead}}
	admin := engine.Principal{Username: "root", Groups: []string{"admins"}, Admin: true}

	cases := []struct {
		name   string
		who    engine.Principal
		repo   engine.Repository
		path   string
		action engine.Action
		want   bool
	}{
		{"grant outside namespace", dev, releases, "org/x/1/x-1.jar", engine.ActionWrite, true},
		{"grant inside namespace", dev, releases, "com/company/x/1/x-1.jar", engine.ActionWrite, false},
		{"owner inside namespace", owner, releases, "com/company/x/1/x-1.jar", engine.ActionWrite, true},
		{"owner outside namespace", owner, releases, "org/x/1/x-1.jar", engine.ActionWrite, false},
		{"parent owner in nested namespace", owner, releases, "com/company/team/x/1/x-1.jar", engine.ActionWrite, false},
		{"group token owner in nested namespace", teamToken, releases, "com/company/team/x/1/x-1.jar", engine.ActionWrite, true},
		{"read-only token of owner", readToken, releases, "com/company/x/1/x-1.jar", engine.ActionWrite, false},
		{"admin inside namespace", admin, releases, "com/company/x/1/x-1.jar", engine.ActionWrite, true},
		{"owner delete still needs a grant", owner, releases, "com/company/x/1/x-1.jar", engine.ActionDelete, true},
		{"dev delete has no grant", dev, releases, "com/company/x/1/x-1.jar", engine.ActionDelete, false},
		{"other format is not covered", dev, goHosted, "com/company/x/@v/list", engine.ActionWrite, false},
		{"owner of other format", owner, goHosted, "com/company/x/@v/list", engine.ActionWrite, false},
		{"group repositories are not covered", owner, group, "com/company/x/1/x-1.jar", engine.ActionWrite, false},
		{"owner repository-level write", owner, releases, "", engine.ActionWrite, true},
		{"team token repository-level write", teamToken, releases, "", engine.ActionWrite, true},
		{"dev repository-level write", dev, releases, "", engine.ActionWrite, true},
		{"owner reads", owner, releases, "com/company/x/1/x-1.jar", engine.ActionRead, true},
	}
	for _, c := range cases {
		if got := a.Can(ctx, c.who, c.repo, c.path, c.action); got != c.want {
			t.Errorf("%s: Can = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestNamespaceLoadFailureDeniesNamespaceChecks(t *testing.T) {
	t.Parallel()
	a := namespaceAuthorizer(&fixedNamespaces{err: errors.New("db down")},
		Grant{SubjectType: SubjectGroup, Subject: "devs", Repository: "releases", Action: engine.ActionWrite})
	releases := engine.Repository{Name: "releases", Format: model.FormatMaven, Type: engine.TypeHosted}
	dev := engine.Principal{Username: "dev", Groups: []string{"devs"}}
	other := engine.Principal{Username: "other", Groups: []string{"others"}}
	if a.Can(context.Background(), dev, releases, "org/x/1/x-1.jar", engine.ActionWrite) {
		t.Fatal("writes must be denied while namespaces cannot be loaded")
	}
	if !a.Can(context.Background(), dev, releases, "", engine.ActionWrite) {
		t.Fatal("repository-level write falls back to grants")
	}
	if a.Can(context.Background(), other, releases, "", engine.ActionWrite) {
		t.Fatal("no grant and no namespace means no write")
	}
}
