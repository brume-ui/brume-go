import { expect, type Locator, type Page, test } from "@playwright/test";
import { login, settle, useScheme } from "./support";

// The 訂單 form (cmd/brume-demo/orders.go): brume-laravel's e2e form.spec.ts order tests, the
// list-tools blur test, the operation-log status edit (without the log) and the workbench edit
// link. Tests in this file run in order in one worker. The orders they create get today's
// BR-<Ymd>-… numbers and amounts of 800 or more (Laravel's use 100 and 80), so grid.spec.ts,
// running beside it, still finds the seeded 120 as the smallest amount and the ?q=BR-202609
// screenshots keep the seeded September rows only.

async function after(page: Page, value: string) {
  await page.getByRole("combobox", { name: "儲存後", exact: true }).click();
  await page.getByRole("option", { name: value, exact: true }).click();
}

async function save(page: Page) {
  await page.getByRole("button", { name: "儲存", exact: true }).click();
}

/** The input is focused and its field, the input and its error all sit inside the dialog body. */
async function assertErrorInsideDialog(input: Locator) {
  await expect(input).toBeFocused();
  const metrics = await input.evaluate((element) => {
    const body = element.closest("[data-dialog-body]");
    const field = element.closest("[data-field-layout]");
    const error = (element.getAttribute("aria-describedby") ?? "")
      .split(" ")
      .map((id) => document.getElementById(id))
      .find((node) => node?.getAttribute("role") === "alert" || node?.id.endsWith("-error"));
    if (!body || !field || !error) throw new Error("Missing dialog error geometry");
    const rect = (node: Element) => {
      const r = node.getBoundingClientRect();
      return { top: r.top, bottom: r.bottom };
    };
    return { body: rect(body), field: rect(field), input: rect(element), error: rect(error) };
  });
  for (const region of [metrics.field, metrics.input, metrics.error]) {
    expect(region.top).toBeGreaterThanOrEqual(metrics.body.top);
    expect(region.bottom).toBeLessThanOrEqual(metrics.body.bottom);
  }
}

/** No horizontal overflow; the dialog's 取消 and 儲存 keep their text inside, on one line. */
async function modalGeometry(page: Page) {
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth),
  ).toBeLessThanOrEqual(0);
  const dialog = page.getByRole("dialog");
  for (const control of [
    dialog.getByRole("button", { name: "取消", exact: true }),
    page.getByRole("button", { name: "儲存", exact: true }),
  ]) {
    await expect(control).toBeVisible();
    const bounds = await control.evaluate((el) => {
      const text = el.querySelector("span") ?? el;
      const a = el.getBoundingClientRect();
      const b = text.getBoundingClientRect();
      return { left: b.left - a.left, right: a.right - b.right, textHeight: b.height };
    });
    expect(bounds.left).toBeGreaterThanOrEqual(0);
    expect(bounds.right).toBeGreaterThanOrEqual(0);
    expect(bounds.textHeight).toBeLessThanOrEqual(24);
  }
}

const runtimeErrors = new WeakMap<Page, string[]>();
test.beforeEach(async ({ page }) => {
  const errors: string[] = [];
  runtimeErrors.set(page, errors);
  page.on("pageerror", (error) => errors.push(error.message));
  page.on("console", (message) => {
    if (message.type() === "error" || message.type() === "warning") errors.push(message.text());
  });
  await login(page);
});
test.afterEach(async ({ page }) => {
  expect(runtimeErrors.get(page)).toEqual([]);
});

test("the top order's number links its edit form, which opens as a dialog over the list", async ({ page }) => {
  await page.goto("/admin/orders");
  const rows = page.locator("tbody tr");
  await expect(rows).toHaveCount(15);
  await expect(rows.first()).toContainText("BR-20261027-060");
  const edit = rows.first().getByRole("link", { name: "BR-20261027-060", exact: true });
  await expect(edit).toHaveAttribute("href", "/admin/orders/60/edit");
  const mount = await page.locator("[data-shell-mount]").getAttribute("data-shell-mount");
  await edit.click();
  const dialog = page.getByRole("dialog", { name: "編輯訂單", exact: true });
  await expect(dialog).toBeVisible();
  await expect(page).toHaveURL(/\/admin\/orders$/);
  await expect(page.locator("[data-shell-mount]")).toHaveAttribute("data-shell-mount", mount as string);
  await dialog.getByRole("button", { name: "取消", exact: true }).click();
  await expect(dialog).toHaveCount(0);
});

