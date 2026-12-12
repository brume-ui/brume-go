# brume-go

Go connector that serves [brume-ui](https://github.com/brume-ui/brume-ui) admin pages over Inertia,
the Go counterpart of brume-laravel. The core packages import the standard library only, and the
brume-ui frontend comes precompiled and embedded, so you don't need Node to use it.

Status: pre-release, batch G2 (grids). It speaks protocol schema `0.4.0` (UI `0.1.0-alpha.46`).

## Install

```sh
go get github.com/brume-ui/brume-go
```

Go 1.24 or newer.

## Quick start (net/http)

```go
admin, err := brume.New(brume.Config{
	Secret: []byte(os.Getenv("BRUME_SECRET")), // at least 32 random bytes
	Auth:   myAuthenticator{db},               // built-in login at /admin/login
})
if err != nil {
	log.Fatal(err)
}

mux := http.NewServeMux()
mux.Handle("/admin", admin)
mux.Handle("/admin/", admin)
log.Fatal(http.ListenAndServe(":8080", mux))
```

`*brume.Admin` is an `http.Handler`. Mount it on both the prefix and everything under it. It
serves its own frontend assets under `<prefix>/_brume/assets/`. A path such as `/adminx` is
outside the prefix and gets a plain 404.

### chi

```go
r := chi.NewRouter()
r.Handle("/admin", admin)
r.Handle("/admin/*", admin)
```

### gin

```go
r := gin.New()
r.Any("/admin", gin.WrapH(admin))
r.Any("/admin/*path", gin.WrapH(admin))
```

### fiber

```go
import "github.com/gofiber/fiber/v2/middleware/adaptor"

app := fiber.New()
app.All("/admin", adaptor.HTTPHandler(admin))
app.All("/admin/*", adaptor.HTTPHandler(admin))
```

Brume reads `r.URL.Path` as it arrives. Don't strip the prefix before handing the request over.

## Config reference

| Field | Default | Meaning |
| --- | --- | --- |
| `Prefix` | `"/admin"` | Where the admin lives; `"/"` mounts it at the root. |
| `AppName` | `"Brume"` | Name in the sidebar and the page title. |
| `LogoURL` | `""` | Logo image URL. |
| `Accent` | `"#0e7490"` | Accent colour, `#rrggbb`. |
| `MenuPosition` | `"side"` | `"side"` or `"top"`. |
| `SidebarCollapsible` | `true` | Whether the sidebar can collapse (`*bool`). |
| `Breadcrumbs` | `true` | Whether breadcrumbs are shown (`*bool`). |
| `Locale` | `"zh_TW"` | Default locale; must be in `Locales`. |
| `Locales` | `zh_TW, en, zh_CN` | Locales the language menu offers. |
| `Secret` | required | Session encryption key, at least 32 bytes. |
| `SecureCookies` | `false` | Always set `Secure` on cookies (it is set anyway for TLS requests). |
| `Auth` | | `auth.Authenticator` for the built-in login. |
| `CurrentUser` | | `func(*http.Request) (auth.User, bool)` when your app signs admins in. |
| `LoginURL` | | Your login page (required with `CurrentUser`). |
| `LogoutURL` | `""` | Host-owned mode: where `<prefix>/logout` sends the browser (with a GET) after clearing Brume's session; `LoginURL` when empty. |
| `LoginField` | `nil` | Changes the built-in login's first field, e.g. `&brume.LoginField{Type: "email"}`. |
| `Throttle` | in-memory | `auth.Throttle` for failed logins (built-in mode). |
| `Authorizer` | `auth.AllowAll` | Decides page and menu permissions. |
| `CSPNonce` | `nil` | `func(*http.Request) string` that returns the nonce for Brume's script and style tags. |
| `Logger` | `slog.Default()` | Where Brume logs. |

`brume.New` validates the config and returns an error when:

- `Secret` is shorter than 32 bytes;
- both `Auth` and `CurrentUser` are set, or neither is;
- `CurrentUser` is set without `LoginURL`;
- `Accent` isn't `#rrggbb`;
- `MenuPosition` isn't `"side"` or `"top"`;
- a locale in `Locales` isn't supported (`zh_TW`, `en`, `zh_CN`), or `Locale` isn't in `Locales`;
- `LoginField.Type` isn't `""`, `"text"` or `"email"`, or a text `LoginField` has no `Label`.

## Sign-in

Set exactly one of `Config.Auth` and `Config.CurrentUser`.

### Built-in login

Brume serves `<prefix>/login` and `<prefix>/logout` and keeps the signed-in user's id in its session.
You supply an `auth.Authenticator`:

```go
type Authenticator interface {
	Attempt(ctx context.Context, login, password string) (auth.User, error)
	Find(ctx context.Context, id string) (auth.User, error)
}
```

- `Attempt` refuses a sign-in with an error wrapping `auth.ErrInvalidCredentials`: a wrong login
  or password, or an account that may not sign in
  (`fmt.Errorf("%w: account disabled", auth.ErrInvalidCredentials)`). A `nil` user with a `nil`
  error is a refusal too. The admin sees the same "wrong username or password" text for every
  refusal, and each one counts towards the throttle.
- Any other `Attempt` error (the database is down, say) is a failure, not a refusal: Brume logs it
  at Error and answers the 500 page (a `500` `ErrorResponse` to a JSON client). It doesn't count
  towards the throttle.
- `Find` loads the user for each request. An error wrapping `auth.ErrUserNotFound`, or a `nil`
  user with a `nil` error, makes the request a guest. Any other error is logged and answered with
  the 500 page.
- A guest who opens an admin page is sent to the login page and comes back to that page after
  signing in. Only paths inside the prefix are honoured.
- **Throttling**: after 5 failed attempts for the same login and client IP, the admin waits 60
  seconds.
- **Input limits**: a login over 255 bytes or a password over 1024 bytes fails like a wrong
  password, without reaching `Attempt` or the throttle.

`cmd/brume-demo/users.go` is a complete SQLite and bcrypt example.

### Host-owned sign-in

If your app already has a login, set `CurrentUser` and `LoginURL`:

```go
brume.Config{
	Secret:      secret,
	CurrentUser: func(r *http.Request) (auth.User, bool) { return userFromMySession(r) },
	LoginURL:    "/login",
	LogoutURL:   "/logout",
}
```

Guests are redirected to `LoginURL`. A JSON request from a guest gets `401` instead.

Signing out: the UI's 登出 item always posts (an Inertia POST with Brume's CSRF token) to
`<prefix>/logout`, which Brume serves in both modes. In host-owned mode Brume clears its own
session there, then sends the browser to `LogoutURL` (or `LoginURL` when `LogoutURL` is empty)
with a full page load. **That request is a GET**, so `LogoutURL` must end your app's sign-in on a
GET. A signed-in GET of `<prefix>/logout` just goes back to the admin home page.

