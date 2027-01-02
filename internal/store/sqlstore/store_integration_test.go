//go:build integration

package sqlstore_test

import (
	"context"
	"database/sql"
	"regexp"
	"slices"
	"strconv"
	"testing"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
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

var placeholder = regexp.MustCompile(`\$(\d+)`)

func rebind(st *sqlstore.Store, query string, args []any) (string, []any) {
	if st.Driver() != sqlstore.MySQL {
		return query, args
	}
	var ordered []any
	query = placeholder.ReplaceAllStringFunc(query, func(m string) string {
		n, _ := strconv.Atoi(m[1:])
		ordered = append(ordered, args[n-1])
		return "?"
	})
	return query, ordered
}

func execSQL(t *testing.T, st *sqlstore.Store, query string, args ...any) {
	t.Helper()
	q, a := rebind(st, query, args)
	if _, err := st.DB().ExecContext(t.Context(), q, a...); err != nil {
		t.Fatalf("exec %q: %v", query, err)
	}
}

func openRaw(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	st, err := sqlstore.Open(sqlstore.Options{Driver: testkit.Driver(), DSN: dsn, Clock: clock.NewFake(testkit.Epoch)})
	if err != nil {
		t.Fatalf("open raw: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st.DB()
}

func TestOpenPingAndMigrateIdempotent(t *testing.T) {
	t.Parallel()
	clk := clock.NewFake(testkit.Epoch)
	st, dsn := testkit.Store(t, clk)
	testkit.NoErr(t, st.Ping(t.Context()), "ping")
	testkit.NoErr(t, sqlstore.Migrate(t.Context(), st.DB(), st.Driver()), "second migrate")
	testkit.NoErr(t, sqlstore.CheckSchema(t.Context(), st.DB(), st.Driver()), "check schema")

	other, err := sqlstore.Open(sqlstore.Options{Driver: testkit.Driver(), DSN: dsn, Clock: clk})
	testkit.NoErr(t, err, "open with defaults")
	testkit.NoErr(t, other.Ping(t.Context()), "ping default store")
	testkit.NoErr(t, other.Close(), "close")
	if err := other.Ping(t.Context()); err == nil {
		t.Fatal("ping after close must fail")
	}
}

func queryStrings(t *testing.T, st *sqlstore.Store, query string, args ...any) []string {
	t.Helper()
	q, a := rebind(st, query, args)
	rows, err := st.DB().QueryContext(t.Context(), q, a...)
	testkit.NoErr(t, err, "query")
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var v string
		testkit.NoErr(t, rows.Scan(&v), "scan")
		out = append(out, v)
	}
	testkit.NoErr(t, rows.Err(), "rows")
	return out
}

func TestTextColumnsCompareByteWise(t *testing.T) {
	t.Parallel()
	st, _ := newStore(t)
	if st.Driver() == sqlstore.Postgres {
		columns := queryStrings(t, st, `SELECT table_name || '.' || column_name FROM information_schema.columns
			WHERE table_schema = current_schema() AND table_name <> 'goose_db_version'
			AND data_type IN ('text', 'character varying') AND collation_name IS DISTINCT FROM 'C'
			ORDER BY 1`)
		if len(columns) > 0 {
			t.Fatalf("text columns without COLLATE \"C\" sort differently from MySQL and Go: %v", columns)
		}
	}
	repo := hostedRepo(t, st, "collation")
	paths := []string{"g/a/1.0/a-1.0.pom", "g/a/1.0/a-1.0.jar", "g/a/1.0/a-1.0-sources.jar", "g/a/1.0/A-1.0.jar"}
	for _, p := range paths {
		pending(t, st, repo.ID, p, testkit.Epoch)
	}
	got := queryStrings(t, st, `SELECT path FROM asset WHERE repository_id = $1 ORDER BY path`, repo.ID)
	want := slices.Clone(paths)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("paths ordered by the database = %v, Go byte order = %v", got, want)
	}
}

func TestOpenFailsForUnreachableDatabase(t *testing.T) {
	t.Parallel()
	for driver, dsn := range map[sqlstore.Driver]string{
		sqlstore.Postgres: "postgres://nobody@127.0.0.1:1/none?sslmode=disable&connect_timeout=2",
		sqlstore.MySQL:    "nobody@tcp(127.0.0.1:1)/none?timeout=2s",
	} {
		_, err := sqlstore.Open(sqlstore.Options{Driver: driver, DSN: dsn, Clock: clock.NewFake(testkit.Epoch)})
		if err == nil {
			t.Fatalf("%s: expected open error", driver)
		}
	}
}

func TestCheckSchemaDetectsMissingMigrations(t *testing.T) {
	t.Parallel()
	db := openRaw(t, testkit.Database(t))
	d := testkit.Driver()
	if err := sqlstore.CheckSchema(t.Context(), db, d); err == nil {
		t.Fatal("expected outdated schema error")
	}
	testkit.NoErr(t, sqlstore.Migrate(t.Context(), db, d), "migrate")
	testkit.NoErr(t, sqlstore.CheckSchema(t.Context(), db, d), "check schema")
}

func TestMigrationHelpersRejectBrokenConnections(t *testing.T) {
	t.Parallel()
	d := testkit.Driver()
	if err := sqlstore.Migrate(t.Context(), nil, d); err == nil {
		t.Fatal("migrate nil db must fail")
	}
	if err := sqlstore.CheckSchema(t.Context(), nil, d); err == nil {
		t.Fatal("check schema nil db must fail")
	}
	db := openRaw(t, testkit.Database(t))
	testkit.NoErr(t, db.Close(), "close")
	if err := sqlstore.Migrate(t.Context(), db, d); err == nil {
		t.Fatal("migrate closed db must fail")
	}
	if err := sqlstore.CheckSchema(t.Context(), db, d); err == nil {
		t.Fatal("check schema closed db must fail")
	}
}

func TestQueryTimeoutMapsToUnavailable(t *testing.T) {
	t.Parallel()
	clk := clock.NewFake(testkit.Epoch)
	_, dsn := testkit.Store(t, clk)
	short, err := sqlstore.Open(sqlstore.Options{Driver: testkit.Driver(), DSN: dsn, Clock: clk, QueryTimeout: time.Nanosecond, MaxOpenConns: 1})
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
		"MarkAssetDeleted":  func(ctx context.Context) error { return st.MarkAssetDeleted(ctx, 1, 1, now, "tester") },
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
		"ListAudit":          func(ctx context.Context) error { _, err := st.ListAudit(ctx, model.AuditQuery{Limit: 10}); return err },
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			wantCode(t, call(ctx), apperr.Internal)
		})
	}
}

