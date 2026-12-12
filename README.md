# brume-go

Go connector that serves [brume-ui](https://github.com/brume-ui/brume-ui) admin pages over Inertia,
the Go counterpart of brume-laravel. The core packages import the standard library only, and the
brume-ui frontend comes precompiled and embedded, so you don't need Node to use it.

Status: pre-release, batch G3 (forms). It speaks protocol schema `0.4.0` (UI `0.1.0-alpha.46`).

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
- **Remote filter options**: `f.Equal("customer", "Customer").RemoteSelect(src, "customer",
  "customer")` searches a `source.OptionSource` on the server as the user types, through
  `GET <page>/_brume/options/{filter key}` (needs `view`). Fixed options can still be read from
  your database in `build`, as the demo's 商品 分類 filter does.
- **Action forms**: `g.RowAction(...).Form(fields, title, submitLabel)` asks for input in a dialog
  before the action runs. The input is validated as a form save is (a 422 names the fields), and
  the handler gets it as `ActionCall.Input`. Action forms are flat: no layout, uploads, dotted
  names or remote options.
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
declared, editable, shown fields are written.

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

Brume never serves stored files, so its sign-in and permissions do not cover them: anyone with
a file's URL can fetch it. The random names make URLs hard to guess, but if the files need
access control, check it in your handler (or have a `Storage` answer signed URLs).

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
- **Stored shapes.** Multiple selects, checkboxes and tags are written as a JSON array string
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
- **Uploads are per instance.** `UploadTemp` is a local directory and the upload throttle is in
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

The 資料 menu group has two Resources on the demo's SQLite, with the rows brume-laravel's
workbench seeds:

- 訂單 (`orders.go`): 60 orders; filters (客戶 is a remote select), a scope and a selector, inline
  status edits, 標記出貨 / 退款 actions, the 取消訂單 action form (a reason, appended to 備註),
  quick create, delete and Excel export. The form opens in a modal; a new order gets its
  `BR-<date>-<ULID>` number in a `Saving` hook.
- 商品 (`products.go`): 30 of the workbench's 64 products, DEMO-030 being the bundle and DEMO-003
  and DEMO-005 synced from the ERP (their basic data is read-only); a 上架 switch, the 分類
  filter and batch actions. The page form has sections 基本資料, 圖片 (a cover image), 預購
  (shown when 預購商品 is on), 銷售與限購 (a remote 分類 select in tree order; a `Saving` hook
  refuses a 總限購 below what was sold and updates 剩餘可售) and 組合內容. Its rich text, colour,
  gallery, FAQ and bundle-component fields are later features.

The 本月 scope means the month of the newest order, so the seeded data never leaves it empty.
Uploaded covers are stored in `uploads/` next to the database and served at `/uploads/`; a
ticker runs `CleanUploads` every hour.

A database kept with `-db` from before G3 lacks the 商品 form's columns: delete the file and
let the demo create it again.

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

## Not in G3 yet

G3 adds forms, `Resource`, quick create, action forms, remote options and uploads to G2's grids
and G1's foundation (shell, menu, sign-in, permissions, dashboards and error pages). Not built
yet (each is a later batch, on request); there is no declaration for any of these in the Go API:

- repeaters, relation pickers and `embeds`;
- rich text, markdown, map, color and the remaining field types;
- `html`, `block`, `button` and `widget` form nodes;
- the `when()` cascade (use `ShowWhen`) and `enableWhen`;
- steps forms and drafts;
- captcha;
- `selectTable` filters and pickers;
- upload `extra` sub-forms;
- per-row edit refusal (`editableRows`);
- Show/view pages;
- the operation log;
- tree parents in the URL (`?_brume_parent`).

Also not built yet, from G2's list:

- Ordering and trees (drag to reorder).
- Toolbar widgets and row tools.
- Column groups and combined headers; filters in column headers.
- Callback filters (`where`, `whereBetween`); `day`, `month`, `year`, `findInSet` and `json` filters.
- Checkbox, tags, switch-group and custom inline editors.
- Remember-me logins.

## Licence

MIT. See [LICENSE](LICENSE).