## Authorizer

```go
type Authorizer interface {
	Can(ctx context.Context, u auth.User, key, ability string) bool
}
```

A page registered with `brume.PermissionKey("reports")` needs `Can(ctx, u, "reports", "view")`.
Without it, the admin gets the 403 page, and menu links to the page are hidden. A `MenuItem`'s
`Permission` field hides the item itself. It is `key.ability`, split on the **last** dot, so the
key may contain dots; a value without a dot is a bare key meaning `key.view`. A group left with no
visible children is hidden too.

```go
admin.Menu(
	brume.MenuItem{Title: "Export", URL: "/reports/export", Permission: "reports.export"},
	// Can(ctx, u, "shop.orders", "refund"): the key is everything before the last dot.
	brume.MenuItem{Title: "Refunds", URL: "/refunds", Permission: "shop.orders.refund"},
	// A bare key: Can(ctx, u, "audit", "view").
	brume.MenuItem{Title: "Audit log", URL: "/audit", Permission: "audit"},
)
```

## Menu and custom pages

```go
admin.Page("/hello", "Hello", func(r *http.Request) (brume.PageNode, error) {
	return brume.Dashboard("Hello").
		Card("Hi", "A page registered from Go.").
		Card("Second card", "Dashboards hold several cards."), nil
})
admin.Page("/reports", "Reports", buildReports, brume.PermissionKey("reports"))

admin.Menu(
	brume.MenuItem{Title: "menu.dashboard", Icon: "layout-dashboard", URL: "/"},
	brume.MenuItem{Title: "Demo", Icon: "sparkles", Children: []brume.MenuItem{
		{Title: "Hello", Icon: "hand", URL: "/hello"},
		{Title: "Reports", Icon: "chart-bar", URL: "/reports"},
	}},
)
```

