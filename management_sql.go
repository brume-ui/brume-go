package brume

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"strings"

	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

// SQLManagementStore uses one private database or schema per admin profile.
type SQLManagementStore struct {
	db      *sql.DB
	dialect sqlsource.Dialect
}

func NewSQLManagementStore(db *sql.DB, d sqlsource.Dialect) (*SQLManagementStore, error) {
	if db == nil {
		return nil, errors.New("management requires a database")
	}
	if d != sqlsource.SQLite && d != sqlsource.Postgres && d != sqlsource.MySQL {
		return nil, errors.New("unsupported management dialect")
	}
	return &SQLManagementStore{db, d}, nil
}

func (s *SQLManagementStore) Migrate(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, spec := range []string{
		"roles(title TEXT NOT NULL UNIQUE)",
		"extensions(name TEXT NOT NULL UNIQUE,revision INTEGER NOT NULL,enabled INTEGER NOT NULL)",
		"extension_pages(name TEXT NOT NULL,path VARCHAR(191) NOT NULL UNIQUE,title TEXT NOT NULL,resource TEXT NOT NULL,menu_id BIGINT NOT NULL UNIQUE)",
		"assignments(admin_id INTEGER NOT NULL,role_id INTEGER NOT NULL, UNIQUE(admin_id,role_id))",
		"admins(subject TEXT NOT NULL UNIQUE,role_id INTEGER NOT NULL,active INTEGER NOT NULL)",
		"grants(role_id INTEGER NOT NULL,resource TEXT NOT NULL,ability TEXT NOT NULL, UNIQUE(role_id,resource,ability))",
		"menus(title TEXT NOT NULL,path TEXT NOT NULL,resource TEXT NOT NULL)",
		"settings(name TEXT NOT NULL UNIQUE,value TEXT NOT NULL)",
		"logs(actor TEXT,operation TEXT,resource TEXT,record_id TEXT,created TEXT DEFAULT CURRENT_TIMESTAMP)",
	} {
		name, cols, _ := strings.Cut(spec, "(")
		id := "INTEGER PRIMARY KEY AUTOINCREMENT"
		switch s.dialect {
		case sqlsource.Postgres:
			id = "BIGSERIAL PRIMARY KEY"
			cols = strings.ReplaceAll(cols, "created TEXT", "created TIMESTAMP")
		case sqlsource.MySQL:
			id = "BIGINT PRIMARY KEY AUTO_INCREMENT"
			cols = strings.ReplaceAll(cols, "created TEXT", "created TIMESTAMP")
			cols = strings.ReplaceAll(cols, "path VARCHAR(191)", "path VARCHAR(191) CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin")
			for _, f := range []string{"title", "subject", "resource", "ability", "name"} {
				cols = strings.ReplaceAll(cols, f+" TEXT", f+" VARCHAR(191) CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin")
			}
		}
		if _, err = tx.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS brume_"+name+"(id "+id+","+cols); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type managementReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func (s *SQLManagementStore) transaction(ctx context.Context) *sql.Tx {
	return sqlsource.New(s.db, s.dialect, "brume_logs").Transaction(ctx)
}
func (s *SQLManagementStore) reader(ctx context.Context) managementReader {
	if tx := s.transaction(ctx); tx != nil {
		return tx
	}
	return s.db
}

func (s *SQLManagementStore) Granted(ctx context.Context, subject, key, ability string) (bool, error) {
	var one int
	err := s.reader(ctx).QueryRowContext(ctx, s.dialect.Bind(`SELECT 1 FROM brume_admins a JOIN brume_roles r ON (a.role_id=r.id OR EXISTS(SELECT 1 FROM brume_assignments x WHERE x.admin_id=a.id AND x.role_id=r.id))
 JOIN brume_grants g ON g.role_id=r.id WHERE a.subject=? AND a.active=1 AND g.resource=? AND g.ability=? LIMIT 1`), subject, key, ability).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}
func (s *SQLManagementStore) Setting(ctx context.Context, key string) (string, error) {
	var v string
	err := s.reader(ctx).QueryRowContext(ctx, s.dialect.Bind("SELECT value FROM brume_settings WHERE name=?"), key).Scan(&v)
	return v, err
}

func (s *SQLManagementStore) Source(_ context.Context, name string) ManagementSource {
	switch name {
	case "admins":
		return adminRecords{sqlsource.New(s.db, s.dialect, "brume_admins")}
	case "roles", "assignments", "grants", "menus", "logs", "settings":
		return sqlsource.New(s.db, s.dialect, "brume_"+name)
	}
	return nil
}
func (s *SQLManagementStore) Menu(ctx context.Context) ([]ManagementMenu, error) {
	rows, err := s.reader(ctx).QueryContext(ctx, `SELECT m.title,m.path,m.resource,COALESCE(p.name,'') FROM brume_menus m
 LEFT JOIN brume_extension_pages p ON p.menu_id=m.id
 LEFT JOIN brume_extensions e ON e.name=p.name
 WHERE p.id IS NULL OR e.enabled=1 ORDER BY m.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []ManagementMenu
	for rows.Next() {
		var item ManagementMenu
		if err := rows.Scan(&item.Title, &item.Path, &item.Resource, &item.Extension); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
func (s *SQLManagementStore) Audit(ctx context.Context, e ManagementEvent) error {
	tx := s.transaction(ctx)
	if tx == nil {
		return errors.New("management audit requires the writing transaction")
	}
	_, err := tx.ExecContext(ctx, s.dialect.Bind("INSERT INTO brume_logs(actor,operation,resource,record_id) VALUES(?,?,?,?)"), e.Actor, e.Operation, e.Resource, e.RecordID)
	return err
}

// SharesDatabase identifies application sources whose transaction can carry the log write.
func (s *SQLManagementStore) SharesDatabase(src *sqlsource.Source) bool {
	return src != nil && src.UsesDatabase(s.db, s.dialect)
}

// The management schema uses integer flags across all dialects. PostgreSQL
// rejects a boolean parameter for an integer column.
type adminRecords struct{ *sqlsource.Source }

func adminValues(v source.Record) source.Record {
	if enabled, ok := v["active"].(bool); ok {
		v = maps.Clone(v)
		v["active"] = 0
		if enabled {
			v["active"] = 1
		}
	}
	return v
}
func (s adminRecords) Create(ctx context.Context, v source.Record) (string, error) {
	return s.Source.Create(ctx, adminValues(v))
}
func (s adminRecords) Update(ctx context.Context, key string, v source.Record) error {
	return s.Source.Update(ctx, key, adminValues(v))
}
