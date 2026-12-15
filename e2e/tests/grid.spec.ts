import { expect, type Page, test } from "@playwright/test";
import { login } from "./support";

// 訂單 (cmd/brume-demo/orders.go): brume-laravel's e2e/tests/grid.spec.ts orders tests for the
// list. They change the seeded orders (ship, delete), so they run in order in one worker: the
// ones that change data come after the ones that read it. form.spec.ts adds orders beside them,
// all newer than the seeded ones and with amounts of 800 or more, and edits only the rows it
// created and the newest rows (a customer, a status); the tests here read older rows.
// The 商品 tests at the end cover the 下架 / 上架 row buttons.
test.describe.configure({ mode: "serial" });

const toastWith = (page: Page, text: string | RegExp) => page.locator("[data-brume-toaster]").getByText(text);

const rows = (page: Page) => page.locator("tbody tr");

/** The amounts in the 金額 column of the visible rows, as numbers. */
async function amounts(page: Page): Promise<number[]> {
  const header = await page.locator("thead th").allTextContents();
  const index = header.findIndex((text) => text.startsWith("金額"));
  const cells = await rows(page).locator(`td:nth-child(${index + 1})`).allTextContents();
  return cells.map((text) => Number(text.replace(/[^\d]/g, "")));
}

/** The order number a row shows: the 訂單編號 cell (its edit link), after the selection checkbox. */
async function numberOf(row: ReturnType<typeof rows>): Promise<string> {
  return ((await row.locator("td").nth(1).textContent()) ?? "").trim();
}

test.beforeEach(async ({ page }) => {
  await login(page);
});

