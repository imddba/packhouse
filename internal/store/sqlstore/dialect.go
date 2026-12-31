package sqlstore

import (
	"fmt"
	"io/fs"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/pressly/goose/v3"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"example.com/packhouse/migrations"
)

type Driver string

const (
	Postgres Driver = "postgres"
	MySQL    Driver = "mysql"
)

func ParseDriver(s string) (Driver, error) {
	switch Driver(s) {
	case Postgres, MySQL:
		return Driver(s), nil
	}
	return "", fmt.Errorf("unsupported database driver %q", s)
}

func (d Driver) orDefault() Driver {
	if d == "" {
		return Postgres
	}
	return d
}

func (d Driver) dialector(dsn string) (gorm.Dialector, error) {
	switch d.orDefault() {
	case Postgres:
		return postgres.Open(dsn), nil
	case MySQL:
		normalized, err := normalizeMySQLDSN(dsn)
		if err != nil {
			return nil, err
		}
		return mysql.Open(normalized), nil
	}
	return nil, fmt.Errorf("unsupported database driver %q", d)
}

func normalizeMySQLDSN(dsn string) (string, error) {
	cfg, err := mysqldriver.ParseDSN(dsn)
	if err != nil {
		return "", fmt.Errorf("parse mysql dsn: %w", err)
	}
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	cfg.ClientFoundRows = true
	if cfg.Params == nil {
		cfg.Params = map[string]string{}
	}
	cfg.Params["collation_connection"] = "'utf8mb4_0900_bin'"
	cfg.Params["transaction_isolation"] = "'READ-COMMITTED'"
	cfg.Params["time_zone"] = "'+00:00'"
	return cfg.FormatDSN(), nil
}

func (d Driver) goose() goose.Dialect {
	if d.orDefault() == MySQL {
		return goose.DialectMySQL
	}
	return goose.DialectPostgres
}

func (d Driver) migrations() (fs.FS, error) {
	if d.orDefault() == MySQL {
		return fs.Sub(migrations.MySQL, "mysql")
	}
	return fs.Sub(migrations.Postgres, "postgres")
}

func (d Driver) byteOrder(column string) string {
	if d.orDefault() == MySQL {
		return column
	}
	return column + ` COLLATE "C"`
}

func (d Driver) upsertReturningID(tx *gorm.DB, pg, my string, args ...any) (int64, error) {
	var id int64
	if d.orDefault() == MySQL {
		if err := tx.Exec(my, args...).Error; err != nil {
			return 0, err
		}
		return id, tx.Raw(`SELECT LAST_INSERT_ID()`).Scan(&id).Error
	}
	return id, tx.Raw(pg, args...).Scan(&id).Error
}

func (d Driver) pick(pg, my string) string {
	if d.orDefault() == MySQL {
		return my
	}
	return pg
}
