# brume-laravel parity fixtures

Envelopes written by brume-laravel, which the `dbtest` parity tests compare with what Brume Go
renders for the same declarations, rows and permissions:

- `orders-*.json`, `products-*.json`: grid envelopes, against `Admin.Grid`
  (`dbtest/parity_test.go`, see "Grids" below);
- `form-orders-*.json`, `form-products-*.json`: Resource lists, form pages and form dialogs, against `Admin.Resource`
  (`dbtest/parity_form_test.go`, see "Forms" below);
- `form-fields-*.json`, `validate-fields.json`: every G4a field type, its pages and its
  validation answers (`dbtest/parity_fields_test.go`, see "G4a fields" below).
- `form-editors-*.json`, `validate-editors.json`: rich text, markdown, map and captcha, their pages
  and their validation answers (`dbtest/parity_editors_test.go`, see "G4b editors, map and captcha"
  below).
- `form-repeaters-*.json`, `validate-repeaters.json`: JSON repeaters (a table and a stacked one with a
  nested repeater), an embeds block and a tree, their pages and their validation answers
  (`dbtest/parity_repeaters_test.go`, see "G5a repeaters, embeds and tree" below).
- `form-relations-*.json`, `options-relations.json`, `validate-relations.json`: relation pickers
  and a relation repeater, their pages, their options endpoint and their saves
  (`dbtest/parity_relations_test.go`, see "G5b relations" below).
- `ordering-*.json`, `form-tree-create-child.json`, `reorder-items.json`, `validate-reorder.json`: an
  orderable list and a tree, their lists, the 新增子項 create dialog, the 調整順序 items and the reorder
  endpoint's answers (`dbtest/parity_ordering_test.go`, see "G5c ordering and trees" below).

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

## G4a fields

- **Source**: brume-laravel `tests/Feature/GoParity/GoParityFieldTest.php`, commit `716908c`
  (branch `feat/go-parity-fields`, from `main` at `7c2afa4`). The `form-fields-*.json`,
  `validate-fields.json` and `validate-conditions.json` files here are its
  `tests/fixtures/go-parity/` files, copied unchanged.
  The same run leaves the grid and form fixtures above byte-identical.
- **Command**: as above; `vendor/bin/pest tests/Feature/GoParity` writes all three sets.
- **Setup**: time frozen at `2026-12-01 10:00:00` (UTC). `GoParityFieldResource` at
  `parity-form-fields` (欄位) over `parity_form_fields` (2 rows), compared by
  `dbtest/parity_fields_test.go`. Its form declares one field of every G4a type with builder variety
  (colour with alpha and swatches, ip and `v4`, icon with and without a list, autocomplete, month,
  year, timezone, rate, slider, time with and without seconds, range, time range, datetime range,
  keyValue, two lists, listbox), a select with two `when()` branches, an `enableWhen` field, `block`,
  `html` and two `button` nodes (literal and closure), a multiple image with an `extra` URL child and
  a multiple file with `sortable(false)`. Row 1 stores the values hydration must keep: `09:05:30` on
  a time without seconds, the unknown icon `zzz-not-real`, keyValue keys `__proto__` then `1`, month
  `3`, range bounds `1.5`/`3`, gallery items with `extra`. `editableRows` refuses row 2.

| File | Request |
| --- | --- |
| `form-fields-index.json` | `/admin/parity-form-fields` (row 2 has no `_meta.editUrl`, the list no `resource.editUrl`) |
| `form-fields-create.json` | `/admin/parity-form-fields/create` |
| `form-fields-edit.json` | `/admin/parity-form-fields/1/edit` |
| `validate-fields.json` | `PUT /admin/parity-form-fields/1`, once per case, in order |

