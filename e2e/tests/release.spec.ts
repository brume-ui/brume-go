import { expect, test } from "@playwright/test";
import { login } from "./support";

test("product detail and remote category branches", async ({ page }) => {
  await login(page);
  await page.goto("/admin/products/show/1");
  await expect(page.getByText("示範商品 001", { exact: false }).first()).toBeVisible();
  await page.goto("/admin/field-showcase/create?dialog=1");
  await page.getByRole("button", { name: /選擇 相關分類/ }).click();
  await page.getByRole("button", { name: "下一頁" }).last().click();
  await expect(page.getByRole("treeitem", { name: /文具/ }).first()).toBeVisible();
  await page.getByRole("searchbox").last().fill("廚房");
  await expect(page.getByRole("treeitem", { name: /廚房用品/ }).first()).toBeVisible();
});

test("order row hover and keyboard commands", async ({ page }, testInfo) => {
  await login(page);
  await page.goto("/admin/orders");
  const cell = page.locator("main tbody tr:visible td:visible").first();
  await cell.waitFor();
  await page.mouse.move(0, 0);
  const color = () => cell.evaluate(el => getComputedStyle(el).backgroundColor);
  const initial = await color();
  await cell.hover();
  await expect.poll(color).not.toBe(initial);
  await page.mouse.move(0, 0);
  await expect.poll(color).toBe(initial);
  await page.keyboard.press("Control+k");
  const dialog = page.getByRole("dialog");
  // UI alpha.53: the command menu is a combobox over a listbox of options.
  await dialog.getByRole("combobox").fill("訂單");
  await dialog.getByRole("option", { name: "訂單", exact: true }).first().waitFor();
  await page.screenshot({ animations: "disabled", path: testInfo.outputPath("go-commands.png") });
  await page.keyboard.press("Escape");
  await dialog.waitFor({ state: "hidden" });
});
