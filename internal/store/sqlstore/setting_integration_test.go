//go:build integration

package sqlstore_test

import (
	"encoding/json"
	"testing"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/testkit"
)

func TestSettingsUpsert(t *testing.T) {
	t.Parallel()
	st, clk := newStore(t)
	ctx := t.Context()
	_, err := st.GetSetting(ctx, "auth.login_methods")
	wantCode(t, err, apperr.NotFound)
	testkit.NoErr(t, st.PutSetting(ctx, "auth.login_methods", []byte(`{"local":true,"oidc":false}`)), "insert")
	clk.Advance(time.Minute)
	testkit.NoErr(t, st.PutSetting(ctx, "auth.login_methods", []byte(`{"local":false,"oidc":true}`)), "update")
	testkit.NoErr(t, st.PutSetting(ctx, "other", []byte(`1`)), "other key")
	raw, err := st.GetSetting(ctx, "auth.login_methods")
	testkit.NoErr(t, err, "get")
	var got map[string]bool
	if err := json.Unmarshal(raw, &got); err != nil || got["local"] || !got["oidc"] {
		t.Fatalf("setting = %s, %v", raw, err)
	}
	wantCode(t, st.PutSetting(ctx, "empty", nil), apperr.Invalid)
}

func TestCountActiveGroupMembers(t *testing.T) {
	t.Parallel()
	st, clk := newStore(t)
	ctx := t.Context()
	now := clk.Now()
	add := func(name, source, status string, groups ...string) {
		u, err := st.CreateUser(ctx, model.User{Username: name, Source: source, Status: status, CreatedAt: now, UpdatedAt: now})
		testkit.NoErr(t, err, "create %s", name)
		testkit.NoErr(t, st.SetUserGroups(ctx, u.ID, groups), "groups %s", name)
	}
	add("local-admin", model.SourceLocal, model.StatusActive, "admins", "devs")
	add("sso-admin", model.SourceOIDC, model.StatusActive, "admins")
	add("sso-admin-off", model.SourceOIDC, model.StatusDisabled, "admins")
	add("sso-dev", model.SourceOIDC, model.StatusActive, "devs")
	for _, tc := range []struct {
		sources []string
		want    int64
	}{
		{[]string{model.SourceLocal}, 1},
		{[]string{model.SourceOIDC}, 1},
		{[]string{model.SourceLocal, model.SourceOIDC}, 2},
		{nil, 0},
	} {
		n, err := st.CountActiveGroupMembers(ctx, "admins", tc.sources)
		testkit.NoErr(t, err, "count")
		if n != tc.want {
			t.Errorf("count %v = %d, want %d", tc.sources, n, tc.want)
		}
	}
}
