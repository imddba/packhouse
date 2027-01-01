//go:build integration

package sqlstore_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/store/sqlstore"
	"example.com/packhouse/internal/testkit"
)

func openHost(t *testing.T, dsn string) *sqlstore.Store {
	t.Helper()
	st, err := sqlstore.Open(sqlstore.Options{Driver: testkit.Driver(), DSN: dsn, MaxOpenConns: 4, Clock: clock.NewFake(testkit.Epoch)})
	testkit.NoErr(t, err, "open")
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestConcurrentMigrationsRunOnce(t *testing.T) {
	t.Parallel()
	dsn := testkit.Database(t)
	const hosts = 3
	results := make([]sqlstore.MigrateResult, hosts)
	errs := make([]error, hosts)
	var wg sync.WaitGroup
	for i := range hosts {
		st := openHost(t, dsn)
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], errs[i] = sqlstore.MigrateWith(t.Context(), st.DB(), st.Driver(), sqlstore.MigrateOptions{LockWait: 2 * time.Minute})
		}()
	}
	wg.Wait()
	migrated := 0
	for i := range hosts {
		testkit.NoErr(t, errs[i], "migrate")
		if len(results[i].Applied) > 0 {
			migrated++
		}
		if results[i].Version != results[0].Version || results[i].Version == 0 {
			t.Errorf("host %d schema version = %d, host 0 = %d", i, results[i].Version, results[0].Version)
		}
	}
	if migrated != 1 {
		t.Fatalf("%d hosts applied migrations, want exactly one: %+v", migrated, results)
	}
	st := openHost(t, dsn)
	var rows, distinct int
	testkit.NoErr(t, st.DB().QueryRowContext(t.Context(), "SELECT COUNT(*), COUNT(DISTINCT version_id) FROM goose_db_version").Scan(&rows, &distinct), "count versions")
	if rows != distinct {
		t.Errorf("goose_db_version has %d rows for %d versions", rows, distinct)
	}
}

func TestMigrationWaitsForTheLockAndGivesUp(t *testing.T) {
	t.Parallel()
	dsn := testkit.Database(t)
	holder := openHost(t, dsn)
	release, err := sqlstore.LockMigrations(t.Context(), holder.DB(), holder.Driver(), sqlstore.MigrateOptions{})
	testkit.NoErr(t, err, "hold lock")

	impatient := openHost(t, dsn)
	var waited atomic.Bool
	_, err = sqlstore.MigrateWith(t.Context(), impatient.DB(), impatient.Driver(), sqlstore.MigrateOptions{LockWait: time.Second, OnWait: func() { waited.Store(true) }})
	if !errors.Is(err, sqlstore.ErrMigrationLocked) || !waited.Load() {
		t.Fatalf("migrate while locked = %v, waited = %v", err, waited.Load())
	}
	if _, err := sqlstore.MigrateWith(t.Context(), impatient.DB(), impatient.Driver(), sqlstore.MigrateOptions{}); !errors.Is(err, sqlstore.ErrMigrationLocked) {
		t.Fatalf("migrate without waiting = %v", err)
	}

	patient := openHost(t, dsn)
	waiting := make(chan struct{})
	done := make(chan error, 1)
	var res sqlstore.MigrateResult
	go func() {
		var err error
		res, err = sqlstore.MigrateWith(context.WithoutCancel(t.Context()), patient.DB(), patient.Driver(), sqlstore.MigrateOptions{LockWait: 2 * time.Minute, OnWait: func() { close(waiting) }})
		done <- err
	}()
	<-waiting
	if err := sqlstore.CheckSchema(t.Context(), holder.DB(), holder.Driver()); err == nil {
		t.Fatal("a waiting migrate must not apply migrations while the lock is held")
	}
	testkit.NoErr(t, release(), "release lock")
	testkit.NoErr(t, <-done, "migrate after release")
	if len(res.Applied) == 0 {
		t.Fatal("migrate after release applied nothing")
	}
	testkit.NoErr(t, sqlstore.CheckSchema(t.Context(), holder.DB(), holder.Driver()), "check schema")
}

func TestLockMigrationsRejectsMissingHandle(t *testing.T) {
	t.Parallel()
	if _, err := sqlstore.LockMigrations(t.Context(), nil, testkit.Driver(), sqlstore.MigrateOptions{}); err == nil {
		t.Fatal("nil handle accepted")
	}
	db := openRaw(t, testkit.Database(t))
	testkit.NoErr(t, db.Close(), "close")
	if _, err := sqlstore.LockMigrations(t.Context(), db, testkit.Driver(), sqlstore.MigrateOptions{}); err == nil {
		t.Fatal("closed handle accepted")
	}
}
