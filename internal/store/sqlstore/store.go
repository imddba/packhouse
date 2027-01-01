package sqlstore

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"syscall"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/pressly/goose/v3"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
)

type Store struct {
	driver       Driver
	db           *gorm.DB
	sqlDB        *sql.DB
	clock        clock.Clock
	queryTimeout time.Duration
	legacy       LegacySettings
	fulltextOnce sync.Once
	fulltext     bool
	ngramSize    int
}

type LegacySettings interface {
	LegacySettings(f model.Format, config json.RawMessage) json.RawMessage
}

type Options struct {
	Driver         Driver
	DSN            string
	MaxOpenConns   int
	QueryTimeout   time.Duration
	Clock          clock.Clock
	LegacySettings LegacySettings
	Metrics        *obs.Metrics
	Trace          QueryTrace
}

func Open(o Options) (*Store, error) {
	dialector, err := o.Driver.dialector(o.DSN)
	if err != nil {
		return nil, err
	}
	db, err := gorm.Open(dialector, &gorm.Config{
		TranslateError:         true,
		SkipDefaultTransaction: true,
		Logger:                 logger.Discard,
		NowFunc:                func() time.Time { return o.Clock.Now() },
	})
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	if err := instrument(db, o.Clock, o.Metrics); err != nil {
		return nil, fmt.Errorf("register database metrics: %w", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("database handle: %w", err)
	}
	if o.Trace != nil {
		if err := registerTrace(db, o.Trace); err != nil {
			return nil, err
		}
	}
	if o.MaxOpenConns > 0 {
		sqlDB.SetMaxOpenConns(o.MaxOpenConns)
		sqlDB.SetMaxIdleConns(o.MaxOpenConns)
	}
	timeout := o.QueryTimeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return &Store{driver: o.Driver.orDefault(), db: db, sqlDB: sqlDB, clock: o.Clock, queryTimeout: timeout, legacy: o.LegacySettings}, nil
}

func (s *Store) Close() error {
	return s.sqlDB.Close()
}

func (s *Store) Ping(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, s.queryTimeout)
	defer cancel()
	return s.sqlDB.PingContext(ctx)
}

func (s *Store) DB() *sql.DB {
	return s.sqlDB
}

func (s *Store) Driver() Driver {
	return s.driver
}

func gooseProvider(db *sql.DB, d Driver) (*goose.Provider, error) {
	sub, err := d.migrations()
	if err != nil {
		return nil, err
	}
	return goose.NewProvider(d.goose(), db, sub)
}

func Migrate(ctx context.Context, db *sql.DB, d Driver) error {
	_, err := MigrateWith(ctx, db, d, MigrateOptions{LockWait: DefaultMigrationLockWait})
	return err
}

func CheckSchema(ctx context.Context, db *sql.DB, d Driver) error {
	p, err := gooseProvider(db, d)
	if err != nil {
		return fmt.Errorf("prepare migrations: %w", err)
	}
	current, err := p.GetDBVersion(ctx)
	if err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	sources := p.ListSources()
	if len(sources) == 0 {
		return nil
	}
	want := sources[len(sources)-1].Version
	if current < want {
		return fmt.Errorf("database schema version %d is older than required %d; run `packhouse migrate` first", current, want)
	}
	return nil
}

const transactionAttempts = 3

func (s *Store) transaction(ctx context.Context, fn func(tx *gorm.DB) error) error {
	for attempt := 1; ; attempt++ {
		err := s.db.WithContext(ctx).Transaction(fn)
		if err == nil || attempt == transactionAttempts || !retryable(err) {
			return err
		}
	}
}

const (
	pgDeadlock            = "40P01"
	pgSerializationFailed = "40001"
	mysqlDeadlock         = 1213
)

func retryable(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == pgDeadlock || pgErr.Code == pgSerializationFailed
	}
	var myErr *mysqldriver.MySQLError
	return errors.As(err, &myErr) && myErr.Number == mysqlDeadlock
}

func (s *Store) ctx(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, s.queryTimeout)
}

func (s *Store) now() time.Time {
	return s.clock.Now()
}

func nullTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func pathHash(p string) []byte {
	sum := sha256.Sum256([]byte(p))
	return sum[:]
}

func parentOf(p string) string {
	p = strings.TrimSuffix(p, "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[:i]
	}
	return ""
}

func baseOf(p string) string {
	p = strings.TrimSuffix(p, "/")
	return p[strings.LastIndex(p, "/")+1:]
}

const restrictViolation = "23001"

func translate(err error, what string) error {
	var pgErr *pgconn.PgError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, gorm.ErrRecordNotFound), errors.Is(err, sql.ErrNoRows):
		return apperr.New(apperr.NotFound, what+" not found")
	case errors.Is(err, gorm.ErrDuplicatedKey):
		return apperr.Wrap(apperr.Conflict, what+" already exists", err)
	case errors.Is(err, gorm.ErrForeignKeyViolated), errors.As(err, &pgErr) && pgErr.Code == restrictViolation:
		return apperr.Wrap(apperr.Conflict, what+" is still referenced", err)
	case errors.Is(err, context.DeadlineExceeded):
		return apperr.Wrap(apperr.Unavailable, "database timeout", err)
	case unreachable(err):
		return apperr.Wrap(apperr.Unavailable, "database unavailable", err)
	}
	return apperr.Wrap(apperr.Internal, "database error", err)
}

func unreachable(err error) bool {
	var netErr net.Error
	var connectErr *pgconn.ConnectError
	return errors.As(err, &netErr) || errors.As(err, &connectErr) ||
		errors.Is(err, driver.ErrBadConn) || errors.Is(err, mysqldriver.ErrInvalidConn) ||
		errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) ||
		errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE)
}

func encodeCursor(s string) string {
	if s == "" {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString([]byte(s))
}

func decodeCursor(c string) (string, error) {
	if c == "" {
		return "", nil
	}
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return "", apperr.New(apperr.Invalid, "invalid cursor")
	}
	return string(b), nil
}

const likeEscape = ` ESCAPE '!'`

var likeEscaper = strings.NewReplacer(`!`, `!!`, `%`, `!%`, `_`, `!_`)

func likeContains(s string) string {
	return "%" + likeEscaper.Replace(s) + "%"
}

func clampLimit(n, def, max int) int {
	if n <= 0 {
		return def
	}
	if n > max {
		return max
	}
	return n
}
