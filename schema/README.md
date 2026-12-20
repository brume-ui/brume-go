# Vendored schema provenance

This release uses
`@brume-ui/brume-schema@0.1.0-alpha.51`, path `schema/v0.json`, installed using the
frozen `frontend/pnpm-lock.yaml`. Its registry tarball is
`https://registry.npmjs.org/@brume-ui/brume-schema/-/brume-schema-0.1.0-alpha.51.tgz`.
Registry integrity:
`sha512-4sdfnh07tvY0LZW0bzYej6abxHtwH8NUWTMWonrqOms9GIxFzLPYVWo/tLlcmYIREs/MUklVHDv6bCqheQSMnQ==`.
Unpatched SHA-256: `6e0fca0f15cd29ca2626a29e8ddc380b000f984502261ae07af44be2517cdd02`.

The local candidate applies `frontend/patches/brume-schema-0.1.0-alpha.51.patch`
through the frozen lockfile. It extends the listbox appearance with remote
options. The installed, vendored and local UI schemas match.
Schema SHA-256: `8b2449568744cbb86f822170f74a45883f7f4f2e0baa043efd1f9b609a085452`.

The base uses schema `0.4.0` (`brume.SchemaVersion`), published from UI commit
`2045c0ca6321f192b7ecf2b70ac1f21231f52be6` by the `v0.1.0-alpha.51` release. It is the same UI commit that brume-laravel's `.ci/ui-integration.json` pins (Go has no such file; the commit is recorded here).
Since alpha.14 it has gained, among others, the `richText` form field (`height`, `contentCss`, `images { accept, maxSize }`; value
`string | null`), which is not a plain field: it is rejected in Action forms, quick-create
forms and upload `extra` fields. Alpha.26 adds the plain `color` and `tel` form fields and the
static `html` block (no value, not a field). Alpha.27 adds the plain `ip`, `rate`, `slider` and `icon`
and `time` form fields, the two-column `range` and `timeRange` fields, and the `button` node.
Alpha.29 adds the `keyValue`, `list`, `tree` and `autocomplete` fields, the `listbox` appearance of
`multipleSelect`, the `table` layout of `repeater`, and the `fieldset` and `group` nodes; `keyValue`,
`list`, `tree` and the listbox are not plain fields. Alpha.31 adds the `markdown` and `map`
fields, neither plain. Alpha.33 adds the `page` page type (rows, columns and the widget nodes,
including the display nodes `alert`, `callout`, `markdown`, `code` and `table` inside forms). Alpha.34 adds the optional `followAfter` flag to the embedded form page node. Alpha.35 adds the optional `fixed` column key and `columnGroups` on the `list` schema (fixed columns and compound headers), plus the list tools keys (`toolbar`, `rowTools`, `rowOrder`). Alpha.39 adds the `metric` page node (statistic cards: `kind`, `key`, optional `ranges` / `range` / `defaultRange`, and `props` or `error`) and the `MetricResponse` definition. Alpha.41 adds the `permissions` form field (permission matrix; props `catalog`, optional `locked`; not a plain field). Alpha.45 adds the optional `app.logo` and the login page `loginField`. Alpha.46 makes the form page `submit` optional: a page without it renders read-only. Alpha.47 changes no schema byte (`v0.json` is the alpha.46 file): the action dialog starts from the form's defaults, and confirm texts gain the `{label}` and `{row.<key>}` placeholders, both page behaviour.

`(brume-laravel) tests/fixtures/conditions/evaluation.json` is the shared UI fixture (59 cases),
byte-identical to `packages/schema/fixtures/conditions/evaluation.json` at that commit.
SHA-256: `991196a640ce258fce11a2ac78d71213570fe4deee0888c38a96eb2d36784775`.

brume-go vendors the same file as brume-laravel (`resources/schema/v0.json`), not a fresh npm install.
Verify its byte equality and provenance whenever updating the UI package version.
