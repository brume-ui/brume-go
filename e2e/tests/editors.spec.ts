import { test as base, expect, type Frame, type Locator, type Page } from "@playwright/test";
import { login, useScheme } from "./support";

// The G4b fields against the demo: brume-laravel's e2e fields-6 (Markdown 與地圖 on 欄位示範),
// rich-text (商品說明, the 常見問題 rows and ERP 備註 on 商品) and the captcha tests of
// fields-4 (驗證碼示範), with the same assertions. 欄位示範 items 1-3 keep their seed (the
// screenshot reads item 1, the empty point is item 3); items 39, 40 and 21 stand in for
// Laravel's 44, 45 and 46. The demo runs with -e2e: map tiles come from its own route, the
// geocoder is the fake one (cmd/brume-demo/fakes.go) and /admin/_demo/rich-text/{reset,legacy,raw}
// put back, overwrite and read the 商品 rich text columns. Nothing may leave the origin. No axe
// audit (the Go suite has none). Linux baselines come from the CI snapshot dispatch only; run
// locally with --grep-invert @visual.

const PNG_1X1 = Buffer.from(
  "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==",
  "base64",
);

async function csrfHeaders(page: Page) {
  const cookies = await page.context().cookies();
  const token = decodeURIComponent(cookies.find((c) => c.name === "XSRF-TOKEN")?.value ?? "");
  return { "X-XSRF-TOKEN": token, Accept: "application/json" };
}

// ---------------------------------------------------------------------------------------------
// Markdown and map (fields-6)
// ---------------------------------------------------------------------------------------------

const SECTION = "Markdown 與地圖";
const TILE_PATH = "**/admin/_demo/tile/**";

const mapTest = base.extend<{ net: { tiles: string[]; mode: { current: "png" | "abort" } } }>({
  net: [
    async ({ page, baseURL }, use) => {
      const tiles: string[] = [];
      const external: string[] = [];
      const mode: { current: "png" | "abort" } = { current: "png" };
      // Any other origin is recorded and aborted, never contacted (no external host is allowed at all).
      const origin = new URL(baseURL ?? "").origin;
      await page.route(
        (url) => url.origin !== origin && !/^(data|blob|about):/.test(url.protocol),
        (route) => {
          external.push(route.request().url());
          return route.abort("blockedbyclient");
        },
      );
      await page.route(TILE_PATH, (route) => {
        tiles.push(route.request().url());
        return mode.current === "abort"
          ? route.abort("failed")
          : route.fulfill({ status: 200, contentType: "image/png", headers: { "cache-control": "no-store" }, body: PNG_1X1 });
      });
      await use({ tiles, mode });
      expect(external, "requests left the origin").toEqual([]);
    },
    { auto: true },
  ],
});

