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

// Check the proposed branch against a single locked tree, including entries
// currently hidden by permissions. PostgreSQL needs a lock before taking the
// snapshot so a waiting editor sees children inserted by the previous writer.
type menuTree struct {
	parents  map[int64]int64
	groups   map[int64]bool
	children map[int64][]int64
	imported map[int64]bool
}

func (s menuRecords) lockedTree(ctx context.Context) (*menuTree, error) {
	tx := s.Transaction(ctx)
	q := `SELECT id,COALESCE(parent_id,0),path,resource,
 EXISTS(SELECT 1 FROM brume_extension_pages p WHERE p.menu_id=m.id)
 FROM brume_menus m ORDER BY id`
	switch s.store.dialect {
	case sqlsource.Postgres:
		if _, err := tx.ExecContext(ctx, "LOCK TABLE brume_menus IN SHARE ROW EXCLUSIVE MODE"); err != nil {
			return nil, err
		}
	case sqlsource.MySQL:
		q += " FOR UPDATE"
	case sqlsource.SQLite:
		// Acquire the writer reservation before reading, even for an empty menu.
		if _, err := tx.ExecContext(ctx, "UPDATE brume_menus SET title=title WHERE 1=0"); err != nil {
			return nil, err
		}
	}
	rows, err := tx.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tree := &menuTree{map[int64]int64{}, map[int64]bool{}, map[int64][]int64{}, map[int64]bool{}}
	for rows.Next() {
		var id, parent int64
		var path, resource string
		var extension bool
		if err := rows.Scan(&id, &parent, &path, &resource, &extension); err != nil {
			return nil, err
		}
		tree.parents[id] = parent
		tree.groups[id] = path == "" && resource == "" && !extension
		tree.children[parent] = append(tree.children[parent], id)
		tree.imported[id] = extension
	}
	return tree, rows.Err()
}

func (tree *menuTree) fits(id int64, depth int) bool {
	if depth > maxMenuDepth {
		return false
	}
	for _, child := range tree.children[id] {
		if !tree.fits(child, depth+1) {
			return false
		}
	}
	return true
}

func (s menuRecords) validate(ctx context.Context, key string, v source.Record) error {
	// Renumbering a group would leave all of its children behind. SQLite
	// and MySQL resolve column names case-insensitively.
	for field, value := range v {
		if strings.EqualFold(field, "id") {
			want, existing := source.NormalizeKey(s.Key(), key)
			got, valid := source.NormalizeKey(s.Key(), value)
			if !existing || !valid || want != got {
				return brumepage.Invalid("id", "選單編號由系統指定，不可變更。")
			}
		}
	}
	for _, k := range []string{"path", "resource"} {
		if v[k] == nil {
			v[k] = ""
		}
	}
	if (v["path"] == "") != (v["resource"] == "") {
		return brumepage.Invalid("path", "請同時填寫路徑與資源，或兩者留白建立群組。")
	}
	tree, err := s.lockedTree(ctx)
	if err != nil {
		return err
	}
	id, _ := strconv.ParseInt(key, 10, 64)
	if id > 0 && len(tree.children[id]) > 0 && v["path"] != "" {
		return brumepage.Invalid("path", "請先移走子選單，再將群組改成連結。")
	}
	invalid := brumepage.Invalid("parent_id", "上層必須是有效群組，且不可循環或超過 32 層。")
	depth := 1
	if v["parent_id"] == nil || v["parent_id"] == "" {
		v["parent_id"] = nil
	} else {
		parent, err := strconv.ParseInt(fmt.Sprint(v["parent_id"]), 10, 64)
		if err != nil || parent <= 0 {
			return invalid
		}
		for ; parent != 0; parent = tree.parents[parent] {
			depth++
			if parent == id || depth > maxMenuDepth || !tree.groups[parent] {
				return invalid
			}
		}
	}
	if id > 0 && !tree.fits(id, depth) {
		return invalid
	}
	return nil
}

func (s menuRecords) Create(ctx context.Context, v source.Record) (string, error) {
	var id string
	err := s.InTx(ctx, func(ctx context.Context) error {
		if err := s.validate(ctx, "", v); err != nil {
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
func (s menuRecords) Update(ctx context.Context, id string, v source.Record) error {
	return s.InTx(ctx, func(ctx context.Context) error {
		if err := s.validate(ctx, id, v); err != nil {
			return err
		}
		return s.Source.Update(ctx, id, v)
	})
}
func (s menuRecords) Delete(ctx context.Context, keys []string) (int, error) {
	var n int
	err := s.InTx(ctx, func(ctx context.Context) error {
		tree, err := s.lockedTree(ctx)
		if err != nil {
			return err
		}
		removing := map[int64]bool{}
		for _, key := range keys {
			if k, ok := source.NormalizeKey(s.Key(), key); ok {
				id, _ := strconv.ParseInt(k, 10, 64)
				if id > 0 {
					removing[id] = true
				}
			}
		}
		for id, parent := range tree.parents {
			// The extension's page record names its menu row: uninstalling removes both.
			if removing[id] && tree.imported[id] {
				return brumepage.Invalid("id", "這個選單由擴充套件匯入，請停用或移除該套件。")
			}
			if removing[parent] && !removing[id] {
				return brumepage.Invalid("parent_id", "請先移走子選單或一併刪除。")
			}
		}
		n, err = s.Source.Delete(ctx, keys)
		return err
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}