- Page URIs are relative to the prefix and match exactly, without parameters.
- The build func returns the page or an error. Return `brume.ErrNotFound` for the 404 page and
  `brume.ErrForbidden` for the 403 page (wrapped errors count too, e.g.
  `fmt.Errorf("order %d: %w", id, brume.ErrNotFound)`). Any other error is logged and answered
  with the 500 page; its text never reaches the browser.
- The title (second argument) names the page in the breadcrumbs when the menu has no item for it.
  It may be an i18n key, like menu titles.
- `admin.Home(build)` replaces the default welcome dashboard.
- Menu titles may be i18n keys such as `menu.dashboard`. Icons are kebab-case lucide names.
- Any other path under the prefix shows the 404 page inside the shell.
- A panic in a page shows the 500 page and is logged.
- `auth.UserFrom(r.Context())` returns the signed-in user inside a build func.

## Grids

`admin.Grid(uri, title, build, opts...)` registers a list page. `build` runs on every request,
for the page and for its endpoints, and declares the grid on a fresh `*grid.Grid`. The rows come
from a `source.DataSource`; `sqlsource` is the one that ships, over a `database/sql` table.

```go
import (
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

admin.Grid("/orders", "Orders", func(r *http.Request, g *grid.Grid) error {
	src := sqlsource.New(db, sqlsource.Postgres, "orders")
	g.Source(src).
		DefaultSort("created_at", true).
		QuickSearch("Order number or customer", "number", "customer").
		PerPage(15, 15, 50, 100).
		Deletable().
		Exportable("") // "Orders-2026-12-12-093000.xlsx"

	paid := grid.Option{Value: "paid", Label: "Paid"}
	shipped := grid.Option{Value: "shipped", Label: "Shipped"}
	g.Column("number", "Number").Primary().Hideable(false)
	g.Column("customer", "Customer")
	g.Column("amount", "Amount").Numeric().Sortable()
	g.Column("status", "Status").
		Label("", grid.LabelOption{Value: "paid", Label: "Paid", Tone: "info"},
			grid.LabelOption{Value: "shipped", Label: "Shipped", Tone: "accent"}).
		Editable(grid.SelectEditor(paid, shipped))

	g.Filters(func(f *grid.Filters) {
		f.Equal("status", "Status").Select(paid, shipped)
		f.Like("customer", "Customer")
		f.Between("amount", "Amount").Number()
	})

	g.RowAction("ship", "Ship").Icon("truck").Exposed().
		Visible(func(row source.Record) bool { return row["status"] == "paid" }).
		Handle(func(ctx context.Context, c *grid.ActionCall) (*grid.Feedback, error) {
			for _, k := range c.Keys {
				if err := src.Update(ctx, k, source.Record{"status": "shipped"}); err != nil {
					return nil, err
				}
			}
			return grid.Toast("success", "Shipped").Refresh(), nil
		})
	return nil
}, brume.PermissionKey("orders"))
```

- The page answers at `<prefix>/orders`; its endpoints live under `<prefix>/orders/_brume`:
  `POST actions/{action}`, `PATCH cells/{id}` (inline edits) and `GET export`.
- With `PermissionKey("orders")` the page and its endpoints need `orders.view`. Actions need
  `orders.update` (or the ability `Permission(...)` names, e.g. `orders.refund`), the built-in
  delete `orders.delete`, inline edits `orders.update` and the export `orders.export`. Anything
  the user may not do is left off the page, not shown disabled.
- Without `PermissionKey` the page and its endpoints need no `view` check, but the other
  abilities are still asked of your `Authorizer`, with an empty key: `Can(ctx, u, "", "delete")`,
  `Can(ctx, u, "", "export")`, `Can(ctx, u, "", "update")` or the action's own ability. The
  default `auth.AllowAll` allows them all; an `Authorizer` that refuses unknown keys hides them.
- Actions, inline edits and deletes look rows up in the source itself, without the page's search,
  filters or paging. `sqlsource.Scope` is the security boundary: its WHERE fragments are added to
  every query, lookup, update and delete.
