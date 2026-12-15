import { expect, type Page, test } from "@playwright/test";
import { login } from "./support";

// The 商品 page form (cmd/brume-demo/products.go): brume-laravel's e2e catalog.spec.ts form
// tests, behaviour only (the page screenshots and the 商品分類 test are in catalog.spec.ts).
// Writes use their own E2E-CAT-… identifiers; DEMO-003 is the seeded ERP row and is restored.

test.beforeEach(async ({ page }) => {
  await login(page);
});

async function continueEditing(page: Page) {
  await page.getByRole("combobox", { name: "儲存後", exact: true }).click();
  await page.getByRole("option", { name: "繼續編輯", exact: true }).click();
}

function saveResponse(page: Page, method: "PUT" | "POST", pattern: RegExp) {
  return page.waitForResponse(
    (response) => pattern.test(new URL(response.url()).pathname) && response.request().method() === method,
  );
}

const png = Buffer.from(
  "iVBORw0KGgoAAAANSUhEUgAAABAAAAAQCAIAAACQkWg2AAAACXBIWXMAAA7EAAAOxAGVKw4bAAAAGUlEQVQokWPkK5nAQApgIkn1qIZRDUNKAwB4twEycPdKNAAAAABJRU5ErkJggg==",
  "base64",
);
const image = (name: string) => ({ name, mimeType: "image/png", buffer: png });

const field = (page: Page, name: string) => page.getByRole("textbox", { name, exact: true });
const rows = (page: Page) => page.locator("tbody tr");

test("a product created with 繼續編輯 lands on its edit page", async ({ page }) => {
  await page.goto("/admin/products/create");
  await field(page, "貨號").fill("E2E-CAT-EDIT");
  await field(page, "商品名稱").fill("E2E 繼續編輯");
  await continueEditing(page);
  const response = saveResponse(page, "POST", /^\/admin\/products$/);
  await page.getByRole("button", { name: "儲存", exact: true }).click();
  expect((await response).status()).toBeLessThan(300);
  await expect(page).toHaveURL(/\/admin\/products\/\d+\/edit/);
  await expect(field(page, "貨號")).toHaveValue("E2E-CAT-EDIT");
});

test("create a product with reordered images, preorder fields and bundle components, then reload", async ({ page }) => {
  await page.goto("/admin/products/create");
  await field(page, "貨號").fill("E2E-CAT-NEW");
  await field(page, "商品名稱").fill("E2E 新品");
  await field(page, "價格（NT$）").fill("1200");
  await field(page, "庫存").fill("9");

  await page
    .getByRole("group", { name: "相簿", exact: true })
    .locator("input[type=file]")
    .setInputFiles([image("one.png"), image("two.png")]);
  await expect(page.getByText("上傳中…", { exact: true })).toHaveCount(0);
  await expect(page.locator("li[data-upload-key]")).toHaveCount(2);
  await page.getByRole("button", { name: "下移 one.png", exact: true }).click();
  await expect(page.locator("li[data-upload-key]").first()).toContainText("two.png");
  await page
    .locator("li[data-upload-key]")
    .first()
    .getByRole("textbox", { name: "連結", exact: true })
    .fill("https://example.test/two");

  // Preorder fields appear only for a preorder.
  await expect(field(page, "預購說明")).toHaveCount(0);
  await page.getByRole("switch", { name: "預購商品", exact: true }).click();
  await page.getByLabel("預計出貨時間", { exact: true }).fill("2026-12-15T10:00");
  await field(page, "預購說明").fill("12 月中旬出貨");

  // Components with quantities.
  await expect(page.getByRole("button", { name: /^組合內容 ·/ })).toHaveCount(0);
  await page.getByRole("switch", { name: "組合商品", exact: true }).click();
  await page.getByRole("button", { name: /^組合內容 ·/ }).click();
  const panel = page.getByRole("region", { name: "組合內容", exact: true });
  await panel.getByRole("checkbox", { name: /示範商品 002/ }).check();
  await panel.getByRole("checkbox", { name: /示範商品 001/ }).check();
  const quantities = panel.getByRole("textbox", { name: "數量", exact: true });
  await expect(quantities).toHaveCount(2);
  await quantities.nth(0).fill("3");
  await quantities.nth(1).fill("2");
  await panel.getByRole("button", { name: "套用", exact: true }).click();

  await continueEditing(page);
  const response = saveResponse(page, "POST", /^\/admin\/products$/);
  await page.getByRole("button", { name: "儲存", exact: true }).click();
  expect((await response).status()).toBe(200);
  await expect(page).toHaveURL(/\/admin\/products\/\d+\/edit/);
  await page.reload();

  await expect(field(page, "貨號")).toHaveValue("E2E-CAT-NEW");
  // The reordered first image carries the link typed on it.
  await expect(page.locator("li[data-upload-key]")).toHaveCount(2);
  await expect(
    page.locator("li[data-upload-key]").first().getByRole("textbox", { name: "連結", exact: true }),
  ).toHaveValue("https://example.test/two");
  await expect(
    page.locator("li[data-upload-key]").nth(1).getByRole("textbox", { name: "連結", exact: true }),
  ).toHaveValue("");
  await expect(page.getByRole("switch", { name: "預購商品", exact: true })).toBeChecked();
  await expect(field(page, "預購說明")).toHaveValue("12 月中旬出貨");
  await expect(page.getByLabel("預計出貨時間", { exact: true })).toHaveValue("2026-12-15T10:00");
  const summary = page.getByRole("list", { name: "組合內容", exact: true });
  await expect(summary.getByRole("listitem")).toHaveCount(2);
  await expect(summary.getByRole("listitem").first()).toContainText("示範商品 002");
  await expect(summary.getByRole("listitem").first()).toContainText("3");
  await expect(summary.getByRole("listitem").nth(1)).toContainText("示範商品 001");
});

