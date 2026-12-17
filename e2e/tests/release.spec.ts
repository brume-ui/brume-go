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
