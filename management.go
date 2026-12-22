package brume

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

// ManagementSource must roll back the operation if the audit append fails.
type ManagementSource interface {
	source.DataSource
	source.Transactor
}

// ManagementStore provides storage for one administrative profile. Source
// returns the requested management collection. Audit must join its transaction.
type ManagementStore interface {
	Migrate(context.Context) error
	Granted(ctx context.Context, subject, resource, ability string) (bool, error)
	Setting(ctx context.Context, key string) (string, error)
	Menu(context.Context) ([]ManagementMenu, error)
	Source(ctx context.Context, name string) ManagementSource
	Audit(context.Context, ManagementEvent) error
}

type ManagementEvent struct{ Actor, Operation, Resource, RecordID string }
type ManagementMenu struct {
	ID, ParentID          int64
	Title, Path, Resource string
	Extension             string // non-empty for menu rows imported by a package
}

// Management keeps owner and control panel policies independent of the store.
type Management struct {
	store  ManagementStore
	owners map[GuardIdentity]bool
}

func NewManagement(db *sql.DB, owners ...string) (*Management, error) {
	return NewSQLManagement(db, sqlsource.SQLite, owners...)
}
func NewSQLManagement(db *sql.DB, d sqlsource.Dialect, owners ...string) (*Management, error) {
	store, err := NewSQLManagementStore(db, d)
	if err != nil {
		return nil, err
	}
	return NewManagementWithStore(context.Background(), store, owners...)
}

func NewManagementWithStore(ctx context.Context, store ManagementStore, owners ...string) (*Management, error) {
	var ids []GuardIdentity
	for _, id := range owners {
		ids = append(ids, GuardIdentity{auth.DefaultGuard, id})
	}
	return NewGuardedManagement(ctx, store, ids...)
}

// GuardIdentity pairs a trusted realm with a host user ID.
type GuardIdentity struct{ Guard, Subject string }

// GuardManagementStore is optional. Without it, named guards receive no
// database grants. Legacy stores only handle default-guard grants.
type GuardManagementStore interface {
	ManagementStore
	GrantedForGuard(ctx context.Context, guard, subject, resource, ability string) (bool, error)
}

func NewGuardedManagement(ctx context.Context, store ManagementStore, owners ...GuardIdentity) (*Management, error) {
	if store == nil || len(owners) == 0 {
		return nil, errors.New("management requires a store and an owner")
	}
	m := &Management{store: store, owners: map[GuardIdentity]bool{}}
	for _, id := range owners {
		if id.Subject == "" || !auth.ValidGuard(id.Guard) {
			return nil, errors.New("invalid owner identity")
		}
		m.owners[id] = true
	}
	if err := store.Migrate(ctx); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *Management) Can(ctx context.Context, u auth.User, key, ability string) bool {
	guard := auth.Guard(u)
	if guard == "" {
		return false
	}
	if m.owners[GuardIdentity{guard, u.ID()}] {
		return key != "manage_logs" || ability == "view"
	}
	if strings.HasPrefix(key, "manage_") || key == "" {
		return false
	}
	if guard != auth.DefaultGuard {
		gs, ok := m.store.(GuardManagementStore)
		if !ok {
			return false
		}
		allowed, err := gs.GrantedForGuard(ctx, guard, u.ID(), key, ability)
		return err == nil && allowed
	}
	allowed, err := m.store.Granted(ctx, u.ID(), key, ability)
	return err == nil && allowed
}
func (m *Management) Setting(ctx context.Context, key string) (string, error) {
	return m.store.Setting(ctx, key)
}

type managedResource struct {
	m           *Management
	name, title string
	fields      []string
}

