import { test, expect } from "@playwright/test";
import { readFileSync, writeFileSync, rmSync, mkdirSync } from "node:fs";
import { resolve } from "node:path";

const seed = JSON.parse(readFileSync("seed.json"));
test("same products through real list, form, draft and update routes", async ({
	page,
	baseURL,
}, info) => {
	const lang = info.project.name,
		py = lang === "python";
	const deny = resolve("..", "deny-" + lang);
	const out = resolve(
		JSON.parse(readFileSync("root.json")),
		"output/playwright/parity24",
		lang,
	);
	mkdirSync(out, { recursive: true });
	let passed = false;
	const log = [],
		errors = [];
	const list = py ? "/parity" : "/admin/parity",
		edit = list + "/1/edit";
	const endpoint = (py ? "/_brume/resource" : "") + list + "/1";
	const snap = (label) =>
		page.screenshot({
			path: resolve(out, label + ".png"),
			animations: "disabled",
		});
	const button = (name) =>
		page.getByRole("button", { name, exact: typeof name === "string" }).first();
	const field = (name) => page.getByRole("textbox", { name }).first();
	const name = field("商品名稱"),
		sku = field("貨號");
	const next = () => button("下一步").click();
	const save = async (status) => {
		const [response] = await Promise.all([
			page.waitForResponse(
				(r) =>
					new URL(r.url()).pathname === endpoint &&
					r.request().method() === "PUT",
				{ timeout: 5000 },
			),
			button(/^儲存/).click(),
		]);
		expect(response.status()).toBe(status);
	};
	page.on("pageerror", (e) => errors.push(e.message));
	page.on("response", (r) => {
		const url = new URL(r.url());
		if (url.pathname.includes("/parity"))
			log.push([r.request().method(), url.pathname, r.status()]);
	});
	page.setDefaultTimeout(5000);
	try {
		await page.goto(py ? "/members" : "/admin/login");
		if (!py) await field("帳號").fill("admin");
		await page
			.locator("input[type=password]")
			.first()
			.fill(
				py
					? process.env.PARITY_PASSWORD
					: lang === "go"
						? "admin-password"
						: "admin1234",
			);
		await button("登入").click();
		if (py)
			await page
				.getByText("member1@example.com", { exact: true })
				.first()
				.waitFor();
		else await page.waitForURL(baseURL + "/admin");
		await page.goto(list);
		const header = page.getByRole("columnheader", { name: /數量/ });
		const rows = page.locator("main tbody tr:visible");
		for (const direction of [1, -1]) {
			await header.getByRole("button").click();
			await expect(header).toHaveAttribute(
				"aria-sort",
				direction === 1 ? "ascending" : "descending",
			);
			await expect(rows).toHaveCount(seed.length);
			for (const [i, row] of [...seed]
				.sort((a, b) => (a.qty - b.qty) * direction)
				.entries())
				await expect(rows.nth(i)).toContainText(row.name);
		}
		await snap("01-sort");
		await page.goto(edit);
		await expect(name).toHaveValue("Tea");
		await name.fill("");
		await next();
		await expect(name).toHaveAttribute("aria-invalid", "true");
		await name.fill("Tea 24");
		await next();
		await expect(sku).toHaveValue("A01");
		await sku.fill("X24");
		const draft = page.waitForResponse(
			(r) =>
				r.request().method() === "PUT" &&
				new URL(r.url()).pathname.endsWith("/draft") &&
				r.request().postData()?.includes("X24"),
			{ timeout: 5000 },
		);
		await button("存草稿").click();
		expect((await draft).status()).toBe(200);
		await expect(
			page.getByText("草稿已儲存", { exact: true }).last(),
		).toBeVisible();
		await page.reload();
		await button("繼續填寫").click();
		await expect(sku).toHaveValue("X24");
		await snap("02-resume");
		await button("上一步").click();
		await expect(name).toHaveValue("Tea 24");
		await next();
		await expect(sku).toHaveValue("X24");
		await sku.fill("");
		await button(/^儲存/).click();
		await expect(sku).toHaveAttribute("aria-invalid", "true");
		await snap("03-invalid");
		// Some adapters reject missing input before sending a PUT, others return 422.
		const invalidWrites = log.filter(
			([method, path]) => method === "PUT" && path === endpoint,
		);
		for (const entry of invalidWrites) expect(entry[2]).toBe(422);
		await sku.fill("X24");
		writeFileSync(deny, "deny");
		await save(403);
		const check = await page.context().newPage();
		try {
			await check.goto(baseURL + list);
			const previous = check
				.locator("main tbody tr:visible")
				.filter({ hasText: "Tea" });
			await expect(previous).toHaveCount(1);
			await expect(previous).not.toContainText("Tea 24");
		} finally {
			await check.close();
		}
		await snap("04-denied");
		rmSync(deny);
		await expect(sku).toHaveValue("X24");
		await save(200);
		await expect(page).toHaveURL(new RegExp(list + "(\\?.*)?$"));
		await expect(rows.filter({ hasText: "Tea 24" })).toHaveCount(1);
		await page.goto(edit);
		await expect(name).toHaveValue("Tea 24");
		await expect(button("繼續填寫")).toHaveCount(0);
		await next();
		await expect(sku).toHaveValue("X24");
		await snap("05-saved");
		expect(
			log
				.filter(([method, path]) => method === "PUT" && path === endpoint)
				.slice(invalidWrites.length)
				.map((r) => r[2]),
		).toEqual([403, 200]);
		expect(
			log.some(
				([method, path, status]) =>
					method === "POST" && path.endsWith("/step") && status === 204,
			),
		).toBeTruthy();
		expect(errors).toEqual([]);
		rmSync(resolve(out, "failure.png"), { force: true });
		passed = true;
	} catch (e) {
		console.log(
			lang,
			log,
			errors,
			(await page.locator("body").innerText()).slice(-430),
		);
		await snap("failure");
		throw e;
	} finally {
		rmSync(deny, { force: true });
		writeFileSync(
			resolve(out, "requests.json"),
			JSON.stringify({ passed, log, errors }, null, 2),
		);
	}
});
