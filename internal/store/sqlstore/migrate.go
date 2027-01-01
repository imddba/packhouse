package sqlstore

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/pressly/goose/v3"
)

const (
	DefaultMigrationLockWait       = 10 * time.Minute
	postgresMigrationLockID  int64 = 0x706b686f7573656d
	mysqlMigrationLockName         = "LEFT(CONCAT('packhouse_migrate_', DATABASE()), 64)"
	pgLockNotAvailable             = "55P03"
)

var ErrMigrationLocked = errors.New("another packhouse migrate holds the migration lock")

type MigrateOptions struct {
	LockWait time.Duration
	OnWait   func()
}

type MigrateResult struct {
	Applied []int64
	Version int64
}

func MigrateWith(ctx context.Context, db *sql.DB, d Driver, o MigrateOptions) (MigrateResult, error) {
	p, err := gooseProvider(db, d)
	if err != nil {
		return MigrateResult{}, fmt.Errorf("prepare migrations: %w", err)
	}
	release, err := LockMigrations(ctx, db, d, o)
	if err != nil {
		return MigrateResult{}, err
	}
	res, err := migrateLocked(ctx, p)
	return res, errors.Join(err, release())
}

func migrateLocked(ctx context.Context, p *goose.Provider) (MigrateResult, error) {
	results, err := p.Up(ctx)
	if err != nil {
		return MigrateResult{}, fmt.Errorf("apply migrations: %w", err)
	}
	var res MigrateResult
	for _, r := range results {
		res.Applied = append(res.Applied, r.Source.Version)
	}
	if res.Version, err = p.GetDBVersion(ctx); err != nil {
		return res, fmt.Errorf("read schema version: %w", err)
	}
	return res, nil
}

func LockMigrations(ctx context.Context, db *sql.DB, d Driver, o MigrateOptions) (func() error, error) {
	if db == nil {
		return nil, errors.New("lock migrations: no database handle")
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("lock migrations: %w", err)
	}
	locker := migrationLocker(d, conn)
	got, err := locker.acquire(ctx, 0)
	if err == nil && !got && o.LockWait > 0 {
		if o.OnWait != nil {
			o.OnWait()
		}
		got, err = locker.acquire(ctx, o.LockWait)
	}
	if err != nil {
		discard(conn)
		return nil, fmt.Errorf("lock migrations: %w", err)
	}
	if !got {
		discard(conn)
		return nil, fmt.Errorf("%w; gave up after %s", ErrMigrationLocked, o.LockWait)
	}
	return func() error {
		err := locker.release(context.WithoutCancel(ctx))
		discard(conn)
		if err != nil {
			return fmt.Errorf("release migration lock: %w", err)
		}
		return nil
	}, nil
}

func discard(conn *sql.Conn) {
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
	_ = conn.Close()
}

type locker interface {
	acquire(ctx context.Context, wait time.Duration) (bool, error)
	release(ctx context.Context) error
}

func migrationLocker(d Driver, conn *sql.Conn) locker {
	if d.orDefault() == MySQL {
		return mysqlLocker{conn: conn}
	}
	return postgresLocker{conn: conn}
}

type mysqlLocker struct{ conn *sql.Conn }

func (l mysqlLocker) acquire(ctx context.Context, wait time.Duration) (bool, error) {
	var got sql.NullInt64
	seconds := int64(math.Ceil(wait.Seconds()))
	if err := l.conn.QueryRowContext(ctx, "SELECT GET_LOCK("+mysqlMigrationLockName+", ?)", seconds).Scan(&got); err != nil {
		return false, err
	}
	if !got.Valid {
		return false, errors.New("GET_LOCK returned NULL; is a database selected in database.dsn?")
	}
	return got.Int64 == 1, nil
}

func (l mysqlLocker) release(ctx context.Context) error {
	_, err := l.conn.ExecContext(ctx, "DO RELEASE_LOCK("+mysqlMigrationLockName+")")
	return err
}

type postgresLocker struct{ conn *sql.Conn }

func (l postgresLocker) acquire(ctx context.Context, wait time.Duration) (bool, error) {
	if wait <= 0 {
		var got bool
		err := l.conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock($1)", postgresMigrationLockID).Scan(&got)
		return got, err
	}
	if _, err := l.conn.ExecContext(ctx, "SELECT set_config('lock_timeout', $1, false)", fmt.Sprintf("%dms", wait.Milliseconds())); err != nil {
		return false, err
	}
	_, err := l.conn.ExecContext(ctx, "SELECT pg_advisory_lock($1)", postgresMigrationLockID)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == pgLockNotAvailable {
		return false, nil
	}
	return err == nil, err
}

func (l postgresLocker) release(ctx context.Context) error {
	_, err := l.conn.ExecContext(ctx, "SELECT pg_advisory_unlock($1)", postgresMigrationLockID)
	return err
}
