import { expect, test } from "@playwright/test";
import { ADMIN, BLOCKED, FAILED, login, submitLogin } from "./support";

test("wrong password shows the failure text", async ({ page }) => {
  await page.goto("/admin/login");
  await submitLogin(page, { username: ADMIN.username, password: "not-the-password" });

  await expect(page.getByText(FAILED)).toBeVisible();
  await expect(page).toHaveURL(/\/admin\/login$/);
});

test("a disabled account shows the same failure text", async ({ page }) => {
  await page.goto("/admin/login");
  await submitLogin(page, BLOCKED);

  await expect(page.getByText(FAILED)).toBeVisible();
  await expect(page).toHaveURL(/\/admin\/login$/);
});

test("correct credentials land on the dashboard", async ({ page }) => {
  await login(page);
  await expect(page.getByRole("heading", { name: "儀表板", level: 1 })).toBeVisible();
  await expect(page.getByText("歡迎使用 Brume")).toBeVisible();
});

test("logout returns to the login page", async ({ page }) => {
  await login(page);
  await page.getByRole("button", { name: /使用者選單/ }).click();
  await page.getByRole("menuitem", { name: "登出" }).click();

  await expect(page).toHaveURL(/\/admin\/login$/);
  await page.goto("/admin");
  await expect(page).toHaveURL(/\/admin\/login$/);
});

test("a guest opening /admin/hello lands there after logging in", async ({ page }) => {
  await page.goto("/admin/hello");
  await expect(page).toHaveURL(/\/admin\/login$/);

  await submitLogin(page, ADMIN);
  await expect(page).toHaveURL(/\/admin\/hello$/);
  await expect(page.getByRole("heading", { name: "Hello", level: 1 })).toBeVisible();
  await expect(page.getByText("你好，Brume")).toBeVisible();
});