`validate-fields.json` is a list of `{label, payload, status, errors}`: `payload` is row 1's
complete form values (as the edit dialog serves them) with only the case's values replaced, `status`
is 200 or 422 and `errors` the 422 body's `errors` (null on 200). The cases are fields-4's
`serverCases` plus one or more cases per G4a rule (ip forms `filter_var` refuses, colour, tel, mobile,
icon list, rate decimals, time seconds, keyValue/list/listbox limits and shapes, `when()` branches,
`enableWhen`, upload `extra`). Cases that pass are written, so Go replays them in the same order on
the same rows and compares the status and, for a 422, the errors: the same keys (in any order, as
JSON objects are compared) and, under each key, the same messages in the same order.

`validate-conditions.json` comes from the same file's `GoParityChainResource` at `parity-chains`
over `parity_chains` (1 row) and `parity_customers` (2 rows), compared by
`dbtest/parity_conditions_test.go`. Its form puts conditions behind conditions: a switch `x` shows
a select `c`, which shows a required `note` when `"b"`; a remote select `customer_id` is shown while
`c` is empty; `x` also shows a required select `kind`, which shows `tax` (max 3) when `"q"`. Each
case PUTs only its own values (a partial payload), and the file is a list of `{label, payload,
status, errors, stored}`, `stored` being row 1's values after the request. The cases cover a hidden
controller whose stored value decides (its sent value ignored), a hidden remote select neither
checked nor written, a shown one checked against its source, and a hidden required controller not
sent (the field it shows fails open) or sent valid (its stored value decides). Go replays them in
order on the same rows and compares the status, the errors as above, and `stored`.

The page masking is the form masking above. One documented difference is asserted, not masked:
Laravel's zh_TW catalog has no `validation.list` text and falls back to English
(`The 規格 field must be a list.`); Go has `規格 必須是清單。` (README "Validation texts"). The test
rewrites that one English text into Go's before comparing.

Kept out of the fixtures, as recorded rulings where Go deliberately differs from Laravel (each has
its own Go test): a stored `extra` key no child declares (Go drops it on save), `extra` sent for an
upload that declares none (Go answers 422, Laravel ignores it), and `Rate.Step` (Go panics).

## G4b editors, map and captcha

- **Source**: brume-laravel `tests/Feature/GoParity/GoParityEditorTest.php`, commit `f80ffa5`
  (branch `feat/go-parity-editors`, from `main` at `716908c`). The `form-editors-*.json` and
  `validate-editors.json` files here are its `tests/fixtures/go-parity/` files, copied unchanged.
  The same run leaves every fixture above byte-identical.
- **Command**: as above; `vendor/bin/pest tests/Feature/GoParity` writes all four sets. The run
  needs mews/captcha (a dev dependency) and PHP's GD extension.
- **Setup**: time frozen at `2026-12-01 10:00:00` (UTC), `config('captcha.disable')` false.
  `GoParityEditorResource` at `parity-editors` (編輯器) over `parity_editors` (1 row), compared by
  `dbtest/parity_editors_test.go`. Its form declares a required `editor('body','內容')`,
  `markdown('notes','備註')->images()->maxLength(500)`, `map('place','位置','place_lat','place_lng')`,
  a required map `pickup` (取貨點) with `withoutSearch()` (for the "both blank" required error,
  which needs a required map) and `captcha()` with its default label. Row 1 stores `body`
  `<p>Hello <strong>world</strong></p>`, `notes` `"a\nb"`, `place` as the strings `25.0339` and
  `121.5645` (string columns, so `stored` shows the text a save writes) and `pickup` as the
  decimals `25.0478` and `121.517` (REAL in SQLite, so hydration formats a stored number).

| File | Request |
| --- | --- |
| `form-editors-create.json` | `/admin/parity-editors/create` |
| `form-editors-edit.json` | `/admin/parity-editors/1/edit` |
| `validate-editors.json` | an image issued, then `PUT /admin/parity-editors/1`, once per case, in order |