test.describe("訂單", () => {
  test.beforeEach(async ({ page }) => {
    await page.goto("/admin/orders");
    await expect(rows(page)).toHaveCount(15);
  });

  test("the menu's 資料 group links 訂單 and 商品", async ({ page }) => {
    const nav = page.getByRole("navigation", { name: "主選單" });
    await expect(nav.getByRole("link", { name: "訂單" })).toBeVisible();
    await nav.getByRole("link", { name: "商品", exact: true }).click();
    await expect(page).toHaveURL(/\/admin\/products$/);
    await expect(page.getByRole("heading", { name: "商品", level: 1 })).toBeVisible();
    await expect(rows(page)).toHaveCount(20);
  });

  test("the 金額 header sorts ascending through a partial reload", async ({ page }) => {
    const shell = page.locator("[data-shell-mount]");
    const mountId = await shell.getAttribute("data-shell-mount");
    const header = page.getByRole("columnheader", { name: /^金額/ });
    await expect(header).toHaveAttribute("aria-sort", "none");

    const visit = page.waitForRequest((request) => request.url().includes("sort=amount"));
    await header.getByRole("button").click();
    expect((await visit).headers()["x-inertia-partial-data"]).toBe("envelope");

    await expect(page).toHaveURL(/[?&]sort=amount(&|$)/);
    await expect(header).toHaveAttribute("aria-sort", "ascending");
    const shown = await amounts(page);
    expect(shown).toEqual([...shown].sort((a, b) => a - b));
    // The smallest of all 60 seeded orders, not only of this page.
    await expect(rows(page).first()).toContainText("BR-20260903-042");
    expect(shown[0]).toBe(120);
    await expect(shell).toHaveAttribute("data-shell-mount", mountId as string);
  });

  test("quick search by order number leaves one row; clearing it brings back 15", async ({ page }) => {
    const search = page.getByRole("searchbox", { name: "搜尋" });
    await search.fill("BR-20261027-060");
    await search.press("Enter");
    await expect(page).toHaveURL(/[?&]q=BR-20261027-060/);
    await expect(rows(page)).toHaveCount(1);
    await expect(rows(page).first()).toContainText("BR-20261027-060");

    await search.fill("");
    await search.press("Enter");
    await expect(page).not.toHaveURL(/[?&]q=/);
    await expect(rows(page)).toHaveCount(15);
  });

  test("the filter panel applies 已付款 as a chip; its ✕ removes it", async ({ page }) => {
    await page.getByRole("button", { name: "篩選", exact: true }).click();
    await page.getByRole("combobox", { name: "狀態" }).click();
    await page.getByRole("option", { name: "已付款" }).click();
    await page.getByRole("button", { name: "套用篩選" }).click();

    const chips = page.getByRole("group", { name: "已套用的篩選" });
    await expect(chips).toContainText("已付款");
    await expect(page).toHaveURL(/filter%5Bstatus%5D=paid|filter\[status\]=paid/);
    await expect(rows(page).first()).toContainText("已付款");

    await chips.getByRole("button", { name: "移除篩選：狀態" }).click();
    await expect(chips).toBeHidden();
    await expect(rows(page)).toHaveCount(15);
  });

  test("the remote 客戶 filter searches the customers on the server", async ({ page }) => {
    await page.getByRole("button", { name: "篩選", exact: true }).click();
    const options = page.waitForResponse((response) => response.url().includes("/admin/orders/_brume/options/customer"));
    const customer = page.getByRole("combobox", { name: "客戶" });
    await customer.click();
    await customer.pressSequentially("百里");
    expect((await options).status()).toBe(200);
    await page.getByRole("option", { name: "百里萍雅", exact: true }).click();
    await page.getByRole("button", { name: "套用篩選" }).click();

    const chips = page.getByRole("group", { name: "已套用的篩選" });
    await expect(chips).toContainText("百里萍雅");
    await expect(rows(page)).toHaveCount(1);
    await expect(rows(page).first()).toContainText("BR-20260903-042");
  });

  test("每頁 50 筆 shows 50 rows", async ({ page }) => {
    await page.getByRole("combobox", { name: "每頁筆數" }).click();
    await page.getByRole("option", { name: "每頁 50 筆" }).click();
    await expect(page).toHaveURL(/[?&]per_page=50/);
    await expect(rows(page)).toHaveCount(50);
  });

  test("hiding 客戶 sticks after a reload", async ({ page }) => {
    await expect(page.getByRole("columnheader", { name: "客戶" })).toBeVisible();
    await page.getByRole("button", { name: "顯示欄位" }).click();
    await page.getByRole("checkbox", { name: "客戶" }).uncheck();
    await expect(page.getByRole("columnheader", { name: "客戶" })).toHaveCount(0);

    await page.reload();
    await expect(rows(page)).toHaveCount(15);
    await expect(page.getByRole("columnheader", { name: "客戶" })).toHaveCount(0);
  });

  test("an empty result offers 清除所有篩選, which brings the rows back", async ({ page }) => {
    await page.goto("/admin/orders?q=no-such-order");
    await expect(page.getByText("沒有符合條件的資料")).toBeVisible();
    await page.getByRole("button", { name: "清除所有篩選" }).last().click();
    await expect(page).not.toHaveURL(/[?&]q=/);
    await expect(rows(page)).toHaveCount(15);
  });

  test("a 422 on inline status edit shows next to the cell", async ({ page }) => {
    await page.route("**/admin/orders/_brume/cells/**", (route) =>
      route.fulfill({
        status: 422,
        contentType: "application/json",
        body: JSON.stringify({
          message: "狀態的值無效。",
          errors: { status: ["狀態的值無效。"] },
        }),
      }),
    );
    const row = rows(page).first();
    await row.getByRole("button", { name: /^編輯狀態：/ }).click();
    await page.getByRole("dialog", { name: "狀態" }).getByRole("radio", { name: "已取消" }).click();
    await expect(row.getByRole("alert")).toHaveText("狀態的值無效。");
  });

  test("匯出 Excel downloads an .xlsx", async ({ page }) => {
    await page.getByRole("button", { name: "匯出 Excel" }).click();
    const download = page.waitForEvent("download");
    await page.getByRole("menuitem", { name: "符合條件的全部資料" }).click();
    expect((await download).suggestedFilename()).toMatch(/\.xlsx$/);
  });

  test("退款 on a paid row asks with its order number", async ({ page }) => {
    const row = rows(page)
      .filter({ has: page.getByRole("button", { name: "標記出貨" }) })
      .first();
    const number = await numberOf(row);
    expect(number).toMatch(/^BR-/);
    await row.getByRole("button", { name: "退款" }).click();
    // {row.number} in the confirm title is the row's 訂單編號 cell.
    const confirm = page.getByRole("alertdialog", { name: `確定要退款訂單 ${number}？`, exact: true });
    await expect(confirm).toContainText("訂單會改成已取消。");
    await confirm.getByRole("button", { name: "取消", exact: true }).click();
    await expect(confirm).toHaveCount(0);
    await expect(row).toContainText("已付款");
  });

  test("標記出貨 on a paid row toasts and the row becomes 已出貨", async ({ page }) => {
    const row = rows(page)
      .filter({ has: page.getByRole("button", { name: "標記出貨" }) })
      .first();
    const number = await numberOf(row);
    expect(number).toMatch(/^BR-/);
    await row.getByRole("button", { name: "標記出貨" }).click();
    await expect(toastWith(page, `${number} 已標記出貨`)).toBeVisible();
    const same = rows(page).filter({ hasText: number });
    await expect(same).toContainText("已出貨");
    await expect(same.getByRole("button", { name: "標記出貨" })).toHaveCount(0);

    // The action wrote the row: a fresh load still shows it shipped.
    await page.reload();
    await expect(rows(page).filter({ hasText: number })).toContainText("已出貨");
  });

  test("batch 標記出貨 on two rows clears the selection", async ({ page }) => {
    await page.getByRole("checkbox", { name: /^選取 BR-/ }).nth(0).check();
    await page.getByRole("checkbox", { name: /^選取 BR-/ }).nth(1).check();
    const bar = page.getByRole("region", { name: "批次操作" });
    await expect(bar).toContainText("已選取 2 筆");
    await bar.getByRole("button", { name: "標記出貨" }).click();
    const confirm = page.getByRole("alertdialog", { name: "將 2 筆訂單標記為已出貨？" });
    await confirm.getByRole("button", { name: "標記出貨" }).click();
    await expect(toastWith(page, /已標記出貨/)).toBeVisible();
    await expect(bar).toBeHidden();
    await expect(page.getByRole("checkbox", { name: /^選取 BR-/, checked: true })).toHaveCount(0);
  });

  test("right-click → 刪除 asks first, then deletes the row", async ({ page }) => {
    const row = rows(page).nth(2);
    const number = await numberOf(row);
    await row.click({ button: "right" });
    const menu = page.getByRole("menu");
    await expect(menu.getByRole("menuitem", { name: /^顯示訂單編號/ })).toBeVisible();
    await menu.getByRole("menuitem", { name: /^刪除/ }).click();

    const confirm = page.getByRole("alertdialog", { name: "刪除這筆資料？" });
    await expect(confirm).toContainText("刪除後無法復原。");
    await confirm.getByRole("button", { name: "刪除" }).click();
    await expect(toastWith(page, "已刪除 1 筆")).toBeVisible();
    await expect(rows(page).filter({ hasText: number })).toHaveCount(0);
  });
});

