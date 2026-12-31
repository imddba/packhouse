//go:build integration

package sqlstore_test

import (
	"testing"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/testkit"
)

func TestRepositoryLifecycle(t *testing.T) {
	t.Parallel()
	st, clk := newStore(t)
	ctx := t.Context()

	releases := hostedRepo(t, st, "releases")
	if releases.ID == 0 || releases.Format != model.FormatMaven || releases.Type != model.TypeHosted || releases.Bucket != "bucket-releases" {
		t.Fatalf("created: %+v", releases)
	}
	if !releases.CreatedAt.Equal(testkit.Epoch) || releases.Config.WritePolicy != model.WriteDenyRedeploy || releases.Members != nil {
		t.Fatalf("created fields: %+v", releases)
	}
	proxy, err := st.CreateRepository(ctx, model.Repository{
		Name: "central", Format: model.FormatMaven, Type: model.TypeProxy, Bucket: "b",
		Config: model.RepoConfig{Proxy: &model.ProxyConfig{UpstreamURL: "https://repo.example", Mode: model.ProxyOnline}},
	})
	testkit.NoErr(t, err, "create proxy")
	if proxy.Config.Proxy == nil || proxy.Config.Proxy.UpstreamURL != "https://repo.example" {
		t.Fatalf("proxy config: %+v", proxy.Config)
	}

	group, err := st.CreateRepository(ctx, model.Repository{
		Name: "public", Format: model.FormatMaven, Type: model.TypeGroup, Bucket: "b",
		Members: []model.Member{{RepositoryID: proxy.ID, Priority: 2}, {RepositoryID: releases.ID, Priority: 1}},
	})
	testkit.NoErr(t, err, "create group")
	if len(group.Members) != 2 || group.Members[0].Name != "releases" || group.Members[0].Type != model.TypeHosted || group.Members[1].Name != "central" || group.Members[1].Priority != 2 {
		t.Fatalf("group members: %+v", group.Members)
	}

	_, err = st.CreateRepository(ctx, model.Repository{Name: "releases", Format: model.FormatMaven, Type: model.TypeHosted, Bucket: "b"})
	wantCode(t, err, apperr.Conflict)

	byName, err := st.GetRepository(ctx, "public")
	testkit.NoErr(t, err, "get by name")
	if byName.ID != group.ID || len(byName.Members) != 2 {
		t.Fatalf("by name: %+v", byName)
	}
	_, err = st.GetRepository(ctx, "missing")
	wantCode(t, err, apperr.NotFound)
	_, err = st.GetRepositoryByID(ctx, 999999)
	wantCode(t, err, apperr.NotFound)

	all, err := st.ListRepositories(ctx)
	testkit.NoErr(t, err, "list")
	names := []string{}
	for _, r := range all {
		names = append(names, r.Name)
	}
	if len(all) != 3 || names[0] != "central" || names[1] != "public" || names[2] != "releases" || len(all[1].Members) != 2 {
		t.Fatalf("list: %v %+v", names, all)
	}

	clk.Advance(time.Hour)
	group.Config.Group = &model.GroupConfig{WriteMember: "releases"}
	group.Members = []model.Member{{RepositoryID: releases.ID, Priority: 5}}
	updated, err := st.UpdateRepository(ctx, group)
	testkit.NoErr(t, err, "update")
	if len(updated.Members) != 1 || updated.Members[0].Priority != 5 || updated.Config.Group == nil || updated.Config.Group.WriteMember != "releases" {
		t.Fatalf("updated: %+v", updated)
	}
	if !updated.UpdatedAt.Equal(testkit.Epoch.Add(time.Hour)) || !updated.CreatedAt.Equal(testkit.Epoch) {
		t.Fatalf("updated times: %v %v", updated.CreatedAt, updated.UpdatedAt)
	}

	releases.Config.MaxFileSize = 1024
	releases.Members = []model.Member{{RepositoryID: proxy.ID, Priority: 1}}
	hosted, err := st.UpdateRepository(ctx, releases)
	testkit.NoErr(t, err, "update hosted")
	if hosted.Config.MaxFileSize != 1024 || hosted.Members != nil {
		t.Fatalf("hosted update: %+v", hosted)
	}

	_, err = st.UpdateRepository(ctx, model.Repository{ID: 999999, Type: model.TypeHosted})
	wantCode(t, err, apperr.NotFound)

	group.Members = []model.Member{{RepositoryID: 999999, Priority: 1}}
	_, err = st.UpdateRepository(ctx, group)
	wantCode(t, err, apperr.Conflict)

	wantCode(t, st.DeleteRepository(ctx, releases.ID), apperr.Conflict)
	testkit.NoErr(t, st.DeleteRepository(ctx, group.ID), "delete group")
	testkit.NoErr(t, st.DeleteRepository(ctx, releases.ID), "delete released member")
	wantCode(t, st.DeleteRepository(ctx, releases.ID), apperr.NotFound)

	_, err = st.CreateRepository(ctx, model.Repository{
		Name: "broken-group", Format: model.FormatMaven, Type: model.TypeGroup, Bucket: "b",
		Members: []model.Member{{RepositoryID: 424242, Priority: 1}},
	})
	wantCode(t, err, apperr.Conflict)
	_, err = st.GetRepository(ctx, "broken-group")
	wantCode(t, err, apperr.NotFound)
}

func TestRepositoryWithCorruptConfig(t *testing.T) {
	t.Parallel()
	st, _ := newStore(t)
	r := hostedRepo(t, st, "corrupt")
	execSQL(t, st, `UPDATE repository SET config = '[1]' WHERE id = $1`, r.ID)

	_, err := st.GetRepository(t.Context(), "corrupt")
	wantCode(t, err, apperr.Internal)
	_, err = st.ListRepositories(t.Context())
	wantCode(t, err, apperr.Internal)
}
