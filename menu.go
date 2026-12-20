package brume

import (
	"context"
	"regexp"
	"strings"

	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/i18n"
)

// MenuItem is one entry of the admin menu. URL is relative to the prefix
// ("/" is the home page) unless it is absolute (scheme:// or //). Title may be
// an i18n key such as "menu.dashboard".
//
// Permission, when set, is what the user needs to see the item, as
// "<key>.<ability>" split on the last dot: "reports.export" asks the
// Authorizer for ("reports", "export") and "shop.orders.refund" for
// ("shop.orders", "refund"). A value without a dot is a bare key meaning
// "<key>.view". A link to a page registered with PermissionKey also needs
// "<key>.view". A group left without children is hidden.
type MenuItem struct {
	Title, Icon, URL, Permission string
	Children                     []MenuItem
}

// Menu replaces the admin menu. Without a call the menu holds the dashboard link only.
func (a *Admin) Menu(items ...MenuItem) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for path, rt := range a.routes {
		if rt.enabled != nil && menuHasPath(items, path) {
			panic("brume: duplicate extension menu " + path)
		}
	}
	a.menu = items
}

var absoluteURL = regexp.MustCompile(`(?i)^([a-z][a-z0-9+.-]*:)?//`)

// menuFor returns the normalized (prefixed, translated) items u may see, as
// brume-laravel's Support\Menu. A guest gets no menu.
func (a *Admin) menuFor(ctx context.Context, u auth.User, locale string) []map[string]any {
	if u == nil {
		return []map[string]any{}
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	items := a.menu
	if a.management != nil {
		items = append(append([]MenuItem{}, items...), a.management.items(ctx, a)...)
	}
	return a.visibleItems(ctx, u, locale, items)
}

func (a *Admin) visibleItems(ctx context.Context, u auth.User, locale string, items []MenuItem) []map[string]any {
	out := []map[string]any{}
	for _, it := range items {
		if it.Permission != "" {
			key, ability := splitPermission(it.Permission)
			if !a.authorizer.Can(ctx, u, key, ability) {
				continue
			}
		}
		node := map[string]any{"title": i18n.T(locale, it.Title, nil)}
		if it.Icon != "" {
			node["icon"] = it.Icon
		}
		if it.URL != "" {
			if absoluteURL.MatchString(it.URL) {
				node["url"] = it.URL
			} else {
				if rt := a.pageAt(routeKey(it.URL)); rt != nil && ((rt.enabled != nil && !rt.enabled(ctx)) || rt.permission != "" && !a.authorizer.Can(ctx, u, rt.permission, "view")) {
					continue
				}
				node["url"] = a.url(it.URL)
			}
		}
		if len(it.Children) > 0 {
			children := a.visibleItems(ctx, u, locale, it.Children)
			if len(children) == 0 {
				if it.URL == "" {
					continue
				}
			} else {
				node["children"] = children
			}
		}
		out = append(out, node)
	}
	return out
}

func splitPermission(p string) (key, ability string) {
	if i := strings.LastIndexByte(p, '.'); i > 0 {
		return p[:i], p[i+1:]
	}
	return p, "view"
}

// breadcrumbs is the home crumb followed by the menu path to the item whose
// url equals path. Without one it is the menu path to the longest url prefix
// (home excluded), followed by a crumb for the registered page's title when
// it has one. Empty on the home page and on pages neither reaches.
func (a *Admin) breadcrumbs(items []map[string]any, path, locale string) []map[string]string {
	home := a.homeURL()
	path = "/" + strings.Trim(path, "/")
	out := []map[string]string{}
	if path == home {
		return out
	}
	trail := a.findTrail(items, path, true)
	if trail == nil {
		trail = a.findTrail(items, path, false)
		if title := a.pageTitle(path); title != "" {
			trail = append(trail, map[string]any{"title": i18n.T(locale, title, nil), "url": path})
		}
	}
	if trail == nil {
		return out
	}
	homeCrumb := map[string]any{"title": i18n.T(locale, "menu.home", nil), "url": home}
	if h := a.findTrail(items, home, true); h != nil {
		homeCrumb = h[len(h)-1]
	}
	for _, it := range append([]map[string]any{homeCrumb}, trail...) {
		c := map[string]string{"title": it["title"].(string)}
		if u, ok := it["url"].(string); ok {
			c["url"] = u
		}
		out = append(out, c)
	}
	return out
}

func (a *Admin) findTrail(items []map[string]any, path string, exact bool) []map[string]any {
	var best []map[string]any
	for _, it := range items {
		u, hasURL := it["url"].(string)
		if hasURL && u == path {
			return []map[string]any{it}
		}
		if !exact && hasURL && u != a.homeURL() && strings.HasPrefix(path, strings.TrimRight(u, "/")+"/") {
			best = longerTrail(best, []map[string]any{it})
		}
		children, _ := it["children"].([]map[string]any)
		if sub := a.findTrail(children, path, exact); sub != nil {
			cand := append([]map[string]any{it}, sub...)
			if exact {
				return cand
			}
			best = longerTrail(best, cand)
		}
	}
	return best
}

func longerTrail(cur, cand []map[string]any) []map[string]any {
	if cur == nil {
		return cand
	}
	last := func(t []map[string]any) int { u, _ := t[len(t)-1]["url"].(string); return len(u) }
	if last(cand) > last(cur) {
		return cand
	}
	return cur
}

// pageTitle is the title the page registered at the request path was given
// ("" for none).
func (a *Admin) pageTitle(path string) string {
	rest, ok := a.within(path)
	if !ok {
		return ""
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if rt := a.pageAt(normalizeURI(rest)); rt != nil {
		return rt.title
	}
	return ""
}

// routeKey is the route a relative menu url leads to, without query or fragment.
func routeKey(u string) string {
	if i := strings.IndexAny(u, "?#"); i >= 0 {
		u = u[:i]
	}
	return normalizeURI(u)
}