- The column, sort, search and filter field names are Go strings you write; none comes from the
  request. `sqlsource` panics on a name that isn't `name` or `table.name`, and binds every value
  as a placeholder. The key (`Key`, `StringKey`) and `Columns` take bare column names only (rows
  are read back keyed by column name); `table.name` is for conditions, search and sort fields.
- Hidden columns are remembered in the browser per `gridId`, which defaults to the page path
  without its slashes, prefix included (`admin/orders`; `admin` for a grid at `/`, and `home` for
  a grid at `/` with `Prefix: "/"`). Moving the page or changing `Prefix` changes it and resets
  everyone's hidden columns; set `g.ID(...)` to keep it.
- A grid at `/` serves its endpoints at `<prefix>/_brume/...` (`/_brume/...` with `Prefix: "/"`).

Behaviour worth knowing:

- **Export is Excel (`.xlsx`)**, written by the standard library and streamed in chunks of 500
  rows. Strings are written as text cells, so a value such as `=SUM(A1)` is never a formula;
  numbers stay numbers. There is no CSV export.
- **`DataSource.Delete(ctx, keys)` returns `(int, error)`**: how many rows went. The page's
  "deleted n rows" toast reports that number.
- **QuickSearch fields must be text columns on PostgreSQL.** The search is
  `lower(field) LIKE lower(?)`, and PostgreSQL has no `lower(integer)`, so a numeric or date
  field there fails the query (brume-laravel has the same caveat). SQLite and MySQL convert.
- **Remote filter options and action forms come in G3.** A filter's options are fixed when the
  grid is declared (read them from your database in `build`, as the demo's 商品 分類 filter
  does), and an action runs without asking for input beyond its confirmation.
- **`Admin.Grid` is the API for now.** A `Resource` that bundles the list with create and edit
  forms comes in G3.

### sqlsource and databases

`sqlsource.New(db, dialect, table, opts...)` takes a `*sql.DB` you opened with the driver of your
choice (`sqlsource.SQLite`, `sqlsource.Postgres` or `sqlsource.MySQL`); the library imports no
driver. MySQL needs nothing special: any DSN works, `clientFoundRows` included or not, and string
keys compare exactly even under case-insensitive collations (for `Find` and `Query`). `Delete`
with string keys on MySQL matches by the column's collation, so `Delete(ctx, []string{"ABC"})`
also removes the row `abc`. Grids are safe, since they look every key up exactly before deleting;
code that calls `Delete` directly should do the same. Options: `Key("field")` (integer
key, default `id`), `StringKey("field")`, `Columns(...)` and `Scope(func(*sqlsource.Select))`.

The database tests live in the nested module `dbtest/`, so the drivers stay out of this module's
`go.mod`. SQLite always runs; PostgreSQL and MySQL run when `BRUME_TEST_PG_DSN` and
`BRUME_TEST_MYSQL_DSN` are set (with `BRUME_TEST_REQUIRE_DBS=1`, as in CI, a missing DSN fails
instead of skipping):

```sh
cd dbtest
BRUME_TEST_PG_DSN='postgres://postgres:brume@127.0.0.1:5432/postgres?sslmode=disable' \
BRUME_TEST_MYSQL_DSN='root:brume@tcp(127.0.0.1:3306)/brume' \
go test ./...
```

CI's `databases` job runs them against PostgreSQL 17 and MySQL 8.4. `dbtest` also renders the
brume-laravel parity grids and compares their envelopes with the ones Laravel wrote.

## Demo

```sh
cd cmd/brume-demo
go run . -demo     # http://127.0.0.1:8141/admin  admin / admin-password
```

The demo needs Go 1.26 or newer (its own `go.mod`; the library itself needs 1.24). It is a
separate module, so its dependencies (chi, SQLite, bcrypt) stay out of this module.
`-demo` uses a fixed, public secret. Without it, the demo requires `BRUME_SECRET`. `-db file.db`
keeps the database; otherwise each run starts fresh in a temporary directory. The disabled account
`blocked` / `blocked-password` shows the refused-login path.