`validate-editors.json` is a list of `{label, payload, status, errors, stored}`. Before each case
the Laravel test leaves in the session what Brume's captcha route leaves after mews drew an image
reading `7777`; `payload` is row 1's complete form values (as the edit dialog serves them) plus
`__captcha__: "7777"`, with only the case's values replaced or removed; `stored` is row 1 afterwards
(`pickup_*` cast to text). The cases: a complete save, `<p>&nbsp;</p>` in the required editor, an
editor value of 300001 bytes, 501 markdown characters, markdown `"ab\r\ncd"` (saved `"ab\ncd"`),
the map rows (one bound, latitude 91, eight decimals, numbers, a list, an unknown key, the required
map with both bounds blank, the optional one blank (saved as nulls), `+025.033900` (saved
`25.0339`), `-0` / `-0.0` (saved `0`)), a wrong captcha answer, and a missing answer next to an
invalid map (only `__captcha__`). Cases that pass are written.

The Go side replays them in order on the same row: it fetches `GET /admin/_brume/captcha` (the
session then holds the fake provider's id, whose answer is `7777`), PUTs the payload and compares
the status, a 422's errors as above and `stored`. It sets `Config.RichText.Sanitize` to a function
returning its input (the seed and every saved value are HTML HTMLPurifier leaves unchanged, ruling
G4b-R1) and a `Config.Geocoder` that is never called, so the Leaflet map emits `search` as
Laravel's default Nominatim makes it (ruling G4b-R3). The page masking is the form masking above;
nothing else is masked.

## G5a repeaters, embeds and tree

- **Source**: brume-laravel `tests/Feature/GoParity/GoParityRepeaterTest.php`, commit `cb4e0e8`
  (branch `feat/go-parity-repeaters`, from `main` at `f80ffa5`). The `form-repeaters-*.json` and
  `validate-repeaters.json` files here are its `tests/fixtures/go-parity/` files, copied unchanged.
  The same run leaves every fixture above byte-identical.
- **Command**: as above; `vendor/bin/pest tests/Feature/GoParity` writes all five sets.
- **Setup**: time frozen at `2026-12-01 10:00:00` (UTC). `GoParityRepeaterResource` at
  `parity-repeaters` (結構) over `parity_repeaters` (1 row, the JSON columns cast to `array`),
  compared by `dbtest/parity_repeaters_test.go`. Its form declares the workbench 欄位示範
  `table('size_chart','尺寸表')` (text `size` required max 10, three numbers min 0, select `fit`
  default `regular` whose `loose` branch shows a required `ease` max 30) with `max(8)` and
  `distinct('size')`; a stacked `repeater('faqs','常見問題')` (text `question` required max 120
  and a nested `repeater('links','連結')` of text `url`, `max(2)`); the workbench
  `embeds('meta','附加資訊')` (select `color` default `teal`, textarea `note` max 500, colour
  `accent` with alpha); and `tree('related_categories','相關分類')` over
  `ShowcaseItem::CATEGORY_TREE` with `expand(false)`. No uploads or editors (unit tests cover
  those; HTMLPurifier output is not compared, G4b-R1). Row 1 stores two keyed `size_chart` rows
  (`row-s`, with a key no field declares, `legacy_note`; `row-m`, `loose` with an `ease`), one
  `faqs` row without `_brume` whose nested link has none either (legacy rows), `meta`
  `{"color":"sand","extra":1}` and `related_categories` `["3","4"]`.

| File | Request |
| --- | --- |
| `form-repeaters-create.json` | `/admin/parity-repeaters/create` |
| `form-repeaters-edit.json` | `/admin/parity-repeaters/1/edit` |
| `validate-repeaters.json` | `PUT /admin/parity-repeaters/1`, once per case, in order |

`validate-repeaters.json` is a list of `{label, payload, status, errors, stored}`: `payload` is
row 1's complete form values (as the edit dialog serves them, the legacy rows with Laravel's
derived keys) with the case's change, and `stored` is row 1 afterwards, each JSON column decoded.
The cases: a complete save (which persists the legacy keys), rows reordered, a forged hidden
`ease` on a `regular` row (ignored), a `loose` row without `ease`, a duplicate `size`, a 513-byte
key, `_brume` with an `id`, a scalar row, nine rows over `max(8)`, three nested links over
`max(2)`, an empty nested `question`, tree `["2"]` (saved `["3","4"]`), tree `["99"]`, embeds
`color` outside its options, and a row removed. Cases that pass are written. Go replays them in
order on the same row and compares the status, a 422's errors as above and `stored`.