// 商品 (cmd/brume-demo/products.go): one 下架 or 上架 button per row, by 上架 state. The test that
// flips a row works on DEMO-021, off the first page catalog.spec.ts screenshots, and flips it back.
test.describe("商品", () => {
  const product = (page: Page, identifier: string) =>
    rows(page).filter({ has: page.getByRole("cell", { name: identifier, exact: true }) });

  test("a published product offers 下架 and an unpublished one 上架", async ({ page }) => {
    await page.goto("/admin/products");
    await expect(rows(page)).toHaveCount(20);
    const published = product(page, "DEMO-001");
    await expect(published.getByRole("button", { name: "下架", exact: true })).toBeVisible();
    await expect(published.getByRole("button", { name: "上架", exact: true })).toHaveCount(0);
    const unpublished = product(page, "DEMO-004");
    await expect(unpublished.getByRole("button", { name: "上架", exact: true })).toBeVisible();
    await expect(unpublished.getByRole("button", { name: "下架", exact: true })).toHaveCount(0);
  });

  test("下架 asks with the 貨號, flips the row to 上架, and 上架 flips it back", async ({ page }) => {
    await page.goto("/admin/products?q=DEMO-021");
    const row = product(page, "DEMO-021");
    await expect(rows(page)).toHaveCount(1);

    await row.getByRole("button", { name: "下架", exact: true }).click();
    const unpublish = page.getByRole("alertdialog", { name: "下架「DEMO-021」？", exact: true });
    await unpublish.getByRole("button", { name: "下架", exact: true }).click();
    await expect(toastWith(page, "1 件商品已下架")).toBeVisible();
    await expect(unpublish).toHaveCount(0);
    await expect(row.getByRole("button", { name: "上架", exact: true })).toBeVisible();
    await expect(row.getByRole("button", { name: "下架", exact: true })).toHaveCount(0);

    await row.getByRole("button", { name: "上架", exact: true }).click();
    const publish = page.getByRole("alertdialog", { name: "上架「DEMO-021」？", exact: true });
    await publish.getByRole("button", { name: "上架", exact: true }).click();
    await expect(toastWith(page, "1 件商品已上架")).toBeVisible();
    await expect(row.getByRole("button", { name: "下架", exact: true })).toBeVisible();
  });
});