func (r managedResource) Source(req *http.Request) source.DataSource {
	u, _ := auth.UserFrom(req.Context())
	src := r.m.store.Source(req.Context(), r.name)
	if src == nil {
		return nil
	}
	return &managedSource{src, r.name, u, r.m.store}
}
func (r managedResource) Grid(_ *http.Request, g *grid.Grid) error {
	g.Column("id", "ID")
	switch r.name {
	case "logs":
	case "menus":
		g.Deletable(deepestFirst)
	default:
		g.Deletable()
	}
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
		case "guard_name":
			f.Text(k, l).Default(auth.DefaultGuard)
		case "parent_id":
			f.Number(k, l)
		case "path", "resource":
			fld := f.Text(k, l)
			if r.name != "menus" {
				fld.Required()
			}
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

// deepestFirst orders a selection of menus so that each row comes before its parent: rows are
// deleted one at a time, and a group is refused while it still has children.
func deepestFirst(_ context.Context, rows []source.Record) error {
	parents := map[string]string{}
	for _, row := range rows {
		parents[fmt.Sprint(row["id"])] = fmt.Sprint(row["parent_id"])
	}
	depth := func(row source.Record) int {
		n := 0
		for id, ok := parents[fmt.Sprint(row["id"])]; ok && n < len(rows); id, ok = parents[id] {
			n++
		}
		return n
	}
	slices.SortStableFunc(rows, func(a, b source.Record) int { return depth(b) - depth(a) })
	return nil
}

type managedSource struct {
	ManagementSource
	name  string
	user  auth.User
	store ManagementStore
}

func (s *managedSource) write(ctx context.Context, operation string, fn func(context.Context) (string, error)) error {
	if s.name == "logs" || auth.Guard(s.user) == "" {
		return ErrForbidden
	}
	return s.InTx(ctx, func(ctx context.Context) error {
		id, err := fn(ctx)
		if err != nil {
			return err
		}
		return s.store.Audit(ctx, ManagementEvent{Actor: auth.Subject(s.user), Operation: operation, Resource: s.name, RecordID: id})
	})
}
func (s *managedSource) Create(ctx context.Context, v source.Record) (key string, err error) {
	err = s.write(ctx, "create", func(c context.Context) (string, error) { key, err = s.ManagementSource.Create(c, v); return key, err })
	if err != nil {
		return "", err
	}
	return
}
func (s *managedSource) Update(ctx context.Context, id string, v source.Record) error {
	return s.write(ctx, "update", func(c context.Context) (string, error) { return id, s.ManagementSource.Update(c, id, v) })
}
func (s *managedSource) Delete(ctx context.Context, ids []string) (n int, err error) {
	err = s.write(ctx, "delete", func(c context.Context) (string, error) {
		n, err = s.ManagementSource.Delete(c, ids)
		return strings.Join(ids, ","), err
	})
	if err != nil {
		return 0, err
	}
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
		if _, ok := m.store.(GuardManagementStore); ok {
			switch r.name {
			case "admins":
				r.fields = append(r.fields, "guard_name:登入來源")
			case "menus":
				r.fields = append(r.fields, "parent_id:上層選單 ID")
			}
		}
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
func (m *Management) items(ctx context.Context, a *Admin) []MenuItem {
	rows, err := m.store.Menu(ctx)
	if err != nil {
		return nil
	}
	children := map[int64][]ManagementMenu{}
	seen := map[int64]bool{}
	for _, row := range rows {
		if row.ID < 0 || row.ParentID < 0 || row.ID != 0 && seen[row.ID] {
			return nil
		}
		seen[row.ID] = true
		children[row.ParentID] = append(children[row.ParentID], row)
	}
	// Following only unique IDs from the root excludes cycles and orphans.
	var branch func(int64, int) []MenuItem
	branch = func(parent int64, depth int) []MenuItem {
		if depth > maxMenuDepth {
			return nil
		}
		var items []MenuItem
		for _, item := range children[parent] {
			if item.Path == "" && item.Resource == "" && item.ID > 0 && item.Extension == "" {
				if nested := branch(item.ID, depth+1); len(nested) > 0 {
					items = append(items, MenuItem{Title: item.Title, Children: nested})
				}
				continue
			}
			rt := a.routes[item.Path]
			if rt == nil || rt.permission != item.Resource || item.Resource == "" || rt.extensionName != item.Extension || !strings.HasPrefix(item.Path, "/") || strings.HasPrefix(item.Path, "//") || strings.ContainsAny(item.Path, "\\\r\n") {
				continue
			}
			items = append(items, MenuItem{Title: item.Title, URL: item.Path})
		}
		return items
	}
	return branch(0, 1)
}

const maxMenuDepth = 32

// AuditedSource wraps application CRUD in the management database transaction.
// Use a fresh wrapper for each authenticated request.
func (m *Management) AuditedSource(src *sqlsource.Source, resource string, user auth.User) (source.DataSource, error) {
	shared, ok := m.store.(interface{ SharesDatabase(*sqlsource.Source) bool })
	if src == nil || !ok || !shared.SharesDatabase(src) || resource == "" || resource == "logs" || strings.HasPrefix(resource, "manage_") || auth.Guard(user) == "" {
		return nil, errors.New("audit requires an authenticated user, resource and shared management database")
	}
	return &managedSource{src, resource, user, m.store}, nil
}