mapTest.describe("markdown and map (fields-6)", () => {
  const test = mapTest;
  const section = (page: Page) => page.getByRole("region", { name: SECTION, exact: true });
  const itemPath = (id: number) => `/admin/field-showcase/${id}`;

  test.beforeEach(async ({ page }) => {
    await login(page);
    page.on("dialog", (dialog) => dialog.accept());
  });

  async function openItem(page: Page, id: number) {
    await page.goto(`${itemPath(id)}/edit`);
    await expect(page.getByRole("heading", { name: "編輯欄位示範", exact: true })).toBeVisible();
    await expect(section(page)).toBeVisible();
  }
  function save(page: Page, id: number) {
    const path = itemPath(id);
    const response = page.waitForResponse((r) => new URL(r.url()).pathname === path && r.request().method() === "PUT");
    return page
      .getByRole("button", { name: "儲存", exact: true })
      .click()
      .then(() => response);
  }
  /** The record's form values as the edit page serves them: a complete, valid payload for a PUT. */
  async function formValues(page: Page, id: number): Promise<Record<string, unknown>> {
    const response = await page.request.get(`${itemPath(id)}/edit`, {
      headers: { "X-Brume-Form": "1", Accept: "application/json" },
    });
    expect(response.status()).toBe(200);
    return (await response.json()).page.values;
  }
  async function putValues(page: Page, id: number, overrides: Record<string, unknown>) {
    const values = { ...(await formValues(page, id)), ...overrides };
    return page.request.put(itemPath(id), { headers: await csrfHeaders(page), data: { values } });
  }
  async function putOk(page: Page, id: number, overrides: Record<string, unknown>) {
    const response = await putValues(page, id, overrides);
    expect(response.status(), await response.text()).toBe(200);
  }
  const noPageScroll = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth);
  const EMPTY = { description_md: null, store: { lat: "", lng: "" } };

  /** The markdown editor of the section: text area and preview (located by path, as the textarea hides on narrow screens). */
  function editor(page: Page) {
    const root = page.locator('[data-field-path="description_md"] .br-markdown-editor');
    return { root, text: root.locator("textarea"), preview: root.locator(".br-markdown") };
  }
  /** Narrow layouts show 編輯 and 預覽 as tabs; wide ones show both side by side (no tabs). */
  async function showTab(page: Page, name: "編輯" | "預覽") {
    const tab = editor(page).root.getByRole("tab", { name, exact: true });
    if ((await tab.count()) > 0) await tab.click();
  }
  function mapField(page: Page) {
    const group = page.getByRole("group", { name: "門市位置", exact: true });
    const region = group.getByRole("region", { name: "地圖：門市位置" });
    return {
      group,
      region,
      marker: region.locator(".leaflet-marker-icon"),
      lat: group.getByRole("textbox", { name: "緯度", exact: true }),
      lng: group.getByRole("textbox", { name: "經度", exact: true }),
      search: group.getByRole("combobox", { name: "搜尋地點" }),
      searchButton: group.getByRole("button", { name: "搜尋", exact: true }),
      status: group.getByRole("status"),
    };
  }
  const mapReady = (region: Locator) => expect(region.locator(".leaflet-tile-loaded").first()).toBeAttached();
  /**
   * Moves `el` down by the fraction of a pixel its page offset has, so it starts on a whole pixel.
   * The sections above end on a half pixel here (the 商品規格 key-value field is 247.5 px tall;
   * Laravel's 結構型欄位 also holds the table, tree and JSON fields brume-go lacks, and its map
   * lands on a whole pixel). At a half-pixel offset Chromium draws the upper row of Leaflet tiles
   * (`mix-blend-mode: plus-lighter`) as light bands, a UI artefact that Laravel's baseline does
   * not show.
   */
  async function onWholePixel(el: Locator) {
    await el.evaluate((node) => {
      const fraction = (node.getBoundingClientRect().top + scrollY) % 1;
      if (fraction !== 0) (node as HTMLElement).style.marginTop = `${1 - fraction}px`;
    });
  }

  const HOSTILE = [
    "<script>window.__xss = 1</script>",
    "",
    '<img src=x onerror="window.__xss = 1">',
    "",
    "[惡意連結](javascript:alert(1))",
    "",
    "![惡意圖片](data:text/html,<script>window.__xss=1</script>)",
    "",
    "<vbscript:msgbox(1)>",
    "",
    "[實體編碼連結](&#106;avascript&#58;alert(1))",
    "",
    "[正常連結](https://example.test/ok)",
    "",
    "結尾",
  ].join("\n");

  /** The rendered DOM below `root` carries no executable markup and no unsafe URL. */
  async function expectInert(root: Locator) {
    const found = await root.evaluate((el) => ({
      executable: el.querySelectorAll("script, iframe, object, embed, style, form").length,
      handlers: [...el.querySelectorAll("*")].flatMap((node) => node.getAttributeNames().filter((name) => /^on/i.test(name))),
      urls: [...el.querySelectorAll("[href], [src], [action], [formaction]")].map(
        (node) => node.getAttribute("href") ?? node.getAttribute("src") ?? "",
      ),
      anchors: [...el.querySelectorAll("a[href]")].map((a) => ({ rel: a.getAttribute("rel"), target: a.getAttribute("target") })),
      xss: (window as unknown as { __xss?: number }).__xss ?? null,
    }));
    expect(found.executable).toBe(0);
    expect(found.handlers).toEqual([]);
    for (const url of found.urls) expect(url, "unsafe URL kept").not.toMatch(/^[\s\p{Cc}]*(javascript|vbscript|data):/iu);
    for (const a of found.anchors) expect(a).toEqual({ rel: "noopener noreferrer", target: "_blank" });
    expect(found.xss).toBeNull();
  }

  test("the seeded document and points are shown: GFM table and task list, trailing zeros dropped", async ({ page }) => {
    await openItem(page, 1);
    const { preview } = editor(page);
    await showTab(page, "預覽");
    await expect(preview.locator("h2")).toHaveText("霧島手作馬克杯");
    await expect(preview.locator("table")).toHaveCount(1);
    await expect(preview.locator('input[type="checkbox"]')).toHaveCount(3);
    await expect(preview.locator("del")).toHaveText("舊款釉色已停產");
    const store = mapField(page);
    await mapReady(store.region);
    await expect(store.lat).toHaveValue("25.0339");
    await expect(store.lng).toHaveValue("121.5645");
    await expect(store.marker).toHaveCount(1);

    await openItem(page, 3);
    await showTab(page, "編輯");
    await expect(editor(page).text).toHaveValue("");
    await expect(mapField(page).lat).toHaveValue("");
    await expect(mapField(page).marker).toHaveCount(0);
  });

  test("both fields are saved on an item and reloaded", async ({ page }) => {
    await putOk(page, 39, EMPTY);
    await openItem(page, 39);
    const { text, preview } = editor(page);
    await text.fill("## 新品\r\n\r\n| 名稱 | 價格 |\r\n| --- | --- |\r\n| 杯 | 300 |\r\n\r\n- [ ] 待辦");
    await showTab(page, "預覽");
    await expect(preview.locator("h2")).toHaveText("新品");
    await expect(preview.locator("table")).toHaveCount(1);
    const store = mapField(page);
    await mapReady(store.region);
    await store.lat.fill("25.060");
    await store.lng.fill("121.50");
    await expect.poll(() => store.marker.count()).toBe(1);
    expect((await save(page, 39)).ok()).toBe(true);

    // Stored normalised (LF) and as plain numbers: the text is untouched, the point has no trailing zero.
    const stored = await formValues(page, 39);
    expect(stored.description_md).toBe("## 新品\n\n| 名稱 | 價格 |\n| --- | --- |\n| 杯 | 300 |\n\n- [ ] 待辦");
    expect(stored.store).toEqual({ lat: "25.06", lng: "121.5" });

    await openItem(page, 39);
    await showTab(page, "預覽");
    await expect(editor(page).preview.locator("table")).toHaveCount(1);
    await expect(mapField(page).lat).toHaveValue("25.06");
    await expect(mapField(page).lng).toHaveValue("121.5");

    // Clearing both stores null; the editor text cleared to whitespace stores null too.
    await showTab(page, "編輯");
    await editor(page).text.fill("  \n ");
    await mapField(page).lat.fill("");
    await mapField(page).lng.fill("");
    expect((await save(page, 39)).ok()).toBe(true);
    expect(await formValues(page, 39)).toMatchObject({ description_md: null, store: null });
  });

  test("hostile Markdown renders as inert text in the preview, after a reload, and is stored unchanged", async ({ page }) => {
    await putOk(page, 40, EMPTY);
    await openItem(page, 40);
    const { text, preview } = editor(page);
    await text.fill(HOSTILE);
    await showTab(page, "預覽");
    await expect(preview.locator('a[href="https://example.test/ok"]')).toBeVisible();
    await expectInert(preview);
    await expect(preview).toContainText("<script>window.__xss = 1</script>");
    await expect(preview).toContainText("<img src=x onerror=");
    expect((await save(page, 40)).ok()).toBe(true);
    expect((await formValues(page, 40)).description_md).toBe(HOSTILE);

    await openItem(page, 40);
    await showTab(page, "編輯");
    await expect(editor(page).text).toHaveValue(HOSTILE);
    await showTab(page, "預覽");
    await expectInert(editor(page).preview);
  });

  test("an image uploaded into the Markdown editor is inserted at the caret and saved", async ({ page }) => {
    await putOk(page, 40, EMPTY);
    await openItem(page, 40);
    const { text, root } = editor(page);
    await text.fill("");
    await text.focus();
    await page.keyboard.type("前文後文");
    await page.keyboard.press("ArrowLeft");
    await page.keyboard.press("ArrowLeft");
    const upload = page.waitForResponse(
      (r) => r.url().includes("/_brume/") && r.url().includes("upload") && r.request().method() === "POST",
    );
    const chooser = page.waitForEvent("filechooser");
    await root.getByRole("button", { name: "插入圖片" }).click();
    await (await chooser).setFiles({ name: "tea shop.png", mimeType: "image/png", buffer: PNG_1X1 });
    expect((await upload).status(), "upload status").toBe(200);
    await expect(text).toHaveValue(/^前文!\[tea shop\]\([^)\s]+\)後文$/);
    expect((await save(page, 40)).ok()).toBe(true);
    expect(String((await formValues(page, 40)).description_md)).toMatch(/^前文!\[tea shop\]\(\/[^)\s]+\)後文$/);
  });

  test("a search result sets the point; search runs only on Enter or the button", async ({ page }) => {
    await putOk(page, 39, EMPTY);
    await openItem(page, 39);
    const store = mapField(page);
    await mapReady(store.region);
    const searches: string[] = [];
    page.on("request", (r) => {
      if (new URL(r.url()).pathname.endsWith("/_brume/geocode")) searches.push(r.url());
    });
    await store.search.click();
    await store.search.pressSequentially("西門");
    await expect(store.group.getByRole("listbox")).toHaveCount(0);
    expect(searches).toHaveLength(0);
    await store.search.press("Enter");
    await expect(store.group.getByRole("option")).toHaveCount(3);
    expect(searches).toHaveLength(1);
    await store.group.getByRole("option", { name: /西門町/ }).click();
    await expect(store.lat).toHaveValue("25.0421");
    await expect(store.lng).toHaveValue("121.5081");
    await expect(store.marker).toHaveCount(1);
    expect((await save(page, 39)).ok()).toBe(true);
    expect((await formValues(page, 39)).store).toEqual({ lat: "25.0421", lng: "121.5081" });
  });

  test("geocoder answers (no result, 429, 502) show a notice and the inputs still work", async ({ page }) => {
    await putOk(page, 39, EMPTY);
    await openItem(page, 39);
    const store = mapField(page);
    await mapReady(store.region);
    const cases: [string, string][] = [
      ["查無此地", "找不到符合的地點。"],
      ["太頻繁", "搜尋太頻繁，請稍後再試。"],
      ["上游故障", "搜尋失敗，請稍後再試。"],
    ];
    for (const [query, message] of cases) {
      await store.search.fill(query);
      await store.search.press("Enter");
      await expect(store.status.filter({ hasText: message })).toBeVisible();
      await expect(store.group.getByRole("listbox")).toHaveCount(0);
    }
    await store.lat.fill("25.1");
    await store.lng.fill("121.6");
    expect((await save(page, 39)).ok()).toBe(true);
    expect((await formValues(page, 39)).store).toEqual({ lat: "25.1", lng: "121.6" });
  });

  test("blocked tiles show a notice and the inputs still accept and save a point", async ({ page, net }) => {
    net.mode.current = "abort";
    await putOk(page, 39, EMPTY);
    await openItem(page, 39);
    const store = mapField(page);
    await expect(store.group.getByRole("status").filter({ hasText: "地圖圖磚載入失敗，仍可直接輸入座標。" })).toBeVisible();
    await store.lat.fill("25.2");
    await store.lng.fill("121.7");
    expect((await save(page, 39)).ok()).toBe(true);
    expect((await formValues(page, 39)).store).toEqual({ lat: "25.2", lng: "121.7" });
  });

  test("a direct POST of bad Markdown or map values is a 422 on the right path and writes nothing", async ({ page }) => {
    await putOk(page, 21, { description_md: "before", store: { lat: "25.5", lng: "121.5" } });
    const before = await formValues(page, 21);
    const cases: { label: string; values: Record<string, unknown>; keys: string[] }[] = [
      { label: "lat out of range, lng missing", values: { store: { lat: "91" } }, keys: ["store.lat", "store.lng"] },
      { label: "lat out of range", values: { store: { lat: "91", lng: "121" } }, keys: ["store.lat"] },
      { label: "lng out of range", values: { store: { lat: "25", lng: "-180.0000001" } }, keys: ["store.lng"] },
      { label: "lng blank", values: { store: { lat: "25.03", lng: "" } }, keys: ["store.lng"] },
      { label: "exponent", values: { store: { lat: "1e2", lng: "121" } }, keys: ["store.lat"] },
      { label: "eight fraction digits", values: { store: { lat: "25.12345678", lng: "121" } }, keys: ["store.lat"] },
      { label: "number instead of string", values: { store: { lat: 25, lng: "121" } }, keys: ["store.lat"] },
      { label: "array member", values: { store: { lat: ["25"], lng: "121" } }, keys: ["store.lat"] },
      { label: "a string for the point", values: { store: "25,121" }, keys: ["store"] },
      { label: "a list for the point", values: { store: [25, 121] }, keys: ["store"] },
      { label: "a number for the point", values: { store: 25 }, keys: ["store"] },
      { label: "Markdown over 65,535 code points", values: { description_md: "😀".repeat(65536) }, keys: ["description_md"] },
      { label: "Markdown that is not a string", values: { description_md: ["x"] }, keys: ["description_md"] },
    ];
    for (const c of cases) {
      const response = await putValues(page, 21, c.values);
      expect(response.status(), c.label).toBe(422);
      expect(Object.keys((await response.json()).errors).sort(), c.label).toEqual(c.keys);
    }
    expect(await formValues(page, 21)).toEqual(before);

    // 65,535 astral code points are accepted as they are.
    const exact = "😀".repeat(65535);
    await putOk(page, 21, { description_md: exact });
    expect((await formValues(page, 21)).description_md).toBe(exact);

    // CRLF counts as one character once normalised: 32,768 astral characters joined by 32,767 CRLFs is exactly
    // 65,535 code points (accepted, stored with \n); one more character is 65,536 (422).
    const crlf = (count: number) => Array.from({ length: count }, () => "😀").join("\r\n");
    await putOk(page, 21, { description_md: crlf(32768) });
    const stored = String((await formValues(page, 21)).description_md);
    expect(stored).toBe(Array.from({ length: 32768 }, () => "😀").join("\n"));
    expect([...stored].length).toBe(65535);
    const over = await putValues(page, 21, { description_md: crlf(32769) });
    expect(over.status()).toBe(422);
    expect(Object.keys((await over.json()).errors)).toEqual(["description_md"]);
    expect((await formValues(page, 21)).description_md).toBe(stored);
    await putOk(page, 21, { description_md: before.description_md, store: before.store });
  });

  test("picking a point and pressing 清除 leaves the form clean against its loaded baseline", async ({ page }) => {
    await openItem(page, 3);
    const store = mapField(page);
    await mapReady(store.region);
    const dirty = page.getByText("有未儲存的變更");
    await expect(dirty).toHaveCount(0);
    await store.lat.fill("25.1");
    await store.lng.fill("121.6");
    await expect(dirty).toBeVisible();
    await store.group.getByRole("button", { name: "清除", exact: true }).click();
    await expect(store.lat).toHaveValue("");
    await expect(store.lng).toHaveValue("");
    await expect(dirty).toHaveCount(0);
  });

  for (const scheme of ["light", "dark"] as const) {
    for (const width of scheme === "light" ? [1440] : [390]) {
      test(`markdown and map section ${scheme} ${width}: screenshot`, { tag: "@visual" }, async ({ page }) => {
        await useScheme(page, scheme);
        await page.setViewportSize({ width, height: 900 });
        await openItem(page, 1);
        await onWholePixel(section(page));
        await mapReady(mapField(page).region);
        await page.evaluate(() => document.fonts.ready);
        expect(await noPageScroll(page)).toBe(true);
        await section(page).scrollIntoViewIfNeeded();
        await expect(section(page)).toHaveScreenshot(`fields-6-markdown-map-${scheme}-${width}.png`, { animations: "disabled" });
      });
    }
  }
});