test("the 新增訂單 modal opens without errors; leaving its empty required 客戶 then shows the error", async ({
  page,
}) => {
  await page.goto("/admin/orders");
  await page.getByRole("button", { name: "新增訂單", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "新增訂單", exact: true });
  const customer = dialog.getByRole("textbox", { name: "客戶", exact: true });
  await expect(customer).toBeVisible();
  await settle(page);
  await expect(dialog.locator('[aria-invalid="true"]')).toHaveCount(0);
  await expect(dialog.getByText("需要修正")).toHaveCount(0);
  await customer.focus();
  await page.keyboard.press("Tab");
  await expect(customer).toHaveAttribute("aria-invalid", "true");
  await dialog.getByRole("button", { name: "取消", exact: true }).click();
  await expect(dialog).toHaveCount(0);
});

test("order modal validates locally, continues creating and preserves the shell", async ({ page }) => {
  await page.goto("/admin/orders");
  const mount = await page.locator("[data-shell-mount]").getAttribute("data-shell-mount");
  let writes = 0;
  page.on("request", (request) => {
    if (request.method() === "POST" && new URL(request.url()).pathname === "/admin/orders") writes++;
  });
  await page.getByRole("button", { name: "新增訂單", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "新增訂單", exact: true });
  await expect(dialog).toBeVisible();
  await expect(page).toHaveURL(/\/admin\/orders$/);
  await expect(page.locator("[data-shell-mount]")).toHaveAttribute("data-shell-mount", mount as string);
  await expect(dialog.getByRole("textbox", { name: "金額", exact: true })).toBeVisible();
  await page.keyboard.press("Meta+Enter");
  await expect(dialog.getByRole("textbox", { name: "客戶", exact: true })).toHaveAttribute("aria-invalid", "true");
  await assertErrorInsideDialog(dialog.getByRole("textbox", { name: "客戶", exact: true }));
  expect(writes).toBe(0);
  await dialog.getByRole("textbox", { name: "客戶", exact: true }).fill("驗收連續新增客戶");
  await dialog.getByRole("textbox", { name: "金額", exact: true }).fill("1000");
  await after(page, "繼續新增");
  await save(page);
  await expect(page.getByText("已新增訂單", { exact: true })).toBeVisible();
  await expect(dialog.getByRole("textbox", { name: "客戶", exact: true })).toHaveValue("");
  await dialog.getByRole("button", { name: "取消", exact: true }).click();
  await expect(page.locator("tbody tr").first()).toContainText("驗收連續新增客戶");
  await expect(page.locator("tbody tr").first()).toContainText(/BR-\d{8}-[0-9A-HJKMNP-TV-Z]{26}/);
  expect(writes).toBe(1);
});

test("order edit keyboard navigation, dirty confirmation, cancel action and quick create persist", async ({
  page,
}) => {
  await page.goto("/admin/orders");
  const numbers = await page.locator("tbody tr td").filter({ hasText: /^BR-/ }).allTextContents();
  const mount = await page.locator("[data-shell-mount]").getAttribute("data-shell-mount");
  await page
    .locator("tbody tr")
    .first()
    .getByRole("link", { name: (numbers[0] as string).trim(), exact: true })
    .click();
  const dialog = page.getByRole("dialog", { name: /編輯訂單/ });
  await expect(dialog).toBeVisible();
  await expect(page).toHaveURL(/\/admin\/orders$/);
  await expect(page.locator("[data-shell-mount]")).toHaveAttribute("data-shell-mount", mount as string);
  const nextResponse = page.waitForResponse(
    (response) => response.url().endsWith("/edit") && response.request().headers()["x-brume-form"] === "1",
  );
  await page.keyboard.press("Alt+ArrowDown");
  const nextForm = (await (await nextResponse).json()).page;
  expect(nextForm.record.label).toBe((numbers[1] as string).trim());
  await expect(dialog.getByRole("textbox", { name: "客戶", exact: true })).toHaveValue(nextForm.values.customer);
  const customer = dialog.getByRole("textbox", { name: "客戶", exact: true });
  await customer.fill("驗收已修改客戶");
  await page.keyboard.press("Escape");
  await expect(page.getByRole("alertdialog")).toBeVisible();
  await page.getByRole("alertdialog").getByRole("button", { name: "取消", exact: true }).click();
  await after(page, "回到列表");
  await save(page);
  await expect(dialog).toHaveCount(0);
  await expect(page.locator("tbody tr").nth(1)).toContainText("驗收已修改客戶");

  await page.getByRole("button", { name: "快速新增", exact: true }).click();
  const quick = page.getByRole("textbox", { name: "客戶", exact: true });
  await quick.fill("驗收快速客戶");
  // Quick-create fields carry no initial values: both required inputs must be supplied.
  const amount = page.getByRole("textbox", { name: "金額", exact: true });
  await quick.press("Enter");
  await expect(amount).toHaveAttribute("aria-invalid", "true");
  await expect(amount).toBeFocused();
  await amount.fill("800");
  const created = page.waitForResponse(
    (response) =>
      response.request().method() === "POST" &&
      new URL(response.url()).pathname === "/admin/orders/_brume/quick-create",
  );
  await quick.press("Enter");
  expect((await created).status()).toBe(200);
  await expect(page.locator("tbody tr").first()).toContainText("驗收快速客戶");
  const row = page.locator("tbody tr").filter({ has: page.getByRole("cell", { name: "驗收快速客戶", exact: true }) });
  await expect(row).toContainText("待付款");

  await row.getByRole("button", { name: /更多操作/ }).click();
  const menu = page.getByRole("menu");
  await expect(menu).toBeVisible();
  const action = page.getByRole("dialog", { name: "取消訂單", exact: true });
  await expect(action).toHaveCount(0);
  await menu.getByRole("menuitem", { name: "取消訂單", exact: true }).click();
  // 通知顧客 opens on its default (switched on) and is posted untouched.
  await expect(action.getByRole("switch", { name: "通知顧客", exact: true })).toBeChecked();
  await action.getByRole("button", { name: "取消訂單", exact: true }).click();
  await expect(action.getByRole("textbox", { name: "取消原因", exact: true })).toHaveAttribute("aria-invalid", "true");
  await action.getByRole("textbox", { name: "取消原因", exact: true }).fill("客戶要求取消");
  await action.getByRole("button", { name: "取消訂單", exact: true }).click();
  await expect(action).toHaveCount(0);
  await expect(row).toContainText("已取消");
  await row.getByRole("link", { name: /^BR-/ }).click();
  const edit = page.getByRole("dialog", { name: "編輯訂單", exact: true });
  await expect(edit.getByRole("textbox", { name: "備註", exact: true })).toHaveValue("取消原因：客戶要求取消\n已通知顧客");
});

