//go:build integration

package sqlstore_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/store/sqlstore"
	"example.com/packhouse/internal/testkit"
)

func newStore(t *testing.T) (*sqlstore.Store, *clock.Fake) {
	t.Helper()
	clk := clock.NewFake(testkit.Epoch)
	st, _ := testkit.Store(t, clk)
	return st, clk
}

func hostedRepo(t *testing.T, st *sqlstore.Store, name string) model.Repository {
	t.Helper()
	r, err := st.CreateRepository(t.Context(), model.Repository{
		Name: name, Format: model.FormatMaven, Type: model.TypeHosted, Bucket: "bucket-" + name,
		Config: model.RepoConfig{Visibility: model.VisibilityPublic, WritePolicy: model.WriteDenyRedeploy},
	})
	testkit.NoErr(t, err, "create repository %s", name)
	return r
}

func wantCode(t *testing.T, err error, code apperr.Code) {
	t.Helper()
	if !apperr.Is(err, code) {
		t.Fatalf("want %s, got %v", code, err)
	}
}

func execSQL(t *testing.T, st *sqlstore.Store, query string, args ...any) {
	t.Helper()
	if _, err := st.DB().ExecContext(t.Context(), query, args...); err != nil {
		t.Fatalf("exec %q: %v", query, err)
	}
}