// ---------------------------------------------------------------------------------------------
// Rich text (rich-text)
// ---------------------------------------------------------------------------------------------

// A real 16×16 PNG: the server reads the header, so the bytes must be an image.
const PNG = [
  ...Buffer.from(
    "iVBORw0KGgoAAAANSUhEUgAAABAAAAAQCAIAAACQkWg2AAAACXBIWXMAAA7EAAAOxAGVKw4bAAAAGUlEQVQokWPkK5nAQApgIkn1qIZRDUNKAwB4twEycPdKNAAAAABJRU5ErkJggg==",
    "base64",
  ),
];
// The same PNG claiming 13000 px of width: small enough for the client, refused by the server's
// MaxImageDimension (12000). Unlike Laravel's fixture, the IHDR checksum is recomputed: Go's PNG
// header reader checks it (PHP's getimagesize does not), and a bad checksum is a type error.
const WIDE_PNG = (() => {
  const bytes = [...PNG];
  bytes.splice(16, 4, 0, 0, 0x32, 0xc8);
  const crc = crc32(bytes.slice(12, 29)); // IHDR type and data
  bytes.splice(29, 4, crc >>> 24, (crc >>> 16) & 0xff, (crc >>> 8) & 0xff, crc & 0xff);
  return bytes;
})();
function crc32(data: number[]): number {
  let c = 0xffffffff;
  for (const b of data) {
    c ^= b;
    for (let k = 0; k < 8; k++) c = c & 1 ? (c >>> 1) ^ 0xedb88320 : c >>> 1;
  }
  return (c ^ 0xffffffff) >>> 0;
}
const UPLOADED = /^\/uploads\/brume\/brume\.products\/editor\/[0-9a-f-]{36}\.png$/;

