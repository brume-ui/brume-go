# brume-laravel parity fixtures

Envelopes written by brume-laravel, which the `dbtest` parity tests compare with what Brume Go
renders for the same declarations, rows and permissions:

- `orders-*.json`, `products-*.json`: grid envelopes, against `Admin.Grid`
  (`dbtest/parity_test.go`, see "Grids" below);
- `form-*.json`: Resource lists, form pages and form dialogs, against `Admin.Resource`
  (`dbtest/parity_form_test.go`, see "Forms" below).

## Grids

- **Source**: brume-laravel `tests/Feature/GoParity/GoParityTest.php`, commit `ab14e3f` (branch
  `feat/go-parity`, from `main` at `9ee66ca`). The files here are its
  `tests/fixtures/go-parity/*.json`, copied unchanged.
- **Command**, in a brume-laravel checkout at that commit (after `composer install`):

  ```sh
  vendor/bin/pest tests/Feature/GoParity
  cp tests/fixtures/go-parity/*.json <brume-go>/testdata/laravel/
  ```

- **Setup**: time frozen at `2026-12-01 10:00:00` (UTC), fixed rows in `parity_orders` (7) and
  `parity_products` (3), both grids registered with `Route::brumeGrid` and every built-in ability.
  Each envelope also passes `JsonSchema::errors($envelope, 'PageEnvelope')`.

| File | Request | User |
| --- | --- | --- |
| `orders-default.json` | `/admin/parity-orders` | super |
| `orders-query.json` | `?sort=-amount&q=A&filter[status]=paid&filter[amount][start]=100&per_page=50` | super |
| `orders-scope.json` | `?scope=this_month&filter[stage][]=paid&filter[stage][]=shipped` | super |
| `orders-readonly.json` | `/admin/parity-orders` | only `parity-orders.view` |
| `products-default.json` | `/admin/parity-products` | super |

### Masking

Both sides are parsed as JSON (object key order is ignored), then:

1. `page.gridId` becomes `"<grid>"` (Laravel uses the route name, Go the page path).
2. Every string that starts with the variant's page path followed by `/_brume/` (e.g.
   `/admin/parity-orders/_brume/export`) loses that page path and its slash, so the endpoint,
   export and action URLs compare as `"_brume/..."`. A URL under any other prefix is left as is
   and fails the diff.

Nothing else is masked: any other difference fails the test and names its JSON path.

## Forms

- **Source**: brume-laravel `tests/Feature/GoParity/GoParityFormTest.php`, commit `7c2afa4`
  (branch `feat/go-parity-forms`, from `main` at `ab14e3f`). The `form-*.json` files here are its
  `tests/fixtures/go-parity/form-*.json`, copied unchanged.
- **Command**, in a brume-laravel checkout at that commit (after `composer install`): the same as
  for the grids; `vendor/bin/pest tests/Feature/GoParity` writes both sets.
- **Setup**: time frozen at `2026-12-01 10:00:00` (UTC). Two Resources registered with
  `Route::brumeResource(...)->names('brume.<uri>')`:
  - `GoParityOrderResource` at `parity-form-orders` (訂單) over `parity_form_orders` (3 rows): the
    workbench 訂單 form (modal, record label = number), its quick create, a 取消訂單 row action
    with a form, and a remote-select 客戶 filter.
  - `GoParityProductResource` at `parity-form-products` (商品) over `parity_form_products` (1 row,
    ERP-locked, with a cover, a preorder and a sale period): four sections; text, currency and
    number fields read-only when ERP-locked; switch, display (with a value closure), image,
    datetime and text with `showWhen`, a remote category select (`parity_form_categories`, with
    depth) and a date range.
  Page variants are `viewData('page')['props']['envelope']`; dialog variants the JSON body of a
  request with `X-Brume-Form: 1`. Each passes `JsonSchema::errors($envelope, 'PageEnvelope')`.

| File | Request | User |
| --- | --- | --- |
| `form-orders-index.json` | `/admin/parity-form-orders` | super |
| `form-orders-create.json` | `/admin/parity-form-orders/create` | super |
| `form-orders-create-dialog.json` | `/admin/parity-form-orders/create` with `X-Brume-Form: 1` | super |
| `form-orders-edit.json` | `/admin/parity-form-orders/1/edit` | super |
| `form-orders-edit-dialog.json` | `/admin/parity-form-orders/2/edit` with `X-Brume-Form: 1` | super |
| `form-orders-create-viewonly.json` | `/admin/parity-form-orders/create` | only `parity-form-orders.view` and `.create` (no 繼續編輯) |
| `form-products-create.json` | `/admin/parity-form-products/create` | super |
| `form-products-edit.json` | `/admin/parity-form-products/1/edit` | super |

The Go side stores images with `upload.Local{BaseURL: "/storage"}`, the URL Laravel's `public` disk
gives in the test (`/storage/<path>`).

### Masking

The grid rules above (`gridId`, endpoint URLs under the page path), and:

1. `page.formId` becomes `"<form>"`.
2. Under the keys `url` (the form's `submit.url` and a field's `remote.url`), `listUrl`,
   `uploadUrl`, `createUrl` and `editUrl` (the list's `resource` and each row's `_meta`), a URL at
   or under the Resource's path (`/admin/parity-form-orders`) loses that path and its slash: the
   list URL is `""`, `/admin/parity-form-orders/1/edit` is `"1/edit"` (the record id stays). A URL
   under any other prefix is left as is and fails the diff.

Nothing else is masked.