func openRaw(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open raw: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestOpenPingAndMigrateIdempotent(t *testing.T) {
	t.Parallel()
	clk := clock.NewFake(testkit.Epoch)
	st, dsn := testkit.Store(t, clk)
	testkit.NoErr(t, st.Ping(t.Context()), "ping")
	testkit.NoErr(t, sqlstore.Migrate(t.Context(), st.DB()), "second migrate")
	testkit.NoErr(t, sqlstore.CheckSchema(t.Context(), st.DB()), "check schema")

	other, err := sqlstore.Open(sqlstore.Options{DSN: dsn, Clock: clk})
	testkit.NoErr(t, err, "open with defaults")
	testkit.NoErr(t, other.Ping(t.Context()), "ping default store")
	testkit.NoErr(t, other.Close(), "close")
	if err := other.Ping(t.Context()); err == nil {
		t.Fatal("ping after close must fail")
	}
}

func TestOpenFailsForUnreachableDatabase(t *testing.T) {
	t.Parallel()
	_, err := sqlstore.Open(sqlstore.Options{
		DSN:   "postgres://nobody@127.0.0.1:1/none?sslmode=disable&connect_timeout=2",
		Clock: clock.NewFake(testkit.Epoch),
	})
	if err == nil {
		t.Fatal("expected open error")
	}
}

func TestCheckSchemaDetectsMissingMigrations(t *testing.T) {
	t.Parallel()
	db := openRaw(t, testkit.Database(t))
	if err := sqlstore.CheckSchema(t.Context(), db); err == nil {
		t.Fatal("expected outdated schema error")
	}
	testkit.NoErr(t, sqlstore.Migrate(t.Context(), db), "migrate")
	testkit.NoErr(t, sqlstore.CheckSchema(t.Context(), db), "check schema")
}

func TestMigrationHelpersRejectBrokenConnections(t *testing.T) {
	t.Parallel()
	if err := sqlstore.Migrate(t.Context(), nil); err == nil {
		t.Fatal("migrate nil db must fail")
	}
	if err := sqlstore.CheckSchema(t.Context(), nil); err == nil {
		t.Fatal("check schema nil db must fail")
	}
	db := openRaw(t, testkit.Database(t))
	testkit.NoErr(t, db.Close(), "close")
	if err := sqlstore.Migrate(t.Context(), db); err == nil {
		t.Fatal("migrate closed db must fail")
	}
	if err := sqlstore.CheckSchema(t.Context(), db); err == nil {
		t.Fatal("check schema closed db must fail")
	}
}

func TestQueryTimeoutMapsToUnavailable(t *testing.T) {
	t.Parallel()
	clk := clock.NewFake(testkit.Epoch)
	_, dsn := testkit.Store(t, clk)
	short, err := sqlstore.Open(sqlstore.Options{DSN: dsn, Clock: clk, QueryTimeout: time.Nanosecond, MaxOpenConns: 1})
	testkit.NoErr(t, err, "open")
	t.Cleanup(func() { _ = short.Close() })
	_, err = short.GetRepository(t.Context(), "x")
	wantCode(t, err, apperr.Unavailable)
}

func TestClosedStoreReturnsInternalErrors(t *testing.T) {
	t.Parallel()
	st, clk := newStore(t)
	testkit.NoErr(t, st.Close(), "close")
	ctx := t.Context()
	now := clk.Now()
	calls := map[string]func(context.Context) error{
		"GetRepository":    func(ctx context.Context) error { _, err := st.GetRepository(ctx, "r"); return err },
		"ListRepositories": func(ctx context.Context) error { _, err := st.ListRepositories(ctx); return err },
		"CreateRepository": func(ctx context.Context) error {
			_, err := st.CreateRepository(ctx, model.Repository{Name: "r"})
			return err
		},
		"UpdateRepository": func(ctx context.Context) error {
			_, err := st.UpdateRepository(ctx, model.Repository{ID: 1})
			return err
		},
		"DeleteRepository": func(ctx context.Context) error { return st.DeleteRepository(ctx, 1) },
		"FindAsset":        func(ctx context.Context) error { _, err := st.FindAsset(ctx, 1, "p"); return err },
		"GetAsset":         func(ctx context.Context) error { _, err := st.GetAsset(ctx, 1, 1); return err },
		"InsertPendingAsset": func(ctx context.Context) error {
			_, err := st.InsertPendingAsset(ctx, model.Asset{Path: "p"})
			return err
		},
		"CommitAsset": func(ctx context.Context) error {
			_, err := st.CommitAsset(ctx, model.CommitAsset{Asset: model.Asset{ID: 1}, Now: now})
			return err
		},
		"RemoveAssetRow":    func(ctx context.Context) error { return st.RemoveAssetRow(ctx, 1, 1) },
		"MarkAssetDeleted":  func(ctx context.Context) error { return st.MarkAssetDeleted(ctx, 1, 1, now) },
		"RecordDownloads":   func(ctx context.Context) error { return st.RecordDownloads(ctx, []model.DownloadCount{{AssetID: 1}}) },
		"FindPackage":       func(ctx context.Context) error { _, err := st.FindPackage(ctx, 1, "p"); return err },
		"GetPackage":        func(ctx context.Context) error { _, err := st.GetPackage(ctx, 1); return err },
		"ListVersions":      func(ctx context.Context) error { _, err := st.ListVersions(ctx, 1); return err },
		"ListVersionAssets": func(ctx context.Context) error { _, err := st.ListVersionAssets(ctx, 1); return err },
		"ListAssetsUnder":   func(ctx context.Context) error { _, err := st.ListAssetsUnder(ctx, 1, "", 10); return err },
		"ListDirectory":     func(ctx context.Context) error { _, err := st.ListDirectory(ctx, 1, "", "", 10); return err },
		"SearchPackages":    func(ctx context.Context) error { _, err := st.SearchPackages(ctx, model.SearchQuery{}); return err },
		"FindProxyEntry":    func(ctx context.Context) error { _, err := st.FindProxyEntry(ctx, 1, "p"); return err },
		"SaveProxyEntry": func(ctx context.Context) error {
			_, err := st.SaveProxyEntry(ctx, model.ProxyEntry{Path: "p"})
			return err
		},
		"AcquireFetchLease": func(ctx context.Context) error {
			_, err := st.AcquireFetchLease(ctx, 1, "p", "o", now, now)
			return err
		},
		"ReleaseFetchLease":  func(ctx context.Context) error { return st.ReleaseFetchLease(ctx, 1, "p", "o") },
		"ListProxyEntries":   func(ctx context.Context) error { _, err := st.ListProxyEntries(ctx, 1, "", "", 10); return err },
		"CreateUser":         func(ctx context.Context) error { _, err := st.CreateUser(ctx, model.User{Username: "u"}); return err },
		"GetUser":            func(ctx context.Context) error { _, err := st.GetUser(ctx, 1); return err },
		"ListUsers":          func(ctx context.Context) error { _, err := st.ListUsers(ctx, "", "", 10); return err },
		"UpdateUser":         func(ctx context.Context) error { return st.UpdateUser(ctx, model.User{ID: 1}) },
		"SetUserGroups":      func(ctx context.Context) error { return st.SetUserGroups(ctx, 1, []string{"g"}) },
		"ListGroupNames":     func(ctx context.Context) error { _, err := st.ListGroupNames(ctx); return err },
		"CreateSession":      func(ctx context.Context) error { return st.CreateSession(ctx, model.Session{IDHash: []byte("s")}) },
		"GetSession":         func(ctx context.Context) error { _, err := st.GetSession(ctx, []byte("s")); return err },
		"TouchSession":       func(ctx context.Context) error { return st.TouchSession(ctx, []byte("s"), now, now) },
		"DeleteSession":      func(ctx context.Context) error { return st.DeleteSession(ctx, []byte("s")) },
		"DeleteUserSessions": func(ctx context.Context) error { return st.DeleteUserSessions(ctx, 1, nil) },
		"CreateToken":        func(ctx context.Context) error { _, err := st.CreateToken(ctx, model.Token{Name: "t"}); return err },
		"FindTokenByHash":    func(ctx context.Context) error { _, err := st.FindTokenByHash(ctx, []byte("h")); return err },
		"GetToken":           func(ctx context.Context) error { _, err := st.GetToken(ctx, 1); return err },
		"ListTokens":         func(ctx context.Context) error { _, err := st.ListTokens(ctx, 1, nil); return err },
		"RevokeToken":        func(ctx context.Context) error { return st.RevokeToken(ctx, 1, now) },
		"TouchToken":         func(ctx context.Context) error { return st.TouchToken(ctx, 1, now) },
		"ListGrants":         func(ctx context.Context) error { _, err := st.ListGrants(ctx); return err },
		"CreateGrant":        func(ctx context.Context) error { _, err := st.CreateGrant(ctx, model.Grant{Subject: "s"}); return err },
		"DeleteGrant":        func(ctx context.Context) error { return st.DeleteGrant(ctx, 1) },
		"InsertAudit":        func(ctx context.Context) error { return st.InsertAudit(ctx, model.AuditEntry{Actor: "a"}) },
		"ListAudit":          func(ctx context.Context) error { _, err := st.ListAudit(ctx, "", 10); return err },
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			wantCode(t, call(ctx), apperr.Internal)
		})
	}
}