// Nothing may leave the origin; the YouTube embed in the sample is answered by a stub.
const richTest = base.extend<{ sameOrigin: string[] }>({
  sameOrigin: [
    async ({ page, baseURL }, use) => {
      const ORIGIN = new URL(baseURL ?? "").origin;
      const external: string[] = [];
      await page.route(/^https?:\/\/([a-z0-9-]+\.)*(youtube\.com|youtube-nocookie\.com)\//, (route) =>
        route.fulfill({
          status: 200,
          contentType: "text/html",
          body: '<!doctype html><html lang="en"><title>stub</title><body></body></html>',
        }),
      );
      page.on("request", (request) => {
        const url = request.url();
        if (/^(data|blob|about):/.test(url)) return;
        const { origin, hostname } = new URL(url);
        if (origin === ORIGIN) return;
        if (/(^|\.)youtube(-nocookie)?\.com$/.test(hostname) && url.includes("/embed/")) return;
        external.push(url);
      });
      await use(external);
      expect(external, "requests left the origin").toEqual([]);
    },
    { auto: true },
  ],
});

richTest.describe("rich text (rich-text)", () => {
  const test = richTest;

  async function demoPost(page: Page, path: string, data: Record<string, unknown> = {}) {
    const response = await page.request.post(`/admin/_demo/rich-text/${path}`, { headers: await csrfHeaders(page), data });
    expect(response.status()).toBe(200);
  }
  type Raw = {
    description: string | null;
    faqs: { question: string; answer: string | null }[] | null;
    sample: string;
    sanitisedSample: string;
  };
  async function raw(page: Page, id: number): Promise<Raw> {
    const response = await page.request.get(`/admin/_demo/rich-text/raw/${id}`, { headers: { Accept: "application/json" } });
    expect(response.status()).toBe(200);
    return response.json();
  }

  test.beforeEach(async ({ page }) => {
    await login(page);
    await demoPost(page, "reset");
    // Leaving a page with unsaved edits asks first; the tests leave on purpose.
    page.on("dialog", (dialog) => dialog.accept());
  });

  /** The editor shell (`.br-rich-text`) whose editing iframe is titled `label`. */
  const editor = (page: Page, label: string, index = 0): Locator =>
    page
      .locator(".br-rich-text")
      .filter({ has: page.locator(`iframe[title="${label}"]`) })
      .nth(index);
  const description = (page: Page) => editor(page, "商品說明");
  const answer = (page: Page, row: number) => editor(page, "回答", row);

  /** The lazy chunk loaded, Jodit is ready and the component set a valid <html lang> in the editing document. */
  async function editorReady(root: Locator) {
    await expect(root.locator("iframe.jodit-wysiwyg_iframe")).toHaveCount(1, { timeout: 15_000 });
    await expect
      .poll(
        () =>
          root
            .locator("iframe.jodit-wysiwyg_iframe")
            .evaluate((f: HTMLIFrameElement) => f.contentDocument?.documentElement?.getAttribute("lang")),
        { timeout: 15_000 },
      )
      .toBe("zh-TW");
  }
  async function frameOf(root: Locator): Promise<Frame> {
    const frame = await (await root.locator("iframe.jodit-wysiwyg_iframe").elementHandle())?.contentFrame();
    if (!frame) throw new Error("editing iframe has no frame");
    return frame;
  }
  async function openProduct(page: Page, id: number) {
    await page.goto(`/admin/products/${id}/edit`);
    await expect(page.getByRole("heading", { name: "編輯商品", exact: true })).toBeVisible();
    for (const root of await page.locator(".br-rich-text").all()) await editorReady(root);
  }

  /** Focus the editing body and put the caret at the end of the first non-empty text inside `selector`. */
  async function caretAt(page: Page, root: Locator, selector = "body") {
    const frame = await frameOf(root);
    await frame.locator("body").focus();
    await frame.evaluate((sel) => {
      const scope = document.querySelector(sel) ?? document.body;
      const walker = document.createTreeWalker(scope, NodeFilter.SHOW_TEXT, {
        acceptNode: (n) =>
          /\S/.test((n.textContent ?? "").replace(/ /g, "")) ? NodeFilter.FILTER_ACCEPT : NodeFilter.FILTER_SKIP,
      });
      const node = walker.nextNode() ?? scope;
      const range = document.createRange();
      range.setStart(node, node.nodeType === 3 ? (node.textContent ?? "").length : 0);
      range.collapse(true);
      getSelection()?.removeAllRanges();
      getSelection()?.addRange(range);
    }, selector);
    await page.waitForTimeout(50);
  }

  /** A synthetic paste, as the browser would deliver it, into the editing document. */
  async function paste(root: Locator, files: { name: string; type: string; bytes?: number[]; size?: number }[]) {
    const frame = await frameOf(root);
    return frame.evaluate((files) => {
      const dt = new DataTransfer();
      dt.setData("text/plain", "plain");
      for (const f of files) {
        const body = f.size ? new Uint8Array(f.size) : new Uint8Array(f.bytes ?? []);
        if (f.size && f.bytes) body.set(f.bytes);
        dt.items.add(new File([body], f.name, { type: f.type }));
      }
      const event = new ClipboardEvent("paste", { clipboardData: dt, bubbles: true, cancelable: true });
      (document.activeElement ?? document.body).dispatchEvent(event);
      return event.defaultPrevented;
    }, files);
  }

  async function continueEditing(page: Page) {
    await page.getByRole("combobox", { name: "儲存後", exact: true }).click();
    await page.getByRole("option", { name: "繼續編輯", exact: true }).click();
    // The select hands focus back to its trigger after it closes; wait for that, or the hand-back can
    // land after the test has put the caret in the editor and take the keyboard away from it.
    await expect(page.getByRole("listbox")).toHaveCount(0);
    await expect(page.getByRole("combobox", { name: "儲存後", exact: true })).toBeFocused();
  }
  async function save(page: Page, id: number, how: "click" | "shortcut" = "click") {
    const response = page.waitForResponse(
      (r) => new URL(r.url()).pathname === `/admin/products/${id}` && r.request().method() === "PUT",
    );
    if (how === "click") await page.getByRole("button", { name: "儲存", exact: true }).click();
    else await page.keyboard.press("ControlOrMeta+Enter");
    expect((await response).status()).toBe(200);
    await expect(page.getByText("已儲存變更", { exact: true })).toBeVisible();
  }
  const imgCount = async (root: Locator) => (await frameOf(root)).locator("img").count();

  test("the seeded sample opens in the editor with the storefront stylesheet; the lazy chunk and its CSS load", async ({ page }) => {
    const failed: string[] = [];
    page.on("response", (r) => {
      if (r.status() >= 400) failed.push(`${r.status()} ${r.url()}`);
    });
    const jodit: string[] = [];
    page.on("request", (r) => {
      if (/jodit/i.test(new URL(r.url()).pathname)) jodit.push(new URL(r.url()).pathname);
    });
    await openProduct(page, 1);
    const root = description(page);
    const frame = await frameOf(root);

    // Structure: nested layout, headings, lists, table, images, embed, a link wrapping a block.
    await expect(frame.locator(".rowOuter > .box100.flexBlock > .box50 h2")).toHaveText("霧島選物｜冬季保養組");
    await expect(frame.locator("h3")).toHaveText(["三個步驟，養出好膚況", "使用示範影片"]);
    await expect(frame.locator("ul.iconList > li")).toHaveCount(3);
    await expect(frame.locator("ol > li")).toHaveCount(3);
    await expect(frame.locator("ol > li ul > li")).toHaveCount(2);
    await expect(frame.locator('table.specTable td[rowspan="2"]')).toHaveText("容量");
    await expect(frame.locator("table.specTable col")).toHaveCount(3);
    await expect(frame.locator("img")).toHaveCount(7);
    await expect(frame.locator('iframe[src="https://www.youtube.com/embed/demoVideo01"]')).toHaveCount(1);
    await expect(frame.locator('a[href="/storefront/winter-set"] > div.cardBox img')).toHaveCount(1);
    // Every image is a local placeholder that loaded.
    await expect
      .poll(() => frame.evaluate(() => [...document.images].every((i) => i.complete && i.naturalWidth > 0)))
      .toBe(true);

    // ContentCSS: the storefront classes are styled inside the editing document.
    const styles = await frame.evaluate(() => ({
      sheet: [...document.querySelectorAll('link[rel="stylesheet"]')].some((l) =>
        (l as HTMLLinkElement).href.endsWith("/storefront/content.css"),
      ),
      badge: getComputedStyle(document.querySelector(".tagBadge")!).backgroundColor,
      title: getComputedStyle(document.querySelector(".font_lv2")!).fontSize,
      card: getComputedStyle(document.querySelector(".cardBox")!).borderTopColor,
    }));
    expect(styles).toEqual({ sheet: true, badge: "rgb(181, 69, 47)", title: "26px", card: "rgb(228, 224, 212)" });

    // The editor chunk and its stylesheet loaded (no 404s), and Jodit's toolbar is themed by them.
    expect(failed).toEqual([]);
    expect(jodit.some((p) => p.endsWith(".js"))).toBe(true);
    const bold = root.locator(".jodit-toolbar-button_bold .jodit-toolbar-button__button");
    await expect(bold).toBeVisible();
    const box = await bold.boundingBox();
    expect(box!.height).toBeGreaterThanOrEqual(24);
    expect(box!.height).toBeLessThanOrEqual(48);
    expect(await root.locator(".jodit-toolbar__box").evaluate((el) => getComputedStyle(el).display)).not.toBe("inline");
    expect(await bold.locator("svg").evaluate((el) => (el as SVGElement).getBoundingClientRect().width)).toBeGreaterThan(8);

    // The FAQ answers are editors too; the ERP note of a non-ERP product is empty.
    await expect(page.locator(".br-rich-text")).toHaveCount(3);
    await expect((await frameOf(answer(page, 0))).locator("strong")).toHaveText("不含香精與色素");
  });

  test("saving untouched stores the sanitised seed, and a second save changes nothing", async ({ page }) => {
    expect((await raw(page, 1)).description).toBe((await raw(page, 1)).sample);
    await openProduct(page, 1);
    await continueEditing(page);
    await save(page, 1);
    const first = await raw(page, 1);
    expect(first.description).toBe(first.sanitisedSample);
    expect(first.description).not.toBe(first.sample); // &nbsp; → U+00A0 and other renders-the-same rewrites

    await openProduct(page, 1);
    await continueEditing(page);
    await save(page, 1);
    expect((await raw(page, 1)).description).toBe(first.description);
  });

  test("typing saves, survives a reload, and saving the reloaded value again leaves it unchanged", async ({ page }) => {
    await openProduct(page, 1);
    const root = description(page);
    await caretAt(page, root, "h2");
    await page.keyboard.type("限定版");
    await continueEditing(page);
    await save(page, 1);
    const saved = (await raw(page, 1)).description ?? "";
    expect(saved).toContain("霧島選物｜冬季保養組限定版</h2>");

    await page.reload();
    await editorReady(description(page));
    await expect((await frameOf(description(page))).locator("h2")).toHaveText("霧島選物｜冬季保養組限定版");
    await continueEditing(page);
    await save(page, 1);
    expect((await raw(page, 1)).description).toBe(saved);
  });

  test("Meta+Enter inside the editor saves the typed text", async ({ page }) => {
    await openProduct(page, 2);
    const root = description(page);
    await continueEditing(page);
    await caretAt(page, root, "h2");
    await page.keyboard.type("快捷鍵");
    await save(page, 2, "shortcut");
    const stored = (await raw(page, 2)).description ?? "";
    expect(stored).toContain("冬季保養組快捷鍵</h2>");
    // The shortcut saved; it did not insert a line break into the heading.
    expect(stored.match(/<h2/g)).toHaveLength(1);
  });

  test("a pasted image uploads, lands as a stored public URL and survives save and reload", async ({ page }) => {
    await openProduct(page, 2);
    const root = description(page);
    const before = await imgCount(root);
    // Hold the upload so the uploading state is observable.
    let release!: () => void;
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    await page.route("**/admin/products/2/_brume/upload", async (route) => {
      await held;
      await route.continue();
    });
    const uploaded = page.waitForResponse((r) => r.url().endsWith("/admin/products/2/_brume/upload"));
    await caretAt(page, root, "h2");
    await paste(root, [{ name: "photo.png", type: "image/png", bytes: PNG }]);
    try {
      await expect(root).toHaveAttribute("data-uploading", "1");
      await expect((await frameOf(root)).locator("[data-br-upload]")).toHaveText("上傳中…");
    } finally {
      release();
    }
    expect((await uploaded).status()).toBe(200);
    await expect(root).not.toHaveAttribute("data-uploading");
    const frame = await frameOf(root);
    await expect(frame.locator("img")).toHaveCount(before + 1);
    const src = await frame.locator("h2 img").getAttribute("src");
    expect(src).toMatch(UPLOADED);
    const file = await page.request.get(src!);
    expect(file.status()).toBe(200);
    expect(file.headers()["content-type"]).toMatch(/^image\/png/);

    await continueEditing(page);
    await save(page, 2);
    expect((await raw(page, 2)).description).toContain(`<img src="${src}"`);
    await page.reload();
    await editorReady(description(page));
    await expect((await frameOf(description(page))).locator(`img[src="${src}"]`)).toHaveCount(1);
  });

  test("a non-image file, an oversize image and an image the server refuses insert nothing", async ({ page }) => {
    await openProduct(page, 2);
    const root = description(page);
    const before = await imgCount(root);
    let uploads = 0;
    page.on("request", (r) => {
      if (r.url().endsWith("/_brume/upload")) uploads++;
    });

    await caretAt(page, root, "h2");
    await paste(root, [{ name: "notes.pdf", type: "application/pdf", bytes: [37, 80, 68, 70] }]);
    await expect(page.getByText(/不支援這種檔案格式/).first()).toBeVisible();

    // Over the field's 2 MB: refused in the browser with the size message, nothing is sent.
    await paste(root, [{ name: "big.png", type: "image/png", bytes: PNG, size: 3 * 1024 * 1024 }]);
    await expect(page.getByText(/檔案超過/).first()).toBeVisible();
    expect(uploads).toBe(0);

    // Within the size, but the server refuses it (13000 px wide): its 422 message is shown.
    const refused = page.waitForResponse((r) => r.url().endsWith("/_brume/upload"));
    await paste(root, [{ name: "wide.png", type: "image/png", bytes: WIDE_PNG }]);
    expect((await refused).status()).toBe(422);
    await expect(page.getByText(/圖片任一邊超過/).first()).toBeVisible();
    await expect(root).not.toHaveAttribute("data-uploading");

    const frame = await frameOf(root);
    await expect(frame.locator("[data-br-upload]")).toHaveCount(0);
    expect(await imgCount(root)).toBe(before);
  });

  test("hostile legacy HTML in the database never executes, shows cleaned and saves clean", async ({ page }) => {
    const evil: string[] = [];
    await page.route("**://evil.example/**", (route) => {
      evil.push(route.request().url());
      return route.abort();
    });
    await demoPost(page, "legacy/6", {
      html: [
        "<p>合法段落一</p>",
        '<img src="x" onerror="window.__xss=1">',
        "<script>window.__xss=1</script>",
        '<p><a href="javascript:window.__xss=1">x</a></p>',
        '<iframe src="https://evil.example/"></iframe>',
        "<p>合法段落二</p>",
      ].join(""),
    });
    expect((await raw(page, 6)).description).toContain("onerror");

    await openProduct(page, 6);
    const root = description(page);
    const frame = await frameOf(root);
    await expect(frame.locator("p").filter({ hasText: /\S/ })).toHaveText(["合法段落一", "x", "合法段落二"]);
    await expect(frame.locator("a")).toHaveCount(1);
    expect(await frame.locator("a").getAttribute("href")).toBeNull();
    await page.waitForTimeout(500);
    expect(await page.evaluate(() => (window as { __xss?: number }).__xss)).toBeUndefined();
    expect(await frame.evaluate(() => (window as { __xss?: number }).__xss)).toBeUndefined();
    const inside = await frame.evaluate(() => document.body.innerHTML);
    for (const bad of ["onerror", "<script", "javascript:", "evil.example"]) expect(inside).not.toContain(bad);
    expect(evil).toEqual([]);

    await continueEditing(page);
    await save(page, 6);
    const stored = (await raw(page, 6)).description ?? "";
    expect(stored).toContain("合法段落一");
    expect(stored).toContain("合法段落二");
    for (const bad of ["onerror", "<script", "javascript:", "evil.example", "<iframe"]) expect(stored).not.toContain(bad);
    expect(await page.evaluate(() => (window as { __xss?: number }).__xss)).toBeUndefined();
  });

  test("an emptied required FAQ answer blocks the save with the standard message", async ({ page }) => {
    await openProduct(page, 1);
    let writes = 0;
    page.on("request", (r) => {
      if (r.method() === "PUT" && new URL(r.url()).pathname === "/admin/products/1") writes++;
    });
    const root = answer(page, 0);
    await (await frameOf(root)).locator("body").focus();
    await page.keyboard.press("ControlOrMeta+a");
    await page.keyboard.press("Backspace");
    await page.getByRole("button", { name: "儲存", exact: true }).click();
    await expect(page.getByText("回答 為必填。").first()).toBeVisible();
    await expect(root.locator("iframe.jodit-wysiwyg_iframe")).toHaveAttribute("aria-invalid", "true");
    await page.waitForTimeout(300);
    expect(writes).toBe(0);
    expect((await raw(page, 1)).faqs?.[0].answer).toContain("不含香精與色素");
  });

  test("FAQ row editors are independent, save cleaned HTML per row and refuse images", async ({ page }) => {
    await openProduct(page, 1);
    const first = answer(page, 0);
    const second = answer(page, 1);
    await caretAt(page, first, "p");
    await page.keyboard.type("（甲）");
    await expect
      .poll(async () => (await frameOf(second)).evaluate(() => document.body.innerHTML))
      .not.toContain("（甲）");

    await caretAt(page, second, "li");
    await paste(second, [{ name: "row.png", type: "image/png", bytes: PNG }]);
    const toast = page.getByRole("status").filter({ hasText: "這個欄位不能貼上或拖放圖片檔。" });
    await expect(toast).toBeVisible();
    expect(await imgCount(second)).toBe(0);
    await toast.getByRole("button", { name: "關閉", exact: true }).click();

    const seeded = (await raw(page, 1)).faqs!;
    await continueEditing(page);
    await save(page, 1);
    const faqs = (await raw(page, 1)).faqs!;
    expect(faqs.map((f) => f.question)).toEqual(["敏感肌可以使用嗎？", "開封後可以放多久？"]);
    expect(faqs[0].answer).toBe("<p>可以。配方（甲）<strong>不含香精與色素</strong>，第一次使用建議先在耳後試擦。</p>");
    // The untouched row is stored as the sanitiser cleans it (&nbsp; becomes U+00A0), nothing else.
    expect(faqs[1].answer).toBe(seeded[1].answer!.replaceAll("&nbsp;", "\u00a0"));
  });

  test("the ERP note is a read-only view: sandboxed, no editor, styled by the storefront sheet", async ({ page }) => {
    await page.goto("/admin/products/3/edit");
    await expect(page.getByRole("heading", { name: "編輯商品", exact: true })).toBeVisible();
    const view = page.getByTitle("ERP 備註");
    await expect(view).toBeVisible();
    const sandbox = (await view.getAttribute("sandbox")) ?? "";
    expect(sandbox).toContain("allow-same-origin");
    for (const token of ["allow-scripts", "allow-forms", "allow-top-navigation"]) expect(sandbox).not.toContain(token);
    const frame = await (await view.elementHandle())!.contentFrame();
    await expect(frame!.locator("strong")).toHaveText("ERP 出貨備註");
    await expect(frame!.locator("li")).toHaveCount(2);
    await expect
      .poll(() => frame!.evaluate(() => getComputedStyle(document.querySelector(".font_lv5")!).fontSize))
      .toBe("15px");
    // Only the description is an editor here (DEMO-003 has no FAQ rows); the view loads none.
    await editorReady(description(page));
    await expect(page.locator(".jodit-container")).toHaveCount(1);
    await expect(page.locator('iframe[title="ERP 備註"].jodit-wysiwyg_iframe')).toHaveCount(0);
  });

  // Linux baselines are generated in CI.
  for (const scheme of ["light", "dark"] as const) {
    for (const width of [1440, 390]) {
      test(`rich-text product editors ${scheme} ${width}: geometry, screenshots`, { tag: "@visual" }, async ({ page }) => {
        const errors: string[] = [];
        page.on("pageerror", (error) => errors.push(error.message));
        await useScheme(page, scheme);
        await page.setViewportSize({ width, height: 900 });
        await openProduct(page, 1);
        expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
        const root = description(page);
        const fit = await root.evaluate((el) => {
          const box = el.getBoundingClientRect();
          const buttons = [...el.querySelectorAll(".jodit-toolbar-button")].map((b) => b.getBoundingClientRect());
          return {
            inside: buttons.every((b) => b.left >= box.left - 1 && b.right <= box.right + 1),
            work: el.querySelector(".jodit-workplace")?.getBoundingClientRect().height ?? 0,
          };
        });
        expect(fit.inside).toBe(true);
        expect(fit.work).toBeGreaterThan(300);
        for (const editorRoot of [root, answer(page, 0), answer(page, 1)])
          await (await frameOf(editorRoot)).evaluate(() => {
            (document.activeElement as HTMLElement | null)?.blur();
            getSelection()?.removeAllRanges();
          });
        await page.evaluate(() => document.fonts.ready);
        // Viewport shots with the block at the top, below the sticky top bar, so the editor is seen
        // in the form (the sticky save bar stays at the bottom, below it).
        const atTop = async (target: Locator) => {
          await target.evaluate((el) => {
            el.scrollIntoView({ block: "start" });
            window.scrollBy(0, -72);
          });
          await page.waitForTimeout(100);
        };
        await atTop(page.getByRole("region", { name: "商品介紹", exact: true }));
        await expect(page).toHaveScreenshot(`rich-text-description-${scheme}-${width}.png`, { animations: "disabled" });
        await atTop(page.getByRole("list", { name: "常見問題", exact: true }).getByRole("listitem").first());
        await expect(page).toHaveScreenshot(`rich-text-faq-${scheme}-${width}.png`, { animations: "disabled" });
        expect(errors).toEqual([]);
      });
    }
  }
});

