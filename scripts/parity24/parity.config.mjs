import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { randomUUID } from "node:crypto";
const root = JSON.parse(readFileSync("root.json"));
// Playwright workers reload this module and inherit the runner's environment.
const password = (process.env.PARITY_PASSWORD ||= randomUUID());
const servers = [
	[
		"go",
		18571,
		"./brume-demo -demo -e2e -addr 127.0.0.1:18571",
		"go/cmd/brume-demo",
	],
	["laravel", 18572, "./e2e/serve-precompiled.sh", "laravel"],
	[
		"python",
		18573,
		`"${root}/brume-python/.venv/bin/python" -m uvicorn examples.demo.app:app --host 127.0.0.1 --port 18573`,
		"python",
	],
];
export default {
	testMatch: "parity.spec.mjs",
	workers: 1,
	retries: 0,
	timeout: 60000,
	expect: { timeout: 4500 },
	reporter: "list",
	use: {
		locale: "zh-TW",
		timezoneId: "Asia/Taipei",
		viewport: { width: 1366, height: 900 },
	},
	webServer: servers.map(([id, port, command, cwd]) => ({
		command,
		cwd: resolve("..", cwd),
		port,
		reuseExistingServer: false,
		timeout: 30000,
		env: {
			PARITY_DENY: resolve("..", "deny-" + id),
			E2E_PRECOMPILED_PORT: "18572",
			...(id === "laravel"
				? {
						DB_CONNECTION: "sqlite",
						DB_URL: "",
						DB_DATABASE: resolve(
							"..",
							"laravel/vendor/orchestra/testbench-core/laravel/database/database.sqlite",
						),
					}
				: {}),
			...(id === "python" ? { DEMO_PASSWORD: password } : {}),
		},
		stderr: "pipe",
	})),
	projects: servers.map(([name, port]) => ({
		name,
		use: { baseURL: "http://127.0.0.1:" + port },
	})),
};