Masking: the form masking above, and every row key that starts with `legacy:` becomes
`"legacy:<key>"`, in the pages and in `stored` (ruling G5a-R2: each connector derives a stored
row's missing key from its own inputs, so the hashes differ). A key a client sent or the row
stored compares as is. Nothing else is masked.

## G5b relations

- **Source**: brume-laravel `tests/Feature/GoParity/GoParityRelationTest.php`, commit `886774d`
  (branch `feat/go-parity-relations`, from `main` at `70e498e`). The `form-relations-*.json`,
  `options-relations.json` and `validate-relations.json` files here are its
  `tests/fixtures/go-parity/` files, copied unchanged. The same run leaves every fixture above
  byte-identical.
- **Command**: as above; `vendor/bin/pest tests/Feature/GoParity` writes all six sets.
- **Setup**: time frozen at `2026-12-01 10:00:00` (UTC), no timestamps on the tables.
  `GoParityRelationResource` at `parity-relations` (關聯) over `parity_relations` (2 rows),
  compared by `dbtest/parity_relations_test.go`. Its form declares a required `name`, a switch
  `is_bundle`, and five relation containers over synthetic rows:
  - `owner` (負責商品), a BelongsTo picker (`owner_id`, nullable) with `multiple(false)`;
  - `components` (組合內容), a BelongsToMany picker over `parity_relation_components` (composite
    key `relation_id, product_id`, plus an undeclared `note`) with `orderColumn('position')`, a
    required number extra `quantity` (min 1) and `showWhen(is_bundle == true)`;
  - `members` (成員), a direct HasMany picker over `parity_relation_members.relation_id`
    (nullable);
  - `picks` (精選), a JSON picker with a switch extra `featured`;
  - `items` (明細), a relation repeater over `parity_relation_items` with a required `title`
    (max 50), `orderColumn('position')` and `distinct('title')`.

  The products source (`owner`, `components`, `picks`) lists the active rows of
  `parity_relation_products` (4 active, `Epsilon` inactive), searches `name` and `sku` and has the
  column `sku` (貨號); the members source lists every member with the column `code` (代碼). Row 1
  has owner 1, components Beta (qty 2, position 0, note `禮盒`) and Alpha (qty 1, position 1),
  members 1 and 2, items `Lid` and `Base` (positions 0 and 1) and picks `[{"id":"3","featured":true}]`;
  row 2 owns member 3 and item 3; member 4 has no parent.

| File | Request |
| --- | --- |
| `form-relations-create.json` | `/admin/parity-relations/create` |
| `form-relations-edit.json` | `/admin/parity-relations/1/edit` |
| `options-relations.json` | four `GET .../_brume/form-options` requests (below) |
| `validate-relations.json` | `PUT /admin/parity-relations/{id}` or `POST /admin/parity-relations`, once per case, in order |

`options-relations.json` is a list of `{label, uri, status, body}`: a `components` search page
(`q=a`, `per_page=2`, with `columns` and `hasMore`), a `components` lookup of three ids on row 1
(two stored, one not) and a `picks` lookup on row 1, both answering `authority`, and a `members`
search on create. Go requests the same URIs and compares the bodies.

`validate-relations.json` is a list of `{label, before, method, uri, payload, status, errors,
stored}`. Each edit case's `payload` is row 1's form values as the edit dialog serves them at that
moment (so each case starts from what the cases before it stored) with the case's change;
`before`, when not null, is SQL run first; `stored` is every row of `parity_relations` (`picks`
decoded), `parity_relation_components`, `parity_relation_members` and `parity_relation_items`,
ordered. The cases: a complete save, components reordered with a quantity changed, items
reordered, an item renamed and one added, an item removed, a component removed, every container
omitted (all kept), components inactive (`is_bundle` off: the submitted selection ignored), shown
again, a foreign item id, item id `"007"`, component id `"007"`, a component id as an integer, a
duplicate component, an inactive product selected, a component without `quantity`, a duplicate item
title, members moved and deselected, an unknown member, picks changed, an inactive pick, owner set,
owner as a list, owner cleared, components `[]`, items `{}`, a create with children, a create with
an item id, and (after deactivating products 1 and 2) record 3's kept selections no longer
eligible. Go replays them in order on the same rows and compares the status, a 422's errors as
above and `stored`.

The page masking is the form masking above. Nothing else is masked.

## G5c ordering and trees

- **Source**: brume-laravel `tests/Feature/GoParity/GoParityOrderingTest.php`, commit `61742f6`
  (branch `feat/go-parity-ordering`, from `main` at `886774d`). The `ordering-*.json`,
  `form-tree-create-child.json`, `reorder-items.json` and `validate-reorder.json` files here are its
  `tests/fixtures/go-parity/` files, copied unchanged. The same run leaves every fixture above
  byte-identical.
- **Command**: as above; `vendor/bin/pest tests/Feature/GoParity` writes all seven sets.
- **Setup**: time frozen at `2026-12-01 10:00:00` (UTC), no timestamps on the tables. Two
  Resources, compared by `dbtest/parity_ordering_test.go`:
  - `GoParitySortedResource` at `parity-sorted` (排序) over `parity_sorted` (7 rows): columns 名稱
    (primary) and 排序, `orderable('sort')`, `perPage(3)`. The rows in order are Beta (1), Delta
    (2), Alpha (3), Eta (4), Epsilon (5), then Gamma and Zeta, whose `sort` is NULL.
  - `GoParityTreeResource` at `parity-tree` (分類樹) over `parity_tree` (8 rows): column 名稱,
    `treeView('parent_id', 'position', maxDepth: 3, root: 0)`; its form has a required `name` and a
    select `parent_id` (上層) over every row plus `0` （頂層）. The rows: Root A and Root B stored
    with parent 0; A1 and A2 under Root A; A1a under A1; Deep under A1a (level 4, older data deeper
    than maxDepth); Orphan, parent 99 (no such row, so it shows as a root); B1 under Root B with
    no position.

  The Go side declares `Deletable()` on both grids (a Laravel Resource offers delete by default).

| File | Request | User |
| --- | --- | --- |
| `ordering-list.json` | `/admin/parity-sorted` | super |
| `ordering-list-readonly.json` | `/admin/parity-sorted` | only `parity-sorted.view` (no `reorder` endpoint) |
| `ordering-tree.json` | `/admin/parity-tree` | super (新增子項 left off A1a and Deep, at maxDepth) |
| `ordering-tree-readonly.json` | `/admin/parity-tree` | only `parity-tree.view` |
| `form-tree-create-child.json` | `/admin/parity-tree/create?_brume_parent=3` with `X-Brume-Form: 1` | super |
| `reorder-items.json` | `GET /admin/parity-sorted/_brume/reorder` | super |
| `validate-reorder.json` | `POST /admin/parity-{sorted,tree}/_brume/reorder`, once per case, in order | super |

`validate-reorder.json` is a list of `{label, grid, payload, status, body, stored}`: `grid` is
`sorted` or `tree`, `payload` the request body, `body` the whole answer (the undo, `{}`, or an
`ErrorResponse`) and `stored` that grid's rows by id afterwards (`id, sort`, or
`id, parent_id, position`). Every case starts from what the cases before it stored. The cases:
list moves (after, before, to the end, the undo, `"007"` after `"005"`), a row and an anchor not in
the list (409), `{ids}` (in order, as strings, missing a row, a duplicate, an unknown row, empty:
409), and every 422 of the endpoint in its check order (ids on a tree, ids not a list / an object /
null, an invalid id in ids, both anchors, parent on a list, no parent on a tree, no id, `"x"`,
`1.5`, an invalid anchor, the anchor `"001"` equal to the row, an invalid parent, the row as its
own parent); tree moves (within siblings, its undo, a reparent, to the top level (writes 0), the
orphan among the roots (keeps 99), a root under the orphan), under a descendant (422), deeper than
maxDepth (422), the level-4 row in place (200) and to the top level, an anchor under another parent,
a parent and a row not in the tree (409), and `"003"` under `"001"`. Go replays them in order on the
same rows and compares the status, the body and `stored`.