// ---------------------------------------------------------------------------------------------
// Captcha (fields-4)
// ---------------------------------------------------------------------------------------------

base.describe("captcha (fields-4)", () => {
  const test = base;
  // The demo's provider answers 7777, as the workbench's one-character alphabet does.
  const ANSWER = "7777";
  const box = (page: Page, name: string) => page.getByRole("textbox", { name, exact: true });
  const fieldOf = (control: Locator) => control.locator("xpath=ancestor::*[@data-field-layout][1]");
  const errorOf = (control: Locator) => fieldOf(control).locator('[id$="-error"]');
  function save(page: Page, path: string, method = "PUT") {
    const response = page.waitForResponse((r) => new URL(r.url()).pathname === path && r.request().method() === method);
    return page
      .getByRole("button", { name: "儲存", exact: true })
      .click()
      .then(() => response);
  }

  test.beforeEach(async ({ page }) => {
    await login(page);
    page.on("dialog", (dialog) => dialog.accept());
  });

  async function openForm(page: Page) {
    await page.goto("/admin/captcha-demos/create");
    await expect(page.getByRole("heading", { name: "新增驗證碼示範", exact: true })).toBeVisible();
    const image = page.getByRole("img", { name: "驗證圖片" });
    await expect(image).toBeVisible();
    // Loaded, not just attached.
    await expect.poll(() => image.evaluate((el: HTMLImageElement) => el.complete && el.naturalWidth > 0)).toBe(true);
    return image;
  }

  test("a wrong answer is refused and the image refreshes; the right one saves", async ({ page }) => {
    const message = `留言 ${Date.now()}`;
    const image = await openForm(page);
    const before = await image.getAttribute("src");
    await box(page, "留言").fill(message);
    const answer = box(page, "驗證碼");
    await answer.fill("0000");
    const refused = await save(page, "/admin/captcha-demos", "POST");
    expect(refused.status()).toBe(422);
    expect(Object.keys((await refused.json()).errors)).toEqual(["__captcha__"]);
    await expect(errorOf(answer)).toHaveText("驗證碼 不正確。");
    // The image reloaded (cache-buster on src) and the typed answer was cleared.
    await expect(image).not.toHaveAttribute("src", before ?? "");
    await expect.poll(() => image.evaluate((el: HTMLImageElement) => el.complete && el.naturalWidth > 0)).toBe(true);
    await expect(answer).toHaveValue("");
    await expect(box(page, "留言")).toHaveValue(message);

    await answer.fill(ANSWER);
    const saved = await save(page, "/admin/captcha-demos", "POST");
    expect(saved.ok()).toBe(true);
    await expect(page).toHaveURL(/\/admin\/captcha-demos$/);
    await expect(page.getByText(message, { exact: true })).toBeVisible();
  });

  test("a direct POST without or with a wrong answer is refused on the captcha only", async ({ page }) => {
    const headers = await csrfHeaders(page);
    for (const values of [{ message: "無答案" }, { message: "錯誤答案", __captcha__: "0000" }]) {
      const response = await page.request.post("/admin/captcha-demos", { headers, data: { values } });
      expect(response.status()).toBe(422);
      expect(Object.keys((await response.json()).errors)).toEqual(["__captcha__"]);
    }
    await page.goto("/admin/captcha-demos");
    await expect(page.getByText("無答案", { exact: true })).toHaveCount(0);
    await expect(page.getByText("錯誤答案", { exact: true })).toHaveCount(0);
  });

  test("the main item form needs no captcha", async ({ page }) => {
    await page.goto("/admin/field-showcase/31/edit");
    await expect(page.getByRole("heading", { name: "編輯欄位示範", exact: true })).toBeVisible();
    await expect(page.getByRole("textbox", { name: "伺服器 IP", exact: true })).toBeVisible();
    await expect(page.getByRole("img", { name: "驗證圖片" })).toHaveCount(0);
  });
});