The 資料 menu group has two grids on the demo's SQLite, with the rows brume-laravel's workbench
seeds: 訂單 (`orders.go`: 60 orders, filters, a scope and a selector, inline status edits,
標記出貨 / 退款 actions that update the rows, delete and Excel export) and 商品 (`products.go`:
30 of the workbench's 64 products, DEMO-030 being the bundle, a 上架 switch, the 分類 filter
read from `product_categories`, and batch actions). The 本月 scope means the month of the
newest order, so the seeded data never leaves it empty.

The Playwright suite in `e2e/` builds and starts the demo itself:

```sh
pnpm --dir e2e install
pnpm --dir e2e exec playwright test --grep-invert @visual
```

Screenshot tests (`@visual`) compare against Linux baselines. Those are generated only by the CI
workflow's `update-snapshots` dispatch.

## Security notes

- **Secret**: `Config.Secret` must be at least 32 random bytes, e.g. `openssl rand -base64 48`.
  Keep it out of source control. Changing it signs everyone out.
- **Cookies**: the session is a stateless AES-256-GCM encrypted cookie (`brume_session`). It is
  HttpOnly and SameSite=Lax, scoped to the prefix, and Secure on TLS requests or with
  `SecureCookies`. Behind a TLS-terminating proxy, set `SecureCookies: true`.
- **Session lifetime is idle-only**: the session lasts 120 minutes from the last request and has
  no absolute cap. Because it is stateless, logout clears the browser's cookie but can't revoke a
  copy of the cookie on the server. A copied cookie stays valid until it goes idle, or until you
  rotate `Secret`.
- **CSRF**: every request except GET, HEAD and OPTIONS must carry the session's token: the
  `XSRF-TOKEN` cookie's value in the `X-XSRF-TOKEN` header (the brume-ui frontend does this), or,
  for a plain form post (`application/x-www-form-urlencoded` or `multipart/form-data`), a
  `_token` field. A missing or mismatched token gets `419`: the expired page, or an
  `ErrorResponse` for a JSON client.
- **Caching**: every Brume page and JSON answer is sent with `Cache-Control: no-cache, private`.
  The hashed frontend assets are cached for a year.
- **Client IP**: Brume uses the host part of `r.RemoteAddr` and never trusts `X-Forwarded-For`.
  Behind a reverse proxy, set `RemoteAddr` from the proxy's header in your own middleware.
  Otherwise every admin shares the proxy's address, and its throttle.
- **Throttle scope**: the default limiter is in memory, per process. If you run several instances,
  supply a shared one (Redis or your database) through `Config.Throttle`, which implements
  `auth.Throttle` (`TooMany`, `Hit` and `Clear`, each taking a `context.Context` and returning an
  error). A throttle that fails fails closed: an error from `TooMany` or `Hit` is logged and
  answered with the 500 page, and the password isn't tried after a `TooMany` error. An error from
  `Clear` is only logged.
- **CSP**: `CSPNonce` puts a nonce on Brume's script and stylesheet tags. Under a strict CSP, the
  500 page shown after a panic has no nonce (Brume calls no host callback while rendering it), so
  the browser blocks its scripts and the page stays blank. The status is still `500`.
- **Timing**: an `Authenticator` should run a dummy password hash when the login doesn't exist,
  so unknown logins take as long as wrong passwords. Brume adds no padding.
- **Remember me**: the login form's `remember` box is accepted and ignored in G1. A sign-in
  lasts as long as the session.

## Not in G2 yet

G2 adds grids and `sqlsource` to the G1 foundation (shell, menu, sign-in, permissions, dashboards
and error pages). Not built yet:

- Forms (create and edit, validation, fields) and a `Resource` that ties them to a grid, in G3.
- Action forms (`form()` inputs on an action), in G3.
- Remote filter options and the `_brume/options` endpoint; `selectTable` filters, in G3.
- Quick-create rows.
- Ordering and trees (drag to reorder).
- Toolbar widgets and row tools.
- Column groups and combined headers; filters in column headers.
- Callback filters (`where`, `whereBetween`); `day`, `month`, `year`, `findInSet` and `json` filters.
- Checkbox, tags, switch-group and custom inline editors.
- The operation log.
- File and image uploads, in G3.
- Remember-me logins.

## Licence

MIT. See [LICENSE](LICENSE).
