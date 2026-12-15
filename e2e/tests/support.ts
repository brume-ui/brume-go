import AxeBuilder from "@axe-core/playwright";
import { expect, type Page } from "@playwright/test";

export const ADMIN = { username: "admin", password: "admin-password" };
export const BLOCKED = { username: "blocked", password: "blocked-password" };

export const FAILED = "帳號或密碼不正確，請再試一次。";

export async function submitLogin(page: Page, account: { username: string; password: string }): Promise<void> {
  await page.getByRole("textbox", { name: "帳號" }).fill(account.username);
  await page.getByRole("textbox", { name: "密碼", exact: true }).fill(account.password);
  await page.getByRole("button", { name: "登入" }).click();
}

/** Signs in as admin from the login page and waits for the dashboard shell. */
export async function login(page: Page): Promise<void> {
  await page.goto("/admin/login");
  await submitLogin(page, ADMIN);
  await expect(page).toHaveURL(/\/admin$/);
  await expect(page.locator("[data-shell-mount]")).toBeVisible();
}

/** Pins the color scheme the way the navbar toggle stores it, before any page script runs. */
export async function useScheme(page: Page, scheme: "light" | "dark"): Promise<void> {
  await page.addInitScript((value) => {
    localStorage.setItem("brume.color-scheme", value);
  }, scheme);
}

/** Waits for Inertia's progress bar and every finite animation to finish. */
export async function settle(page: Page): Promise<void> {
  await expect(page.locator("#nprogress")).toHaveCount(0);
  await page.evaluate(() =>
    Promise.all(
      document
        .getAnimations()
        .filter((a) => a.effect?.getComputedTiming().endTime !== Number.POSITIVE_INFINITY)
        .map((a) => a.finished.catch(() => undefined)),
    ),
  );
}

/** axe on the settled page, as { url, id, help, nodes } per violation (brume-laravel's helper). */
export async function axeViolations(page: Page): Promise<unknown[]> {
  await settle(page);
  const { violations } = await new AxeBuilder({ page }).analyze();
  return violations.map((v) => ({
    url: new URL(page.url()).pathname,
    id: v.id,
    help: v.help,
    nodes: v.nodes.map((n) => `${n.target.join(" ")} — ${n.failureSummary}`),
  }));
}
