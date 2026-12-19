package brume

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

// Management is an optional SQL control panel. The host authenticates identities.
// Only configured owners can administer grants and settings.
type Management struct {
	dialect sqlsource.Dialect
	db      *sql.DB
	owners  map[string]bool
}

func NewManagement(db *sql.DB, owners ...string) (*Management, error) {
	return NewSQLManagement(db, sqlsource.SQLite, owners...)
}

// NewSQLManagement uses a dedicated database or schema per administration profile.
func NewSQLManagement(db *sql.DB, d sqlsource.Dialect, owners ...string) (*Management, error) {
	if d != sqlsource.SQLite && d != sqlsource.Postgres && d != sqlsource.MySQL {
		return nil, errors.New("unsupported management dialect")
	}
	if db == nil || len(owners) == 0 {
		return nil, errors.New("management requires a database and an owner")
	}
	m := &Management{db: db, dialect: d, owners: map[string]bool{}}
	for _, id := range owners {
		if id == "" {
			return nil, errors.New("empty owner")
		}
		m.owners[id] = true
	}
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	for _, spec := range []string{
		"roles(title TEXT NOT NULL UNIQUE)",
		"extensions(name TEXT NOT NULL UNIQUE,revision INTEGER NOT NULL,enabled INTEGER NOT NULL)",
		"assignments(admin_id INTEGER NOT NULL,role_id INTEGER NOT NULL, UNIQUE(admin_id,role_id))",
		"admins(subject TEXT NOT NULL UNIQUE,role_id INTEGER NOT NULL,active INTEGER NOT NULL)",
		"grants(role_id INTEGER NOT NULL,resource TEXT NOT NULL,ability TEXT NOT NULL, UNIQUE(role_id,resource,ability))",
		"menus(title TEXT NOT NULL,path TEXT NOT NULL,resource TEXT NOT NULL)",
		"settings(name TEXT NOT NULL UNIQUE,value TEXT NOT NULL)",
		"logs(actor TEXT,operation TEXT,resource TEXT,record_id TEXT,created TEXT DEFAULT CURRENT_TIMESTAMP)",
	} {
		name, cols, _ := strings.Cut(spec, "(")
		id := "INTEGER PRIMARY KEY AUTOINCREMENT"
		switch d {
		case sqlsource.Postgres:
			id = "BIGSERIAL PRIMARY KEY"
			cols = strings.ReplaceAll(cols, "created TEXT", "created TIMESTAMP")
		case sqlsource.MySQL:
			id = "BIGINT PRIMARY KEY AUTO_INCREMENT"
			cols = strings.ReplaceAll(cols, "created TEXT", "created TIMESTAMP")
			for _, f := range []string{"title", "subject", "resource", "ability", "name"} {
				cols = strings.ReplaceAll(cols, f+" TEXT", f+" VARCHAR(191) CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin")
			}
		}
		if _, err = tx.Exec("CREATE TABLE IF NOT EXISTS brume_" + name + "(id " + id + "," + cols); err != nil {
			return nil, err
		}
	}
	return m, tx.Commit()
}

func (m *Management) Can(ctx context.Context, u auth.User, key, ability string) bool {
	if u == nil {
		return false
	}
	if m.owners[u.ID()] {
		return key != "manage_logs" || ability == "view"
	}
	if strings.HasPrefix(key, "manage_") || key == "" {
		return false
	}
	var one int
	return m.db.QueryRowContext(ctx, m.dialect.Bind(`SELECT 1 FROM brume_admins a JOIN brume_roles r ON (a.role_id=r.id OR EXISTS(SELECT 1 FROM brume_assignments x WHERE x.admin_id=a.id AND x.role_id=r.id))
 JOIN brume_grants g ON g.role_id=r.id WHERE a.subject=? AND a.active=1 AND g.resource=? AND g.ability=? LIMIT 1`), u.ID(), key, ability).Scan(&one) == nil
}
func (m *Management) Setting(ctx context.Context, key string) (string, error) {
	var v string
	err := m.db.QueryRowContext(ctx, m.dialect.Bind("SELECT value FROM brume_settings WHERE name=?"), key).Scan(&v)
	return v, err
}

type managedResource struct {
	m           *Management
	name, title string
	fields      []string
}