test("editing an order's status in its 編輯訂單 dialog saves and closes it", async ({ page }) => {
  await page.goto("/admin/orders");
  const link = page.locator("tbody tr").first().getByRole("link", { name: /^BR-/ });
  const number = ((await link.textContent()) ?? "").trim();
  await link.click();
  const dialog = page.getByRole("dialog", { name: "編輯訂單", exact: true });
  await expect(dialog).toBeVisible();
  const status = dialog.getByRole("combobox", { name: "狀態", exact: true });
  const current = ((await status.textContent()) ?? "").trim();
  expect(["待付款", "已付款", "已出貨", "已完成", "已取消"]).toContain(current);
  const next = current === "已取消" ? "已完成" : "已取消";
  await status.click();
  await page.getByRole("option", { name: next, exact: true }).click();
  await dialog.getByRole("button", { name: /^儲存/ }).click();
  await expect(dialog).toHaveCount(0);
  await expect(page.locator("tbody tr").filter({ hasText: number })).toContainText(next);
});

// brume-laravel's form.spec.ts acceptance matrix (the 訂單 part; its axe audit is not ported,
// this suite has no axe) and polish.spec.ts's order slice. Linux baselines come from the CI
// snapshot dispatch only.
for (const viewport of [
  { name: "desktop", width: 1440, height: 900 },
  { name: "mobile", width: 390, height: 844 },
]) {
  test.describe(`${viewport.name} order form`, () => {
    test.use({ viewport: { width: viewport.width, height: viewport.height } });
    for (const scheme of ["light", "dark"] as const) {
      test(`order modal errors geometry and screenshot ${scheme}`, { tag: "@visual" }, async ({ page }) => {
        await useScheme(page, scheme);
        await page.goto("/admin/orders?q=BR-202609");
        await page.getByRole("button", { name: "新增訂單", exact: true }).click();
        // Submit only once the loaded form owns focus; earlier key presses race the dialog load.
        await expect(page.getByRole("dialog").getByRole("textbox", { name: "金額", exact: true })).toBeVisible();
        await page.keyboard.press("Meta+Enter");
        await assertErrorInsideDialog(page.getByRole("dialog").getByRole("textbox", { name: "客戶", exact: true }));
        await modalGeometry(page);
        await settle(page);
        await expect(page).toHaveScreenshot(`order-modal-errors-${scheme}-${viewport.name}.png`);
      });

      test(`order modal after an empty save ${scheme} ${viewport.width}`, { tag: "@visual" }, async ({ page }) => {
        await useScheme(page, scheme);
        await page.goto("/admin/orders?q=BR-202609");
        await page.getByRole("button", { name: "新增訂單", exact: true }).click();
        await page.getByRole("dialog").getByRole("button", { name: "儲存", exact: true }).click();
        // A create dialog has no record navigation.
        await expect(page.getByRole("button", { name: "上一筆", exact: true })).toHaveCount(0);
        await expect(page.getByRole("button", { name: "下一筆", exact: true })).toHaveCount(0);
        expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
        await settle(page);
        await expect(page).toHaveScreenshot(`order-modal-${scheme}-${viewport.width}.png`, {
          fullPage: false,
          animations: "disabled",
        });
      });
    }
  });
}
