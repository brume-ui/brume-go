package brume

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"strconv"
	"strings"

	"github.com/brume-ui/brume-go/auth"
	brumepage "github.com/brume-ui/brume-go/page"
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
		"admins(subject TEXT NOT NULL,role_id INTEGER NOT NULL,active INTEGER NOT NULL,guard_name VARCHAR(48) NOT NULL DEFAULT 'default', UNIQUE(guard_name,subject))",
		"grants(role_id INTEGER NOT NULL,resource TEXT NOT NULL,ability TEXT NOT NULL, UNIQUE(role_id,resource,ability))",
		"menus(title TEXT NOT NULL,path TEXT NOT NULL,resource TEXT NOT NULL,parent_id BIGINT)",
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
			cols = strings.ReplaceAll(cols, "guard_name VARCHAR(48)", "guard_name VARCHAR(48) CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin")
			cols = strings.ReplaceAll(cols, "path VARCHAR(191)", "path VARCHAR(191) CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin")
			for _, f := range []string{"title", "subject", "resource", "ability", "name"} {
				cols = strings.ReplaceAll(cols, f+" TEXT", f+" VARCHAR(191) CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin")
			}
		}
		if _, err = tx.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS brume_"+name+"(id "+id+","+cols); err != nil {
			return err
		}
	}
	if err := upgradeGuards(ctx, tx, s.dialect); err != nil {
		return err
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
	return s.GrantedForGuard(ctx, auth.DefaultGuard, subject, key, ability)
}
func (s *SQLManagementStore) GrantedForGuard(ctx context.Context, guard, subject, key, ability string) (bool, error) {
	if !auth.ValidGuard(guard) || subject == "" {
		return false, nil
	}
	var one int
	err := s.reader(ctx).QueryRowContext(ctx, s.dialect.Bind(`SELECT 1 FROM brume_admins a JOIN brume_roles r ON (a.role_id=r.id OR EXISTS(SELECT 1 FROM brume_assignments x WHERE x.admin_id=a.id AND x.role_id=r.id))
 JOIN brume_grants g ON g.role_id=r.id WHERE a.guard_name=? AND a.subject=? AND a.active=1 AND g.resource=? AND g.ability=? LIMIT 1`), guard, subject, key, ability).Scan(&one)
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
		return adminRecords{sqlsource.New(s.db, s.dialect, "brume_admins"), s}
	case "roles":
		return roleRecords{sqlsource.New(s.db, s.dialect, "brume_roles"), s}
	case "menus":
		return menuRecords{sqlsource.New(s.db, s.dialect, "brume_menus"), s}
	case "assignments":
		return referenceRecords{sqlsource.New(s.db, s.dialect, "brume_assignments"), s, []string{"admin_id", "role_id"}}
	case "grants":
		return referenceRecords{sqlsource.New(s.db, s.dialect, "brume_grants"), s, []string{"role_id"}}
	case "logs", "settings":
		return sqlsource.New(s.db, s.dialect, "brume_"+name)
	}
	return nil
}
func (s *SQLManagementStore) Menu(ctx context.Context) ([]ManagementMenu, error) {
	rows, err := s.reader(ctx).QueryContext(ctx, `SELECT m.id,COALESCE(m.parent_id,0),m.title,m.path,m.resource,COALESCE(p.name,'') FROM brume_menus m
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
		if err := rows.Scan(&item.ID, &item.ParentID, &item.Title, &item.Path, &item.Resource, &item.Extension); err != nil {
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
type adminRecords struct {
	*sqlsource.Source
	store *SQLManagementStore
}

func adminValues(v source.Record) (source.Record, error) {
	v = maps.Clone(v)
	if v["guard_name"] == nil || v["guard_name"] == "" {
		delete(v, "guard_name")
	} else if guard, _ := v["guard_name"].(string); !auth.ValidGuard(guard) {
		return nil, brumepage.Invalid("guard_name", "登入來源格式不正確。")
	}
	if enabled, ok := v["active"].(bool); ok {
		v["active"] = 0
		if enabled {
			v["active"] = 1
		}
	}
	return v, nil
}
func (s adminRecords) Create(ctx context.Context, v source.Record) (string, error) {
	v, err := adminValues(v)
	if err != nil {
		return "", err
	}
	return referenceRecords{s.Source, s.store, []string{"role_id"}}.Create(ctx, v)
}
func (s adminRecords) Update(ctx context.Context, key string, v source.Record) error {
	v, err := adminValues(v)
	if err != nil {
		return err
	}
	return referenceRecords{s.Source, s.store, []string{"role_id"}}.Update(ctx, key, v)
}

// referenceRecords refuses a write naming a role or an administrator that does not exist.
// The named rows stay locked until the write commits, so a concurrent delete waits and then
// sees the new reference.
type referenceRecords struct {
	*sqlsource.Source
	store  *SQLManagementStore
	fields []string
}

var referenceTables = map[string][2]string{
	"role_id":  {"brume_roles", "找不到這個角色 ID。"},
	"admin_id": {"brume_admins", "找不到這個管理員 ID。"},
}

func (s referenceRecords) check(ctx context.Context, v source.Record) error {
	for _, field := range s.fields {
		id, sent := v[field]
		if !sent {
			continue
		}
		ref := referenceTables[field]
		if _, ok, err := s.store.locked(ctx, s.Transaction(ctx), ref[0], id); err != nil {
			return err
		} else if !ok {
			return brumepage.Invalid(field, ref[1])
		}
	}
	return nil
}
func (s referenceRecords) Create(ctx context.Context, v source.Record) (string, error) {
	var id string
	err := s.InTx(ctx, func(ctx context.Context) error {
		if err := s.check(ctx, v); err != nil {
			return err
		}
		var err error
		id, err = s.Source.Create(ctx, v)
		return err
	})
	if err != nil {
		return "", err
	}
	return id, nil
}
func (s referenceRecords) Update(ctx context.Context, key string, v source.Record) error {
	return s.InTx(ctx, func(ctx context.Context) error {
		if err := s.check(ctx, v); err != nil {
			return err
		}
		return s.Source.Update(ctx, key, v)
	})
}

// An administrator is deleted with their additional roles.
func (s adminRecords) Delete(ctx context.Context, keys []string) (int, error) {
	return s.store.deleteReferenced(ctx, s.Source, "brume_admins", keys, func(tx *sql.Tx, id int64) error {
		_, err := tx.ExecContext(ctx, s.store.dialect.Bind("DELETE FROM brume_assignments WHERE admin_id=?"), id)
		return err
	})
}

type roleRecords struct {
	*sqlsource.Source
	store *SQLManagementStore
}

// A role is deleted with its grants and assignments: the administrators holding it as an
// additional role lose it. An administrator's primary role is required, so it stays.
func (s roleRecords) Delete(ctx context.Context, keys []string) (int, error) {
	bind := s.store.dialect.Bind
	return s.store.deleteReferenced(ctx, s.Source, "brume_roles", keys, func(tx *sql.Tx, id int64) error {
		var used int
		if err := tx.QueryRowContext(ctx, bind("SELECT COUNT(*) FROM brume_admins WHERE role_id=?"), id).Scan(&used); err != nil {
			return err
		}
		if used > 0 {
			return brumepage.Invalid("role_id", "仍有管理員以此為主要角色，請先替他們改派角色。")
		}
		for _, table := range []string{"brume_assignments", "brume_grants"} {
			if _, err := tx.ExecContext(ctx, bind("DELETE FROM "+table+" WHERE role_id=?"), id); err != nil {
				return err
			}
		}
		return nil
	})
}

// deleteReferenced deletes keys from src in one transaction, after locking each row and running
// release on it: release refuses the delete or removes the rows that refer to it. The lock
// makes a writer adding a reference wait (see locked), so none appears in between.
func (s *SQLManagementStore) deleteReferenced(ctx context.Context, src *sqlsource.Source, table string, keys []string, release func(tx *sql.Tx, id int64) error) (int, error) {
	var n int
	err := src.InTx(ctx, func(ctx context.Context) error {
		tx := src.Transaction(ctx)
		for _, key := range keys {
			id, ok, err := s.locked(ctx, tx, table, key)
			if err != nil {
				return err
			}
			if !ok {
				continue
			}
			if err := release(tx, id); err != nil {
				return err
			}
		}
		var err error
		n, err = src.Delete(ctx, keys)
		return err
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}

// locked reports whether table has the row id names, holding it until tx ends: a row that is
// found can be neither deleted nor newly referred to by another transaction in the meantime.
// SQLite has no row locks, so the writer reservation is taken before the read.
func (s *SQLManagementStore) locked(ctx context.Context, tx *sql.Tx, table string, id any) (int64, bool, error) {
	key, ok := source.NormalizeKey(source.Key{Field: "id", Integer: true}, id)
	if !ok {
		return 0, false, nil
	}
	n, err := strconv.ParseInt(key, 10, 64)
	if err != nil {
		return 0, false, nil
	}
	q := "SELECT id FROM " + table + " WHERE id=? FOR UPDATE"
	if s.dialect == sqlsource.SQLite {
		if _, err := tx.ExecContext(ctx, "UPDATE "+table+" SET id=id WHERE 1=0"); err != nil {
			return 0, false, err
		}
		q = "SELECT id FROM " + table + " WHERE id=?"
	}
	err = tx.QueryRowContext(ctx, s.dialect.Bind(q), n).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return n, err == nil, err
}