func TestStatementsAreMeasured(t *testing.T) {
	t.Parallel()
	clk := clock.NewFake(testkit.Epoch)
	_, dsn := testkit.Store(t, clk)
	metrics := obs.NewMetrics()
	st, err := sqlstore.Open(sqlstore.Options{Driver: testkit.Driver(), DSN: dsn, Clock: clk, Metrics: metrics})
	testkit.NoErr(t, err, "open with metrics")
	t.Cleanup(func() { _ = st.Close() })
	_, err = st.ListRepositories(t.Context())
	testkit.NoErr(t, err, "list repositories")
	if _, err := st.GetRepository(t.Context(), "missing"); err == nil {
		t.Fatal("missing repository found")
	}
	if n := testkit.MetricValue(t, metrics.Registry, "pkg_db_query_duration_seconds", map[string]string{"operation": "query", "table": "repository"}); n < 2 {
		t.Errorf("query samples on repository = %v, want at least 2", n)
	}
	if n := testkit.MetricValue(t, metrics.Registry, "pkg_db_query_errors_total", nil); n != 0 {
		t.Errorf("errors = %v, want 0", n)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := st.ListRepositories(ctx); err == nil {
		t.Fatal("query with canceled context succeeded")
	}
	if n := testkit.MetricValue(t, metrics.Registry, "pkg_db_query_errors_total", map[string]string{"operation": "query"}); n != 1 {
		t.Errorf("errors after canceled query = %v, want 1", n)
	}
}
