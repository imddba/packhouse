package sqlstore

import (
	"errors"
	"time"

	"gorm.io/gorm"

	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/obs"
)

const (
	metricsStartKey = "packhouse:metrics_start"
	noTable         = "none"
)

type statementTimer struct {
	clock   clock.Clock
	metrics *obs.Metrics
}

func (t statementTimer) start(db *gorm.DB) {
	db.InstanceSet(metricsStartKey, t.clock.Now())
}

func (t statementTimer) finish(operation string) func(*gorm.DB) {
	return func(db *gorm.DB) {
		v, _ := db.InstanceGet(metricsStartKey)
		started, ok := v.(time.Time)
		if !ok {
			return
		}
		table := db.Statement.Table
		if table == "" {
			table = noTable
		}
		t.metrics.ObserveDB(operation, table, statementResult(db.Error), t.clock.Now().Sub(started))
	}
}

func statementResult(err error) string {
	switch {
	case err == nil:
		return obs.ResultOK
	case errors.Is(err, gorm.ErrRecordNotFound):
		return obs.ResultNotFound
	}
	return obs.ResultError
}

func instrument(db *gorm.DB, c clock.Clock, m *obs.Metrics) error {
	if m == nil {
		return nil
	}
	t := statementTimer{clock: c, metrics: m}
	cb := db.Callback()
	return errors.Join(
		cb.Create().Before("gorm:create").Register("packhouse:start_create", t.start),
		cb.Create().After("gorm:create").Register("packhouse:finish_create", t.finish("create")),
		cb.Query().Before("gorm:query").Register("packhouse:start_query", t.start),
		cb.Query().After("gorm:query").Register("packhouse:finish_query", t.finish("query")),
		cb.Update().Before("gorm:update").Register("packhouse:start_update", t.start),
		cb.Update().After("gorm:update").Register("packhouse:finish_update", t.finish("update")),
		cb.Delete().Before("gorm:delete").Register("packhouse:start_delete", t.start),
		cb.Delete().After("gorm:delete").Register("packhouse:finish_delete", t.finish("delete")),
		cb.Row().Before("gorm:row").Register("packhouse:start_row", t.start),
		cb.Row().After("gorm:row").Register("packhouse:finish_row", t.finish("row")),
		cb.Raw().Before("gorm:raw").Register("packhouse:start_raw", t.start),
		cb.Raw().After("gorm:raw").Register("packhouse:finish_raw", t.finish("raw")),
	)
}
