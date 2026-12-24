# brume-go

Go connector that serves [brume-ui](https://github.com/brume-ui/brume-ui) admin pages over Inertia,
the Go counterpart of brume-laravel. The core packages import the standard library only, and the
brume-ui frontend comes precompiled and embedded, so you don't need Node to use it.

Status: pre-release. It speaks protocol schema `0.4.0` (UI `0.1.0-alpha.55`).

## Install

This local candidate has no published tag. Extract the archive beside your
project and use the local module. See [both module paths](#local-alpha14-adapter-changes)
for the optional GORM integration.

```sh
go mod edit -require=github.com/brume-ui/brume-go@v0.1.0-alpha.18
go mod edit -replace=github.com/brume-ui/brume-go=../brume-go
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
| `Storage` | `nil` | `upload.Storage` for the files of image and file fields, e.g. `upload.Local{Dir, BaseURL}`. Required once a form has an upload field. |
| `UploadTemp` | `<os.TempDir>/brume-uploads-<hash of Secret>` | Private directory (created `0700`) where uploads wait for their form's save. |
| `UploadTTL` | `24h` | How long an uploaded file waits for the save (its token's lifetime). |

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

- Page URIs are relative to the prefix. `Page` matches exactly. Use `PagePattern` for a detail page.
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

### Custom reports and detail pages

Import `github.com/brume-ui/brume-go/page` alongside `brume`. This example uses the default prefix.

```go
admin.Page("/reports", "Reports", func(r *http.Request) (brume.PageNode, error) {
    return brume.CustomPage("Reports",
        page.Row(
            page.Column(4, page.Stat("total", "Total", 12)),
            page.Column(8, page.Line("trend", "Trend", "day",
                []page.Series{{Key: "count", Label: "Count"}},
                []map[string]any{{"day": "Mon", "count": 5}, {"day": "Tue", "count": 7}}))),
        page.Table([]page.Header{{Key: "report", Label: "Report"}},
            []map[string]any{{"report": page.Link("Weekly", "/admin/reports/week")}}),
    ), nil
}, brume.PermissionKey("reports"))

admin.PagePattern("/reports/{id}", "Report", func(r *http.Request) (brume.PageNode, error) {
    if r.PathValue("id") != "week" {
        return nil, brume.ErrNotFound
    }
    return brume.CustomPage("Weekly", page.Stat("weekly", "Weekly", 12)), nil
}, brume.PermissionKey("reports"))
```

A pattern ends with one named segment following a literal prefix. Two patterns with the
same prefix are ambiguous and registration panics. Literal paths and built-in endpoints
take precedence. Authorize each detail page independently. Use a unique lowercase metric
key per page (letters, digits and hyphens). Use `page.MetricError("stat", "total", "Total")`
to display a failed card while keeping the rest of the page available.

### Per-admin frontend

To use `page.Component("History", props)`, register History in your own copy of
`frontend/src/components.ts`. Build that frontend with the pinned lockfile, keeping the
Vite entry `src/app.tsx`. Supply only the public build output to `Config.Frontend`.
For example, use `//go:embed all:dist` on an `embed.FS` and pass the result of
`fs.Sub(files, "dist")`. The all: prefix includes `.vite/manifest.json`. Each Admin uses
its own asset files, tags and Inertia version. Leaving Frontend nil uses the bundled UI.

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

### Full forms in row and toolbar dialogs

Use a Resource with `DialogFormTools` for a single-record action that needs
remote options, uploads, a repeater or a relation picker. For example, the
demo's `/product-materials` list uses a full create form and a focused edit
form for the cover image, category and FAQ rows.

```go
admin.Resource("/product-materials", "商品素材", materials,
    brume.PermissionKey("products"),
    brume.DialogFormTools("materials", "維護素材", "完整新增商品"))
```

- The row key, row label and toolbar label replace the usual edit and create
  links. Both entry points use the schema 0.4.0 `dialogForm` and derive local
  URLs from the Resource and configured admin prefix. Omit both row strings
  or the toolbar label to hide that entry. Use permissions to restrict routes.
- The list requires view permission. Opening a form, querying remote options,
  uploading and saving require create or update permission. Edit checks the
  scoped record and `EditableRows`. The form request uses `X-Brume-Form: 1`;
  the response varies on this header. The toolbar creates by POST and a row
  updates by PUT. A normal success closes the dialog and reloads the list.
- A 422 keeps the dialog open and maps errors to paths such as
  `faqs.0.question`. Temporary uploads stay available for a retry on that
  form and record. Cancel sends no save request. Schedule `Admin.CleanUploads`
  to remove abandoned uploads after `UploadTTL`. Successful saves consume
  tokens. Use a transactional source for rollback and file cleanup.
- Call `f.CheckDialogForm()` to preflight a declaration. Steps require a page.
  `Action.Form` (including batch actions) and `QuickCreate` keep their flat
  `PlainFieldDef` checks. Declaring complex controls there panics.

Behaviour worth knowing:

- **Export is Excel (`.xlsx`)**, written by the standard library and streamed in chunks of 500
  rows. Strings are written as text cells, so a value such as `=SUM(A1)` is never a formula;
  numbers stay numbers. There is no CSV export.
- **`DataSource.Delete(ctx, keys)` returns `(int, error)`**: how many rows went. The page's
  "deleted n rows" toast reports that number.
- **QuickSearch fields must be text columns on PostgreSQL.** The search is
  `lower(field) LIKE lower(?)`, and PostgreSQL has no `lower(integer)`, so a numeric or date
  field there fails the query (brume-laravel has the same caveat). SQLite and MySQL convert.
- **Remote filter options**: `f.Equal("customer", "Customer").RemoteSelect(src, "customer",
  "customer")` searches a `source.OptionSource` on the server as the user types, through
  `GET <page>/_brume/options/{filter key}` (needs `view`). Fixed options can still be read from
  your database in `build`, as the demo's 商品 分類 filter does.
- **Action forms**: `g.RowAction(...).Form(fields, title, submitLabel)` asks for input in a dialog
  before the action runs. The input is validated as a form save is (a 422 names the fields), and
  the handler gets it as `ActionCall.Input`. Action forms are flat: no layout, uploads, dotted
  names or remote options. A field's `Default` is where the dialog starts, and it is posted when
  the user leaves the field alone: `f.Switch("notify", "Notify the customer").Default(true)` opens
  switched on and sends `"notify": true`. The server adds no defaults of its own to the input.
- **Confirm texts take placeholders**, which the page fills in:
  - `{count}` is the number of rows the action runs on, wherever the action is declared.
  - `{label}` is the row's label: the plain text of its `Primary` column (else the first column),
    or `#<id>`.
  - `{row.<key>}` is that row's `<key>` value as plain text, the value the server sent: a
    server-side `Display` result is what is sent, but the page's own displays (`Label` and badge
    mappings, number, currency and date formats) are not applied. A `Label` column `status`
    shows 已付款, yet `{row.status}` gives `paid`; `{label}` is plain text in the same way.

  `{label}` and `{row.<key>}` are filled only for a row action run on one row; on a batch
  action or a tool they stay as written. An unknown `<key>` also stays as written, so a typo
  shows on the page. The texts are filled in one pass: a row value that itself contains
  `{count}` is shown as is.
- **Two buttons for one flag**: declare two row actions, `Exposed()`, with `Visible` on the same
  flag, so each row shows the one that applies, each with its own confirm:

  ```go
  // The driver decides the type of a stored flag (int64, bool, []byte, string), so compare
  // loosely; the demo's isPublished does the same.
  published := func(row source.Record) bool {
  	switch v := row["is_published"].(type) {
  	case bool:
  		return v
  	case int64:
  		return v != 0
  	case string:
  		return v == "1" || v == "t" || v == "true"
  	case []byte:
  		return string(v) == "1"
  	}
  	return false
  }
  g.RowAction("unpublish_row", "Unpublish").Icon("eye-off").Danger().Exposed().
  	Visible(published).Confirm("Unpublish {label}?", "", "").Handle(publish(false))
  g.RowAction("publish_row", "Publish").Icon("eye").Exposed().
  	Visible(func(row source.Record) bool { return !published(row) }).
  	Confirm("Publish {label}?", "", "").Handle(publish(true))
  ```

  A request that posts the hidden one anyway (`publish_row` on a published row) is refused with
  403 and runs nothing.
- **Handlers run in a transaction** when the grid's Source implements `source.Transactor`
  (`sqlsource` does): a returned error rolls back, a `*page.ValidationError` becomes a 422 with
  its own keys.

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

## Forms and Resources

`admin.Resource(uri, name, res, opts...)` registers a list with create and edit forms over one
`source.DataSource`, as brume-laravel's `Resource`. `res` implements three methods, each called
on every request:

```go
import (
	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/page"
)

type orders struct{ db *sql.DB }

func (o orders) Source(r *http.Request) source.DataSource {
	return sqlsource.New(o.db, sqlsource.Postgres, "orders")
}

// Grid declares the list; its Source is already set.
func (o orders) Grid(r *http.Request, g *grid.Grid) error {
	g.Deletable() // a Resource's rows are deletable only when the Grid says so
	g.Column("number", "Number").Primary()
	g.Column("customer", "Customer")
	g.QuickCreate(func(f *form.Form) {
		f.Text("customer", "Customer").Required().MaxLength(50)
	})
	return nil
}

// Form declares the create and edit form; f.Record() is the record edited, nil on create.
func (o orders) Form(r *http.Request, f *form.Form) error {
	f.Presentation("modal").RecordLabel(func(rec source.Record) string { return fmt.Sprint(rec["number"]) })
	f.Text("customer", "Customer").Required().MaxLength(50)
	f.Currency("amount", "Amount").Required().Min(0).Default(nil)
	f.Select("status", "Status").Options(form.Option{Value: "paid", Label: "Paid"}).Required()
	f.Saving(func(ctx context.Context, rec source.Record, values map[string]any) (*page.Feedback, error) {
		if rec["id"] == nil { // a new record: set what the form does not ask for
			rec["number"] = newOrderNumber()
		}
		return nil, nil
	})
	return nil
}

admin.Resource("/orders", "Order", orders{db: db}, brume.PermissionKey("orders"))
```

A Resource may also implement `Creatable(r *http.Request) bool`: `false` hides the create
button and quick create, and answers 404 to the create form and to every new-record save.

**Routes**, under `<prefix>/orders`:

| Route | What | Ability |
| --- | --- | --- |
| `GET /orders` and its `_brume/...` grid endpoints | the list, as `Admin.Grid` | `view` (+ the grid's own) |
| `GET /orders/create` | the create form | `create` |
| `POST /orders` | save a new record | `create` |
| `GET /orders/{id}/edit` | the edit form | `update` |
| `PUT /orders/{id}` | save the record | `update` |
| `GET /orders[/{id}]/_brume/form-options?field=…` | a remote field's choices | `view` |
| `POST /orders[/{id}]/_brume/upload` | a file for an image or file field | `create` / `update` |
| `POST /orders/_brume/quick-create` | a quick-create row | `create` |

With `PermissionKey("orders")` every route also needs `orders.view`. Without a key the view
check is skipped, but `create` and `update` are still asked of the `Authorizer` with an empty key.
What the user may not do is left off the page: no create button or quick create without
`create`, no edit links without `update`, and the after-save choices lose what is not allowed.

A form opens as a page, or, for a request with the `X-Brume-Form: 1` header (the list's dialogs),
as JSON `{schemaVersion, page}`. Presentation `auto` (the default) is a page once the form has
three sections or more than 16 fields, a modal otherwise.

**Fields** (`f.Text`, `Textarea`, `Email`, `URL`, `Password`, `Hidden`, `Display`, `IDField`,
`Number`, `Decimal`, `Currency`, `Date`, `Datetime`, `DateRange`, `DatetimeRange`, `Select`,
`MultipleSelect`, `Radio`, `Checkbox`, `Switch`, `Tags`, `Image`, `File`, `MultipleImage`,
`MultipleFile`), layout (`Section`, `Fieldset`, `Row`, `Columns`, `Tabs`), `ShowWhen` with
`form.Eq`/`Ne`/`In` over `form.Root(...)` paths, rules (`Required`, `MinLength`, `MaxLength`,
`Min`, `Max`, `Pattern`, `Unique`, `Rules`), `ReadOnly`/`ReadOnlyWhen`, and remote selects
(`Select(...).Remote(src, nil)` over a `source.OptionSource`, with `Depth` for trees). Field,
column, option and search names are Go strings you write; none comes from the request, and only
declared, editable, shown fields are written. The G4a fields and form nodes are in
[More fields](#more-fields).

**Hooks**: `Submitted` (before validation), `Saving` (after validation, before the write; it may
change the record and the values, which are validated again), `Saved` (after the write), and
`Deleting`/`Deleted` (around the list's delete). A hook that returns a `*page.ValidationError`
(`page.Invalid("total", "…")`) is answered as a 422 with those keys; a returned `*page.Feedback`
cancels the save or delete and is shown instead (from `Saved` it is merged into the success
answer); any other error is logged and answered with a 500.

**Transactions**: when the Source implements `source.Transactor` (`sqlsource` does), each save,
quick create, delete and action handler runs in one transaction: `Find` re-reads the edited
record with `FOR UPDATE` (PostgreSQL, MySQL), every `sqlsource` call made with the hook's `ctx`
joins it, and a nested `InTx` joins the outer one (there are no savepoints). A Source without it
runs the same steps without a transaction, and a failure part way leaves what was already
written.

**Uploads**: an `Image` or `File` field needs `Config.Storage`. The browser sends the file to
`_brume/upload` first; it waits in `Config.UploadTemp` under a random name, with a signed token
that binds the user, form, field and record. The save that carries the token moves the file to
the Storage as `brume/<formId>/<uuid>.<ext>` (the extension of the sniffed type, never the
client's) and writes that path to the column. A replaced or deleted record's old files are
deleted after the commit.

```go
admin, err := brume.New(brume.Config{
	// ...
	Storage: upload.Local{Dir: "/var/lib/app/uploads", BaseURL: "/uploads"},
})
// Your app serves Dir at BaseURL: files only (a directory listing would name every stored
// file), with nosniff.
files := http.StripPrefix("/uploads/", http.FileServer(http.Dir("/var/lib/app/uploads")))
mux.HandleFunc("GET /uploads/", func(w http.ResponseWriter, r *http.Request) {
	if strings.HasSuffix(r.URL.Path, "/") {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	files.ServeHTTP(w, r)
})
```

The public storage example above serves files directly. Anyone with a URL
can fetch one. For authorization on every download, use private storage.

#### Private uploads across nodes

Every node needs the same secret, prefix, clock settings, upload TTL, access
policies, transactional resource database and SQL draft store. Mount a trusted
shared POSIX directory outside the web root with atomic rename and consistent
modification times. Use one dedicated root per admin. Keep the directories
private and allow access only to the service account.

```go
drafts := brume.SQLDraftStore{DB: db, Dialect: sqlsource.Postgres}
if err := drafts.Migrate(ctx); err != nil { return err }
cfg.DraftStore = drafts
cfg.PrivateUploads = &brume.PrivateUploads{
    Dir: "/srv/shop/shared/private",
    // Optional separate backend. Otherwise objects go in Dir/files.
    Objects: upload.Local{Dir: "/srv/shop/private-objects"},
    CanDownload: func(ctx context.Context, u auth.User, key string) bool {
        var allowed bool
        err := db.QueryRowContext(ctx,
            "SELECT EXISTS (SELECT 1 FROM items WHERE cover=$1 AND owner_id=$2)",
            key, u.ID()).Scan(&allowed)
        return err == nil && allowed
    },
    // Optional scanner, in addition to built-in size and type checks.
    Validate: scanFile, // func(context.Context, string, io.Reader) error
}
```

- Leave `Storage` and `UploadTemp` unset. Provision the optional independent
  object directory with mode 0700, or implement `upload.PrivateStorage`
  (`Storage` plus `Open(context.Context, string) (io.ReadCloser, error)`).
  Keep the backend private, make Delete idempotent and clean up incomplete
  writes if Put fails. Brume always generates an authenticated
  `<prefix>/_brume/files/...` URL. The mandatory download policy receives
  the current user and a relative key. Check live record ownership and
  grants before returning true. Responses use `private, no-store`.
- Node A writes to `Dir/upload-temp` after size and MIME checks. A scanner
  error rejects the upload. The sealed token binds a SHA-256 digest to the
  user, form slot and record. Private mode verifies the bytes on preview,
  draft restoration or renewal, and again after claiming the file for save.
  Legacy tokens without a digest need a fresh upload. Node B can save a
  stepped form draft, reload the edit page and submit the renewed token
  under `page.draft.uploads`. A claim can be consumed only once.
- Rollback deletes the new object and releases the claim for retry.
  Failed object deletions leave signed retry markers under `Dir/delete-retry`.
  Run `admin.CleanUploads(ctx)` and `admin.CleanDrafts(ctx)` on a schedule,
  alert on errors, and drain retries before rotating secrets or replacing
  the backend. Upload traffic alone only sweeps temporary files. Reconcile
  orphan objects after a crash between storage and SQL writes. Brume never
  deletes an unreferenced final object based solely on its age.
- `NewProfiles` uses private storage automatically. ProfileConfig accepts
  `ValidateUpload` and a supplementary `CanDownload` after `profile_files.view`.
  Run `cd dbtest && go test -race -run '^(TestSharedPrivateUploads|TestProfiles)$' .`
  for independent handlers, SQL pools and shared disk tests.

**Cleaning temp uploads**: files that were uploaded but never saved stay in `UploadTemp` until
`admin.CleanUploads(ctx)` deletes those older than `UploadTTL`. Upload requests also sweep at
most once an hour, but a quiet admin never sweeps, so schedule it:

```go
go func() {
	for range time.Tick(time.Hour) {
		if err := admin.CleanUploads(ctx); err != nil {
			slog.Error("clean uploads", "err", err)
		}
	}
}()
```

Behaviour worth knowing:

- **Forms answer JSON, never redirects.** A save is a JSON 200 (`FormSubmitResponse`: id,
  feedback and the list/edit/create URLs the after-save choice uses) or a JSON 422
  `ErrorResponse`, as brume-laravel's. There is no session flash, no old input and no Inertia
  `errors` bag. Save bodies are JSON only (`{"values": {...}}`).
- **There is no `DELETE` route.** Deleting is the list's delete action, and a Resource's list has
  it only when its `Grid` calls `g.Deletable()` (brume-laravel's Resource deletes by default).
  It runs the form's `Deleting`/`Deleted` hooks for every row in one transaction, and deletes the
  rows' stored files after the commit.
- **Quick create and action forms** use the same fields, validation and save machinery as forms.
  Quick create saves through the Resource's create save with the quick form's own hooks (declare
  `f.Saving` inside `QuickCreate` too when new records need values the form does not ask for).
- **Input is trimmed, and blanks are null.** Every string in a form or action input is trimmed,
  passwords included, and `""` becomes `null`, recursively (what Laravel's default
  `TrimStrings` and `ConvertEmptyStringsToNull` middleware do). A host cannot opt out in this
  version.
- **Passwords need a hash function.** `f.Password(...).Hash(func(string) (string, error))` stores
  `Hash(value)` and writes nothing when the field is left blank. Without `Hash` the declaration
  panics: the standard library has no bcrypt, so bring your own (`golang.org/x/crypto/bcrypt`).
- **Remote listbox.** Use the same option source for search, selected labels and
save validation. Scope it by authenticated user and by current dependencies.

```go
choices := source.Options(func(ctx context.Context, oc source.OptionContext) (source.DataSource, error) {
    user, ok := auth.UserFrom(ctx)
    if !ok { return nil, brume.ErrForbidden }
    region, _ := oc.Depends["region"].(string)
    return sqlsource.New(db, sqlsource.SQLite, "labels", sqlsource.Scope(func(q *sqlsource.Select) {
        q.Where("owner=? AND region=? AND active=1", user.ID(), region)
    })), nil
}, "name").Search("name")
f.Select("region", "Region").Options(form.Option{Value: "N", Label: "North"})
f.Listbox("labels", "Labels").Remote(choices, map[string]string{"region": "region"}).MaxSelections(2)
```

The field sends `type: "multipleSelect"`, `appearance: "listbox"` and `remote`.
The options URL supports `q`, `page`, `per_page` (up to 50) and a JSON
`depends` parameter. Repeated `value[]` keys look up selected labels in
request order across pages, omitting inaccessible choices. Save checks all
selected keys against the source again. Invalid, duplicate or unavailable
keys reject the whole save. Keep the resource's view and write permissions
in place. A listbox cannot mix static and remote options, use
`ExcludeSelectedIn`, or appear in a plain action form.

**Stored shapes.** Multiple selects, checkboxes and tags are written as a JSON array string
  and read from a JSON string, `[]any` or `[]string`; switches are written as Go `bool`;
  datetimes as `"2006-01-02 15:04:00"`; decimals and currency as canonical strings with the
  declared fraction digits. These differ from Laravel only where Laravel relies on Eloquent casts.
- **Validation texts.** Messages follow brume-laravel's catalog; `validation.list` and
  `validation.distinct` have zh_TW/zh_CN texts of their own (Laravel falls back to English there).
- **Upload limits.** Upload routes take a body of up to the largest declared `MaxSize` + 1 MiB
  (other requests keep the 8 MiB cap), and are throttled to 60 a minute per user, Resource and
  ability: create and edit uploads have separate buckets. For a
  multipart request the CSRF token must be in the `X-XSRF-TOKEN` header (a `_token` field is not
  read), so the body is never parsed before the CSRF check.
- **Uploads want a Transactor Source.** Without one, a save that fails after storing files deletes
  the newly stored files but cannot undo a row write already made. A failure after the row write
  (a `Saved` hook's error, say) leaves the row pointing at a file that was just deleted, so the
  record references a missing file; the record's old file may also be left behind.
- **Upload throttles are per instance.** `UploadTemp` is a local directory and the upload throttle is in
  memory: with several instances, the upload and the save must reach the same instance (sticky
  sessions) or share `UploadTemp` (a shared volume), and the 60-a-minute limit is per instance.
- **A `Saving` hook cannot set the record key.** Changing the key, on create too, answers a 422
  (as brume-laravel's). A table whose key is not generated by the database must declare the key
  as a form field.
- **The `Resource` methods take the request**, as `Admin.Grid`'s build func does, because hooks
  and options need the user and the record.
- **`OptionSource` builders mutate in place.** `Search`, `Depth` and `Sort` change the source and
  return it; don't share one `*source.OptionSource` between uses that configure it differently.
  Declare it where it is used (in `Grid`/`Form`) or make one per use.

### More fields

G4a adds brume-laravel's remaining small and structural fields, `when()` branches, three
display nodes, upload `extra` sub-forms and per-row edit refusal. The demo's 欄位示範 Resource
(`cmd/brume-demo/showcase.go`) declares most of them:

```go
f.Section("其他欄位", func(f *form.Form) {
	f.Ip("server_ip", "伺服器 IP")
	f.Rate("discount_rate", "折扣率").Decimals(2).Min(0).Max(100)
	f.Slider("volume", "音量").Min(0).Max(100).Step(5)
	f.Range("weight", "重量範圍（kg）", "weight_min", "weight_max").Decimals(2)
	f.Icon("icon", "圖示")
	f.TimeRange("business_hours", "營業時間", "opens_at", "closes_at")
	f.Time("reminder_at", "提醒時間")
	f.Month("birth_month", "生日月份")
	f.Year("founded_year", "創立年份")
	f.Timezone("timezone", "時區")
	f.ButtonFunc("查看商品列表", func(rec source.Record) string {
		if rec == nil { // the create page
			return "/admin/field-showcase"
		}
		return "/admin/field-showcase?" + url.Values{"q": {fmt.Sprint(rec["sku"])}}.Encode()
	})
})
f.Section("結構型欄位", func(f *form.Form) {
	f.KeyValue("specs", "商品規格").KeyLabel("項目").ValueLabel("內容").MaxPairs(20)
	f.List("selling_points", "賣點").MaxItems(6).MaxLength(40)
	f.Select("shipping_method", "運送方式").Options(methods...).
		When("home", func(f *form.Form) { f.Select("delivery_slot", "配送時段").Options(slots...).Required() }).
		When("store", func(f *form.Form) { f.Select("store_chain", "取貨超商").Options(chains...).Required() })
	f.Listbox("badges", "商品標章").Options(badges...).MaxSelections(3)
	f.Autocomplete("brand", "品牌").Suggestions("霧島生活", "森野工房").MaxLength(100)
})
f.Section("媒體", func(f *form.Form) {
	f.MultipleImage("gallery", "相簿").Sortable(true).MaxFiles(6).
		Extra(func(f *form.Form) { f.URL("link", "連結") })
})
```

**Text-like fields**

| Constructor | Value and builders |
| --- | --- |
| `Color` | `#rgb` or `#rrggbb`, stored lowercase and in full (`#ABC` is written `#aabbcc`). `Alpha(true)` also takes `#rgba` and `#rrggbbaa`; `Swatches(hex...)` offers up to 24 colours (one with transparency needs `Alpha`). |
| `Tel` | A Taiwanese telephone, an extension allowed (`02-2345-6789#123`); `Pattern` replaces the check. |
| `Mobile` | A Taiwanese mobile number, `09` and eight digits; `Pattern` replaces the check. |
| `Ip` | An IPv4 or IPv6 address; `V4()` or `V6()` takes only one. No client rule is sent; the server check is authoritative. |
| `Icon` | A lucide icon name in kebab-case, at most 64 characters. An unknown name is kept, unless `Icons(names...)` (at most 200) restricts the choice. |
| `Autocomplete` | Free text with suggestions: `Suggestions(s...)` (at most 500) or `Remote(src, dependsOn)`. Suggestions never restrict the value. |

**Numbers and times**

| Constructor | Value and builders |
| --- | --- |
| `Month` | A select of the months `"1"` to `"12"`, labelled in the page's locale (一月…十二月). |
| `Year` | `Number(...).Min(1900).Max(2100)`; `Min` and `Max` change the bounds. |
| `Timezone` | A searchable select of PHP's time-zone identifiers. |
| `Rate` | A percentage: a decimal string shown with a `%` suffix, no fraction digits by default (`Decimals`, `Min`, `Max`). |
| `Slider` | A number on the grid min + k×step, 0 to 100 in steps of 1 by default (`Min`, `Max`, `Step`). A value off the grid is refused, never rounded. |
| `Time` | A 24-hour time; `Seconds(true)` shows and takes seconds. `"HH:mm"` and `"HH:mm:ss"` are both accepted. |
| `Range` | Two decimal bounds, `{start, end}`, stored in two columns. Each bound is optional, and the end may not be below the start (the error is on `<name>.end`). `Decimals` applies to both. |
| `TimeRange` | Two times in two columns (`Seconds` as `Time`). The end may be before the start: 22:00–06:00 is an overnight range. |

**Structured fields**

| Constructor | Value and builders |
| --- | --- |
| `KeyValue` | An ordered list of `{key, value}` pairs. Keys are trimmed and must be unique and non-empty; a row with neither is dropped. `KeyLabel`, `ValueLabel` and `MaxPairs(n)` (1 to 200; 200 by default). |
| `List` | An ordered list of strings; blank items are dropped and duplicates are kept. `MinItems`, `MaxItems` (at most 500), `MaxLength` per item (255 by default) and `Sortable(bool)` (on by default). |
| `Listbox` | A multiple select shown as available and chosen lists. Use either static `Options` or `Remote`, with optional `MaxSelections(n)`. |

**Stored shapes.** Month is written as an int (`7`) and read back as the option's string
(`"7"`). Rate and range bounds are canonical decimal strings with the declared fraction digits
(`1.5` with `Decimals(2)` is `"1.50"`). Times are written `"HH:mm:ss"` and read back `"HH:mm"`
without `Seconds`, unless that would lose something: a stored `"09:05:30"` stays as it is. A
key-value field is written as one JSON **object** string with the keys in submitted order
(`"{}"` when empty), so a key such as `1`, `0`, `__proto__` or `a.b` stays a key. A list is
written as a JSON array string, a listbox as a multiple select is (a JSON array string). Range
and time range write their two columns. Blank `Ip` and `Icon` values are written as null.

**`when()` branches.** `When(value, fn)` on a `Select`, `Radio` or `Switch` declares fields that
are shown, validated and written only while that field's value equals `value`;
`WhenOp(op, value, fn)` takes `"="`, `"!="`, `"in"` or `"notIn"` (a slice for the last two). The
branch's fields are declared in the same scope as the source field, wrapped in one group node.
A value must be one of the source's options when it has static options.

**`EnableWhen(cond)`** keeps a field editable only while `cond` holds. While it does not, the
field is disabled: its submitted value is ignored, it is not validated and its stored value is
kept.

**`ExcludeSelectedIn(paths...)`** refuses a choice that one of the fields at `paths` has chosen
too (a `distinct` failure on this field). It is not a condition: both fields stay active. Choice
fields only (select, multiple select, tags, radio, checkbox).

**Conditions on key-value and list fields.** A `ShowWhen` or `EnableWhen` condition whose path
is a `KeyValue` or `List` field may only use `form.Empty(...)` (or `form.Not(form.Empty(...))`);
any other operator panics at declaration with `Only an empty condition can test a keyValue field:
<path>`, as brume-laravel refuses it.

**Inactive fields are never written.** A field in a `when()` branch that is not taken, or whose
`EnableWhen` is false, keeps its stored value whatever is sent for it, and its rules are not
checked, so a `Required` field in a hidden branch does not block the save.

**Which values conditions read.** `ShowWhen`, `When`, `EnableWhen` and `ExcludeSelectedIn` read
the other fields' values in one of two ways, as brume-laravel does:

- **Resource saves and quick create** (Laravel's `FormSaver` and `RelationPlanner`): a field's
  sent value counts only when the field is editable, active and sent. Otherwise its stored value
  counts (its default on create). So a field that is hidden, disabled, read-only or not sent
  contributes what the record holds, and a chain of conditions follows it: a hidden controller's
  stored value decides the fields behind it. Remote selects are checked against their sources on
  the same view.
- **Grid action forms** (Laravel's `Action::validateInput`) **and upload `extra` children**: an
  editable field's sent value counts, active or not, and a field that is not sent counts as null.
  Only read-only fields count with their stored value.

Either way, a condition whose source value is itself invalid (wrong shape, or refused by its own
rules, a required field not sent included) fails open: the branches stay active, so their
required fields report too.

**Display nodes.** None of them has a value; none may be in a `Row` or `Columns`.

- `Block(title, fn)` groups nodes without a box, under `title` when it is not empty.
- `HTML(html, label)` and `HTMLFunc(func(rec) string, label)` show markup. **The html is sent as
  declared, never sanitised by Brume** (brume-laravel does not sanitise it either): the
  renderer's whitelist is what keeps scripts out. Never build it from user data without escaping
  it yourself.
- `Button(label, href)` and `ButtonFunc(label, func(rec) string)` are links styled as buttons, with
  `NewTab()` and `Secondary()`. The href must be an absolute `http(s)` URL or a path starting with
  a single `/` (no `mailto:`, `javascript:` or `//host`). A literal `Button` href is checked when
  it is declared and panics; a `ButtonFunc` URL that fails the check is logged and that button is
  left out of the page.
- `f.WithoutSubmit()` renders a form with no save button, no after-save choice and no
  Ctrl+Enter, for a page the user may only view (mark its fields `ReadOnly` too).

**Upload `extra`.** `Extra(fn)` on an `Image`, `File`, `MultipleImage` or `MultipleFile` declares
a small form of plain fields per file. Each file's value becomes `{path, url, extra}`; the
submitted `extra` is validated on save, with errors under `gallery.0.extra.link` (`cover.extra.link`
for a single file), and stored with the file: the column holds a JSON array of `{path, extra}`
objects (one object for a single file). Without `Extra` the G3 shapes stay. An `extra` that is
not an object, or an `extra` sent for a field that declares none, is a 422; a key no child
declares is dropped. The children see the parent record, as in Laravel: `ReadOnlyWhen` and
`Unique` on a child act on the edited record and its table. A child stores its value under its
own name, so a child with a dotted `Column` panics. `Sortable(bool)` lets the user reorder a
multiple upload's files.

**`Sortable` now takes a bool**: G3's `Sortable()` on a multiple upload is `Sortable(true)` (a
breaking change for G3 callers).

**Per-row edit refusal.** A Resource may implement
`EditableRows(r *http.Request) func(rec source.Record) bool`, as brume-laravel's
`Resource::editableRows`. A nil func means every row. A refused row has no edit link in the
list, and its edit page, record form-options, save and record upload answer 403. Delete, row
actions, editable cells and create do not consult it. A `Form` that returns `brume.ErrForbidden`
still refuses delete too.

```go
// Only drafts may be edited.
func (o orders) EditableRows(*http.Request) func(rec source.Record) bool {
	return func(rec source.Record) bool { return rec["status"] == "draft" }
}
```

Behaviour worth knowing (rulings G4-R1 to G4-R8 and the differences from brume-laravel):

- **Month and year are constructors, not types** (G4-R1). `Month` is a `select` and `Year` a
  `number` on the wire, as in Laravel; month stores an int.
- **The time zones are embedded** (G4-R2): `form/timezones.go` is PHP 8.5.4's
  `DateTimeZone::listIdentifiers()` (tzdb 2025.3, 419 identifiers), not the host's tzdb. The file
  says how to regenerate it:
  `php -r 'foreach (DateTimeZone::listIdentifiers() as $id) echo "\t\"$id\",\n";'`.
- **Numbers compare as numbers** (G4-R3). `Min`, `Max` and `Step` take Go numbers; PHP's `25.0`
  and Go's `25` are the same value on the wire.
- **Input is trimmed** (G4-R4), on top of which each field canonicalises its value: colours are
  lowercased and expanded, times get `:00`, blank IPs and icons become null, key-value and list
  values are normalised. Mobile and autocomplete values are trimmed too (Laravel skips them, but
  its default middleware trims them anyway). Action-form handlers get the same canonical values.
- **IP checks copy PHP's `filter_var`** (G4-R5): leading-zero octets (`010.0.0.1`), zone ids
  (`fe80::1%eth0`), brackets, ports (`10.0.0.1:80`) and prefixes (`10.0.0.0/8`) are refused;
  `::ffff:1.2.3.4` is accepted.
- **Stored shapes** (G4-R6): as above. Laravel relies on Eloquent casts for them.
- **`EditableRows` gates only the edit form endpoints** (G4-R7), as in Laravel.
- **Empty condition groups are sent** (G4-R8): `ShowWhen(form.All())` sends
  `{"op":"all","conditions":[]}`, as Laravel does (G3 left the key out).
- **`in` is strict**, as in laravel/framework 13: `"07"` is not the option `"7"`.
- **`Rate(...).Step(n)` panics.** Laravel accepts it but sends a `step` key the schema forbids
  and checks nothing; Go sends what the schema allows, so there is nothing to send.
- **`Autocomplete` needs a label** (and so do `Range` and `TimeRange`); an empty one panics.
- **A literal `Button` href is checked at declaration**, not when the page renders.
- **Upload `extra` storage keeps only declared children.** Laravel keeps a stored key whose child
  declaration was removed; Go drops it on the next save. Go also refuses (422) an `extra` sent for
  an upload without `Extra`, which Laravel ignores.
- **Every remote select a save writes is checked against its source.** Laravel's
  `RelationPlanner` skips the check for a field that is active only because a controller failed
  its own rules (a hidden required controller not sent); Go checks it.

### Rich text, markdown, map and captcha

G4b adds the editors, the map field and the form captcha. Their wire shapes are brume-laravel's;
the server-side pieces that Laravel gets from packages (HTMLPurifier, Nominatim, mews/captcha) are
the host's choice in Go, and the differences are listed under each. The declarations in these
snippets compile in `example_g4b_test.go`; the dchest/captcha code is text only, because brume-go's
core module depends on neither it nor bluemonday. The bluemonday policy below is compiled and used,
word for word, by the demo (`cmd/brume-demo/sanitize.go`).

#### Rich text

```go
admin, err := brume.New(brume.Config{
	Secret:  secret,
	Storage: upload.Local{Dir: "/var/www/storage/app/public", BaseURL: "/storage"},
	RichText: brume.RichTextConfig{
		Sanitize: sanitize, // required; see the policy below
		Limits:   form.HTMLLimits{MaxBytes: 500000, MaxElements: -1}, // 0 keeps a default, -1 lifts a limit
	},
})

func (p posts) Form(r *http.Request, f *form.Form) error {
	f.RichText("body", "內文").Required().Height(480).ContentCSS("/css/article.css")
	f.RichText("notes", "備註").WithoutImages()
	f.Markdown("summary", "摘要").Images().MaxLength(20000)
	return nil
}
```

`RichText` stores one HTML string. A document with no content (empty paragraphs, whitespace,
`&nbsp;`) is null, so `Required` reports it. `Height` is 120 to 2000 and `ContentCSS` takes http,
https or relative stylesheet URLs. `Accept`, `MaxSize` and `ImageDirectory` configure the
editor's images (see Editor images below).

**Nothing reaches the browser or the database unsanitised.** The HTML goes through
`Config.RichText.Sanitize` on every save and on every read: stored values, `Value` readers and
defaults alike. A form with a RichText field and no `Sanitize` answers 500 and logs
`brume: RichText fields need Config.RichText.Sanitize`; it never echoes the raw HTML. A sanitiser
that panics answers 500 too. A stored value over the limits (below) is sent to the editor as
`null`, with the warning `Brume rich text value over the brume.html limits was not sent to the
editor.` in the log; a submitted one is refused with a 422.

**The sanitiser is yours** (G4b-R1). `Sanitize func(html string) string` must return HTML that is
safe to print raw and **well-formed**: the depth, element and attribute limits are measured on its
output (G4b-R2), so a sanitiser that returns unbalanced or half-open markup is judged on that.
Requests call it concurrently. This policy, for
[bluemonday](https://github.com/microcosm-cc/bluemonday) and `golang.org/x/net/html` (dependencies
of your host, not of brume-go), mirrors brume-laravel's `HtmlSanitizer`: its elements and
attributes, its CSS properties with the value patterns of its `addCssProperties` (lengths,
`calc()`/`clamp()`/`min()`/`max()` of plain numbers, colours, positions; `position` without
`fixed`), `url()` only in the background properties and only for http, https or relative URLs (the
schemes HTMLPurifier treats as browsable, so never `data:` or `javascript:`), YouTube-only
iframes, and the reserved-name rule for `id`, `input[name]` and `label[for]`, with repeated ids
dropped as HTMLPurifier does. The demo (`cmd/brume-demo/sanitize.go`) compiles and uses it word for
word:

```go
import (
	"regexp"
	"strings"

	"github.com/microcosm-cc/bluemonday"
	"golang.org/x/net/html"
)

// newSanitizer mirrors brume-laravel's HtmlSanitizer (ELEMENTS, ATTRIBUTES, CSS_PROPERTIES and
// addCssProperties) as far as bluemonday allows. Every CSS value is checked against a pattern;
// none lets url(), expression(), quotes or backslashes through except the url() of the
// background properties, which must be http, https or relative, as HTMLPurifier's URI filter.
func newSanitizer() func(string) string {
	const (
		length  = `-?(?:\d+|\d*\.\d+)(?:px|em|rem|%|vw|vh|vmin|vmax|pt|ch)?`
		plength = `(?:\d+|\d*\.\d+)(?:px|em|rem|%|vw|vh|vmin|vmax|pt|ch)?` // not negative
		fn      = `(?:calc|clamp|min|max)\([0-9a-z.%+\-*/ ,]+\)`
		lenOrFn = `(?:` + length + `|` + fn + `|auto)`
		num     = `(?:\d+|\d*\.\d+)`
		color   = `(?:#[0-9a-f]{3,8}|rgba?\([0-9., %]+\)|[a-z]+)`
		shadow  = `(?:inset )?(?:` + length + ` ){1,3}` + length + `(?: ` + color + `)?`
		pos     = `(?:left|right|top|bottom|center|` + length + `)`
		bWidth  = `(?:thin|medium|thick|` + plength + `)`
		bStyle  = `(?:none|hidden|dotted|dashed|solid|double|groove|ridge|inset|outset)`
		bSide   = `(?:` + bWidth + `|` + bStyle + `|` + color + `)(?: (?:` + bWidth + `|` + bStyle + `|` + color + `)){0,2}`
		radius  = plength + `(?: ` + plength + `){0,3}(?: ?/ ?` + plength + `(?: ` + plength + `){0,3})?`
		lsType  = `(?:disc|circle|square|decimal|lower-roman|upper-roman|lower-alpha|upper-alpha|none)`
		font    = `(?:[\p{L}\p{N} \-]+|"[\p{L}\p{N} \-]+"|'[\p{L}\p{N} \-]+')`
		bgToken = `(?:` + color + `|url|repeat|repeat-x|repeat-y|no-repeat|scroll|fixed|` + pos + `)`
	)
	re := func(body string) *regexp.Regexp { return regexp.MustCompile(`^(?:` + body + `)$`) }

	p := bluemonday.NewPolicy()
	p.AllowElements("h1", "h2", "h3", "h4", "h5", "h6", "p", "ul", "ol", "li",
		"table", "caption", "thead", "tbody", "tfoot", "tr", "th", "td", "colgroup", "col",
		"img", "a", "br", "strong", "b", "em", "i", "u", "s", "sup", "sub",
		"span", "div", "article", "blockquote", "pre", "code", "hr", "iframe", "input", "label")
	// HTMLPurifier keeps a link or label whose attributes were all refused.
	p.AllowNoAttrs().OnElements("a", "label")

	// id, input[name] and label[for]: any value without spaces here; reserved names and
	// repeated ids are removed afterwards (dropReservedNames).
	p.AllowAttrs("class").Globally()
	p.AllowAttrs("id").Matching(regexp.MustCompile(`^\S+$`)).Globally()

	p.AllowURLSchemes("http", "https", "mailto", "tel")
	p.AllowRelativeURLs(true)
	p.AllowAttrs("href", "title").OnElements("a")
	p.AllowAttrs("target").Matching(regexp.MustCompile(`^(?:_blank|blank)$`)).OnElements("a")
	p.AllowAttrs("rel").Matching(regexp.MustCompile(`^(?:noopener|noreferrer|nofollow)(?:\s+(?:noopener|noreferrer|nofollow))*$`)).OnElements("a")
	// mailto and tel are not browsable: never in src.
	p.AllowAttrs("src").Matching(regexp.MustCompile(`^(?:(?i:https?:)|[^:/?#]*(?:[/?#]|$))`)).OnElements("img")
	p.AllowAttrs("alt", "title").OnElements("img")
	p.AllowAttrs("width", "height").Matching(regexp.MustCompile(`^\d+$`)).OnElements("img", "iframe")
	p.AllowAttrs("loading").Matching(regexp.MustCompile(`^(?:lazy|eager)$`)).OnElements("img", "iframe")
	p.AllowAttrs("colspan", "rowspan").Matching(regexp.MustCompile(`^\d+$`)).OnElements("th", "td")
	p.AllowAttrs("data-th").OnElements("td")
	p.AllowAttrs("border", "cellpadding", "cellspacing").Matching(regexp.MustCompile(`^\d+$`)).OnElements("table")
	p.AllowAttrs("width").Matching(regexp.MustCompile(`^\d+%?$`)).OnElements("table", "col")
	p.AllowAttrs("start").Matching(regexp.MustCompile(`^\d+$`)).OnElements("ol")
	p.AllowAttrs("type").Matching(regexp.MustCompile(`^(?:1|a|A|i|I)$`)).OnElements("ol")
	p.AllowAttrs("span").Matching(regexp.MustCompile(`^\d+$`)).OnElements("col")

	// Only real YouTube embeds, as brume-laravel's DEFAULT_IFRAME_REGEXP (Go's regexp has no
	// lookahead, so `videoseries` is not singled out).
	p.AllowAttrs("src").Matching(regexp.MustCompile(`^(?:https?:)?//(?:www\.)?youtube(?:-nocookie)?\.com/embed/[A-Za-z0-9_-]{11}(?:[?#][^\s"<>]*)?$`)).OnElements("iframe")
	p.AllowAttrs("allowfullscreen").Matching(regexp.MustCompile(`^(?i:|allowfullscreen|true)$`)).OnElements("iframe")
	p.AllowAttrs("frameborder").Matching(regexp.MustCompile(`^[01]$`)).OnElements("iframe")
	p.AllowAttrs("title").OnElements("iframe")

	// CSS-only accordions: checkboxes and radios, and the labels that toggle them.
	p.AllowAttrs("type").Matching(regexp.MustCompile(`^(?i:checkbox|radio)$`)).OnElements("input")
	p.AllowAttrs("checked").OnElements("input")
	p.AllowAttrs("name").Matching(regexp.MustCompile(`^\S+$`)).OnElements("input")
	p.AllowAttrs("for").Matching(regexp.MustCompile(`^\S+$`)).OnElements("label")

	// CSS: bluemonday hands every value over lower-cased; !important is dropped, the value kept.
	style := func(pattern string, properties ...string) {
		p.AllowStyles(properties...).Matching(re(pattern)).Globally()
	}
	// HTMLPurifier's own properties (CSS_PROPERTIES).
	style(`left|right|center|justify`, "text-align")
	style(color, "color", "background-color")
	style(plength+`|auto|none`, "width", "height", "max-width", "min-width", "max-height", "min-height")
	style(`(?:`+length+`|auto)(?: (?:`+length+`|auto)){0,3}`, "margin")
	style(length+`|auto`, "margin-top", "margin-right", "margin-bottom", "margin-left")
	style(plength+`(?: `+plength+`){0,3}`, "padding")
	style(plength, "padding-top", "padding-right", "padding-bottom", "padding-left")
	style(bSide, "border", "border-top", "border-right", "border-bottom", "border-left")
	style(bWidth+`(?: `+bWidth+`){0,3}`, "border-width")
	style(bStyle+`(?: `+bStyle+`){0,3}`, "border-style")
	style(color+`(?: `+color+`){0,3}`, "border-color")
	style(bWidth, "border-top-width", "border-right-width", "border-bottom-width", "border-left-width")
	style(bStyle, "border-top-style", "border-right-style", "border-bottom-style", "border-left-style")
	style(color, "border-top-color", "border-right-color", "border-bottom-color", "border-left-color")
	style(`collapse|separate`, "border-collapse")
	style(plength+`(?: `+plength+`)?`, "border-spacing")
	style(`normal|bold|bolder|lighter|[1-9]00`, "font-weight")
	style(`normal|italic|oblique`, "font-style")
	style(`none|(?:underline|overline|line-through|blink)(?: (?:underline|overline|line-through|blink))*`, "text-decoration")
	style(`baseline|sub|super|top|text-top|middle|bottom|text-bottom|`+length, "vertical-align")
	style(`xx-small|x-small|small|medium|large|x-large|xx-large|larger|smaller|`+plength, "font-size")
	style(font+`(?:, ?`+font+`)*`, "font-family")
	style(`normal|`+num+`|`+plength, "line-height")
	style(`normal|`+length, "letter-spacing")
	style(length, "text-indent")
	style(`normal|pre|nowrap|pre-wrap|pre-line`, "white-space")
	style(`(?:`+lsType+`|inside|outside)(?: (?:`+lsType+`|inside|outside))?`, "list-style")
	style(lsType, "list-style-type")
	style(`inside|outside`, "list-style-position")
	style(`left|right|none`, "float")
	style(`none|left|right|both`, "clear")
	style(`cover|contain|(?:`+plength+`|auto)(?: (?:`+plength+`|auto))?`, "background-size")
	style(`repeat|repeat-x|repeat-y|no-repeat`, "background-repeat")
	style(radius, "border-radius")
	style(plength+`(?: `+plength+`)?`, "border-top-left-radius", "border-top-right-radius", "border-bottom-left-radius", "border-bottom-right-radius")
	// url() only with a browsable URL: http, https or relative, never data: or javascript:.
	bgTokens := re(bgToken + `(?: ` + bgToken + `)*`)
	p.AllowStyles("background-image").MatchingHandler(func(v string) bool {
		return v == "none" || cssURL(v)
	}).Globally()
	p.AllowStyles("background").MatchingHandler(func(v string) bool {
		ok := true
		rest := cssURLs.ReplaceAllStringFunc(v, func(u string) string {
			ok = ok && cssURL(u)
			return "url"
		})
		return ok && bgTokens.MatchString(rest)
	}).Globally()

	// The CSS3 properties of addCssProperties, with its patterns.
	enum := func(properties []string, values ...string) {
		p.AllowStyles(properties...).MatchingEnum(values...).Globally()
	}
	enum([]string{"display"}, "inline", "block", "inline-block", "flex", "inline-flex", "grid", "list-item", "table", "table-row", "table-cell", "none")
	enum([]string{"justify-content"}, "flex-start", "flex-end", "center", "space-between", "space-around", "space-evenly", "start", "end", "left", "right", "normal", "stretch")
	enum([]string{"align-items", "align-self"}, "flex-start", "flex-end", "center", "baseline", "stretch", "start", "end", "normal", "auto")
	enum([]string{"flex-direction"}, "row", "row-reverse", "column", "column-reverse")
	enum([]string{"flex-wrap"}, "nowrap", "wrap", "wrap-reverse")
	style(num, "flex-grow", "flex-shrink")
	style(lenOrFn, "flex-basis")
	style(`none|auto|`+num+`(?: `+num+`)?(?: `+lenOrFn+`)?|`+lenOrFn, "flex")
	style(lenOrFn+`(?: `+lenOrFn+`)?`, "gap")
	enum([]string{"box-sizing"}, "border-box", "content-box")
	style(`none|`+shadow+`(?:, ?`+shadow+`)*`, "box-shadow")
	enum([]string{"object-fit"}, "contain", "cover", "fill", "none", "scale-down")
	// No `fixed`: it would overlay the whole storefront page.
	enum([]string{"position"}, "static", "relative", "absolute", "sticky")
	style(lenOrFn, "top", "right", "bottom", "left", "padding-inline-start")
	style(`auto|-?\d{1,4}`, "z-index")
	style(`none|0|`+length+`(?: (?:none|solid|dashed|dotted|double))?(?: `+color+`)?`, "outline")
	style(pos+`(?: `+pos+`){0,3}`, "background-position")
	enum([]string{"background-attachment"}, "scroll", "fixed", "local", "initial")
	enum([]string{"background-origin", "background-clip"}, "border-box", "padding-box", "content-box", "initial")
	enum([]string{"overflow"}, "visible", "hidden", "auto", "scroll")
	style(`(?:0|1)(?:\.0*)?|0?\.\d+`, "opacity")

	return func(s string) string { return dropReservedNames(p.Sanitize(s)) }
}

// cssURLs finds the url() values of a background shorthand.
var cssURLs = regexp.MustCompile(`url\([^)]*\)`)

// cssURLValue is one url() value, its URL quoted or not.
var cssURLValue = regexp.MustCompile(`^url\(\s*(?:"([^"]*)"|'([^']*)'|([^"'\s]*))\s*\)$`)

// cssURL reports whether v is one url() with an http, https or relative URL and nothing that
// could end the value early (quotes inside, parentheses, backslashes, spaces, angle brackets).
func cssURL(v string) bool {
	m := cssURLValue.FindStringSubmatch(v)
	if m == nil {
		return false
	}
	u := m[1] + m[2] + m[3]
	if u == "" || strings.ContainsAny(u, "\\()\"'<> \t\r\n") {
		return false
	}
	if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
		return true
	}
	colon := strings.IndexByte(u, ':')
	// Relative: no colon, or a / ? # before the first one. Any other scheme is refused.
	i := strings.IndexAny(u, "/?#")
	return colon < 0 || (i >= 0 && i < colon)
}

// reservedNames are HtmlSanitizer::RESERVED_NAMES: values refused for id, input[name] and
// label[for] (DOM and form clobbering), whole value, case-insensitive; a trailing * is a prefix.
var reservedNames = []string{
	"submit", "reset", "action", "method", "target", "elements", "length", "name", "id",
	"parentNode", "children", "attributes", "nodeName", "body", "head", "forms", "documentElement",
	"document", "window", "location", "cookie", "domain", "constructor", "prototype", "__proto__",
	"toString", "valueOf", "hasOwnProperty", "getElementById", "querySelector",
	"_token", "csrf*", "token", "login", "password", "app", "admin", "form", "__*",
}

func reserved(v string) bool {
	for _, n := range reservedNames {
		if prefix, ok := strings.CutSuffix(n, "*"); ok {
			if len(v) >= len(prefix) && strings.EqualFold(v[:len(prefix)], prefix) {
				return true
			}
		} else if strings.EqualFold(v, n) {
			return true
		}
	}
	return false
}

// dropReservedNames removes, from bluemonday's output, the id, input[name] and label[for]
// attributes HTMLPurifier would refuse: a reserved name, or (for id) a value used before in the
// document. Only the attribute goes; everything else is copied byte for byte.
func dropReservedNames(s string) string {
	if !strings.Contains(s, "id=") && !strings.Contains(s, "name=") && !strings.Contains(s, "for=") {
		return s
	}
	var out strings.Builder
	seen := map[string]bool{}
	z := html.NewTokenizer(strings.NewReader(s))
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			return out.String()
		}
		raw := z.Raw()
		if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
			out.Write(raw)
			continue
		}
		t := z.Token()
		kept := t.Attr[:0]
		for _, a := range t.Attr {
			switch {
			case a.Key == "id" && (reserved(a.Val) || seen[a.Val]):
				continue
			case a.Key == "id":
				seen[a.Val] = true
			case (a.Key == "name" && t.Data == "input") || (a.Key == "for" && t.Data == "label"):
				if reserved(a.Val) {
					continue
				}
			}
			kept = append(kept, a)
		}
		if len(kept) == len(t.Attr) {
			out.Write(raw)
			continue
		}
		t.Attr = kept
		out.WriteString(t.String())
	}
}
```

Where it still differs from Laravel's, because bluemonday cannot express the rule or checks values
its own way:

- **Stock CSS values are this policy's patterns, not HTMLPurifier's definitions.** For the
  properties HTMLPurifier validates itself (`CSS_PROPERTIES`), the patterns above follow its rules
  (non-negative widths and paddings, border shorthands, font keywords) but are not its code: a
  value at the edge (a colour name HTMLPurifier does not know, a `background` shorthand in an
  unusual order) can be kept by one and dropped by the other. Nothing either keeps can carry
  `url()` outside the background properties, quotes, backslashes or `expression()`.
- **Values are kept as written.** HTMLPurifier rewrites some (`center center` to `center`, `url('…')`
  to `url("…")`, colours to lower case); bluemonday keeps the declaration and drops `!important`.
- **The iframe pattern has no `videoseries` exclusion** (Go's regexp has no lookahead).
- **An `img` without `src` or an `input` without `type` keeps its tag** with the other attributes;
  HTMLPurifier removes the element.
- **`rel` is all or nothing.** A `rel` with any token outside `noopener noreferrer nofollow` is
  dropped whole; HTMLPurifier keeps the allowed tokens.

**Limits** (`HTMLLimits`; 0 for the default, -1 for none): `MaxBytes` 300000, `MaxDepth` 250,
`MaxElements` 20000, `MaxAttributeBytes` 8192 (one attribute value; a tag may also hold at most
`max(256, MaxAttributeBytes/8)` words) and `MaxClasses` 200 per element. The messages are
brume-laravel's.

Parity with brume-laravel:

- **G4b-R1: Go does not reproduce HTMLPurifier's output byte for byte.** The host's sanitiser
  decides what is kept, so a policy may keep or drop different tags than Laravel's does. HTML that
  both sanitisers leave unchanged (the parity fixtures) round-trips identically.
- **G4b-R2: the limits are Go's own measurement.** `MaxBytes` is exact (the submitted HTML's length,
  checked first). Depth, elements and attributes are measured on the sanitised result, not on
  libxml's tree of the input, so an input near a limit can be judged differently from Laravel;
  the messages are the same.

#### Editor images

A rich text field uploads pasted, dropped and toolbar images (`WithoutImages()` turns that off; the
editor can still insert an image by URL). A Markdown field does so only after `Images()`. The form
needs an id, which a Resource form always has (`brume.<uri>`).

- **Accepted**: JPEG, PNG, GIF and WebP; `Accept("image/png", "image/webp")` narrows them. SVG is
  never accepted, a type outside the four panics at declaration, and the type is sniffed from the
  file's bytes, never taken from its name or `Content-Type`. The stored name is
  `<uuid>.<sniffed ext>`; the answer's `name` (the alt text) is the client's base name.
- **Size**: `MaxSize` (in kilobytes, 10240 by default as for other uploads) and
  `Config.MaxImageDimension` (default 12000) for the width and height. Dimensions are read from the
  file's header (JPEG, PNG and GIF through the standard library, WebP from its RIFF header), so an
  unreadable header is a 422 `upload_type`, as PHP's `getimagesize` failing is (G4b-R6). The two
  readers differ on one case: a PNG whose IHDR CRC is wrong is a 422 `upload_type` in Go (the
  standard library checks the CRC while decoding the header), while Laravel's `getimagesize`
  ignores the CRC, measures the size and answers on that.
- **Directories**: `brume/<form id>/editor` for rich text, `brume/<form id>/markdown` for Markdown,
  or `ImageDirectory("uploads/terms")`: a relative path without `.` or `..` segments (anything
  else panics when the form is declared).
- **One storage** (G4b-R7): Laravel's per-editor `disk()` has no counterpart. Every editor image goes
  to `Config.Storage`, under its directory.
- **Permanent at once**: an editor image is stored when it is uploaded, not when the form is saved,
  so one the user then discards stays in storage. Nothing sweeps them.
- **It needs a public URL**: the editor inserts `Storage.URL(path)` into the document. The URL goes
  through `page.SafeHref`. **A protocol-relative `Storage.URL` (`//cdn.acme.test/...`) is refused**, although Laravel accepts
  it: the file is deleted again and the upload answers 422 `rich_text_no_public_url`. Use an
  absolute URL or a root-relative path.
- **Request size**: an upload's body may be the largest `MaxSize` of the form's file-taking fields
  plus 1 MiB, on the upload endpoint. **On a form whose only file-taking field is an editor with images off, that is 0 plus
  1 MiB, so a request body over 1 MiB gets 413.**
- **Not plain fields**: action forms, quick create and upload `extra` refuse editors, maps and
  captchas with the usual `PlainFields` panic, as Laravel's `Form::plainFields` does.

#### Map

```go
admin, err := brume.New(brume.Config{
	Secret: secret,
	Map: form.MapSettings{
		Center: &form.LatLng{Lat: 24.1477, Lng: 120.6736},
		Zoom:   13,
		Google: form.MapGoogle{Key: os.Getenv("GOOGLE_MAPS_KEY")}, // for the one field below on "google"
		Tiles: form.MapTiles{
			URL:         "https://tiles.acme.test/{z}/{x}/{y}.png",
			Attribution: "© Acme Maps",
			MaxZoom:     18,
		},
	},
	Geocoder: &geocode.Nominatim{UserAgent: "Acme admin (ops@acme.test)", Countries: []string{"tw"}},
})

f.Map("location", "座標", "lat", "lng").Height(360).Zoom(16)
f.Map("pickup", "取貨點", "pickup_lat", "pickup_lng").Center(25.0478, 121.5170).WithoutSearch()
f.Map("branch", "分店", "branch_lat", "branch_lng").Provider("google")
```

`Map(name, label, latColumn, lngColumn)` edits a point as two decimal strings (`{lat, lng}`) stored
in two columns. Both blank is no point (both columns null); one blank is an error on that bound. A
bound has at most 7 fraction digits, the latitude within ±90 and the longitude within ±180. Stored
and read-back text is canonical: `"+025.033900"` saves as `25.0339`, `-0` as `0`, and a stored
`25.03390000000001` shows as `25.0339`. A point saved back unchanged writes neither column.
`Height` is 160 to 800.

**`Config.Map`** holds the defaults (G4b-R8). The zero value is Laravel's: the `leaflet` provider
centred on `{25.0339, 121.5645}` at zoom 15 over OpenStreetMap's tiles, attribution
`© OpenStreetMap contributors`, maximum zoom 19. A field's `Provider`, `Center` and `Zoom` override
them. **Setting `Tiles.URL` replaces the whole tiles default, so set `Attribution` (and `MaxZoom`)
too**: Brume does not mix your URL with OpenStreetMap's attribution. The `google` provider needs
`Config.Map.Google.Key` (and takes an optional `MapID`); without it its form page
answers 500 with `The google map provider needs Config.Map.Google.Key.`.

**Address search.** A Leaflet map shows its search box only when `Config.Geocoder` is set and the
field does not call `WithoutSearch()`. The browser asks `GET <prefix>/_brume/geocode?q=…`, for
signed-in users, 30 requests a minute each. The route returns at most 5 places: blank, non-UTF-8
or over-200-character labels are cut or dropped, and out-of-range coordinates dropped. Every answer
carries `Cache-Control: private, no-store`. `geocode.ErrThrottled` is a 429 with `Retry-After: 1`;
any other error is a 502 `geocode_failed` (logged unless it wraps `geocode.ErrFailed`), so a slow
or broken service degrades to a message. Implement `geocode.Geocoder`
(`Search(ctx, query, locale string) ([]geocode.Result, error)`) for any service;
`&geocode.Nominatim{...}` is built in and follows Nominatim's usage policy: `UserAgent` is
required and must identify your application (a request without one fails), requests are limited
to one a second per `Nominatim` value (the next one is `ErrThrottled`), results are cached for 24 hours
(`CacheTTL`), a request times out after `Timeout` (5 seconds), and search runs on submit, never as
you type (the public service forbids autocomplete). For heavy use, run your own Nominatim and
set `URL`.

**G4b-R3: there is no geocoder by default.** Laravel defaults to Nominatim; Go calls a third party
only when the host opts in. A host porting from Laravel adds one line
(`Geocoder: &geocode.Nominatim{...}`) to get the search back. TGOS address search is not built.

#### Captcha

```go
admin, err := brume.New(brume.Config{Secret: secret, Captcha: captchaProvider{}})

f.Text("name", "姓名").Required()
f.Captcha("驗證碼") // always required; CaptchaConfig("login") picks a named config
```

`Config.Captcha` implements `brume.CaptchaProvider`:

```go
type CaptchaProvider interface {
	Generate(ctx context.Context, config string) (brume.CaptchaChallenge, error)
	Verify(ctx context.Context, config, id, answer string) bool
}
```

`Generate` draws a challenge for the named config (`default` unless the field chose one) and
returns its `ID`, the image bytes and their content type; `brume.ErrUnknownCaptchaConfig` answers
the image route 404, and any other error is logged and answered 500. **`Verify` must be one-shot**
(G4b-R4): its first call consumes the id, right or wrong, so a replayed session cookie cannot be
answered twice. Brume also calls it with an empty answer to consume an id the submitted form did
not answer. How answers are compared (case, spaces) is the provider's job.

The image route is `GET <prefix>/_brume/captcha[/{config}]`, for signed-in users, sent with
`Cache-Control: no-store, private`. It stores `{config, id}` (never the answer) in the session,
replacing the previous one. Every save checks the answer **before** `Submitted` and any other
validation, and removes the id whether the answer passes or fails. So a resubmit with the same
answer fails, a POST with no image ever fetched fails, a wrong answer next to other invalid fields is
a 422 on `__captcha__` alone, and a right answer shows those fields' errors. Nothing is written in
any failing case. A form holds at most one captcha, outside `when()` branches.

An adapter for [`github.com/dchest/captcha`](https://github.com/dchest/captcha) (digits; its store
is in memory, so with several instances use `captcha.SetCustomStore`):

```go
type captchaProvider struct{}

func (captchaProvider) Generate(ctx context.Context, config string) (brume.CaptchaChallenge, error) {
	if config != "default" {
		return brume.CaptchaChallenge{}, brume.ErrUnknownCaptchaConfig
	}
	id := captcha.NewLen(5)
	var buf bytes.Buffer
	if err := captcha.WriteImage(&buf, id, 160, 60); err != nil {
		return brume.CaptchaChallenge{}, err
	}
	return brume.CaptchaChallenge{ID: id, Image: buf.Bytes(), ContentType: "image/png"}, nil
}

func (captchaProvider) Verify(ctx context.Context, config, id, answer string) bool {
	// VerifyString returns false for any non-digit character before it touches the store, so
	// an answer such as "abc" or "" would leave the id alive. Keep only the digits and
	// substitute "0" when none remain: a wrong guess, but it consumes the id.
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, answer)
	if digits == "" {
		digits = "0"
	}
	return captcha.VerifyString(id, digits) // clears the id, right or wrong
}
```

The digit filter matters: dchest/captcha v1.1.0 rejects an answer with a non-digit character
before it looks the id up, so `VerifyString(id, "abc")` or `VerifyString(id, "")` would leave the
id valid and the one-shot rule would be broken. Whatever package you use, test that a wrong,
non-digit and blank answer each make a second `Verify` of the same id fail.

**G4b-R5: a captcha field without `Config.Captcha` is a 500, not "disabled".** brume-laravel's
`captcha.disable` omits the field; in Go a forgotten provider must not silently remove a
protection, so the form answers 500 (`brume: Captcha fields need Config.Captcha`). The image route
answers 404 while no provider is set, as Laravel does without its package. The demo's provider
accepts the fixed answer `7777`, as the Laravel workbench does.

Differences from brume-laravel in this batch:

- The sanitiser, geocoder and captcha provider are the host's (G4b-R1, R3, R4); Laravel bundles
  HTMLPurifier, Nominatim and mews/captcha.
- Limits are measured on the sanitised output (G4b-R2).
- A missing captcha provider is a 500 (G4b-R5).
- Image dimensions come from headers (G4b-R6); WebP's from the RIFF header (VP8, VP8L, VP8X).
- One storage (G4b-R7) and map defaults in `Config.Map` (G4b-R8).
- `//cdn…` image URLs are refused by `page.SafeHref`; Laravel accepts them.

### File type checks

An upload's type is sniffed from its bytes, never taken from its name or the browser's
`Content-Type`: `http.DetectContentType`, plus a zip check that looks for `word/`, `xl/` or
`ppt/` entries (docx, xlsx, pptx) or an OpenDocument `mimetype` entry (odt, ods, odp), plus
`text/plain` that starts with `<` counted as markup (never safe). The safe types, and the
extension each is stored with, are: jpg, png, webp, gif, pdf, txt, zip, gz, rar, mp3, mp4, wav,
ogg, webm, docx, xlsx, pptx, odt, ods, odp. Compared with brume-laravel (libmagic and its
`safe_extensions`):

- 7z, tar, rtf and the old Office formats (doc, xls, ppt) are not recognised, so they are refused;
- CSV and RTF files sniff as plain text and are stored as `.txt`;
- HTML, XML and SVG are refused;
- a file that is both a GIF and a script (a polyglot) is a GIF, as libmagic also says: it is stored
  as `.gif` (never the client's `.js`), and Brume's temp preview is sent with `nosniff` and a CSP.

Serve `Local.BaseURL` (or your Storage's URLs) with `X-Content-Type-Options: nosniff`, so a
browser never reads a stored file as a type other than the one it is served as.

### Repeaters, embeds and tree

G5a adds the JSON-mode repeater (rows stored in one JSON column), `embeds` blocks (a JSON object
column) and the checkbox tree field. Relation pickers and relation-mode repeaters (rows in
another table) are G5b (see Relations below). The snippets compile in `example_g5a_test.go`.

#### Declaring rows

```go
f.Repeater("faqs", "常見問題", func(r *form.Form) {
	r.Text("question", "問題").Required().MaxLength(120)
	r.RichText("answer", "答案").Required()
	r.Switch("pinned", "置頂")
}).Min(1).Max(20).Distinct("question")
```

`Repeater(name, label, rows)` (`Array` is the same) declares each row's fields on a fresh row
form. Field paths in a row are relative to the row (`question`, not `faqs.0.question`), the label
is required, and a field named `_brume` panics. A row may hold any field, layout node, `Embeds`
block or nested repeater, except a captcha. `Min(n)` and `Max(n)` are whole row counts (0 to
2147483647; a minimum above the maximum panics with `Repeater minimum exceeds maximum.`).
`Distinct(path)` refuses two rows with the same value at a row field's path and may be given
several times. A repeater has no `Default`: a new record starts with no rows.
Each field's own default is used for a row the user adds.

For **one SKU per package**, apply `Distinct("sku")` to the lines repeater. It compares
the submitted lines of each package separately. Different packages can reuse a SKU.
For **one SKU across packages**, declare `r.Text("sku", "SKU").UniqueIn(lines)` inside
that repeater. This checks both the submitted rows of that declaration across all
packages and existing records visible to the supplied data source. Use an unrestricted
source for global uniqueness or a trusted `sqlsource.Scope` for a tenant or order.
Editing a model row excludes its own key. For pivot extras, return both link identity
columns from the lookup so the same product on a different order remains a conflict.
A JSON row has no independent model key. Enforce the matching database constraint for
concurrent writes. See `dbtest/unique_relation_test.go` for executable examples.

A repeater, tree or embeds block is not a plain field: action forms, quick create and upload
`extra` panic with the existing plain-fields message when they hold one.

**Table layout.** `Table(name, label, rows)` (or `Repeater(...).Table()`) shows the rows as a
table, stacked cards on narrow screens. Each column is one plain field: no layout node, upload,
rich text, markdown, map, key-value, list, nested repeater, tree or listbox. `when()` branches are
allowed (their group nodes are dropped, so the branch's fields become columns). A table that
breaks this panics with `A table repeater accepts only plain fields as columns.`

```go
f.Table("size_chart", "尺寸表", func(r *form.Form) {
	r.Select("fit", "版型").Required().Options(
		form.Option{Value: "regular", Label: "標準"},
		form.Option{Value: "loose", Label: "寬鬆"},
	)
	r.Number("chest", "胸圍").Required().Min(0)
	r.Decimal("ease", "鬆份").Decimals(1).
		ShowWhen(form.Eq(form.Row("fit"), "loose")).Required()
}).Max(12)
```

**Row conditions.** `form.Row(path)` is a condition path relative to the same row; `form.Root`
reads a field of the page. `Row` is valid only inside a row (anywhere else the form panics when
it is rendered or validated). Conditions, `When`, `EnableWhen`, rules and `After` hooks run per
row as they do at the root, and a hidden or disabled cell is never written: a row sent with a
value for a cell that its own condition hides keeps the stored value (or none), and a shown
`Required` cell that is missing is `size_chart.<i>.ease` required.

**Remote selects in rows.** `Remote` reads dependencies from the page. `RemoteWith(src,
map[string]form.Path)` takes condition paths, so a row's select can depend on a sibling cell:

```go
r.Select("city", "城市").RemoteWith(cities, map[string]form.Path{
	"region": form.Row("region"), // the same row's field
	"site":   form.Root("site"),  // a field of the form
})
```

`Row` is accepted in a row field only; a path naming a row index or `*` panics. The source
receives the dependency values only (`source.OptionContext` carries no row chain). On save, a
remote value in a row is checked against its source with the row's own dependencies.

#### Row keys

Every row carries an identity, `_brume: {key}`, made by the browser. The server **matches rows to
their stored data by key, never by position**. When a form is saved, each submitted row is merged
into the stored row with the same key: reordering rows moves each row's own data with it; keys
the form does not declare are kept; a row whose key is no longer submitted is removed, and its
uploaded files are deleted after the commit; a new key is a new row. A repeater that is omitted,
read-only or not shown changes nothing (nothing is deleted).

- A submitted row whose `_brume` is missing, is not an object with exactly the string key `key`
  (an `id` is refused too), or whose key is empty, over 512 bytes or used by an earlier row, is
  refused with `Invalid relation graph.` (untranslated, as brume-laravel's planner answers) at
  `items.<i>`; when several rows are malformed, the last one is reported. A `Distinct` duplicate is
  refused with the same text at `items.<i>.<path>`, where `<i>` is the later of the two rows and
  `<path>` is the path given to `Distinct` (`size_chart.1.meta.code`); a missing, null or empty
  value is never a duplicate. A repeater value that is not a list (a non-empty
  object, a scalar) is a field error at the repeater's own path, "must be an array" and "must be a
  list" (as Laravel's array rules); so is a list holding a row that is not an object (a scalar or
  a list), with "must be an array" only. These field errors come before, and suppress, any row
  error. A row count outside `Min`/`Max` is refused at the
  repeater's path with the standard array-size message (`The items field must have at least 1
  items.`); a repeater that was not submitted is not counted.
- **Stored rows** may be a JSON string, `[]byte` or already decoded values (see below). A stored
  row without `_brume` (data written before it existed) gets the key `legacy:` plus the hex
  SHA-256 of Go's JSON of `[form name, record key or null, template, ancestors, index]`; the key
  is written on the next save. brume-laravel hashes a different value, so the same unsaved legacy
  rows get different keys in the two connectors (G5a-R2).
- Stored rows that are not valid JSON, or are not objects, are a **500** that is logged; the
  stored text is never put in the page. Because every repeater's rows are planned first (as in
  Laravel), a broken repeater is a 500 even when the request did not submit it.
- Row errors are reported as Laravel's Resource save does (G5a-R1): root field errors come first
  and, when there are any, no row error is shown; otherwise only the **first failing row's**
  errors are returned, keyed `faqs.<i>.<child>` (nested: `variants.0.stock.1.qty`); otherwise the
  first `Distinct` duplicate (a row error beats a duplicate).
- **What a save rewrites.** A row that is saved is written in full: a stored row missing a child
  (data written before the child existed, say without `meta`) is saved with the values the page
  showed for it, the envelope's defaults (`"meta":{"color":null,"links":[]}`). A hidden or
  read-only cell keeps its stored value but is re-written in canonical spelling (a decimal
  `"1.50"` as `"1.5"`, a datetime `"2026-01-02T03:04"` as `"2026-01-02 03:04:00"`). So "an
  untouched repeater writes nothing" holds only for rows stored canonically, as Brume writes them.
- A password in a row reads `""` (the stored hash is never sent), as at the root.
- Rich text in a row is sanitised through `Config.RichText.Sanitize` on every read and once on
  save, as at the root; an empty `<p>&nbsp;</p>` answer fails `Required`.

#### Uploads and editor images in rows

`Image`, `File`, `MultipleImage` and `MultipleFile` and the editors' image uploads work inside a
row, also in stacked (nested) rows. An upload token is bound to its field template **and** the
exact row chain it was issued for (the template and key of each repeater the row sits in), and
the page sends that chain as the `rowContext` parameter of the upload and options requests (a
JSON list of `{path, key}`; an `id`, a chain with more or fewer links than the field has
repeaters above it, or a key over 512 bytes is a 422 `rowContext: Invalid options context.`). A
token for row A submitted in row B, or a kept `{path}` that is not one of that same row's stored
files, is a 422 at that path. Tokens issued before G5a carry no chain and stay valid at the root.

The endpoints check `ancestorSources` against the declared owner.

- options: a remote picker extra accepts the matching parent path, row context and dependencies.
  An unrelated or duplicate ancestor is a 422 `ancestorSources: Invalid options context.`.
- upload: a non-empty list is a 422 `ancestorSources: Invalid options context.`; a value that is
  not a JSON list is a 422 `rowContext: Invalid upload context.` (UploadController's shared
  check); invalid JSON or a value over 64 KiB is a 422 `ancestorSources: Invalid upload context.`.

A form whose uploads are only in rows needs `form.ID` (a Resource always has one); a bare form
without it answers the upload with the configure-`FormID` error, as brume-laravel's
`Configure Form::id()` does.

#### Embeds and the JSON column

```go
f.Embeds("meta", "外觀", func(e *form.Form) {
	e.Text("color", "主色").Required()
	e.Text("badge", "標籤")
})
```

`Embeds(name, label, fields)` stores its children together as one JSON **object** at `name`
(`meta` is a column holding `{"color":…,"badge":…}`), while the page shows them under the block's
label. A child's path is `name` + `.` + its own name (`meta.color`): that is its error key and
its condition path (`form.Root("meta.color")`). `name` may be dotted; only its first segment is
the column. Embeds nest (an inner name is relative to the block it sits in) and may sit in a
repeater row, where they are relative to the row. The block's value on the wire is an object, `{}`
when empty. A field at the block's path or above it, a second block at the same path, an embeds
in a `Row` and a captcha in a block panic.

Saving **merges** the submitted children into the stored object: other keys and their order are
kept, new keys follow in declaration order, and nothing is written when the merged object is the
stored one. A plain root field with a dotted name does the same (`f.Text("meta.note", …)`
merges into `meta`); writing a column whole and by dotted path in one form is an error.

**JSON columns are decoded by Go** (G5a-R4). A repeater, tree or embeds column may come from the
source as a JSON string (`sqlsource` TEXT or JSON), `[]byte`, or an already decoded `[]any` or
`map[string]any`. Strings are decoded keeping the stored key order. Brume writes a JSON string.
brume-laravel needs an array cast on the model and fails without one; Go has nothing to cast. A
host `DataSource` that wants native JSON values receives strings, as for key-value fields. An
embeds column that is not valid JSON is a logged 500.

#### Tree

```go
f.Tree("categories", "分類").Nodes(nodes).WithParents().Expand(false)

f.Tree("regions", "地區").
	IDColumn("code").TitleColumn("title").ParentColumn("up").RootParentID(nil).
	NodesFunc(func(ctx context.Context) ([]map[string]any, error) {
		return loadRegions(ctx)
	})
```

`Tree(name, label)` is a checkbox tree over rows with an id, a title and a parent id (columns
`id`, `name` and `parent_id`; `IDColumn`, `TitleColumn`, `ParentColumn` take an attribute or a
dotted path, which descends nested `map[string]any` values only). The nodes come from the host
(G5a-R5): `Nodes(rows)` with `[]map[string]any`, or
`NodesFunc(func(ctx) ([]map[string]any, error))`, called when the request first needs the tree
(its schema, its value, a condition reading it) and at most once per request, with the request's
context (`form.Env.Context`; a host calling `Envelope` directly sets it, else it is
`context.Background()`). An options request for another field never calls it. An error is a
logged 500 for the request that needed the tree. brume-laravel's closure or iterable becomes
these two.

The value is the list of checked ids (strings; a stored whole-number float such as `2.0`, which
`encoding/json` gives a Go host, reads as `"2"`), written as a JSON array string, always in node
order. `leaves` (the default) keeps leaf ids only, a checked parent standing for its leaves;
`WithParents()` also keeps every fully checked parent; `Independent()` keeps exactly what is
checked. An id that is not a node is refused (`Choose only items from the tree`). A stored value
may also be a JSON string, a comma-joined string of ids, or (from a host `DataSource`) a slice
of strings or of any integer type. `DisabledColumn` names an attribute whose truthy value
disables a node (and, in `leaves` and `all` mode, everything below it).

A row whose parent is empty, equal to `RootParentID` (`"0"` by default; a string, integer or
`nil`, then only an empty or unknown parent) or not a node is a root. More than 2000 nodes, a depth
beyond 20, a duplicate id or a cycle make the page and the save fail with a logged 500.

The grid's tree view, reordering and child-adding are in "Ordering and trees" below.

### Relations

G5b adds relation pickers (choose rows of another table) and relation-mode repeaters (rows kept
in another table). They work on the page form of a Resource. The snippets compile
in `example_g5b_test.go`.

#### Pickers

```go
products := source.Options(func(ctx context.Context, oc source.OptionContext) (source.DataSource, error) {
	return sqlsource.New(db, sqlsource.Postgres, "products"), nil
}, "name").Search("name", "sku").
	Column("sku", "貨號").Column("price", "售價")

// Pivot: one link row per selection, with its extras and its position.
f.RelationPicker("components", "組合內容", products).
	Pivot(sqlsource.Pivot(db, sqlsource.Postgres, "product_components", "product_id", "component_id")).
	OrderColumn("position").
	Extra(func(e *form.Form) {
		e.Number("quantity", "數量").Min(1).Required()
	})

// BelongsTo: the selected id goes into a column of the record.
f.RelationPicker("category", "分類", products).Multiple(false).BelongsTo("category_id")

// Direct: the chosen rows point at this record with a nullable foreign key.
f.RelationPicker("members", "商品", products).
	Direct(sqlsource.Direct(db, sqlsource.Postgres, "products", "category_id"))

// JSON (no relation call): a list of {id, ...extras} in the field's own column.
f.RelationPicker("related", "相關商品", products).
	Extra(func(e *form.Form) { e.Text("note", "備註") })
```

`RelationPicker(name, label, options)` searches the option source page by page through the
form's options endpoint. `Multiple(false)` makes the value one selection or `null` (the default is
a list). A selection is `{id: "<key>", ...extras}`; the id is a string. Where it is stored depends
on the mode:

| Mode | Declared with | Stored |
| --- | --- | --- |
| JSON | nothing | The field's own column, a JSON list (one object with `Multiple(false)`). Extras allowed. |
| BelongsTo | `BelongsTo(column)` | The id in `column` of the record. `Multiple(false)` only. Pass a writable source for extras. |
| Pivot | `Pivot(store)` | One link row per selection. Extras and `OrderColumn` allowed. |
| Direct | `Direct(store)` | The chosen rows point at the record. Extras are stored on the selected rows. |

Laravel's `associateBy` is covered by `sqlsource.Pivot`: give the association attribute as the
related column. The helper needs no key of its own on the link table, so it works with or
without a primary key.

A picker takes one of `BelongsTo`, `Pivot` and `Direct`. An extra may not be named `id` or
`_brume`. To update selected rows, use `BelongsTo("owner_id", writableSource)` with an
explicitly scoped data source sharing the save transaction, or `Direct(store)` with a store
that declares its identity columns. Authorize writes to the selected record in the host.

`Column(field, label)` on the option source (repeatable, in order) adds columns to each choice in
the picker; the search answer carries them as `columns`. Other remote fields ignore them. A
Pivot or JSON picker with extras also sends `hydrateAuthority: true` and answers lookups with
`authority`, so the page can fill the extras of a row it already has.

**Shape and eligibility.** These checks follow brume-laravel's, in its order:

1. Before any field rule, each picker whose selections are submitted (editable, active and
   present) has every id checked to be its canonical key (`"7"`, not `"007"`), and every *new*
   selection (one the record does not hold yet) looked up in the option source. A failure is
   `Invalid relation graph.` at the field, and it is the whole answer.
2. With the field rules, a value of the wrong shape (not a list of objects with a non-empty string
   `id`, or with `Multiple(false)` not one such object or `null`: `7` as an id, a list for a
   single picker, a bare string) is `<label> 必須是陣列。` at the field.
3. After the rules, a selection listed twice is `Invalid relation graph.` at its path
   (`picks.1`).
4. Last, a selection the record already holds that the option source no longer lists is
   `Selection is not currently eligible.` at the field.

Eligibility is checked without a lock. A BelongsTo whose stored column points at a row that no
longer exists reads as `{id}`; it counts as a selection the record holds, so submitting it is
`Selection is not currently eligible.` and the user has to clear it. (Laravel reads such a
dangling BelongsTo as `null`, so only a hand-made request resubmits it, and Laravel answers
that with `Invalid relation graph.`.) Likewise a Pivot link row whose related row was deleted
still shows, counts as held and on resubmit is `Selection is not currently eligible.`: the
`sqlsource.Pivot` store reads link rows without the related table, while Laravel's
BelongsToMany read joins it and drops the row (ruling T7-b). Removing the selection clears it;
a database foreign key with a cascade normally prevents the situation.

A BelongsTo writes the selection's id as a string, so a `Saved` hook sees a string in the
column, not the integer the database stores:

```go
f.Saved(func(ctx context.Context, rec source.Record) (*page.Feedback, error) {
	id, _ := rec["category_id"].(string)
	_ = id
	return nil, nil
})
```

A stored JSON picker that is not valid JSON, or holds a selection without a valid id, is a logged
500; the stored text is never shown.

#### Relation repeaters

```go
f.Repeater("lines", "明細", func(r *form.Form) {
	r.Text("sku", "貨號").Required()
	r.Number("qty", "數量").Min(1)
}).HasMany(sqlsource.HasMany(db, sqlsource.Postgres, "order_lines", "order_id")).
	OrderColumn("position").Min(1).Max(50)
```

`HasMany(store)` on a repeater keeps its rows as rows of another table that point at the record.
The repeater is declared on the page form with a plain name (no dot). Its row keys come from the
store: a stored row reads as `_brume: {key: "record:<id>", id: "<id>"}`, and the browser sends
`_brume.id` back for a row that already exists. A new row has no `id`. A submitted id is used only
after Go has matched it against this record's stored rows: another record's row, a deleted row
and `"007"` are `Invalid relation graph.` at `lines.<i>`, and nothing is written. On create, a
row with an id is refused the same way. Row fields, `Min`, `Max`, `Distinct`, `Table` and row
conditions work as in JSON repeaters (see above). A value that is not a list of objects, `{}`
included, is `<label> 必須是陣列。` at the field, as in Laravel, and every child is kept.

`OrderColumn(column)` makes the rows sortable and writes each row's position, a 0-based list
index, to `column` (on a Pivot picker, each selection's position). Without it the rows come back
ordered by id. The column may not be a row field, an extra, or a column the store identifies rows
by.

#### Child stores

```go
type ChildStore interface {
	Children(ctx context.Context, parent, order string) ([]source.Child, error)
	Save(ctx context.Context, parent string, diff source.ChildDiff) error
}
```

`sqlsource.HasMany`, `Pivot` and `Direct` are the SQL stores. All take `(db, dialect, table, ...)`
and `sqlsource.StringParent()` when the parent key is a string. Ids are the table key (`Key`,
`StringKey`; integer `id` by default); for a pivot the key is the related column.

| Store | Removed | New row | Existing row |
| --- | --- | --- | --- |
| `HasMany(db, d, table, foreignKey)` | `DELETE` | `INSERT` with the foreign key set | `UPDATE` of the changed columns, by key and parent |
| `Pivot(db, d, table, parentColumn, relatedColumn)` | `DELETE` of the link | `INSERT` of both columns and the extras | `UPDATE` of the changed columns, by the pair |
| `Direct(db, d, table, foreignKey)` | foreign key set to `NULL` | moved (`UPDATE`), never inserted | foreign key set to the record, wherever the row was |

A removed row is deleted for good (no soft delete). A child table that has rows of its own
needs a database foreign key rule (cascade or restrict).

`Children(ctx, parent, order)` returns the parent's children, locked inside a transaction, ordered
by `order` when set, then by id. `parent` is the record's key. `Save(ctx, parent, diff)` applies a
`ChildDiff`: `Removed` ids first, then `Rows` in submitted order. A `ChildWrite` has the child
`ID` (`""` for a new repeater row), `Exists` (the row is already a child) and `Values`, which for
an existing row holds only the changed columns, plus the order column when its position changed.

A host with its own storage implements the two methods:

```go
func (s memLines) Save(ctx context.Context, parent string, diff source.ChildDiff) error {
	tx, ok := sqlsource.Tx(ctx)
	if !ok {
		return errors.New("lines: no transaction in ctx")
	}
	for _, id := range diff.Removed {
		if _, err := tx.ExecContext(ctx, "DELETE FROM lines WHERE parent = ? AND id = ?", parent, id); err != nil {
			return err
		}
	}
	for _, w := range diff.Rows {
		_ = w.Exists // true: update w.Values by w.ID; false: insert
	}
	return nil
}

// Optional: lets the form refuse an OrderColumn or extra that names these columns.
func (memLines) IdentityColumns() []string { return []string{"id", "parent"} }
```

- **Transactions.** A save runs in one transaction only when the Resource's `Source` is a
  `source.Transactor`; otherwise each sqlsource store opens its own transaction and a failure
  cannot undo the stores written before it. A store must join the form's transaction with
  `sqlsource.Tx(ctx)`, and return an error when there is none. The sqlsource helpers return an error, a logged 500, when the context
  carries a transaction on another `*sql.DB`, so all relations of one form must use the database
  of the Resource. Any error from `Save` rolls back the record and every store written before it.
- **`source.ChildIdentity`.** The sqlsource stores implement this optional interface
  (`IdentityColumns() []string`). Without it, a host store gets no check that `OrderColumn` or an
  extra does not name the identity column.
- **`Exists: true` with no matching row.** The sqlsource stores do nothing and report no error.
  The form only sends ids it has matched.

#### What a save does

- The write order is: the record (with its BelongsTo columns), then each relation container in
  declaration order, removals before upserts.
- A container missing from the request keeps every child. `[]` removes every child. A read-only
  container, or one that is inactive (hidden by `ShowWhen`, say), keeps its children and ignores
  what was submitted.
- A container that was submitted but whose diff is empty (nothing removed, no new row, no changed
  column) calls no `Save`; neither does an absent, read-only or inactive one.
- On create, children are written with the new record's key.
- A selection or row that is reordered keeps its extras; undeclared link columns keep their values.

#### Nested relations

Each cell describes a child declared directly on the owner, including picker
`Extra` fields. A JSON repeater or picker stores its children in the same
document. The model columns require a stable owner key.

| Owner | JSON repeater | JSON picker | HasMany | Pivot | Direct | BelongsTo |
| --- | --- | --- | --- | --- | --- | --- |
| Resource | Yes | Yes | Yes | Yes | Yes | Yes |
| JSON repeater row | Yes | Yes | — | — | — | — |
| JSON picker selection | Yes | Yes | — | — | — | — |
| HasMany row | Yes | Yes | ID | ID | ID | — |
| Pivot selection | Yes | Yes | ID | ID | ID | — |
| Direct selection | Yes | Yes | ID | ID | ID | — |
| Writable BelongsTo selection | Yes | Yes | Yes | Yes | Yes | — |

- **ID** requires the owner's store to implement `source.ChildIDStore`. Its
  `SaveIDs` must return one distinct, nonempty key per submitted row in order,
  preserving existing keys and every selected ID. Only new HasMany rows get
  generated keys. The entire batch is checked before descendant writes.
- **—** is refused by `CheckResource`. BelongsTo extras require an explicit
  writable source. Direct extras require identity columns.
- Pivot JSON fields belong to the link. Model descendants belong to the
  **selected record** and are shared by every parent selecting that record.
  Expose these fields only to users allowed to edit the shared record.
  Removing a link preserves that record and its model descendants.
- A hard-deleted HasMany row or Pivot link is recreated on resubmission.
  Configure foreign keys for child deletion. To restore a soft-deleted Pivot
  link with its original primary key, use
  `store.SoftDelete("deleted_at").RestoreRemoved()` and a unique constraint
  on the parent/related pair. Direct detaches and reattaches an existing row.
  Clearing BelongsTo removes the reference. JSON items are removed and re-added.
- Run `go test -run TestRelationOwnerMatrix -count=1` in `dbtest/` for the
  SQLite HTTP lifecycle checks. See `cmd/brume-demo/advanced.go` for setup.

#### Limits

- HasMany rows support remote fields and uploads. Pivot, Direct and BelongsTo extras can load remote options using the parent picker context. Use UniqueIn with a scoped child source. Relation editors may enable Images().
- A Pivot, Direct or BelongsTo picker, or a HasMany repeater, inside an `Embeds` block panics
  `An Eloquent relation requires a model owner, not a JSON row.`.
- An action form and quick create refuse relation fields with the existing plain-fields panic
  (`PlainFields`). An upload `Extra` refuses them with `Upload extras must be flat non-upload
  fields.`
- Clearing a NOT NULL BelongsTo, or deselecting a Direct row whose foreign key is NOT NULL, rolls back and returns 422 on supported database constraint errors.

### Ordering and trees

G5c adds drag-to-reorder lists and tree lists. They work on any grid, standalone or a Resource's.
The snippets compile in `example_g5c_test.go`.

```go
g.Source(src).
	Orderable("position", false). // the order column; true numbers from the highest down
	ReorderLabel("title").        // what the 調整順序 dialog shows per row
	OrderSaved(func(ctx context.Context, changed []string) error { return nil })

g.Source(src).
	TreeView("parent_id", "position", grid.TreeOptions{MaxDepth: 3, Root: 0}).
	Deletable()
g.Column("title", "Title").Primary()
```

- **`Orderable(column, desc)`** is for a flat list. The rows are numbered 1, 2, 3, ... in
  `column` (with `desc`, the first row gets the highest number). The order covers the whole
  Source, never the page's search, filters or sort. Without a sort from the URL the list is shown
  in this order, and rows whose value is NULL come last (they get a number on the first save). A
  sort the user picks wins over it; `DefaultSort` cannot be used with it.
- **`TreeView(parent, order, TreeOptions)`** is for rows that point at a parent row. It shows
  **every row at once**, without paging, depth first with siblings in `order`; a row whose parent
  is missing from the Source is shown as a root, and a cycle is cut. `Root` is the stored parent
  of a top-level row (`0` for Dcat-style tables, `nil` for NULL; it matches as a string, so `0`
  and `"0"` are the same). `MaxDepth` limits the levels (a root is level 1; 0 is no limit; a
  negative value panics). A tree has no search, filters, sortable columns, batch actions, inline
  editing or `Fixed` columns: building the grid panics with a message saying which one to remove.
  `Deletable` is allowed and deletes one node at a time.
- **When to use which.** `Orderable` when rows have one position among all rows; `TreeView` when
  they also belong to a parent. Using both on one grid panics.
- **Permissions.** The reorder endpoint (`<grid>/_brume/reorder`) needs `update`. Without it a
  list shows its order but offers no dragging or 調整順序, a tree still shows its levels but
  gets no `reorder` endpoint, and a POST is a 403. The endpoint's GET (the 調整順序 list) needs
  only the view ability. Reorders are not written to an operation log (Go has none).
- **What a save writes.** Dragging a row, or saving the 調整順序 dialog, renumbers the rows
  whose number changed (1..N). Each goes through `DataSource.Update`, one call per changed row,
  with only the order column; a moved tree row also gets the parent column (`Root` for the top
  level). The answer carries an undo that the page offers as a toast. A scope that no longer
  matches what the page showed (a row added or removed meanwhile) is a 409; a move under its own
  descendant or beyond `MaxDepth` is a 422. The texts come from `grid.reorder.*` in `i18n`
  (Laravel's).
- **`OrderSaved(fn)`** runs after a save changed something, with the
  normalized keys (strings) of the rows whose value changed. On a `source.Transactor` source
  (`sqlsource`) it runs inside the same transaction and an error rolls the order back; without a
  Transactor the earlier writes stay. Either way a `*page.ValidationError` is answered as a 422
  and any other error is a logged 500. Without
  `Orderable` or `TreeView` the grid panics when it is built.
- **新增子項.** A Resource's tree gets a row action `add-child` (key reserved) that opens the
  create form with `?_brume_parent=<id>`; the form then starts with the parent field set to that
  row. It is offered when the user may update and create, and left off for a node at `MaxDepth`
  or one `TreeOptions.AddChild` refuses. `TreeOptions{NoAddChild: true}` leaves it out and frees
  the key. The prefill is silent: an unknown, malformed or missing id, a form without the parent
  field, or a flat list just gives a plain form, and nothing checks the parent again on save.
- **`Column.Tree(depthField)`** indents the cell by the row's depth and works on any grid, as
  display only: the source must already be in tree order (a `TreeView` grid supplies depth
  itself). It takes a field name only; a depth that is not an integer of 0 or more (NULL is 0)
  is a logged 500.

#### Limits

- G5c-R3: `source.Order.NullsLast` and `source.Query.Lock` are new. `sqlsource` writes
  `<col> IS NULL, <col> <dir>` and, inside `InTx` on PostgreSQL or MySQL, `FOR UPDATE`; it
  ignores `Lock` outside a transaction and on SQLite. A host `DataSource` that ignores these
  fields still works, but its NULL order values may sort first and its reads are not locked.
  On a `Transactor` a reorder reads its scope twice: a locking read in key order, then the
  ordered read, so a reorder that waited on another's locks sees the committed order
  (PostgreSQL sorts a `FOR UPDATE` read before it locks).
- G5c-R4: writes are one `DataSource.Update` per changed row, only the order column (and the
  parent column for the moved row), with no model events. `sqlsource` does not stamp
  `updated_at`; a host source that does differs from Laravel's `toBase()->update()`. Without a
  `Transactor` the writes run one by one, so an error midway leaves the earlier ones.
- G5c-R6: `Column.Tree` takes a field name only (Laravel also takes a closure).
- A tree reads every row once per request; keep it to a few thousand rows. A list's 調整順序
  dialog loads at most 1000 rows, and a list with more answers a 422.
- See the custom page with a tree grid at `/category-board`.

## Demo

```sh
cd cmd/brume-demo
go run . -demo     # http://127.0.0.1:8141/admin  admin / admin-password
```

The demo needs Go 1.26 or newer (its own `go.mod`; the library itself needs 1.24). It is a
separate module, so its dependencies (chi, SQLite, bcrypt, bluemonday) stay out of this module.
`-demo` uses a fixed, public secret. Without it, the demo requires `BRUME_SECRET`. `-db file.db`
keeps the database; otherwise each run starts fresh in a temporary directory. The disabled account
`blocked` / `blocked-password` shows the refused-login path.

The 資料 menu group has four Resources on the demo's SQLite, with the rows brume-laravel's
workbench seeds:

- 訂單 (`orders.go`): 60 orders; filters (客戶 is a remote select), a scope and a selector, inline
  status edits, 標記出貨 / 退款 actions, the 取消訂單 action form (a reason, appended to 備註),
  quick create, delete and Excel export. The form opens in a modal; a new order gets its
  `BR-<date>-<ULID>` number in a `Saving` hook.
- 商品 (`products.go`): 30 of the workbench's 64 products, DEMO-030 being the bundle and DEMO-003
  and DEMO-005 synced from the ERP (their basic data is read-only); a 上架 switch, the 分類
  filter and batch actions. The page form has sections 基本資料 (with a 標籤顏色 colour and its
  swatches), 商品介紹 (an `html` note), 圖片 (a cover image and a 相簿 gallery with a 連結 per
  image), 預購 (shown when 預購商品 is on), 銷售與限購 (a remote 分類 select in tree order; a
  `Saving` hook refuses a 總限購 below what was sold and updates 剩餘可售) and 組合內容 (shown when
  組合商品 is on: a Pivot relation picker over `product_components` that offers every product but the
  one edited, with a 數量 per component and its order; DEMO-030 holds DEMO-001 ×2 and DEMO-002 ×1). 基本資料
  ends with a read-only 「ERP 備註」 rich text view (set on the ERP rows) and 商品介紹 holds the
  「商品說明」 rich text editor (images up to 2 MB); both render with a made-up storefront stylesheet
  served at `/storefront/`, and DEMO-001, 002 and 005 carry its layout sample. 商品介紹 ends with
  a 常見問題 repeater (at most 6 rows of a 問題 and a required 回答 editor without images); DEMO-001
  and 002 carry two rows each. The demo's sanitiser is the README's bluemonday policy. A product
  a bundle still uses cannot be deleted (a `Deleting` toast names the bundle); a deleted bundle
  takes its component rows with it.
- 商品分類 (`categories.go`): the workbench's three categories (服飾 with its child 外套, and 家居). The
  list shows 分類名稱, indented by level with each parent right before its children (from the
  `product_category_tree` view, which `Column.Tree` reads the depth from), and 商品數, which a
  wrapping DataSource adds with one grouped query per page; the row tools are a later feature.
  The form has 分類名稱, a remote 上層分類 select in tree order without the category itself and its
  descendants (clearable, 無（頂層）), and a Direct 商品 picker: a save moves the chosen products into the category and leaves the
  deselected ones uncategorised. A category with sub-categories cannot be deleted; a deleted one
  leaves its products uncategorised.
- 欄位示範 (`showcase.go`): 40 items with the G4a fields, in the section titles of the workbench's
  Grid 示範 form: 基本資料 (with the id), 媒體 (cover, a gallery with a 連結 per image, documents),
  其他欄位 (ip, rate, slider, range, icon, time range, time, month, year, time zone and a
  查看商品列表 button), 結構型欄位 (key-value, list, a 尺寸表 table whose 版型 shows 寬鬆說明 when 寬鬆, the
  運送方式 select with three `When` branches, a 相關分類 tree, listbox, autocomplete and a collapsed
  進階設定 fieldset), Markdown 與地圖 (a Markdown 商品介紹 with image uploads and a 門市位置 map) and 其他
  (e-mail, mobile, telephone and a 附加資訊 `Embeds` block in the JSON `meta` column: 顏色, 附註 and an
  alpha 強調色). Items 1 to 3 hold the workbench's fixed values (item 3 has no document and no point).

The 排序示範 group has the workbench's three drag-to-order pages (G5c):

- 網站選單 (`navmenus.go`, `/nav-menus`): 18 menus in two levels, a `TreeView` with `MaxDepth: 2`.
  The 上層選單 select offers the root menus (none to a menu that has sub-menus); a menu with
  sub-menus cannot be deleted.
- 首頁橫幅 (`banners.go`, `/home-banners`): 45 banners, 20 a page, `Orderable("sort", false)`, with a
  title search and a 上架狀態 filter. Banners 41 to 45 have no sort value yet and list last.
- 分類排序 (`/product-category-tree`, in `categories.go`): the 商品分類 categories as a `TreeView` with
  `MaxDepth: 3`, with 商品分類's form and delete. The 商品分類 list follows a move at once, because
  its view computes the order.

驗證碼示範 (`/admin/captcha-demos`, `captcha.go`) is a one-field form with a captcha, kept out of the
menu as in the workbench. Its provider draws `7777` every time (with one-shot ids): a demo
answer, never one for a real admin. Without `-e2e` the map uses OpenStreetMap's tiles and has no
address search (no geocoder is configured).

The 本月 scope means the month of the newest order, so the seeded data never leaves it empty.
Uploaded images and files are stored in `uploads/` next to the database and served at
`/uploads/`; a ticker runs `CleanUploads` every hour.

A database kept with `-db` from before G5a lacks the 商品 `faqs` column and the 欄位示範 `size_chart`,
`related_categories` and `meta` columns (from before G4b, also the rich text, Markdown and map
columns; from before G4a, the whole 欄位示範 table): delete the file and let
the demo create it again. The demo creates missing tables but never adds columns to a kept one.

The Playwright suite in `e2e/` builds and starts the demo itself with `-e2e`: map tiles come from the
demo's own `/admin/_demo/tile/…` route, a fake geocoder answers the address search (with
throttled, failing and empty queries), and `/admin/_demo/rich-text/…` routes reset and read the
商品 rich text and FAQ rows, so no request leaves the machine. Its `_demo` routes overwrite data and do not ask
anyone to sign in, so the demo refuses `-e2e` without `-demo` or with `-db`: it only runs on a fresh
temporary database. The write routes take JSON only (415 otherwise).

```sh
pnpm --dir e2e install
pnpm --dir e2e exec playwright test --grep-invert @visual
```

Screenshot tests (`@visual`) compare against Linux baselines. Those are generated only by the CI
workflow's `update-snapshots` dispatch. `ordering.spec.ts` (the 排序示範 pages, with an axe audit of
each) runs in its own Playwright project; on CI it waits for every other spec, since its moves
would show in their screenshots.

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
- **Remember me** extends the session to `Config.RememberLifetime` (30 days by default).
  A negative duration disables extended login.

## Custom pages, forms and integrations

- Use `brume.CustomPage` with `page.Row`, `Column`, `Tabs`, `Card`, `Text`, `Table`,
  `Alert`, `Callout`, `Markdown`, `Code`, `Modal`, `LazyModal`, `DialogForm`, `DialogTable`
  and `Form`. Register lazy content with `Admin.Fragment`. A `brume.GridLayout` takes exactly
  one `page.Grid()`. The demo's `/category-board` combines a category tree and a metric.
- Wrap a stat, line, bar, donut or radial metric in `page.Ranged` to load just the requested
  card on a range change. Give each card a distinct key. See `metrics_test.go`.
- Use `Form.Widget` for alert, callout, markdown, code and table content.
  `SelectTable` and `MultipleSelectTable` are grid filter inputs. For relation picker search,
  declare `OptionSource.Section(key, label)` and apply `OptionContext.Section` in the query.
  A lookup without a section searches across tabs. Apply authorization on every query.
- `grid.CheckboxEditor` and `grid.TagsEditor` store JSON lists. `Column.SwitchGroup`
  writes the declared booleans. `grid.CustomEditor` accepts a custom validation rule.
- `sqlsource.Pivot(...).SoftDelete("deleted_at").RestoreRemoved()` restores removed links.
  Give each parent and selection pair a unique key. Use a nullable timestamp column.
- Call `f.Steps()` before declaring top-level sections. Set `Config.DraftDir` to a private
  directory per application or use `f.Steps(false)` to opt out. With neither `DraftDir` nor
  `DraftStore`, the form is served as `f.Steps(false)`: the steps work, no draft is saved,
  the draft endpoint is a 404 and a warning is logged once. Drafts are scoped to the
  signed-in user, URL prefix, resource and record. They expire in 30 days and exclude
  passwords and captchas. Verified temporary uploads can be restored. Schedule `Admin.CleanDrafts(ctx)` to reclaim disk space.
  Use a single writer process per directory. The demo's `/promotions` uses these features.
- Use `form.Form.Component` with a server rule and register React components in
  `frontend/src/components.ts` under fields, displays or components. Rebuild the frontend.
- `gormsource.New(db, sqlsource.SQLite, "products")` borrows the SQL pool via `DB()`.
  Specify scopes explicitly. The adapter runs SQL directly without GORM hooks or model defaults.
- Run `go run ./cmd/brume-make admin Products name:text price:number` to print a resource.
  Pass each editable field explicitly. Supported types are text, number, email, bool, date,
  datetime, time and textarea. Supply the generated resource's Open function before registering it.

### Preview and create a resource package

The original positional command prints Go source to stdout. With `-out`, the
command previews a file plan and unified diffs. Put flags before the package
name. Use a relative path from the working directory and an exported ASCII
resource name. The resource file is always included. Each `-with` option
can be used independently, including with the existing inspection modes.

```sh
go run ./cmd/brume-make -out admin -with model,show,locale,seed,action admin Products name:text:required price:number
go run ./cmd/brume-make -out admin -with model,show,locale,seed,action -apply admin Products name:text:required price:number
```

`CREATE` marks new files and `UNCHANGED` leaves existing matching bytes
and timestamps alone. `CONFLICT` preserves an edited file. On conflict,
`-apply` stops before creating any files. Review the diff and merge edits
manually. Removed options never delete files. Absolute paths, parent
components and symbolic links in the destination are rejected. Use one
writer per package. File creation is exclusive. An interrupted write or
filesystem error may leave a partial package, so inspect a fresh preview
before retrying. Preview output can contain local edits.

For the example above, register the generated package with the host's
scoped source factory and permission policy.

```go
products := admin.Products{
    Open: openProducts, // func(*http.Request) source.DataSource
    Locale: func(*http.Request) string { return "zh_TW" },
}
panel.Resource("/products", "Products", products, brume.PermissionKey("products"))
```

- `model` supplies `admin.ProductsModel{Name: "Tea", Price: 5}.Record()`
  for application writes. Adjust numeric precision and nullable fields to
  match your schema.
- `show` renders only declared fields at `/admin/products/show/1` under the
  default prefix. `locale` adds a request locale callback and editable
  Traditional Chinese labels with English fallback. Omit the callback
  field when generating without `locale`.
- `seed` adds `admin.SeedProducts(ctx, src)`. Invoke it explicitly on an
  empty development source. Sequential reruns with existing rows skip
  insertion. Review the sample values first. It calls the source directly
  and does not run HTTP form validation.
- `action` registers a read-only `inspect` row action requiring
  `products.view`. It reports the selected ID.
- Auto-inspection excludes common secrets including API keys and private
  keys. Always review the field list. Explicit field specifications remain
  under the caller's control.

Run `GOPROXY=off go test -race -count=2 -run '^TestScaffold' ./cmd/brume-make`
with cached module dependencies. The tests build isolated generated packages
and send requests through the registered resource.

## Local candidate features

The frozen frontend lockfile pins UI alpha.55, which includes remote
listboxes (since alpha.52), with no local patches. Rebuild with
`pnpm --dir frontend install --frozen-lockfile`, `pnpm --dir frontend build`
and `node frontend/scripts/check-dist.mjs`.

- Implement `DetailResource.Show(request, record)` to expose a scoped detail page at `/<resource>/show/{id}`. Return `ErrForbidden` for additional row restrictions.
- Use `Grid.ColumnGroup`, `Grid.Toolbar`, `Grid.RowTool` and `Filter.Header` to organize the list. Filters support `Where`, `WhereBetween`, `Year`, `Month`, `Day`, `FindInSet` and `JSON`.
- Use `Form.Tree(...).Nodes(...).DialogTree(true)` for a searchable modal. RemoteTree("/admin/category-options") accepts pages of whole branches from TreePage. The demo includes a live promotion preview and address editor. Database checks run before commit for choice counts and previously awarded gifts.
- Configure `Config.RememberLifetime` for persistent sign-in. A negative duration disables it. Set `Config.DraftStore` to a migrated `SQLDraftStore` to share drafts across processes. Share upload storage and signing keys too.
- The independent module (`github.com/brume-ui/brume-go/integrations/gorm`) exposes `New[Product](db, scope)` with model hooks and scoped writes. Set ownership on create in your model. Run tests inside that module.
- Generate a starting point with `go run ./cmd/brume-make admin Products -sqlite app.db products` or `go run ./cmd/brume-make admin Products -model product.go Product`. Review the inferred columns, permissions, and validation before registering the resource.
- The optional `dbtest/compose.yaml` runs two disposable test databases for 90 seconds with `docker compose up --abort-on-container-exit`. In that directory, once both services are ready, run `go test ./... -count=1 -args -brume-local-pg -brume-local-mysql`. The suite drops and recreates tables. Use disposable databases exclusively.

The host supplies authentication, authorization and audit policy. SQL HasMany removes owned uploads after commit for permanent deletions. Only opt into `PurgesChildren() bool` if child records and their files are exclusively owned and permanently deleted.

## Licence

MIT. See [LICENSE](LICENSE).

### Optional administration and model children

#### Two back offices on one host

Use `NewProfiles` when each back office has a private SQL database, login
realm and file tree. Existing single-admin applications can keep `New`.
For example, given two open databases, authenticators and independent random
secrets of at least 32 bytes each, mount both paths on one server:

```go
panels, err := brume.NewProfiles(ctx, "/srv/shop/private",
    brume.ProfileConfig{
        Name: "east", DB: eastDB, Dialect: sqlsource.Postgres, Owners: []string{"1"},
        Config: brume.Config{Prefix: "/ops/east", Auth: eastAuth, Secret: eastSecret, SecureCookies: true},
    },
    brume.ProfileConfig{
        Name: "west", DB: westDB, Dialect: sqlsource.Postgres, Owners: []string{"1"},
        Config: brume.Config{Prefix: "/ops/west", Auth: westAuth, Secret: westSecret, SecureCookies: true},
    },
)
if err != nil { return err }
for _, name := range []string{"east", "west"} {
    panel, _ := panels.Lookup(name)
    // The application's items Resource returns this source from Source(r).
    panel.Admin.Resource("/items", "Items", items{src: panel.Source("items")},
        brume.PermissionKey("items"))
}
mux.Handle("/ops/", panels)
```

- Keep names stable and unique within the deployment. Use a lowercase letter
  followed by up to 47 lowercase letters, digits, underscores or hyphens.
  Prefixes are explicit, non-overlapping paths without trailing slashes.
  The constructor rejects duplicate names, secrets and pools, missing owners,
  or overrides of Authorizer, SessionCookieName, Storage, PrivateUploads, UploadTemp, DraftDir
  or DraftStore. The caller closes the databases.
- Each database records its name and prefix in the singleton `brume_profile`
  row. Reopening with the same pair reruns idempotent management and draft
  migrations. A second pool pointing at that database with a different pair
  fails, including after restart. Plan database and file migrations explicitly
  before renaming a profile or changing its prefix. Startup is not a transaction
  across databases and directories. If a later migration fails, earlier
  bindings can remain. Correct the setup and retry with those same bindings.
- Each Admin has its own registered Management, cookie path, named session
  cookie, upload signatures, SQL drafts, form and grid IDs and login throttle
  namespace. The XSRF cookie keeps its standard name under each prefix.
  Store the trusted private directory outside any static file server.
  Uploads use `<name>/upload-temp` and `<name>/files`. Serve saved files
  through the profile handler, which checks login and `profile_files.view`,
  and sends `Cache-Control: private, no-store`. By default the grant covers all
  files in that profile. Set ProfileConfig.CanDownload to narrow it. Schedule `panel.Admin.CleanUploads` for each panel.
- The server selects `brume.ProfileFrom(r.Context())` by path. Use
  `panel.CacheKey("items:1")` for host cache entries. Resource and grid
  sources must implement `UsesDatabase(*sql.DB, sqlsource.Dialect) bool`
  and match that profile. A mismatched source is a server configuration error.
  Host code still owns authentication (including any CurrentUser cookies),
  custom pages, relations, option queries, actions, workers and caches. Bind
  their dependencies to that same panel and never select a database by a
  submitted field. Paths share one browser origin. Only serve mutually
  trusted frontends on the same host.

Run `cd dbtest && go test -race -run '^TestProfiles$' -count=2 .` for the
SQLite HTTP example with a shared cookie jar, parallel saves of ID 1, and
cross-profile session, CSRF, upload, file and database rejection checks.

#### Operation events

Set `Config.Operations` to an implementation of
`RecordOperation(context.Context, brume.OperationEvent) error` or use the SQL
sink. For example, with a host configuration and a trusted request ID set in
the context by middleware:

```go
events, err := brume.NewSQLOperations(ctx, db, sqlsource.Postgres, 30*24*time.Hour)
if err != nil { return err }
cfg.Operations = events
cfg.OperationID = func(ctx context.Context) string {
    id, _ := ctx.Value(requestIDKey{}).(string)
    return id
}
// Pass cfg to New or ProfileConfig. Schedule events.Purge(ctx) daily.
```

The observer receives one event after a recognized resource or grid operation
including list/detail/form reads, creates, edits, deletes, row and batch
actions, exports and reordering. Custom pages, workers and external side
effects remain host responsibilities. `Outcome` is `success`, `failure` or
`cancelled` (including a grid Rollback answered with HTTP 200).
`Transaction` reports `committed` or `rolled_back` only for a confirmed
outer SQL source transaction. It stays `unknown` for an unconfirmed
transaction and `none` without a transaction. Callback writes outside that
transaction can survive a cancellation.

Use opaque actor IDs and static action keys. Events carry those identifiers,
the registered route, profile (or Admin prefix), operation, target, HTTP
status, outcome, transaction status, time and an opaque event ID. Brume
omits submitted values, record IDs, query strings, credentials and callback
messages. With observation enabled, Brume diagnostics retain the subsystem
and error type and omit raw errors, paths and stacks. Configure host logging
and any attributes already bound to the host logger separately.

- Each request gets a random ID unless the host supplies one. Set a unique
  trusted ID per logical operation and reuse it only for retries. Never trust
  a client header directly. Replicas need the same secret and profile.
  A keyed digest scopes IDs by profile, actor, route, operation, declared
  action, target, record or sorted selection, outcome and status. Failed
  attempts and later successes remain distinct. A unique key in
  `brume_operations` deduplicates events across observers. Business writes
  still run on each request.
- Use one positive retention period per shared table. `Purge` deletes expired
  rows and returns their count. Delivery of an already expired event is ignored.
  Deduplication lasts while the row exists.
- Delivery is synchronous and best effort with a separate five-second
  context. Sink errors are logged independently of the HTTP result. Keep
  `Management.AuditedSource` for writes requiring a transactional audit row
  in `brume_logs`. Those records have their own retention policy.

Run `cd dbtest && go test -race -run '^TestOperationDrivers$' -count=2 .`
on disposable databases. The test recreates `items`, checks real HTTP writes
and SQL outcomes on each configured driver, and tests expiry in isolated SQLite.

#### Management storage

Use one private database or schema per admin profile. The SQLite shortcut
`brume.NewManagement(db, "root")` and the dialect-aware
`brume.NewSQLManagement(db, dialect, "root")` initialize the management
tables. Supported dialects are SQLite, PostgreSQL and MySQL 8.4. Startup
reapplies the table creation statements without clearing existing records.
MySQL DDL may implicitly commit, so fix any failed statement and retry startup.

For a custom store or a wrapper around the SQL implementation, construct
the authorizer explicitly. Here `cfg` already has authentication and a secret.

```go
store, err := brume.NewSQLManagementStore(db, sqlsource.Postgres)
if err != nil { return err }
m, err := brume.NewManagementWithStore(ctx, store, "root")
if err != nil { return err }
cfg.Authorizer = m
admin, err := brume.New(cfg)
if err != nil { return err }
if err := m.Register(admin); err != nil { return err }
```

Owner IDs supplied to these constructors belong to the default guard. Keep authentication and
CSRF protection enabled. Only owners administer users, grants, roles, menus
and settings. The log is read-only in the panel. For other users each check
reads current grants on the primary and additional roles of an active user.
Deleting a grant or an assignment, or disabling a user, takes effect on the
next check. Store errors deny access.

Every list except the log offers the delete action, for one row or a
selection, and each deleted row writes an audit row. The SQL store deletes
an administrator together with their assignments, and a role together with
its grants and assignments. A role that is still an administrator's primary
role is refused with a 422: give those administrators another role first.
A setting is a free name and value, so deleting one only returns
`m.Setting` to `sql.ErrNoRows`. The role and administrator IDs entered on
the administrator, assignment and grant forms must name existing rows: an
unknown ID is a 422 on that field, as an invalid `parent_id` is on a menu. Read settings with `m.Setting(ctx, name)`.
Keep credentials outside these settings.

##### Multiple login guards and managed navigation

Keep the host's `CurrentUser` and `LoginURL`. When two authenticated
realms can issue the same user ID, have the user implement
`auth.GuardedUser`. Resolve the realm from a verified host session.
Never accept a guard from client headers, form values or query parameters.

```go
type staffMember struct{ auth.User }
func (staffMember) BrumeGuard() string { return "staff" }
```

For example, use the following owner policy in place of the constructor
above. The owner has ID 42 in the staff realm only.

```go
m, err := brume.NewGuardedManagement(ctx, store,
    brume.GuardIdentity{Guard: "staff", Subject: "42"},
)
if err != nil { return err }
```

- For profiles use `ProfileConfig.GuardOwners` alongside the default
  guard's `Owners`. Plain users and pre-upgrade sessions use `default`.
  An explicit guard must match `[a-z][a-z0-9_-]{0,47}`. Invalid identities
  are guests. Built-in login pins both the ID and guard returned by
  `Attempt` and checks them again on `Find`. Since `Find` receives just
  the ID, use host authentication for ambiguous lookups.
- Each administrator row has a unique pair of `guard_name` and `subject`.
  Grant roles to that row's numeric ID. Role definitions are shared in a
  profile. Host callbacks still receive the raw user. Check both guard and
  ID in host policies, or use `auth.Subject(u)` for scoped keys. This is
  the identity used by UI state, drafts, temporary uploads and audit
  actors. The prefix `@brume:` is reserved. If old IDs used it, expire old
  temporary uploads, drafts and sessions before enabling named guards.
- Create a group by leaving path and resource empty. Give its children
  the group's numeric `parent_id`, leaving this blank at the root. A leaf
  needs an exact registered local path without the admin prefix, and
  its resource must match the route's `PermissionKey`. For example,
  register `/orders` with `brume.PermissionKey("orders")` and enter
  `/orders` and `orders` in the menu. The route enforces `orders.view`
  on direct requests. Menu entries never grant access or protect an
  otherwise open route. Missing or mismatched routes, disabled extension
  pages, orphans, cycles, levels beyond 32 and empty groups are omitted.
  Menu writes validate the entire moved subtree, counting the root as level 1.
  Move all children before turning a group into a link. When deleting, in
  the panel or through the management source, select the entire branch or
  move its children first. A row imported by an extension is refused:
  disable or uninstall the extension instead.
- Run one migration at a time before serving traffic. The built-in schema
  upgrade assigns existing rows to `default`, preserves IDs and assignments
  and leaves old links at the root. SQLite rebuilds the administrator table
  in a transaction, retaining its sequence even when empty. Startup refuses
  to rebuild a customized SQLite table, including extra columns, indexes,
  triggers and inbound foreign keys. Migrate these tables manually, preserving
  local objects while replacing the subject constraint with a unique pair of
  `guard_name` and `subject`. For the original schema migration test,
  run `BRUME_TEST_REQUIRE_DBS=1 go test -race -count=2 -run '^TestGuardDrivers$' .`
  first in `dbtest/` with fresh disposable PostgreSQL and MySQL databases.

A replacement `brume.ManagementStore` implements the following operations.

- `Migrate` prepares the schema on startup and must tolerate repeated calls.
- `Granted`, `Setting` and `Menu` load the profile's data. Menu entries carry a
  local path and resource key. Management checks the view permission.
  Supply unique positive `ID` and `ParentID` references for grouped items.
  Implement `GuardManagementStore.GrantedForGuard` and accept `guard_name`
  and `parent_id` in management sources to expose the new editing fields.
  Legacy stores only supply grants to the default guard.
- `Source` supplies a transactional `ManagementSource` for each of `admins`,
  `roles`, `assignments`, `grants`, `menus`, `settings` and `logs`. The panel
  calls `Delete` with one key at a time on every source except `logs`. Return
  a `*page.ValidationError` to refuse a delete that would leave references,
  or a `role_id`, `admin_id` or `parent_id` that names no row.
- `Audit` appends actor, operation, resource and record ID using the source's
  transaction context. Return an error to roll back both changes.
- `ManagementExtensions` is optional. The SQL store supports it. For audited
  application CRUD, `m.AuditedSource` additionally requires a store implementing
  `SharesDatabase(*sqlsource.Source) bool` to verify the pool and dialect.

To check migrations, role changes, management HTTP writes and audit rollback,
set `BRUME_TEST_PG_DSN` and `BRUME_TEST_MYSQL_DSN` for disposable databases.
Run `BRUME_TEST_REQUIRE_DBS=1 go test -race -shuffle=on -count=2 -run '^TestManagementDrivers$' ./...`
inside `dbtest/`. The test uses generated identities and cleans up only its
own rows and temporary business table.

#### Versioned report extensions

Declare trusted migrations and handlers in application code. Register each
package on every Admin at startup, even before installation. The SQL
management store imports and tracks menu entries during `ChangeExtension`.
For example, given matching `brume.Migration` functions and report page
builders, after `m.Register(admin)`:

```go
reports := brume.Extension{
    Name: "reports",
    Up: []brume.Migration{installSummary, installBreakdown},
    Down: []brume.Migration{removeSummary, removeBreakdown},
    Pages: []brume.ExtensionPage{
        {Path: "/reports/sales", Title: "Sales", Permission: "reports", Build: sales},
        {Path: "/reports/regions", Title: "Regions", Permission: "reports", Since: 2, Build: regions},
    },
}
if err := m.RegisterExtension(admin, reports); err != nil { return err }
```

Only an authorized deployment or administration command should change
state. Read the current state with `m.ExtensionState(ctx, reports.Name)`.
To install or upgrade and enable revision two, run:

```go
err := m.ChangeExtension(ctx, reports, brume.ExtensionState{Revision: 2, Enabled: true})
```

- The code revision equals the number of Up migrations. Only a mounted
  instance at the exact enabled database revision can show the menu or
  serve its pages. A mismatch or disabled state returns 404 on the next
  request, including other running replicas. Each page also requires
  `<Permission>.view`. Missing permission returns 403.
- Set `Revision: 2` with `Enabled: false` to disable without removing data.
  Target revision one with the two-step manifest to run `removeBreakdown`
  and remove the Regions link. Deploy the one-step code to serve version
  one. Target the zero state to uninstall. A later installation runs Up
  again. Repeating an installed target never duplicates the menu.
- Keep path, title and permission stable. `Since` and `Until` are inclusive
  revision bounds, defaulting to first and latest. Retain historical entries
  for downgrade. Use a new path for a replacement. Routes are local,
  relative to the Admin prefix. Registration rejects existing routes and
  menu collisions. Installation checks database menu ownership. Removing
  a page detaches a manually modified menu row and only deletes an unchanged
  imported row. Resolve a retained path conflict before reinstalling.
- State, page ownership, imported menus and migrations share one transaction.
  Use the supplied `*sql.Tx` and return errors to roll back. MySQL requires
  transactional DML here because DDL can implicitly commit. External effects
  remain the host's responsibility. A custom store needs
  `ManagementExtensionPages` for page support and must mark imported menu
  rows with their owning `ManagementMenu.Extension`.

The runnable report example in `dbtest/extension_pages_test.go` exercises
actual HTTP requests against multiple Admin instances. In `dbtest/` run
`go test -race -count=2 -run '^TestReportExtensionDrivers$' .` with the
disposable database settings above. The test removes only its own rows.

#### Model children

Call `children, err := childSource.HasMany("order_id")` on the GORM integration
source and pass the checked store to the parent relation. Use the same database
and transaction for both. The parent key and child primary key are reserved.
JSON picker extras support uploads, editor images, remote options and embedded
JSON selections. A model relation still needs a persistent owner with stable IDs.
Call `f.CheckResource()` on a completed form during startup to report declaration
errors before serving requests.

### Generate from PostgreSQL or MySQL metadata

Use a dedicated account with SELECT on the target table. The live adapters
invoke the installed `psql` or `mysql` client, query metadata in a read-only
transaction and roll it back. They never read application rows. Use a trusted
client installation and configuration. The query times out after 20 seconds.

```sh
# PostgreSQL uses libpq settings and the host's password file.
PGHOST=127.0.0.1 PGDATABASE=shop PGUSER=inspector \
  go run ./cmd/brume-make admin Orders -live-postgres public orders

# Optional absolute path to a private [client] file (mode 0600).
BRUME_MYSQL_DEFAULTS_FILE=/srv/shop/private/inspector.cnf \
  go run ./cmd/brume-make admin Orders -live-mysql shop orders
```

With a MySQL defaults file the adapter uses `--no-login-paths`, so a saved
login cannot override the account. Otherwise the native client reads its
normal configuration. Never pass credentials as generator arguments.

For offline operation, export one schema's metadata as a JSON array in
column order with lowercase keys. Use `-postgres columns.json orders` or
`-mysql columns.json orders` in place of the live flag and its arguments.
The fields are `table_name`, `column_name`, `data_type`, `is_nullable`,
`column_default`, `character_maximum_length` and `column_key`, plus
`is_generated` and `is_identity` for PostgreSQL or `extra` and `column_type`
for MySQL. Set `column_key` to `PRI` for primary-key members or `UNI` for
an independently unique column. PostgreSQL's columns view lacks those flags.
The adapter derives them from `pg_catalog.pg_index` because a SELECT-only
account may not see constraint definitions.

Primary keys, generated columns, identities and sensitive names are omitted.
A default suppresses `Required()` while retaining the field. Compound unique
indexes impose no per-column `Unique()` rule. MySQL `tinyint(1)` maps to a
switch. Review these inferences, database constraints and write permissions
before registering the resource.

**Local parity check.** Use only the disposable databases from
`dbtest/compose.yaml`. Start the fixture in one terminal using cached images:

```sh
docker compose -f dbtest/compose.yaml up --force-recreate --abort-on-container-exit --pull never
```

Once both databases are ready, run this in another terminal from the Go root.
The fixture exits automatically after 90 seconds.

```sh
BRUME_MAKE_COMPOSE=1 GOPROXY=off go test -race -count=2 -v -run '^TestLiveInspectionParity$' ./cmd/brume-make
```

The test uses the fixture owner only to provision and clean up its own
randomly named tables and PostgreSQL reader. It checks that each reader
can SELECT and receives a permission error for a no-op DELETE. It then
compares generated Go source byte-for-byte across live and offline clients
and against one shared expected field list.

### Local alpha.13 adapter changes

- Form predicates now include Gt, Gte, Lt, Lte and Contains. Use numeric bounds on numeric fields and string members on collections. A JSON picker can live on a HasMany child or on a pivot. Nested model writes still need stable child IDs. Use UniqueIn with an explicitly scoped source and enforce uniqueness in the database.
- Use NewSQLManagement with sqlsource.SQLite, sqlsource.MySQL (8.4) or sqlsource.Postgres. Assign one database or isolated schema, authentication policy, secret and file namespace per admin. Existing NewManagement uses SQLite. For a business SQL source, Management.AuditedSource requires the same pool and dialect and an authenticated user. CRUD writes and audit events share a transaction. Host callbacks outside this wrapper need their own logging.
- The GORM module exposes Relations[JoinModel](db) for Pivot and Direct SQL stores. Use a model with one primary key. Supply tenant constraints explicitly with sqlsource.Scope. These adapters share the SQL pool and do not apply model hooks or implicit GORM scopes. HasMany and New retain model behavior.

### Local alpha.15 adapter changes

- The SQL management store validates menu changes inside the writing
  transaction. Move children before turning groups into links. Deleting a
  parent requires deleting or moving its children as well. A subtree may
  extend to level 32, counting the root as level 1.
- GORM sources can reserve derived columns for update hooks with
  [WithUpdateHookColumns](integrations/gorm/README.md#derived-columns-in-update-hooks).
  Existing sources retain partial updates. Remove uses of this method
  before rolling both modules back to alpha.14. No schema changes are needed.

### Local alpha.16 changes

- The embedded UI moves to the published alpha.53 packages. The header has a
  search button that opens the command menu. A remote tree field sends its
  requests like the other remote fields, and a read-only form reads the tree
  endpoint page by page to label the selected nodes. No Go API or schema
  changes.

### Local alpha.17 changes

- The embedded UI moves to the published alpha.54 packages. An empty list shows
  its message on a card under the column headers, with an icon. No Go API or
  schema changes.

### Local alpha.18 changes

- The embedded UI moves to the published alpha.55 packages. A `page.Button`
  shows a spinner until its page has loaded and ignores presses in between.
  When it links to the current page with another query, the scroll position
  stays. No Go API or schema changes.

The core and `integrations/gorm` candidates use `v0.1.0-alpha.18` together.
Both declare Go 1.24. The demo and database test modules use Go 1.26.
The embedded UI uses the published alpha.55 packages and protocol
schema 0.4.0. The version references above identify the intended release.
For an unpublished source archive, extract it outside your application
and use local replacements in the consuming module.

```sh
go mod edit -require=github.com/brume-ui/brume-go@v0.1.0-alpha.18
go mod edit -replace=github.com/brume-ui/brume-go=../brume-go
go mod edit -require=github.com/brume-ui/brume-go/integrations/gorm@v0.1.0-alpha.18
go mod edit -replace=github.com/brume-ui/brume-go/integrations/gorm=../brume-go/integrations/gorm
```

The last two commands are needed only by GORM applications.

### Local alpha.14 adapter changes

- Forms now support remote dual listboxes and full resource dialogs.
  Relation validation checks batch duplicates, existing records, owner keys
  and composite pivot identities. Review the scoped uniqueness rules before
  deploying nested writes.
- SQL management supports isolated profiles, trusted login guards, role
  assignments and hierarchical menus. Versioned extensions can mount
  report pages and manage their own links. Back up the management database
  before upgrading. Older binaries cannot safely interpret named guards.
  To roll back, restore the matching pre-upgrade database and alpha.13
  application together.
- Hosts can opt into deduplicated operation events and private upload
  storage shared across instances. Configure the host identity, retention,
  download policy and periodic cleanup before enabling these features.
- The GORM bridge adds scoped model-backed pivot and direct selection
  stores with hooks and shared transactions. The SQL-only adapters remain
  available. See [the GORM integration](integrations/gorm/README.md).
- The generator now checks primary keys, uniqueness and generated columns
  when inspecting PostgreSQL and MySQL. Optional package scaffolds preview
  diffs before creating files and preserve existing edits.
