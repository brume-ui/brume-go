import { expect, type Page, test } from "@playwright/test";
import { login, settle, useScheme } from "./support";

// The 商品 and 商品分類 pages (cmd/brume-demo/products.go, categories.go) as brume-laravel's
// e2e/tests/catalog.spec.ts checks them. Its page matrix screenshots each page light and dark,
// 1440 and 390 wide, the 商品分類 list with its tree indent (no axe audit here; only
// ordering.spec.ts runs axe). Linux baselines come from the CI snapshot dispatch only; run
// locally with --grep-invert @visual.
// The 商品分類 test below moves products out of 服飾 and 家居 and puts them back when it ends,
// so these checks see the seeded data in any order, retries included.
for (const scheme of ["light", "dark"] as const) {
  for (const width of [1440, 390]) {
    for (const [name, path, heading] of [
      ["products", "/admin/products", "商品"],
      ["product-create", "/admin/products/create", "新增商品"],
      ["product-edit", "/admin/products/30/edit", "編輯商品"],
      ["categories", "/admin/product-categories", "商品分類"],
      ["category-edit", "/admin/product-categories/1/edit", "編輯商品分類"],
    ] as const) {
      test(`catalog ${name} ${scheme} ${width}: geometry, screenshot`, { tag: "@visual" }, async ({ page }) => {
        const errors: string[] = [];
        page.on("pageerror", (error) => errors.push(error.message));
        page.on("console", (m) => {
          if (m.type() === "error" || m.type() === "warning") errors.push(m.text());
        });
        await useScheme(page, scheme);
        await page.setViewportSize({ width, height: 900 });
        await login(page);
        await page.goto(path);
        await expect(page.getByRole("heading", { name: heading, exact: true }).first()).toBeVisible();
        await page.evaluate(() => document.fonts.ready);
        expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
        expect(errors).toEqual([]);
        await settle(page);
        await expect(page).toHaveScreenshot(`catalog-${name}-${scheme}-${width}.png`, { animations: "disabled" });
      });
    }
  }
}

async function continueEditing(page: Page) {
  await page.getByRole("combobox", { name: "儲存後", exact: true }).click();
  await page.getByRole("option", { name: "繼續編輯", exact: true }).click();
}

function saveResponse(page: Page, method: "PUT" | "POST", pattern: RegExp) {
  return page.waitForResponse(
    (response) => pattern.test(new URL(response.url()).pathname) && response.request().method() === method,
  );
}

const field = (page: Page, name: string) => page.getByRole("textbox", { name, exact: true });
const rows = (page: Page) => page.locator("tbody tr");

function panelOf(page: Page) {
  return page.getByRole("region", { name: "商品", exact: true });
}

// The seed puts DEMO-001 in 家居 (2) and DEMO-021 in 服飾 (1) (i%3 picks 2 and 1). The category
// scenario moves both out; this puts them back, so a retried @visual test of this file (which
// may then run after it) still sees the seeded data. Selecting a product on a category's edit
// page moves it there, and it is a no-op for one already in place.
async function restoreSeededCategories(page: Page) {
  for (const [id, code, secondPage] of [
    ["2", /示範商品 001/, false],
    ["1", /示範商品 021/, true],
  ] as const) {
    await page.goto(`/admin/product-categories/${id}/edit`);
    await page.getByRole("button", { name: /^商品 ·/ }).click();
    if (secondPage) await panelOf(page).getByRole("button", { name: "下一頁", exact: true }).click();
    await panelOf(page).getByRole("checkbox", { name: code }).check();
    await panelOf(page).getByRole("button", { name: "套用", exact: true }).click();
    const saved = saveResponse(page, "PUT", /^\/admin\/product-categories\/\d+$/);
    await page.getByRole("button", { name: "儲存", exact: true }).click();
    expect((await saved).status()).toBe(200);
  }
}

test("category: pick across two pages, cancel, reapply, move out of old category and deselect", async ({ page }) => {
  await login(page);
  try {
    await categoryScenario(page);
  } finally {
    await restoreSeededCategories(page);
  }
});

async function categoryScenario(page: Page) {
  // Own category.
  await page.goto("/admin/product-categories/create");
  await field(page, "分類名稱").fill("E2E 分類");
  await continueEditing(page);
  const created = saveResponse(page, "POST", /^\/admin\/product-categories$/);
  await page.getByRole("button", { name: "儲存", exact: true }).click();
  expect((await created).status()).toBeLessThan(300);
  await expect(page).toHaveURL(/\/admin\/product-categories\/\d+\/edit/);

  const trigger = page.getByRole("button", { name: /^商品 ·/ });
  await trigger.click();
  const panel = panelOf(page);
  await panel.getByRole("checkbox", { name: /示範商品 001/ }).check();
  await panel.getByRole("button", { name: "下一頁", exact: true }).click();
  await panel.getByRole("checkbox", { name: /示範商品 021/ }).check();
  await panel.getByRole("button", { name: "取消", exact: true }).click();
  await expect(trigger).toContainText("0");

  await trigger.click();
  // The panel reopens on the page it was left on.
  await panelOf(page).getByRole("button", { name: "上一頁", exact: true }).click();
  await panelOf(page).getByRole("checkbox", { name: /示範商品 001/ }).check();
  await panelOf(page).getByRole("button", { name: "下一頁", exact: true }).click();
  await panelOf(page).getByRole("checkbox", { name: /示範商品 021/ }).check();
  await panelOf(page).getByRole("button", { name: "套用", exact: true }).click();
  await expect(trigger).toContainText("2");
  let response = saveResponse(page, "PUT", /^\/admin\/product-categories\/\d+$/);
  await page.getByRole("button", { name: "儲存", exact: true }).click();
  expect((await response).status()).toBe(200);
  await page.reload();
  await expect(trigger).toContainText("2");

  // Both products now sit in the new category, and DEMO-001 left 家居 (category 2).
  const categoryId = new URL(page.url()).pathname.split("/")[3];
  const inCategory = async (id: string) => {
    await page.goto(`/admin/products?filter[category_id]=${id}&per_page=50`);
    await expect(page.getByRole("searchbox")).toBeVisible();
    return rows(page);
  };
  await expect(await inCategory(categoryId)).toHaveCount(2);
  await expect((await inCategory("2")).filter({ hasText: "DEMO-001" })).toHaveCount(0);

  // Deselect DEMO-021: it becomes uncategorised and is not deleted.
  await page.goto(`/admin/product-categories/${categoryId}/edit`);
  await trigger.click();
  await panelOf(page).getByRole("button", { name: "移除「示範商品 021」", exact: true }).click();
  await panelOf(page).getByRole("button", { name: "套用", exact: true }).click();
  response = saveResponse(page, "PUT", /^\/admin\/product-categories\/\d+$/);
  await page.getByRole("button", { name: "儲存", exact: true }).click();
  expect((await response).status()).toBe(200);
  await expect(await inCategory(categoryId)).toHaveCount(1);
  await page.goto("/admin/products?q=DEMO-021");
  await expect(rows(page)).toHaveCount(1);
}
