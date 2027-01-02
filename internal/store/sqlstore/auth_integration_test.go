//go:build integration

package sqlstore_test

import (
	"strings"
	"testing"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/store/sqlstore"
	"example.com/packhouse/internal/testkit"
)

func newUser(t *testing.T, st *sqlstore.Store, name string, at time.Time) model.User {
	t.Helper()
	u, err := st.CreateUser(t.Context(), model.User{
		Username: name, Source: model.SourceLocal, DisplayName: strings.ToUpper(name), Email: name + "@example.com",
		PasswordHash: "hash-" + name, MustChangePassword: true, Status: model.StatusActive, CreatedAt: at, UpdatedAt: at,
	})
	testkit.NoErr(t, err, "create user %s", name)
	return u
}

func TestUserLifecycle(t *testing.T) {
	t.Parallel()
	st, clk := newStore(t)
	ctx := t.Context()

	alice := newUser(t, st, "alice", clk.Now())
	if alice.ID == 0 || alice.Groups != nil || alice.DisplayName != "ALICE" || !alice.MustChangePassword || alice.Status != model.StatusActive {
		t.Fatalf("alice: %+v", alice)
	}
	_, err := st.CreateUser(ctx, model.User{Username: "alice", Source: model.SourceLocal, CreatedAt: clk.Now(), UpdatedAt: clk.Now()})
	wantCode(t, err, apperr.Conflict)

	testkit.NoErr(t, st.SetUserGroups(ctx, alice.ID, []string{"devs", "admins"}), "set groups")
	got, err := st.GetUser(ctx, alice.ID)
	testkit.NoErr(t, err, "get user")
	if strings.Join(got.Groups, ",") != "admins,devs" || got.Email != "alice@example.com" {
		t.Fatalf("got: %+v", got)
	}
	byName, err := st.GetUserByName(ctx, "alice")
	testkit.NoErr(t, err, "get by name")
	if byName.ID != alice.ID || len(byName.Groups) != 2 {
		t.Fatalf("by name: %+v", byName)
	}
	_, err = st.GetUser(ctx, 999999)
	wantCode(t, err, apperr.NotFound)
	_, err = st.GetUserByName(ctx, "nobody")
	wantCode(t, err, apperr.NotFound)

	clk.Advance(time.Hour)
	locked := clk.Now().Add(time.Minute)
	login := clk.Now()
	got.DisplayName = "Alice A."
	got.Email = "a@example.com"
	got.PasswordHash = "new-hash"
	got.MustChangePassword = false
	got.Status = model.StatusDisabled
	got.FailedLogins = 3
	got.LockedUntil = &locked
	got.LastLoginAt = &login
	got.UpdatedAt = clk.Now()
	testkit.NoErr(t, st.UpdateUser(ctx, got), "update")
	after, err := st.GetUser(ctx, alice.ID)
	testkit.NoErr(t, err, "get updated")
	if after.DisplayName != "Alice A." || after.PasswordHash != "new-hash" || after.MustChangePassword || after.Status != model.StatusDisabled || after.FailedLogins != 3 {
		t.Fatalf("after: %+v", after)
	}
	if after.LockedUntil == nil || !after.LockedUntil.Equal(locked) || after.LastLoginAt == nil || !after.LastLoginAt.Equal(login) || !after.UpdatedAt.Equal(clk.Now()) {
		t.Fatalf("after times: %+v", after)
	}
	wantCode(t, st.UpdateUser(ctx, model.User{ID: 999999, UpdatedAt: clk.Now()}), apperr.NotFound)

	testkit.NoErr(t, st.SetUserGroups(ctx, alice.ID, nil), "clear groups")
	got, _ = st.GetUser(ctx, alice.ID)
	if got.Groups != nil {
		t.Fatalf("cleared groups: %v", got.Groups)
	}
}

