package sqlstore

import (
	"context"
	"errors"
	"slices"

	"gorm.io/gorm"
)

type QueryTrace func(ctx context.Context, sql string, vars []any)

func registerTrace(db *gorm.DB, trace QueryTrace) error {
	record := func(tx *gorm.DB) {
		if tx.Statement.SQL.Len() > 0 && !tx.DryRun {
			trace(tx.Statement.Context, tx.Statement.SQL.String(), slices.Clone(tx.Statement.Vars))
		}
	}
	cb := db.Callback()
	return errors.Join(
		cb.Query().After("gorm:query").Register("packhouse:trace", record),
		cb.Row().After("gorm:row").Register("packhouse:trace", record),
		cb.Raw().After("gorm:raw").Register("packhouse:trace", record),
		cb.Create().After("gorm:create").Register("packhouse:trace", record),
		cb.Update().After("gorm:update").Register("packhouse:trace", record),
		cb.Delete().After("gorm:delete").Register("packhouse:trace", record),
	)
}
