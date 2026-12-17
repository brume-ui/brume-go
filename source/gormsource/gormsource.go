// Package gormsource borrows the database/sql pool from a GORM database.
// Brume owns its transactions. GORM scopes, hooks and model conventions do
// not run here. Provide an explicit table, key, columns and tenant scope.
package gormsource

import (
	"database/sql"
	"errors"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

type Pool interface{ DB() (*sql.DB, error) }

func New(pool Pool, dialect sqlsource.Dialect, table string, options ...sqlsource.Option) (*sqlsource.Source, error) {
	if pool == nil {
		return nil, errors.New("gormsource: missing pool")
	}
	db, err := pool.DB()
	if err != nil {
		return nil, err
	}
	if db == nil {
		return nil, errors.New("gormsource: missing database")
	}
	return sqlsource.New(db, dialect, table, options...), nil
}