func TestSetUserGroupsRejectsUnknownUserAndDuplicates(t *testing.T) {
	t.Parallel()
	st, clk := newStore(t)
	ctx := t.Context()
	u := newUser(t, st, "bob", clk.Now())
	testkit.NoErr(t, st.SetUserGroups(ctx, u.ID, []string{"keep"}), "set")

	wantCode(t, st.SetUserGroups(ctx, 999999, []string{"g"}), apperr.Conflict)
	wantCode(t, st.SetUserGroups(ctx, u.ID, []string{"x", "x"}), apperr.Conflict)
	got, err := st.GetUser(ctx, u.ID)
	testkit.NoErr(t, err, "get")
	if strings.Join(got.Groups, ",") != "keep" {
		t.Fatalf("groups after failed replace: %v", got.Groups)
	}
}

func TestListUsersAndGroups(t *testing.T) {
	t.Parallel()
	st, clk := newStore(t)
	ctx := t.Context()
	ids := map[string]int64{}
	for _, n := range []string{"carol", "alice", "bob", "dave_x", "daveyx"} {
		ids[n] = newUser(t, st, n, clk.Now()).ID
	}
	testkit.NoErr(t, st.SetUserGroups(ctx, ids["alice"], []string{"devs"}), "alice groups")
	testkit.NoErr(t, st.SetUserGroups(ctx, ids["bob"], []string{"ops", "devs"}), "bob groups")
	execSQL(t, st, `INSERT INTO local_group (name, created_at, updated_at) VALUES ('auditors', $1, $1), ('devs', $1, $1)`, clk.Now())

	var seen []string
	cursor := ""
	pages := 0
	for {
		page, err := st.ListUsers(ctx, "", cursor, 2)
		testkit.NoErr(t, err, "list")
		pages++
		for _, u := range page.Items {
			seen = append(seen, u.Username+"="+strings.Join(u.Groups, "+"))
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	if strings.Join(seen, ",") != "alice=devs,bob=devs+ops,carol=,dave_x=,daveyx=" || pages != 3 {
		t.Fatalf("users %v over %d pages", seen, pages)
	}

	cases := []struct {
		query string
		want  string
	}{
		{"AL", "alice"},
		{"e_", "dave_x"},
		{"o", "bob,carol"},
		{"zzz", ""},
	}
	for _, c := range cases {
		page, err := st.ListUsers(ctx, c.query, "", 0)
		testkit.NoErr(t, err, "query %s", c.query)
		var names []string
		for _, u := range page.Items {
			names = append(names, u.Username)
		}
		if strings.Join(names, ",") != c.want || page.NextCursor != "" {
			t.Errorf("query %q: got %v", c.query, names)
		}
	}
	_, err := st.ListUsers(ctx, "", "%%%", 10)
	wantCode(t, err, apperr.Invalid)

	groups, err := st.ListGroupNames(ctx)
	testkit.NoErr(t, err, "groups")
	if strings.Join(groups, ",") != "auditors,devs,ops" {
		t.Fatalf("groups: %v", groups)
	}
}

func TestSessions(t *testing.T) {
	t.Parallel()
	st, clk := newStore(t)
	ctx := t.Context()
	u := newUser(t, st, "alice", clk.Now())
	now := clk.Now()

	s1 := model.Session{IDHash: []byte("hash-1"), UserID: u.ID, RemoteAddr: "10.0.0.1", UserAgent: "curl", LastSeenAt: now, ExpiresAt: now.Add(time.Hour), CreatedAt: now}
	testkit.NoErr(t, st.CreateSession(ctx, s1), "create")
	testkit.NoErr(t, st.CreateSession(ctx, model.Session{IDHash: []byte("hash-2"), UserID: u.ID, LastSeenAt: now, ExpiresAt: now, CreatedAt: now}), "create second")
	wantCode(t, st.CreateSession(ctx, s1), apperr.Conflict)
	wantCode(t, st.CreateSession(ctx, model.Session{IDHash: []byte("orphan"), UserID: 999999, LastSeenAt: now, ExpiresAt: now, CreatedAt: now}), apperr.Conflict)

	got, err := st.GetSession(ctx, []byte("hash-1"))
	testkit.NoErr(t, err, "get")
	if got.UserID != u.ID || got.RemoteAddr != "10.0.0.1" || got.UserAgent != "curl" || !got.ExpiresAt.Equal(now.Add(time.Hour)) || !got.CreatedAt.Equal(now) {
		t.Fatalf("session: %+v", got)
	}

	clk.Advance(time.Minute)
	testkit.NoErr(t, st.TouchSession(ctx, []byte("hash-1"), clk.Now(), clk.Now().Add(2*time.Hour)), "touch")
	got, _ = st.GetSession(ctx, []byte("hash-1"))
	if !got.LastSeenAt.Equal(clk.Now()) || !got.ExpiresAt.Equal(clk.Now().Add(2*time.Hour)) {
		t.Fatalf("touched: %+v", got)
	}

	testkit.NoErr(t, st.DeleteSession(ctx, []byte("hash-1")), "delete")
	_, err = st.GetSession(ctx, []byte("hash-1"))
	wantCode(t, err, apperr.NotFound)
	testkit.NoErr(t, st.DeleteSession(ctx, []byte("hash-1")), "delete missing")

	testkit.NoErr(t, st.DeleteUserSessions(ctx, u.ID, nil), "delete user sessions")
	_, err = st.GetSession(ctx, []byte("hash-2"))
	wantCode(t, err, apperr.NotFound)
}

func TestTokens(t *testing.T) {
	t.Parallel()
	st, clk := newStore(t)
	ctx := t.Context()
	alice := newUser(t, st, "alice", clk.Now())
	bob := newUser(t, st, "bob", clk.Now())

	mk := func(name string, owner *int64, group string, scopes []model.Action, repos []string) model.Token {
		t.Helper()
		tok, err := st.CreateToken(ctx, model.Token{
			Name: name, Hash: []byte("h-" + name), DisplayPrefix: "ph_" + name[:1], OwnerUserID: owner, OwnerGroup: group,
			Scopes: scopes, Repositories: repos, ExpiresAt: clk.Now().Add(24 * time.Hour), CreatedBy: "alice", CreatedAt: clk.Now(),
		})
		testkit.NoErr(t, err, "create token %s", name)
		clk.Advance(time.Second)
		return tok
	}
	ci := mk("ci", &alice.ID, "", []model.Action{model.ActionRead, model.ActionWrite}, []string{"releases"})
	if ci.ID == 0 || len(ci.Scopes) != 2 || ci.Scopes[1] != model.ActionWrite || len(ci.Repositories) != 1 || ci.OwnerUserID == nil || *ci.OwnerUserID != alice.ID {
		t.Fatalf("ci token: %+v", ci)
	}
	team := mk("team", nil, "devs", nil, nil)
	if team.Scopes != nil || len(team.Repositories) != 0 || team.OwnerUserID != nil {
		t.Fatalf("team token: %+v", team)
	}
	mk("bobs", &bob.ID, "", []model.Action{model.ActionRead}, nil)
	revoked := mk("old", &alice.ID, "", []model.Action{model.ActionRead}, nil)

	_, err := st.CreateToken(ctx, model.Token{Name: "dup", Hash: []byte("h-ci"), DisplayPrefix: "x", Scopes: []model.Action{model.ActionRead}, ExpiresAt: clk.Now(), CreatedBy: "x", CreatedAt: clk.Now()})
	wantCode(t, err, apperr.Conflict)

	byHash, err := st.FindTokenByHash(ctx, []byte("h-ci"))
	testkit.NoErr(t, err, "find by hash")
	if byHash.ID != ci.ID || byHash.Name != "ci" || byHash.CreatedBy != "alice" {
		t.Fatalf("by hash: %+v", byHash)
	}
	_, err = st.FindTokenByHash(ctx, []byte("nope"))
	wantCode(t, err, apperr.NotFound)
	byID, err := st.GetToken(ctx, team.ID)
	testkit.NoErr(t, err, "get token")
	if byID.OwnerGroup != "devs" {
		t.Fatalf("by id: %+v", byID)
	}
	_, err = st.GetToken(ctx, 999999)
	wantCode(t, err, apperr.NotFound)

	clk.Advance(time.Minute)
	testkit.NoErr(t, st.RevokeToken(ctx, revoked.ID, clk.Now()), "revoke")
	wantCode(t, st.RevokeToken(ctx, revoked.ID, clk.Now()), apperr.NotFound)
	gone, err := st.GetToken(ctx, revoked.ID)
	testkit.NoErr(t, err, "get revoked")
	if gone.RevokedAt == nil || !gone.RevokedAt.Equal(clk.Now()) {
		t.Fatalf("revoked: %+v", gone)
	}

	testkit.NoErr(t, st.TouchToken(ctx, ci.ID, clk.Now()), "touch")
	touched, _ := st.GetToken(ctx, ci.ID)
	if touched.LastUsedAt == nil || !touched.LastUsedAt.Equal(clk.Now()) {
		t.Fatalf("touched: %+v", touched)
	}

	names := func(ts []model.Token) string {
		out := []string{}
		for _, tk := range ts {
			out = append(out, tk.Name)
		}
		return strings.Join(out, ",")
	}
	own, err := st.ListTokens(ctx, alice.ID, nil)
	testkit.NoErr(t, err, "list own")
	if names(own) != "ci" {
		t.Fatalf("own: %s", names(own))
	}
	withGroups, err := st.ListTokens(ctx, alice.ID, []string{"devs"})
	testkit.NoErr(t, err, "list with groups")
	if names(withGroups) != "team,ci" {
		t.Fatalf("with groups: %s", names(withGroups))
	}
}

func TestGrantsAndAudit(t *testing.T) {
	t.Parallel()
	st, clk := newStore(t)
	ctx := t.Context()

	g1, err := st.CreateGrant(ctx, model.Grant{SubjectType: model.SubjectGroup, Subject: "devs", Repository: "releases", Action: model.ActionWrite, CreatedAt: clk.Now()})
	testkit.NoErr(t, err, "grant 1")
	g2, err := st.CreateGrant(ctx, model.Grant{SubjectType: model.SubjectUser, Subject: "bob", RepositoryFormat: "maven", PathPrefix: "org/", Action: model.ActionRead, CreatedAt: clk.Now()})
	testkit.NoErr(t, err, "grant 2")
	if g1.ID == 0 || g2.ID <= g1.ID {
		t.Fatalf("grant ids: %d %d", g1.ID, g2.ID)
	}
	grants, err := st.ListGrants(ctx)
	testkit.NoErr(t, err, "list grants")
	if len(grants) != 2 || grants[0].Subject != "devs" || grants[1].PathPrefix != "org/" || grants[1].Action != model.ActionRead || grants[1].RepositoryFormat != "maven" || !grants[0].CreatedAt.Equal(clk.Now()) {
		t.Fatalf("grants: %+v", grants)
	}
	testkit.NoErr(t, st.DeleteGrant(ctx, g1.ID), "delete grant")
	wantCode(t, st.DeleteGrant(ctx, g1.ID), apperr.NotFound)
	_, err = st.CreateGrant(ctx, model.Grant{SubjectType: "user", Subject: strings.Repeat("s", 200), Action: model.ActionRead, CreatedAt: clk.Now()})
	wantCode(t, err, apperr.Internal)

	for i := range 5 {
		clk.Advance(time.Second)
		e := model.AuditEntry{OccurredAt: clk.Now(), Actor: "alice", RemoteAddr: "10.0.0.1", Action: "upload", Repository: "releases", Path: "p" + string(rune('0'+i)), Result: "ok"}
		if i%2 == 0 {
			e.Details = map[string]any{"n": i}
		}
		testkit.NoErr(t, st.InsertAudit(ctx, e), "audit %d", i)
	}
	wantCode(t, st.InsertAudit(ctx, model.AuditEntry{OccurredAt: clk.Now(), Actor: "x", Result: "ok", Details: map[string]any{"bad": make(chan int)}}), apperr.Invalid)

	var paths []string
	cursor := ""
	pages := 0
	for {
		page, err := st.ListAudit(ctx, model.AuditQuery{Cursor: cursor, Limit: 2})
		testkit.NoErr(t, err, "list audit")
		pages++
		for _, e := range page.Items {
			paths = append(paths, e.Path)
			if e.Actor != "alice" || e.Action != "upload" || e.Result != "ok" || e.Details == nil {
				t.Fatalf("audit entry: %+v", e)
			}
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	if strings.Join(paths, ",") != "p4,p3,p2,p1,p0" || pages != 3 {
		t.Fatalf("audit %v over %d pages", paths, pages)
	}
	first, err := st.ListAudit(ctx, model.AuditQuery{})
	testkit.NoErr(t, err, "list default")
	if len(first.Items) != 5 || first.Items[0].Details["n"] != float64(4) || len(first.Items[1].Details) != 0 || !first.Items[0].OccurredAt.Equal(clk.Now()) {
		t.Fatalf("default audit page: %+v", first.Items)
	}

	_, err = st.ListAudit(ctx, model.AuditQuery{Cursor: "%%%", Limit: 10})
	wantCode(t, err, apperr.Invalid)
	_, err = st.ListAudit(ctx, model.AuditQuery{Cursor: "bm90LWEtbnVtYmVy", Limit: 10})
	wantCode(t, err, apperr.Invalid)
	_, err = st.ListAudit(ctx, model.AuditQuery{Cursor: "MTox", Limit: 10})
	if err != nil {
		t.Fatalf("well-formed cursor: %v", err)
	}

	same := clk.Now()
	for i, e := range []model.AuditEntry{
		{Actor: "bob", Action: "login", Result: "failure"},
		{Actor: "bob", Action: "upload", Repository: "snapshots", Result: "success"},
		{Actor: "carol", Action: "upload", Repository: "snapshots", Result: "failure"},
		{Actor: "carol", Action: "upload", Repository: "snapshots", Result: "failure"},
	} {
		e.OccurredAt = same
		e.Path = "q" + string(rune('0'+i))
		testkit.NoErr(t, st.InsertAudit(ctx, e), "filtered audit %d", i)
	}
	collect := func(q model.AuditQuery) []string {
		t.Helper()
		var out []string
		for {
			page, err := st.ListAudit(ctx, q)
			testkit.NoErr(t, err, "list audit %+v", q)
			for _, e := range page.Items {
				out = append(out, e.Path)
			}
			if page.NextCursor == "" {
				return out
			}
			q.Cursor = page.NextCursor
		}
	}
	for name, c := range map[string]struct {
		q    model.AuditQuery
		want string
	}{
		"actor":           {model.AuditQuery{Actor: "bob"}, "q1,q0"},
		"action":          {model.AuditQuery{Action: "upload", Limit: 1}, "q3,q2,q1,p4,p3,p2,p1,p0"},
		"repository":      {model.AuditQuery{Repository: "snapshots", Limit: 1}, "q3,q2,q1"},
		"result":          {model.AuditQuery{Result: "failure", Limit: 2}, "q3,q2,q0"},
		"combined":        {model.AuditQuery{Actor: "carol", Result: "failure"}, "q3,q2"},
		"since":           {model.AuditQuery{Since: same.Add(-time.Second), Limit: 3}, "q3,q2,q1,q0,p4,p3"},
		"until":           {model.AuditQuery{Until: same.Add(-time.Second)}, "p2,p1,p0"},
		"since and until": {model.AuditQuery{Since: same.Add(-3 * time.Second), Until: same}, "p3,p2,p1"},
		"nothing":         {model.AuditQuery{Actor: "nobody"}, ""},
	} {
		if got := strings.Join(collect(c.q), ","); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
}
