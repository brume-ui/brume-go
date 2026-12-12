# brume-laravel parity fixtures

Grid envelopes (`page.props.envelope`) written by brume-laravel, which `dbtest/parity_test.go`
compares with what `Admin.Grid` renders for the same grids, rows and permissions.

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

## Masking

Both sides are parsed as JSON (object key order is ignored), then:

1. `page.gridId` becomes `"<grid>"` (Laravel uses the route name, Go the page path).
2. Every string that starts with the variant's page path followed by `/_brume/` (e.g.
   `/admin/parity-orders/_brume/export`) loses that page path and its slash, so the endpoint,
   export and action URLs compare as `"_brume/..."`. A URL under any other prefix is left as is
   and fails the diff.

Nothing else is masked: any other difference fails the test and names its JSON path.