func (r managedResource) Source(req *http.Request) source.DataSource {
	u, _ := auth.UserFrom(req.Context())
	return &managedSource{sqlsource.New(r.m.db, r.m.dialect, "brume_"+r.name), r.name, u, r.m.dialect}
}
func (r managedResource) Grid(_ *http.Request, g *grid.Grid) error {
	g.Column("id", "ID")
	for _, def := range r.fields {
		k, l, _ := strings.Cut(def, ":")
		g.Column(k, l)
	}
	return nil
}
func (r managedResource) Form(_ *http.Request, f *form.Form) error {
	for _, def := range r.fields {
		k, l, _ := strings.Cut(def, ":")
		switch k {
		case "active":
			f.Switch(k, l)
		case "role_id", "admin_id":
			f.Number(k, l).Required()
		default:
			f.Text(k, l).Required()
		}
	}
	return nil
}

type managedSource struct {
	*sqlsource.Source
	name    string
	user    auth.User
	dialect sqlsource.Dialect
}

func (s *managedSource) write(ctx context.Context, operation string, fn func(context.Context) (string, error)) error {
	if s.name == "logs" || s.user == nil {
		return ErrForbidden
	}
	return s.InTx(ctx, func(ctx context.Context) error {
		id, err := fn(ctx)
		if err != nil {
			return err
		}
		_, err = s.Transaction(ctx).ExecContext(ctx, s.dialect.Bind("INSERT INTO brume_logs(actor,operation,resource,record_id) VALUES(?,?,?,?)"), s.user.ID(), operation, s.name, id)
		return err
	})
}
func (s *managedSource) Create(ctx context.Context, v source.Record) (key string, err error) {
	err = s.write(ctx, "create", func(c context.Context) (string, error) { key, err = s.Source.Create(c, v); return key, err })
	return
}
func (s *managedSource) Update(ctx context.Context, id string, v source.Record) error {
	return s.write(ctx, "update", func(c context.Context) (string, error) { return id, s.Source.Update(c, id, v) })
}
func (s *managedSource) Delete(ctx context.Context, ids []string) (n int, err error) {
	err = s.write(ctx, "delete", func(c context.Context) (string, error) {
		n, err = s.Source.Delete(c, ids)
		return strings.Join(ids, ","), err
	})
	return
}

// Register requires this same instance as Config.Authorizer to avoid accidentally
// exposing administrative routes under a permissive host policy.
func (m *Management) Register(a *Admin) error {
	if a.authorizer != m {
		return errors.New("set Config.Authorizer to this management instance")
	}
	for _, r := range []managedResource{
		{m, "admins", "管理員", []string{"subject:登入身分 ID", "role_id:角色 ID", "active:啟用"}},
		{m, "assignments", "附加角色", []string{"admin_id:管理員 ID", "role_id:角色 ID"}},
		{m, "roles", "角色", []string{"title:角色名稱"}},
		{m, "grants", "權限", []string{"role_id:角色 ID", "resource:資源", "ability:操作"}},
		{m, "menus", "選單", []string{"title:名稱", "path:路徑", "resource:資源"}},
		{m, "settings", "系統設定", []string{"name:名稱", "value:設定值"}},
		{m, "logs", "操作紀錄", []string{"actor:操作者", "operation:操作", "resource:資源", "record_id:紀錄", "created:時間"}},
	} {
		key := "manage_" + r.name
		a.Resource("/manage/"+r.name, r.title, r, PermissionKey(key))
		a.mu.Lock()
		a.menu = append(a.menu, MenuItem{Title: r.title, URL: "/manage/" + r.name, Permission: key + ".view"})
		a.mu.Unlock()
	}
	a.mu.Lock()
	a.management = m
	a.mu.Unlock()
	return nil
}
func (m *Management) items(ctx context.Context) []MenuItem {
	rows, err := m.db.QueryContext(ctx, "SELECT title,path,resource FROM brume_menus ORDER BY id")
	if err != nil {
		return nil
	}
	defer rows.Close()
	var items []MenuItem
	for rows.Next() {
		var item MenuItem
		if rows.Scan(&item.Title, &item.URL, &item.Permission) != nil {
			return nil
		}
		if !strings.HasPrefix(item.URL, "/") || strings.HasPrefix(item.URL, "//") || strings.ContainsAny(item.URL, "\\\r\n") || item.Permission == "" {
			continue
		}
		item.Permission += ".view"
		items = append(items, item)
	}
	return items
}

// AuditedSource wraps application CRUD in the management database transaction.
// Use a fresh wrapper for each authenticated request.
func (m *Management) AuditedSource(src *sqlsource.Source, resource string, user auth.User) (source.DataSource, error) {
	if src == nil || !src.UsesDatabase(m.db, m.dialect) || resource == "" || resource == "logs" || strings.HasPrefix(resource, "manage_") || user == nil || user.ID() == "" {
		return nil, errors.New("audit requires an authenticated user, resource and shared management database")
	}
	return &managedSource{src, resource, user, m.dialect}, nil
}