test("ERP product: locked fields are readonly, total limit validates against sold and shows the new remaining", async ({
  page,
}) => {
  // DEMO-003: ERP row with sold_count 3 and total_limit 100.
  await page.goto("/admin/products?q=DEMO-003");
  await rows(page).first().getByRole("link", { name: "DEMO-003", exact: true }).click();
  await expect(page).toHaveURL(/\/admin\/products\/\d+\/edit/);
  // Locked fields are read-only text, not inputs.
  for (const name of ["貨號", "商品名稱", "價格（NT$）", "庫存"]) await expect(field(page, name)).toHaveCount(0);
  await expect(page.getByRole("region", { name: "基本資料" })).toContainText("DEMO-003");
  await expect(field(page, "條碼")).toBeEditable();

  await continueEditing(page);
  const save = () => page.getByRole("button", { name: "儲存", exact: true }).click();
  const put = () => saveResponse(page, "PUT", /^\/admin\/products\/\d+$/);

  // An editable field saves.
  await field(page, "條碼").fill("E2E-BARCODE-3");
  let response = put();
  await save();
  expect((await response).status()).toBe(200);
  await expect(page.getByText("已儲存變更", { exact: true })).toBeVisible();
  await page.reload();
  await expect(field(page, "條碼")).toHaveValue("E2E-BARCODE-3");

  // Total below sold shows the field error.
  const total = page.getByRole("spinbutton", { name: "總限購", exact: true }).or(field(page, "總限購"));
  await total.fill("2");
  response = put();
  await save();
  expect((await response).status()).toBe(422);
  await expect(total).toHaveAttribute("aria-invalid", "true");
  await expect(page.getByText(/總限購.*已售出|不可小於/).first()).toBeVisible();

  // A valid total gives remaining = total - sold after reload.
  await total.fill("50");
  response = put();
  await save();
  expect((await response).status()).toBe(200);
  await page.reload();
  await expect(total).toHaveValue("50");
  await expect(page.getByText("剩餘可售", { exact: true })).toBeVisible();
  await expect(page.locator("[data-field-layout]").filter({ hasText: "剩餘可售" })).toContainText("47");
  // Restore.
  await total.fill("100");
  response = put();
  await save();
  expect((await response).status()).toBe(200);
});
