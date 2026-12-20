package brume

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	brumepage "github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

// Upgrade only the built-in schema. Existing subjects and admin IDs stay
// bound to the default guard, including assignments referring to deleted IDs.
func upgradeGuards(ctx context.Context, tx *sql.Tx, d sqlsource.Dialect) error {
	for _, table := range []string{"brume_admins", "brume_menus"} {
		// Use stable metadata queries. pgx caches the result shape of
		// prepared statements, which changes across ALTER TABLE for SELECT *.
		q := "SELECT name FROM pragma_table_info(?)"
		switch d {
		case sqlsource.Postgres:
			q = "SELECT attname FROM pg_attribute WHERE attrelid=to_regclass($1) AND attnum>0 AND NOT attisdropped"
		case sqlsource.MySQL:
			q = "SELECT COLUMN_NAME FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME=?"
		}
		rows, err := tx.QueryContext(ctx, q, table)
		if err != nil {
			return err
		}
		var cols []string
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				rows.Close()
				return err
			}
			cols = append(cols, name)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		var ddl []string
		if table == "brume_menus" {
			if !slices.Contains(cols, "parent_id") {
				ddl = []string{"ALTER TABLE brume_menus ADD COLUMN parent_id BIGINT"}
			}
		} else if !slices.Contains(cols, "guard_name") {
			switch d {
			case sqlsource.Postgres:
				ddl = []string{"ALTER TABLE brume_admins DROP CONSTRAINT brume_admins_subject_key, ADD COLUMN guard_name VARCHAR(48) NOT NULL DEFAULT 'default', ADD UNIQUE(guard_name,subject)"}
			case sqlsource.MySQL:
				ddl = []string{"ALTER TABLE brume_admins DROP INDEX subject, ADD COLUMN guard_name VARCHAR(48) CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin NOT NULL DEFAULT 'default', ADD UNIQUE(guard_name,subject)"}
			case sqlsource.SQLite:
				if err := checkSQLiteAdmins(ctx, tx); err != nil {
					return err
				}
				ddl = []string{
					"CREATE TABLE brume_admins_upgrade(id INTEGER PRIMARY KEY AUTOINCREMENT,subject TEXT NOT NULL,role_id INTEGER NOT NULL,active INTEGER NOT NULL,guard_name VARCHAR(48) NOT NULL DEFAULT 'default', UNIQUE(guard_name,subject))",
					"INSERT INTO brume_admins_upgrade(id,subject,role_id,active) SELECT id,subject,role_id,active FROM brume_admins",
					"INSERT INTO sqlite_sequence(name,seq) SELECT 'brume_admins_upgrade',seq FROM sqlite_sequence WHERE name='brume_admins' AND NOT EXISTS(SELECT 1 FROM sqlite_sequence WHERE name='brume_admins_upgrade')",
					"UPDATE sqlite_sequence SET seq=MAX(seq,COALESCE((SELECT seq FROM sqlite_sequence WHERE name='brume_admins'),0)) WHERE name='brume_admins_upgrade'",
					"DROP TABLE brume_admins",
					"ALTER TABLE brume_admins_upgrade RENAME TO brume_admins",
				}
			}
		}
		for _, q := range ddl {
			if _, err := tx.ExecContext(ctx, q); err != nil {
				return err
			}
		}
	}
	return nil
}

// SQLite cannot drop the original UNIQUE(subject) constraint in place.
// Only rebuild our original table, with no custom objects or referencing
// foreign keys (DROP TABLE may otherwise cascade to the host's data).
func checkSQLiteAdmins(ctx context.Context, tx *sql.Tx) error {
	const original = "CREATE TABLE brume_admins(id INTEGER PRIMARY KEY AUTOINCREMENT,subject TEXT NOT NULL UNIQUE,role_id INTEGER NOT NULL,active INTEGER NOT NULL)"
	var ddl string
	if err := tx.QueryRowContext(ctx, "SELECT sql FROM sqlite_schema WHERE name='brume_admins' AND type='table'").Scan(&ddl); err != nil {
		return err
	}
	normalize := func(q string) string { return strings.ToLower(strings.Join(strings.Fields(q), "")) }
	manual := errors.New("brume: customized SQLite brume_admins requires manual guard migration")
	if normalize(ddl) != normalize(original) {
		return manual
	}
	var custom bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(
 SELECT 1 FROM sqlite_schema WHERE tbl_name='brume_admins' COLLATE NOCASE
 AND type IN ('index','trigger') AND sql IS NOT NULL
 UNION ALL SELECT 1 FROM sqlite_schema s JOIN pragma_foreign_key_list(s.name) f
 WHERE s.type='table' AND f."table"='brume_admins' COLLATE NOCASE
 )`).Scan(&custom); err != nil {
		return err
	}
	if custom {
		return manual
	}
	return nil
}

type menuRecords struct {
	*sqlsource.Source
	store *SQLManagementStore
}

func (s menuRecords) values(ctx context.Context, key string, v source.Record) (source.Record, error) {
	for _, k := range []string{"path", "resource"} {
		if v[k] == nil {
			v[k] = ""
		}
	}
	if (v["path"] == "") != (v["resource"] == "") {
		return nil, brumepage.Invalid("path", "請同時填寫路徑與資源，或兩者留白建立群組。")
	}
	if v["parent_id"] == nil || v["parent_id"] == "" {
		v["parent_id"] = nil
		return v, nil
	}
	parent, err := strconv.ParseInt(fmt.Sprint(v["parent_id"]), 10, 64)
	invalid := brumepage.Invalid("parent_id", "上層必須是有效群組，且不可循環或超過 32 層。")
	if err != nil || parent <= 0 {
		return nil, invalid
	}
	id, _ := strconv.ParseInt(key, 10, 64)
	for depth := 1; parent != 0; depth++ {
		if parent == id || depth >= maxMenuDepth {
			return nil, invalid
		}
		q := s.store.dialect.Bind("SELECT COALESCE(parent_id,0) FROM brume_menus WHERE id=? AND path='' AND resource=''")
		err = s.store.reader(ctx).QueryRowContext(ctx, q, parent).Scan(&parent)
		if err == sql.ErrNoRows {
			return nil, invalid
		}
		if err != nil {
			return nil, err
		}
	}
	return v, nil
}
func (s menuRecords) Create(ctx context.Context, v source.Record) (string, error) {
	v, err := s.values(ctx, "", v)
	if err != nil {
		return "", err
	}
	return s.Source.Create(ctx, v)
}
func (s menuRecords) Update(ctx context.Context, id string, v source.Record) error {
	v, err := s.values(ctx, id, v)
	if err != nil {
		return err
	}
	return s.Source.Update(ctx, id, v)
}