The page masking is the form masking above. Nothing else is masked: Go answers every case as
Laravel does.

Recorded rulings, kept out of the fixtures (each pinned by a Go test):

- **G5c-P3, too many ids.** `Reorderer::MAX_ITEMS` (1000) is a PHP constant the test cannot lower,
  so the 1001-id `{ids}` save and the 1001-row 調整順序 list (422 `ids`) are not here;
  `grid/reorder_test.go` (`TestReorderListSave`, `TestReorderItems`) covers them with Laravel's
  text.
- **G5c-P4, `ids` as a keyed JSON object.** PHP turns an object whose keys are exactly
  `"0"…"n-1"` in ascending order (e.g. `{"0":1,"1":2}`) into a list and saves it. Any other keyed
  object (keys out of order, a gap, `"00"`, `"a"`) is 422 on both sides. Go refuses every non-empty
  object; it chose not to decode the key order. Cost: a hand-written client sending that exact
  list-shaped object gets a 422 instead of a save. The page always sends arrays. (`{"ids":{"a":1}}`
  is in the fixtures; `TestReorderListSave` pins the list-shaped object.)
- **G5c-P5, a stored parent with leading zeros.** On an integer key Go matches a stored parent
  `"007"` (a string column) to row 7 (`source.NormalizeKey`); Laravel compares the stored text
  `"007"` with `"7"` and shows the row as an orphan root. The fixtures' parent column is an integer,
  so they agree; only a string parent column holding zero-padded ids shows the difference
  (`grid/tree_test.go`, `TestHierarchy`).
- Laravel writes each reorder to its operation log; Go has none (README "Ordering and trees").
  Nothing in the answers shows it.
- Go locks the scope (a locking read in key order) before it reads the order, because PostgreSQL
  sorts a `SELECT … FOR UPDATE` before it locks and a reorder that waited would renumber the old
  order, undoing the other one (`dbtest`, `TestReorderWaitsForCommittedOrder`). Laravel reads once
  and has that lost update. Cost: one more read of the whole scope per reorder.

## Tree canonical cases

- **Source**: brume-laravel `tests/fixtures/tree/canonical.json` at commit `f80ffa5` (`origin/main`;
  the file last changed in `6e077c9`), copied unchanged as `tree-canonical.json`. It is the table
  the browser's `checkbox-tree-model.ts` and Laravel's `TreeModel::canonical` share (38 cases,
  checked by `StructuralChoiceFieldsTest.php`).
- **Command**: `git show f80ffa5:tests/fixtures/tree/canonical.json > testdata/laravel/tree-canonical.json`
  in a brume-laravel checkout; nothing is generated.
- **Go side**: `form/tree_test.go` (`TestTreeCanonicalFixture`) runs every case through the tree
  field's canonical form: `{name, mode, options, value, expected}`, compared exactly (order
  included).
