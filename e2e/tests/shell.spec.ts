import { expect, test } from "@playwright/test";
import { login, settle, useScheme } from "./support";

test.describe("signed in", () => {
  test.beforeEach(async ({ page }) => {
    await login(page);
  });

  test("the menu shows 儀表板 and the 示範頁 group", async ({ page }) => {
    const nav = page.getByRole("navigation", { name: "主選單" });
    await expect(nav.getByRole("link", { name: "儀表板" })).toBeVisible();
    const group = nav.getByRole("button", { name: "示範頁" });
    await expect(group).toBeVisible();

    await group.click();
    await expect(nav.getByRole("link", { name: "機密頁" })).toBeVisible();
    await nav.getByRole("link", { name: "Hello" }).click();
    await expect(page).toHaveURL(/\/admin\/hello$/);
    await expect(page.getByRole("heading", { name: "Hello", level: 1 })).toBeVisible();
    await expect(page.getByText("第二張卡片")).toBeVisible();
  });

  test("the dark mode toggle persists across a reload", async ({ page }) => {
    await page.getByRole("button", { name: "色彩模式" }).click();
    await page.getByRole("menuitemradio", { name: "深色" }).click();
    await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");

    await page.reload();
    await expect(page.locator("[data-shell-mount]")).toBeVisible();
    await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
  });

  test("an unknown page shows the 404 page inside the shell", async ({ page }) => {
    const response = await page.goto("/admin/nope");
    expect(response?.status()).toBe(404);
    await expect(page.locator("[data-shell-mount]")).toBeVisible();
    await expect(page.getByRole("heading", { name: "找不到這個頁面" })).toBeVisible();
    await expect(page.getByRole("link", { name: "回到首頁" })).toBeVisible();
  });
});

// Linux baselines come from the CI snapshot dispatch only; run locally with --grep-invert @visual.
for (const scheme of ["light", "dark"] as const) {
  for (const width of [1440, 390]) {
    test(`login page, ${scheme}, ${width}px`, { tag: "@visual" }, async ({ page }) => {
      await useScheme(page, scheme);
      await page.setViewportSize({ width, height: 900 });
      await page.goto("/admin/login");
      await expect(page.getByRole("button", { name: "登入" })).toBeVisible();
      await settle(page);
      await expect(page).toHaveScreenshot(`login-${scheme}-${width}.png`, { animations: "disabled" });
    });

    test(`dashboard, ${scheme}, ${width}px`, { tag: "@visual" }, async ({ page }) => {
      await useScheme(page, scheme);
      await page.setViewportSize({ width, height: 900 });
      await login(page);
      await expect(page.getByText("歡迎使用 Brume")).toBeVisible();
      await settle(page);
      await expect(page).toHaveScreenshot(`dashboard-${scheme}-${width}.png`, { animations: "disabled" });
    });
  }
}
