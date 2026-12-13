import { defineConfig, devices } from "@playwright/test";

// The demo (cmd/brume-demo) always listens here; never 8100, 8131, 4180 or 5213.
const PORT = 8141;

export default defineConfig({
  testDir: "./tests",
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  workers: 2,
  reporter: process.env.CI ? [["github"], ["list"], ["html", { open: "never" }]] : "list",
  use: {
    baseURL: `http://127.0.0.1:${PORT}`,
    locale: "zh-TW",
    timezoneId: "Asia/Taipei",
    trace: "retain-on-failure",
  },
  projects: [
    {
      name: "chromium",
      use: { ...devices["Desktop Chrome"] },
    },
  ],
  webServer: {
    // Builds the demo and runs it with the public demo secret, a fresh temporary database and -e2e
    // (local map tiles, the fake geocoder and the _demo routes that reset demo data).
    command: `go build -o brume-demo . && exec ./brume-demo -demo -e2e -addr 127.0.0.1:${PORT}`,
    cwd: "../cmd/brume-demo",
    url: `http://127.0.0.1:${PORT}/admin/login`,
    // Never reuse: the suite counts on a fresh database and an empty login throttle.
    reuseExistingServer: false,
    timeout: 300_000,
    stdout: "ignore",
    stderr: "pipe",
  },
});
