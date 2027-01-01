package testkit

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	mysqldriver "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"

	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/store/s3store"
	"example.com/packhouse/internal/store/sqlstore"
)

const (
	EnvDB          = "PKG_TEST_DB"
	EnvPostgres    = "PKG_TEST_POSTGRES_DSN"
	EnvMySQL       = "PKG_TEST_MYSQL_DSN"
	EnvS3Endpoint  = "PKG_TEST_S3_ENDPOINT"
	EnvS3AccessKey = "PKG_TEST_S3_ACCESS_KEY"
	EnvS3SecretKey = "PKG_TEST_S3_SECRET_KEY" //nolint:gosec
	EnvFaults      = "PKG_TEST_FAULTS"
	EnvPlans       = "PKG_TEST_PLANS"
)

var Epoch = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

func RandomName(prefix string) string {
	b := make([]byte, 5)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

func requireEnv(t testing.TB, name string) string {
	t.Helper()
	v := os.Getenv(name)
	if v == "" {
		t.Skipf("%s is not set; run integration tests through make test-integration", name)
	}
	return v
}

func RequireOptIn(t testing.TB, env, target string) {
	t.Helper()
	if os.Getenv(env) == "" {
		t.Skipf("%s is not set; these tests run in the daily build through make %s", env, target)
	}
}

func Logger(t testing.TB) *slog.Logger {
	t.Helper()
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func Driver() sqlstore.Driver {
	if os.Getenv(EnvDB) == string(sqlstore.MySQL) {
		return sqlstore.MySQL
	}
	return sqlstore.Postgres
}

type databaseKind struct {
	env        string
	sqlDriver  string
	create     string
	drop       string
	withDBName func(admin, name string) (string, error)
}

var databaseKinds = map[sqlstore.Driver]databaseKind{
	sqlstore.Postgres: {
		env: EnvPostgres, sqlDriver: "pgx",
		create: "CREATE DATABASE %s TEMPLATE template0 ENCODING 'UTF8' LOCALE_PROVIDER icu ICU_LOCALE 'en-US-u-ka-shifted' LOCALE 'C'",
		drop:   "DROP DATABASE IF EXISTS %s WITH (FORCE)",
		withDBName: func(admin, name string) (string, error) {
			u, err := url.Parse(admin)
			if err != nil {
				return "", err
			}
			u.Path = "/" + name
			return u.String(), nil
		},
	},
	sqlstore.MySQL: {
		env: EnvMySQL, sqlDriver: "mysql",
		create: "CREATE DATABASE %s CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin", drop: "DROP DATABASE IF EXISTS %s",
		withDBName: func(admin, name string) (string, error) {
			cfg, err := mysqldriver.ParseDSN(admin)
			if err != nil {
				return "", err
			}
			cfg.DBName = name
			return cfg.FormatDSN(), nil
		},
	},
}

func Database(t testing.TB) string {
	t.Helper()
	kind := databaseKinds[Driver()]
	admin := requireEnv(t, kind.env)
	name := RandomName("pkgtest_")
	conn, err := sql.Open(kind.sqlDriver, admin)
	if err != nil {
		t.Fatalf("open admin connection: %v", err)
	}
	ctx := context.Background()
	if _, err := conn.ExecContext(ctx, fmt.Sprintf(kind.create, name)); err != nil {
		_ = conn.Close()
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() {
		_, _ = conn.ExecContext(context.Background(), fmt.Sprintf(kind.drop, name))
		_ = conn.Close()
	})
	dsn, err := kind.withDBName(admin, name)
	if err != nil {
		t.Fatalf("build dsn: %v", err)
	}
	return dsn
}

func Store(t testing.TB, clk clock.Clock) (*sqlstore.Store, string) {
	t.Helper()
	dsn := Database(t)
	st, err := sqlstore.Open(sqlstore.Options{Driver: Driver(), DSN: dsn, MaxOpenConns: 8, QueryTimeout: 10 * time.Second, Clock: clk})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := sqlstore.Migrate(context.Background(), st.DB(), st.Driver()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return st, dsn
}

type S3Env struct {
	Endpoint  string
	AccessKey string
	SecretKey string
	Prefix    string
}

func S3(t testing.TB) S3Env {
	t.Helper()
	env := S3Env{
		Endpoint:  requireEnv(t, EnvS3Endpoint),
		AccessKey: os.Getenv(EnvS3AccessKey),
		SecretKey: os.Getenv(EnvS3SecretKey),
		Prefix:    RandomName("pkgt") + "-",
	}
	t.Cleanup(func() { env.cleanup(t) })
	return env
}

func (e S3Env) Blobs() *s3store.Store {
	return s3store.New(s3store.Options{Endpoint: e.Endpoint, Region: "us-east-1", AccessKey: e.AccessKey, SecretKey: e.SecretKey})
}

func (e S3Env) Bucket(t testing.TB, suffix string) string {
	t.Helper()
	name := e.Prefix + suffix
	if err := e.Blobs().CreateBucket(context.Background(), name); err != nil {
		t.Fatalf("create bucket %s: %v", name, err)
	}
	return name
}

func (e S3Env) client() *s3.Client {
	return s3.New(s3.Options{
		Region:       "us-east-1",
		BaseEndpoint: aws.String(e.Endpoint),
		UsePathStyle: true,
		Credentials:  credentials.NewStaticCredentialsProvider(e.AccessKey, e.SecretKey, ""),
	})
}

func (e S3Env) cleanup(t testing.TB) {
	ctx := context.Background()
	c := e.client()
	out, err := c.ListBuckets(ctx, &s3.ListBucketsInput{})
	if err != nil {
		t.Logf("list buckets: %v", err)
		return
	}
	for _, b := range out.Buckets {
		name := aws.ToString(b.Name)
		if !strings.HasPrefix(name, e.Prefix) {
			continue
		}
		p := s3.NewListObjectsV2Paginator(c, &s3.ListObjectsV2Input{Bucket: aws.String(name)})
		for p.HasMorePages() {
			page, err := p.NextPage(ctx)
			if err != nil {
				break
			}
			var ids []s3types.ObjectIdentifier
			for _, o := range page.Contents {
				ids = append(ids, s3types.ObjectIdentifier{Key: o.Key})
			}
			if len(ids) > 0 {
				_, _ = c.DeleteObjects(ctx, &s3.DeleteObjectsInput{Bucket: aws.String(name), Delete: &s3types.Delete{Objects: ids, Quiet: aws.Bool(true)}})
			}
		}
		if _, err := c.DeleteBucket(ctx, &s3.DeleteBucketInput{Bucket: aws.String(name)}); err != nil {
			t.Logf("delete bucket %s: %v", name, err)
		}
	}
}

func Must[T any](t testing.TB, v T, err error) T {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	return v
}

func NoErr(t testing.TB, err error, what string, args ...any) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", fmt.Sprintf(what, args...), err)
	}
}
