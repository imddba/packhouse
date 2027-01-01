package sqlstore

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"slices"
	"strings"
	"syscall"
	"testing"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"

	"example.com/packhouse/internal/apperr"
)

func TestParseDriver(t *testing.T) {
	for _, in := range []string{"postgres", "mysql"} {
		d, err := ParseDriver(in)
		if err != nil || string(d) != in {
			t.Fatalf("ParseDriver(%q) = %q, %v", in, d, err)
		}
	}
	if _, err := ParseDriver("sqlite"); err == nil {
		t.Fatal("expected unsupported driver error")
	}
}

func TestDialectorRejectsBadInput(t *testing.T) {
	if _, err := Driver("oracle").dialector("x"); err == nil {
		t.Fatal("expected unsupported driver error")
	}
	if _, err := MySQL.dialector("not a dsn"); err == nil {
		t.Fatal("expected mysql dsn parse error")
	}
}

func TestNormalizeMySQLDSNForcesSessionSettings(t *testing.T) {
	got, err := normalizeMySQLDSN("u:p@tcp(db:3306)/pkg?parseTime=false&loc=Local")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"parseTime=true", "clientFoundRows=true", "collation_connection=%27utf8mb4_0900_bin%27", "transaction_isolation=%27READ-COMMITTED%27", "time_zone=%27%2B00%3A00%27"} {
		if !strings.Contains(got, want) {
			t.Fatalf("normalized dsn %q lacks %q", got, want)
		}
	}
	if strings.Contains(got, "loc=Local") {
		t.Fatalf("normalized dsn %q keeps local time zone", got)
	}
}

func TestDialectFragments(t *testing.T) {
	if Postgres.byteOrder("name") != `name COLLATE "C"` || MySQL.byteOrder("name") != "name" || Driver("").byteOrder("n") != `n COLLATE "C"` {
		t.Fatal("unexpected byte order fragments")
	}
	if Postgres.pick("a", "b") != "a" || MySQL.pick("a", "b") != "b" {
		t.Fatal("unexpected pick")
	}
	for _, d := range []Driver{Postgres, MySQL} {
		sub, err := d.migrations()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := sub.Open("00001_init.sql"); err != nil {
			t.Fatalf("%s migrations: %v", d, err)
		}
	}
}

func TestRetryableRecognisesDeadlocks(t *testing.T) {
	cases := []struct {
		err  error
		want bool
	}{
		{&pgconn.PgError{Code: "40P01"}, true},
		{&pgconn.PgError{Code: "40001"}, true},
		{&pgconn.PgError{Code: "23505"}, false},
		{&mysqldriver.MySQLError{Number: 1213}, true},
		{&mysqldriver.MySQLError{Number: 1062}, false},
		{apperr.Wrap(apperr.Internal, "database error", &mysqldriver.MySQLError{Number: 1213}), true},
		{errors.New("other"), false},
	}
	for _, c := range cases {
		if got := retryable(c.err); got != c.want {
			t.Errorf("retryable(%v) = %v, want %v", c.err, got, c.want)
		}
	}
}

func TestMigrationVersionsMatchAcrossDrivers(t *testing.T) {
	versions := func(d Driver) []string {
		sub, err := d.migrations()
		if err != nil {
			t.Fatal(err)
		}
		entries, err := fs.ReadDir(sub, ".")
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range entries {
			version, _, ok := strings.Cut(e.Name(), "_")
			if !ok || !strings.HasSuffix(e.Name(), ".sql") {
				t.Fatalf("%s: unexpected migration file %s", d, e.Name())
			}
			out = append(out, version)
		}
		return out
	}
	pg, my := versions(Postgres), versions(MySQL)
	if !slices.Equal(pg, my) {
		t.Fatalf("migration versions differ: postgres %v, mysql %v", pg, my)
	}
}

func TestTranslateReportsUnreachableDatabasesAsUnavailable(t *testing.T) {
	cases := []struct {
		err  error
		want apperr.Code
	}{
		{&net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}, apperr.Unavailable},
		{fmt.Errorf("query: %w", driver.ErrBadConn), apperr.Unavailable},
		{mysqldriver.ErrInvalidConn, apperr.Unavailable},
		{fmt.Errorf("read: %w", io.ErrUnexpectedEOF), apperr.Unavailable},
		{context.DeadlineExceeded, apperr.Unavailable},
		{errors.New("syntax error"), apperr.Internal},
	}
	for _, c := range cases {
		if err := translate(c.err, "asset"); !apperr.Is(err, c.want) {
			t.Errorf("translate(%v) = %v, want %s", c.err, err, c.want)
		}
	}
}
