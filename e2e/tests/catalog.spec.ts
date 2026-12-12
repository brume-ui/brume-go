import { expect, test } from "@playwright/test";
import { login, settle, useScheme } from "./support";

// The 商品 list (cmd/brume-demo/products.go) as brume-laravel's e2e/tests/catalog.spec.ts
// screenshots it: light and dark, 1440 and 390 wide, on the seeded rows.
// Linux baselines come from the CI snapshot dispatch only; run locally with --grep-invert @visual.
for (const scheme of ["light", "dark"] as const) {
  for (const width of [1440, 390]) {
    test(`catalog products ${scheme} ${width}: geometry, screenshot`, { tag: "@visual" }, async ({ page }) => {
      const errors: string[] = [];
      page.on("pageerror", (error) => errors.push(error.message));
      page.on("console", (m) => {
        if (m.type() === "error" || m.type() === "warning") errors.push(m.text());
      });
      await useScheme(page, scheme);
      await page.setViewportSize({ width, height: 900 });
      await login(page);
      await page.goto("/admin/products");
      await expect(page.getByRole("heading", { name: "商品", exact: true }).first()).toBeVisible();
      await page.evaluate(() => document.fonts.ready);
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
      expect(errors).toEqual([]);
      await settle(page);
      await expect(page).toHaveScreenshot(`catalog-products-${scheme}-${width}.png`, { animations: "disabled" });
    });
  }
}
