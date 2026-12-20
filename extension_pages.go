package brume

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/brume-ui/brume-go/source/sqlsource"
)

// ExtensionPage is a trusted local page and its imported management menu.
// The package serves it only at its exact code revision (len(Extension.Up)).
type ExtensionPage struct {
	Path, Title, Permission string
	// Inclusive installation range. Zero means first or latest respectively.
	Since, Until int
	Build        func(*http.Request) (PageNode, error)
}

func (p ExtensionPage) included(revision int) bool {
	return revision > 0 && revision >= p.Since && (p.Until == 0 || revision <= p.Until)
}

// ManagementExtensionPages is the optional interface for stores that persist
// page ownership and import menus in the same transaction as ChangeExtension.
type ManagementExtensionPages interface {
	ManagementExtensions
	ExtensionPageEnabled(context.Context, string, int, ExtensionPage) (bool, error)
}

var extensionPath = regexp.MustCompile(`^(/[A-Za-z0-9_-]+)+$`)
var extensionPermission = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,190}$`)

func (e Extension) validate() error {
	if !extensionName.MatchString(e.Name) || len(e.Up) != len(e.Down) || len(e.Up) == 0 {
		return errors.New("invalid extension manifest")
	}
	for i := range e.Up {
		if e.Up[i] == nil || e.Down[i] == nil {
			return errors.New("missing extension migration")
		}
	}
	seen := map[string]bool{}
	for _, p := range e.Pages {
		if p.Since < 0 || p.Since > len(e.Up) || p.Until < 0 || p.Until > len(e.Up) || p.Until > 0 && p.Until < p.Since {
			return errors.New("invalid extension page revision range")
		}
		if !extensionPath.MatchString(p.Path) || len(p.Path) > 191 || strings.Contains(p.Path+"/", "/_brume/") ||
			strings.HasPrefix(p.Path+"/", "/manage/") || p.Path == "/login" || p.Path == "/logout" ||
			!extensionPermission.MatchString(p.Permission) || strings.HasPrefix(p.Permission, "manage_") ||
			strings.TrimSpace(p.Title) == "" || len([]rune(p.Title)) > 191 || p.Build == nil || seen[p.Path] {
			return errors.New("invalid or duplicate extension page")
		}
		seen[p.Path] = true
	}
	return nil
}

// RegisterExtension mounts all page handlers at startup, even when uninstalled.
// A fresh database check gates each request, including other running replicas.
func (m *Management) RegisterExtension(a *Admin, e Extension) error {
	if err := e.validate(); err != nil {
		return err
	}
	store, ok := m.store.(ManagementExtensionPages)
	if !ok {
		return errNoExtensions
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.management != m || a.authorizer != m {
		return errors.New("register this management instance before mounting extensions")
	}
	for _, p := range e.Pages {
		if a.pageAt(p.Path) != nil || menuHasPath(a.menu, p.Path) {
			return fmt.Errorf("extension conflicts with existing route or menu: %s", p.Path)
		}
		for base, rt := range a.routes {
			if rt.res != nil && strings.HasPrefix(p.Path, base+"/") {
				return errors.New("extension overlaps resource routes")
			}
			if rt.extensionName == e.Name {
				return errors.New("extension already registered")
			}
		}
	}
	for _, p := range e.Pages {
		a.routes[p.Path] = &route{title: p.Title, permission: p.Permission, build: p.Build, extensionName: e.Name,
			enabled: func(ctx context.Context) bool {
				on, err := store.ExtensionPageEnabled(ctx, e.Name, len(e.Up), p)
				return err == nil && on
			}}
	}
	return nil
}

func menuHasPath(menu []MenuItem, path string) bool {
	for _, it := range menu {
		if routeKey(it.URL) == path || menuHasPath(it.Children, path) {
			return true
		}
	}
	return false
}

func (a *Admin) protectExtension(path string) {
	if rt := a.routes[path]; rt != nil && rt.enabled != nil {
		panic("brume: cannot replace extension route " + path)
	}
}

func (s *SQLManagementStore) ExtensionPageEnabled(ctx context.Context, name string, revision int, p ExtensionPage) (bool, error) {
	var count int
	err := s.reader(ctx).QueryRowContext(ctx, s.dialect.Bind(`
 SELECT COUNT(*) FROM brume_extension_pages p JOIN brume_extensions e ON p.name=e.name
 WHERE p.name=? AND p.path=? AND p.title=? AND p.resource=? AND e.revision=? AND e.enabled=1`), name, p.Path, p.Title, p.Permission, revision).Scan(&count)
	return count == 1, err
}

// Imported menu IDs are recorded separately, never inferred from titles.
// A matching path in the host menu is a conflict, not an invitation to adopt it.
func (s *SQLManagementStore) syncExtensionPages(ctx context.Context, tx *sql.Tx, e Extension, current, target int) error {
	bind := s.dialect.Bind
	type entry struct {
		title, resource string
		menuID          int64
	}
	entries := map[string]entry{}
	rows, err := tx.QueryContext(ctx, bind("SELECT path,title,resource,menu_id FROM brume_extension_pages WHERE name=?"), e.Name)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var path string
		var it entry
		if err := rows.Scan(&path, &it.title, &it.resource, &it.menuID); err != nil {
			return err
		}
		entries[path] = it
	}
	if err := rows.Err(); err != nil {
		return err
	}
	previous := 0
	for _, p := range e.Pages {
		if p.included(current) {
			previous++
		}
	}
	if len(entries) != previous {
		return errors.New("extension page manifest changed")
	}
	for _, p := range e.Pages {
		installed := p.included(target)
		it, ok := entries[p.Path]
		if ok != p.included(current) {
			return errors.New("extension page path changed")
		}
		if ok {
			if it.title != p.Title || it.resource != p.Permission {
				return errors.New("extension page ownership conflict")
			}
			if installed {
				continue
			}
			// Uninstall detaches manually edited menu rows without deleting them.
			q := "DELETE FROM brume_menus WHERE parent_id IS NULL AND id=? AND path=? AND title=? AND resource=?"
			if s.dialect == sqlsource.MySQL {
				q = `DELETE FROM brume_menus WHERE parent_id IS NULL AND id=?
                    AND CAST(path AS BINARY)=CAST(? AS BINARY)
                    AND CAST(title AS BINARY)=CAST(? AS BINARY)
                    AND CAST(resource AS BINARY)=CAST(? AS BINARY)`
			}
			if _, err := tx.ExecContext(ctx, bind(q), it.menuID, p.Path, p.Title, p.Permission); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, bind("DELETE FROM brume_extension_pages WHERE name=? AND path=?"), e.Name, p.Path); err != nil {
				return err
			}
			continue
		}
		if !installed {
			continue
		}
		var count int
		if err := tx.QueryRowContext(ctx, bind("SELECT COUNT(*) FROM brume_menus WHERE path=?"), p.Path).Scan(&count); err != nil {
			return err
		}
		if count != 0 {
			return errors.New("extension menu path already in use")
		}
		q := bind("INSERT INTO brume_menus(title,path,resource) VALUES(?,?,?)")
		var id int64
		if s.dialect == sqlsource.Postgres {
			err = tx.QueryRowContext(ctx, q+" RETURNING id", p.Title, p.Path, p.Permission).Scan(&id)
		} else {
			var result sql.Result
			result, err = tx.ExecContext(ctx, q, p.Title, p.Path, p.Permission)
			if err == nil {
				id, err = result.LastInsertId()
			}
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, bind("INSERT INTO brume_extension_pages(name,path,title,resource,menu_id) VALUES(?,?,?,?,?)"), e.Name, p.Path, p.Title, p.Permission, id); err != nil {
			return err
		}
	}
	return nil
}
