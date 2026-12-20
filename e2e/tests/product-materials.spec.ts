import { writeFile } from "node:fs/promises";
import { expect, test } from "@playwright/test";
import { login, settle } from "./support";

// playwright.config.ts starts -demo -e2e on a fresh temporary SQLite database
// and upload directory. Keep only screenshots and allow-listed HTTP metadata.
test.use({ trace: "off", reducedMotion: "reduce" });

const catalog = "/admin/product-materials";
const png = Buffer.from(
  "iVBORw0KGgoAAAANSUhEUgAAABAAAAAQCAIAAACQkWg2AAAACXBIWXMAAA7EAAAOxAGVKw4bAAAAGUlEQVQokWPkK5nAQApgIkn1qIZRDUNKAwB4twEycPdKNAAAAABJRU5ErkJggg==",
  "base64",
);

for (const [device, width, height] of [
  ["desktop", 1440, 900],
  ["mobile", 390, 844],
] as const) {
  test(`product materials: cancel, validate, save and reload (${device})`, async ({ page, baseURL }, info) => {
    test.setTimeout(60_000);
    await page.setViewportSize({ width, height });
    const sku = `E2E-MAT-${width}-${info.retry}`;
    const product = `收納盒 ${width}`;
    let record: string, edit: string, upload: string, options: string;
    const events: object[] = [];
    const external: string[] = [];
    const failures: string[] = [];
    const writes: string[] = [];
    const origin = new URL(baseURL!).origin;
    expect(new URL(baseURL!).hostname).toBe("127.0.0.1");
    await page.route("**/*", (route) => {
      const url = new URL(route.request().url());
      if (url.origin === origin || !/^https?:$/.test(url.protocol)) return route.continue();
      external.push(url.origin);
      return route.abort();
    });
    page.on("pageerror", (e) => failures.push(e.name));
    page.on("request", (req) => {
      const path = new URL(req.url()).pathname;
      if (path.startsWith(catalog) && req.method() !== "GET" && path !== upload) {
        writes.push(req.method() + " " + path);
      }
    });
    page.on("requestfailed", (req) => {
      const url = new URL(req.url());
      if (url.pathname === options) {
        events.push({
          pathname: options, error: req.failure()?.errorText,
          labels: url.searchParams.has("value[]"), search: url.searchParams.get("q"),
        });
      }
    });
    page.on("response", (res) => {
      const { pathname, searchParams } = new URL(res.url());
      if (!pathname.startsWith(catalog)) return;
      events.push({
        method: res.request().method(), pathname, status: res.status(),
        form: res.request().headers()["x-brume-form"] === "1",
        field: searchParams.get("field"), search: searchParams.get("q"),
      });
    });

    const shot = async (stage: string) => {
      await settle(page);
      await page.screenshot({ animations: "disabled", path: info.outputPath(`${device}-${stage}.png`) });
    };
    const response = (method: string, path: string) => page.waitForResponse((r) =>
      r.request().method() === method && new URL(r.url()).pathname === path);
    // Picking an option resolves its label again, even if the previous search
    // already populated the input. Wait for that response before any new action.
    const labelResponse = () => page.waitForResponse((res) => {
      const url = new URL(res.url());
      return url.pathname === options && url.searchParams.get("field") === "category_id"
        && url.searchParams.get("value[]") === "2";
    });
    const row = page.locator("tbody tr").filter({ hasText: sku });
    const dialog = page.getByRole("dialog");
    const category = dialog.getByRole("combobox", { name: "分類", exact: true });
    const question = dialog.getByRole("textbox", { name: "問題", exact: true });
    const answer = dialog.getByRole("textbox", { name: "回答", exact: true });
    const cover = dialog.locator("li[data-upload-key]");
    const open = async () => {
      const pending = response("GET", edit);
      await row.getByRole("button", { name: "維護素材", exact: true }).click();
      const res = await pending;
      expect(res.status()).toBe(200);
      expect(res.request().headers()["x-brume-form"]).toBe("1");
      expect(res.headers().vary.toLowerCase()).toContain("x-brume-form");
      const form = (await res.json()).page;
      expect(form.submit.url).toBe(record);
      expect(form.uploadUrl).toBe(upload);
      await expect(category).toBeVisible();
      return form.values;
    };
    const stageCover = async (name: string) => {
      const pending = response("POST", upload);
      await dialog.locator('input[type=file][aria-label="封面圖"]').setInputFiles({ name, mimeType: "image/png", buffer: png });
      const res = await pending;
      expect(res.status()).toBe(200);
      const data = await res.json();
      expect(typeof data.token).toBe("string");
      expect(data.previewUrl.startsWith("/admin/_brume/uploads/")).toBe(true);
      expect(data.size).toBe(png.length);
      expect(data.name).toBe(name);
      await expect(cover).toHaveCount(1);
      await expect(dialog.getByText("上傳中…", { exact: true })).toHaveCount(0);
      return data;
    };
    const preview = async (url: string, status: number) => {
      const res = await page.request.get(url);
      events.push({ method: "GET", pathname: "/admin/_brume/uploads/[redacted]", status: res.status() });
      expect(res.status()).toBe(status);
      if (status === 200) expect((await res.body()).equals(png)).toBe(true);
    };
    const addFAQ = async (value: string) => {
      await dialog.getByRole("button", { name: "新增 常見問題", exact: true }).click();
      await question.fill(value);
      await answer.fill("收到商品後七天內可辦理退貨。");
    };
    const save = async (status: number) => {
      const pending = response("PUT", record);
      await dialog.getByRole("button", { name: "儲存", exact: true }).click();
      const res = await pending;
      expect(res.status()).toBe(status);
      const input = res.request().postDataJSON().values;
      expect(String(input.category_id)).toBe("2");
      expect(typeof input.cover.token).toBe("string");
      expect(input.faqs).toHaveLength(1);
      expect(input.faqs[0].answer).toBe("收到商品後七天內可辦理退貨。");
      return { input, result: await res.json() };
    };
    const read = async () => {
      const res = await page.request.get(edit, { headers: { "X-Brume-Form": "1", Accept: "application/json" } });
      events.push({ method: "GET", pathname: edit, status: res.status(), readback: true });
      expect(res.status()).toBe(200);
      return (await res.json()).page.values;
    };

    try {
      await login(page);
      await page.goto(catalog);
      const create = response("GET", catalog + "/create");
      await page.getByRole("button", { name: "完整新增商品", exact: true }).click();
      const creating = await create;
      expect(creating.status()).toBe(200);
      expect(creating.request().headers()["x-brume-form"]).toBe("1");
      expect((await creating.json()).page.submit).toMatchObject({ method: "post", url: catalog });
      await dialog.getByRole("textbox", { name: "貨號", exact: true }).fill(sku);
      await dialog.getByRole("textbox", { name: "商品名稱", exact: true }).fill(product);
      await shot("create");
      const posted = response("POST", catalog);
      const createdList = response("GET", catalog);
      await dialog.getByRole("button", { name: "儲存", exact: true }).click();
      const created = await posted;
      expect(created.status()).toBe(200);
      const id = String((await created.json()).id);
      expect(id).toMatch(/^[1-9]\d*$/);
      record = `${catalog}/${id}`;
      edit = record + "/edit";
      upload = record + "/_brume/upload";
      options = record + "/_brume/form-options";
      expect((await createdList).status()).toBe(200);
      await expect(dialog).toHaveCount(0);
      await expect(row).toContainText(product);
      await page.goto(`${catalog}?q=${sku}`);
      await expect(row).toContainText(product);
      await shot("list");
      const before = await open();
      expect(before.faqs ?? []).toEqual([]);
      expect(before.cover ?? null).toBeNull();
      const discarded = await stageCover("discard.png");
      await preview(discarded.previewUrl, 200);
      await addFAQ("取消的問題");
      await dialog.getByRole("button", { name: "取消", exact: true }).click();
      const discard = page.getByRole("alertdialog");
      await expect(discard).toBeVisible();
      await shot("cancel");
      await discard.getByRole("button", { name: "放棄變更", exact: true }).click();
      await expect(dialog).toHaveCount(0);
      expect(writes).toEqual([`POST ${catalog}`]);
      expect(await open()).toEqual(before);
      await expect(cover).toHaveCount(0);
      await expect(question).toHaveCount(0);

      const pending = page.waitForResponse((res) => {
        const url = new URL(res.url());
        return url.pathname === options && url.searchParams.get("field") === "category_id"
          && !url.searchParams.has("value[]") && !url.searchParams.has("value");
      });
      await category.click();
      const option = page.getByRole("option", { name: "家居", exact: true });
      await expect(option).toBeVisible();
      const optionsResponse = await pending;
      expect(optionsResponse.status()).toBe(200);
      expect((await optionsResponse.json()).data).toEqual(expect.arrayContaining([expect.objectContaining({ label: "家居" })]));
      await shot("options");
      const selected = labelResponse();
      await option.click();
      expect((await selected).status()).toBe(200);
      expect(await (await selected).finished()).toBeNull();
      await expect(category).toHaveValue("家居");
      const staged = await stageCover("home.png");
      expect(staged.token === discarded.token).toBe(false);
      await addFAQ("短");
      const invalid = await save(422);
      expect(invalid.result.errors["faqs.0.question"]).toContain("問題至少需要 2 個字。");
      await expect(question).toHaveAttribute("aria-invalid", "true");
      await expect(cover).toHaveCount(1);
      await expect(answer).toHaveValue(invalid.input.faqs[0].answer);
      expect(invalid.input.cover.token === staged.token).toBe(true);
      await preview(staged.previewUrl, 200);
      expect(await read()).toEqual(before);
      await shot("error");
      await question.fill("可以退貨嗎？");
      const refreshed = response("GET", catalog);
      const valid = await save(200);
      expect(valid.input.cover.token === invalid.input.cover.token).toBe(true);
      expect(String(valid.result.id)).toBe(id);
      expect((await refreshed).status()).toBe(200);
      await expect(dialog).toHaveCount(0);
      expect(writes).toEqual([`POST ${catalog}`, `PUT ${record}`, `PUT ${record}`]);
      await preview(staged.previewUrl, 404);

      await page.reload();
      const loaded = labelResponse();
      const persisted = await open();
      expect((await loaded).status()).toBe(200);
      expect(await (await loaded).finished()).toBeNull();
      expect(String(persisted.category_id)).toBe("2");
      await expect(category).toHaveValue("家居");
      expect(persisted.cover.url).toMatch(/^\/uploads\//);
      expect("token" in persisted.cover).toBe(false);
      const archived = await page.request.get(persisted.cover.url);
      events.push({ method: "GET", pathname: "/uploads/[archived]", status: archived.status() });
      expect(archived.status()).toBe(200);
      expect((await archived.body()).equals(png)).toBe(true);
      await expect(cover.locator("img")).toHaveAttribute("src", persisted.cover.url);
      await expect.poll(() => cover.locator("img").evaluate((el: HTMLImageElement) => el.naturalWidth)).toBeGreaterThan(0);
      await expect(question).toHaveValue("可以退貨嗎？");
      await expect(answer).toHaveValue("收到商品後七天內可辦理退貨。");
      await shot("saved");
      expect(external).toEqual([]);
      expect(failures).toEqual([]);
    } finally {
      await writeFile(info.outputPath("network.json"), JSON.stringify({ device, sku, events, writes, external, failures }, null, 2));
    }
  });
}
