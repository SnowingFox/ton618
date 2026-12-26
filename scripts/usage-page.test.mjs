import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";
import { ANSWERS, MEMORY, SANDBOX_USAGE, SUMMARY, USAGE, openUsage } from "./usage-page-data.mjs";

// Settings › Usage: two tabs with one range, and the pages behind them (TON-536).
let browser, built;
beforeAll(async () => {
  if (!hasChromium()) return;
  const [script, css] = await Promise.all([buildFixture("packages/views/workspace-panel/__tests__/thread-tabs.fixture.tsx"), buildAppCss()]);
  built = { script, css };
  browser = await chromium.launch();
}, 60_000);
afterAll(() => browser?.close());

const open = (address, options) => openUsage(browser, built, address, options);
const flat = async (l) => (await l.innerText()).replace(/\s+/g, " ");
const numbers = (t) => t.page.locator('[data-slot="usage-numbers"]');
const number = (t, name) => numbers(t).getByRole("button", { name: new RegExp(`^${name}`) });
const down = (route) => route.fulfill({ status: 503, json: { code: "internal_error", error: "The database is away" } });

describe.skipIf(!hasChromium())("Settings › Usage", () => {
  test("each tab is one row of numbers, one chart and one list, without a sentence", async () => {
    const t = await open("/settings/usage");
    await t.page.getByText("Claude Opus 5.6").waitFor();
    await number(t, "Credits left").getByText("$87.40").waitFor();
    expect(await flat(numbers(t))).toBe("Cost $412.60 Tokens 1.24B Turns 1,318 Credits left $87.40");
    expect((await t.page.locator('[data-slot="usage-models"]').innerText()).split("\n").filter(Boolean)).toEqual(["Claude Opus 5.6", "612M", "$231.10", "GPT-6.3 Astra", "318M", "$96.40", "DeepSeek V4.1 Flash", "240M", "$51.70", "GLM 5.2", "70M", "$33.40", "All turns"]);
    await t.page.getByRole("tab", { name: "Sandboxes" }).click();
    await t.page.locator('[data-slot="usage-sandbox-row"]').first().waitFor();
    expect(await flat(numbers(t))).toBe("Running 2 of 16 Time used 31h 30m Time left 68h 30m");
    expect(await flat(t.page.locator('[data-slot="usage-sandbox-row"]').first())).toBe("Fix the checkout test orders-api 42m");
    expect(await t.page.getByRole("img", { name: "Running" }).count()).toBe(2);
    expect(await t.page.locator('[data-slot="usage-chart"]').count()).toBe(1);
    expect(t.errors).toEqual([]);
    await t.close();
  }, 30_000);

  test("one range for both tabs and the pages behind them, and it stands in the address", async () => {
    const t = await open("/settings/usage");
    await t.page.getByRole("tab", { name: "7d" }).click();
    await t.page.getByRole("tab", { name: "Sandboxes" }).click();
    expect(t.where()).toBe("/settings/usage?range=7d#sandboxes");
    await t.page.getByRole("link", { name: "History" }).click();
    expect(t.where()).toBe("/settings/usage/history?range=7d");
    await t.page.goBack();
    await t.page.getByRole("tab", { name: "Models" }).click();
    await t.page.getByRole("link", { name: "All turns" }).click();
    await t.page.locator('[data-slot="usage-turns"]').waitFor();
    expect(t.where()).toBe("/settings/usage/turns?range=7d");
    expect(await t.page.getByRole("tab", { name: "7d" }).getAttribute("aria-selected")).toBe("true");
    expect(t.asked.filter((p) => p.startsWith("/api/usage?") && p.includes("limit=200")).every((p) => { const q = new URL(`https://x.invalid${p}`).searchParams; return Date.parse(q.get("to")) - Date.parse(q.get("from")) === 7 * 86_400_000; })).toBe(true);
    // The ranges without a button of their own.
    await t.page.getByRole("button", { name: "Choose a range" }).click();
    await t.page.getByRole("button", { name: "1 year" }).click();
    expect(t.where()).toBe("/settings/usage/turns?range=1y");
    await t.page.getByRole("button", { name: "Range: 1 year" }).waitFor();
    expect(await t.page.getByRole("tab", { name: /^(7|30|90)d$/, selected: true }).count()).toBe(0);
    await t.close();
    const own = await open("/settings/usage?from=2026-11-02&to=2026-12-01#sandboxes");
    await own.page.getByRole("button", { name: "Range: Nov 2 – Dec 1" }).waitFor();
    await own.close();
  }, 30_000);

  test("what a number is made of stands behind it", async () => {
    const t = await open("/settings/usage");
    const behind = async (name) => {
      await number(t, name).click();
      const text = await flat(t.page.getByRole("dialog", { name }));
      await t.page.keyboard.press("Escape");
      await t.page.getByRole("dialog", { name }).waitFor({ state: "detached" });
      return text;
    };
    await number(t, "Credits left").getByText("$87.40").waitFor();
    expect(await behind("Cost")).toContain("Billed by ton618 $33.40 Of that for Cloud $4.30 Your own plans, estimated $379.20 Per turn $0.31 Billed, by member Lee Park $23.38 Noa Weiss $10.02 All ");
    expect(await behind("Tokens")).toBe("Cache read 1.06B Input 71M Output 34M Cache write 66M Reasoning 9M From cache 89% Project work 992M Private work 248M");
    expect(await behind("Turns")).toBe("Sessions 118 Harnesses Claude Code 916 $282.80 Codex 351 $96.40 OpenCode 51 $33.40 Members Lee Park 923 $288.82 Noa Weiss 395 $123.78");
    expect(await behind("Credits left")).toBe("Plan $67.40 of $100, again Jan 11 Balance $20 Billing");
    await t.close();
  }, 30_000);

  test("an admin sees who spends the credits, and every member's turns; a member only the turns", async () => {
    const names = ["Lee Park", "Noa Weiss", "Sam Ortiz", "Ida Lund", "Max Roth", "Eva Klein", "Tom Hale", "Una Berg"];
    const [one] = SUMMARY.splits.member, micros = (i) => (8 - i) * 1e6;
    const member = names.map((label, i) => ({ ...one, key: `u${i}`, label, totals: { ...one.totals, billedMicros: micros(i) } }));
    const usage = (route, url) => route.fulfill({ json: { ...USAGE, turns: url.searchParams.get("member") ? USAGE.turns.slice(0, 3) : USAGE.turns, byMember: names.slice(0, 7).map((label, i) => ({ ...USAGE.byMember[0], key: `u${i}`, label })) } });
    const answers = { "/api/usage": usage, "/api/usage/summary": { ...SUMMARY, splits: { ...SUMMARY.splits, member } } };
    const t = await open("/settings/usage?range=7d", { answers });
    await number(t, "Credits left").getByText("$87.40").waitFor();
    await number(t, "Cost").click();
    const card = t.page.getByRole("dialog", { name: "Cost" });
    expect(await flat(card.getByRole("region", { name: "Billed, by member" }))).toBe("Billed, by member Lee Park $8.00 Noa Weiss $7.00 Sam Ortiz $6.00 Ida Lund $5.00 Max Roth $4.00 3 more $6.00");
    await card.getByRole("link", { name: "All" }).click();
    await t.page.locator('[data-slot="usage-turns"]').getByText("1–20 of 46").waitFor();
    expect(t.where()).toBe("/settings/usage/turns?range=7d");
    const filter = t.page.getByRole("button", { name: "Filter by member" });
    await filter.click();
    await t.page.getByRole("menuitemradio", { name: "Una Berg" }).waitFor();
    // The last one spent credits only in threads that this reader can't open.
    expect((await t.page.getByRole("menuitemradio").allInnerTexts()).map((x) => x.replace(/\s+/g, " ").trim())).toEqual(["All members", ...names.map((name, i) => `${name} $${8 - i}.00`)]);
    await t.page.getByRole("menuitemradio", { name: "Noa Weiss" }).click();
    await t.page.locator('[data-slot="usage-turns"] tbody tr').nth(3).waitFor({ state: "detached" });
    expect([await filter.innerText(), t.asked.filter((p) => p.startsWith("/api/usage?") && p.includes("member=u1")).length]).toEqual(["Noa Weiss", 1]);
    await t.close();
    const m = await open("/settings/usage", { answers: { ...answers, "/api/auth/me": { ...ANSWERS["/api/auth/me"], role: "member" } } });
    await number(m, "Credits left").getByText("$87.40").waitFor();
    await number(m, "Cost").click();
    await m.page.getByRole("dialog", { name: "Cost" }).getByText("Billed by ton618").waitFor();
    expect(await m.page.getByText("Billed, by member").count()).toBe(0);
    await m.page.goto("https://fixture.invalid/settings/usage/turns");
    await m.page.getByRole("button", { name: "Filter by member" }).click();
    expect(await m.page.getByRole("menuitemradio", { name: "$" }).count()).toBe(0);
    await m.close();
    // Alone, there is nothing to choose and nobody to name.
    const alone = await open("/settings/usage", { answers: { "/api/usage": { ...USAGE, byMember: USAGE.byMember.slice(0, 1) }, "/api/usage/summary": { ...SUMMARY, splits: { ...SUMMARY.splits, member: [one] } } } });
    await number(alone, "Credits left").getByText("$87.40").waitFor();
    await number(alone, "Cost").click();
    await alone.page.getByRole("dialog", { name: "Cost" }).getByText("Billed by ton618").waitFor();
    expect(await alone.page.getByText("Billed, by member").count()).toBe(0);
    await alone.page.goto("https://fixture.invalid/settings/usage/turns");
    await alone.page.locator('[data-slot="usage-turns"]').waitFor();
    expect(await alone.page.getByRole("button", { name: "Filter by member" }).count()).toBe(0);
    await alone.close();
  }, 40_000);

  test("a budget is set, kept and cleared behind the cost, and Escape closes only its field", async () => {
    const t = await open("/settings/usage");
    await number(t, "Cost").click();
    const budget = t.page.getByRole("region", { name: "Budget" });
    await budget.getByRole("button", { name: "Set budget" }).click();
    await budget.getByRole("textbox").press("Escape");
    await budget.getByRole("button", { name: "Set budget" }).click();
    await budget.getByRole("textbox").fill("400");
    await budget.getByRole("textbox").press("Enter");
    await budget.getByText("$412.60 of $400").waitFor();
    await t.page.reload();
    await number(t, "Cost").click();
    await budget.getByText("$412.60 of $400").waitFor();
    await budget.getByRole("button", { name: "Edit budget" }).click();
    await budget.getByRole("button", { name: "Clear" }).click();
    await budget.getByRole("button", { name: "Set budget" }).waitFor();
    await t.close();
  }, 30_000);

  test("the chart says the day under the pointer, a click opens what it is made of, and the arrows go through the days", async () => {
    const days = Array.from({ length: 365 }, (_, i) => ({ ...USAGE.daily[0], day: new Date(Date.now() - (364 - i) * 86_400_000).toISOString().slice(0, 10), costUsd: 1, totalTokens: 1000, turns: 1 }));
    const span = (q) => Date.parse(q.get("to")) - Date.parse(q.get("from"));
    const day = { ...USAGE, totals: { ...USAGE.totals, totalCostUsd: 24.38, totalTokens: 73.3e6, turnCount: 78 }, byModel: USAGE.byModel.slice(0, 2).map((m, i) => ({ ...m, costUsd: [20, 4.38][i] })), byMember: USAGE.byMember.map((m, i) => ({ ...m, costUsd: [14, 10.38][i] })) };
    const t = await open("/settings/usage", { answers: { "/api/usage": (route, url) => route.fulfill({ json: span(url.searchParams) <= 86_400_000 ? day : span(url.searchParams) > 300 * 86_400_000 ? { ...USAGE, daily: days } : USAGE }) } });
    const chart = t.page.getByRole("region", { name: "Cost per day" }), columns = chart.locator('[data-slot="usage-column"]');
    await columns.first().waitFor();
    expect(await columns.count()).toBe(30);
    await columns.last().hover();
    expect(await chart.locator("p").innerText()).toMatch(/^\w+ \d+ · \$24\.38 · 73\.3M tokens · 78 turns$/);
    await columns.last().click();
    const card = t.page.getByRole("dialog", { name: /^\w+ \d+$/ });
    await card.getByRole("heading", { name: "Members" }).waitFor();
    expect(await flat(card)).toMatch(/^\w+ \d+ Cost \$24\.38 Tokens 73\.3M Turns 78 Models Claude Opus 5\.6 \$20\.00 GPT-6\.3 Astra \$4\.38 Members Lee Park \$14\.00 Noa Weiss \$10\.38$/);
    await t.page.keyboard.press("Escape");
    await card.waitFor({ state: "detached" });
    // One stop for Tab, the arrows do the rest.
    expect(await chart.locator('[data-slot="usage-column"][tabindex="0"]').count()).toBe(1);
    await columns.last().press("ArrowLeft");
    await t.page.keyboard.press("Home");
    expect(await columns.first().evaluate((el) => el === document.activeElement)).toBe(true);
    await t.page.keyboard.press("Enter");
    await t.page.getByRole("dialog", { name: /^\w+ \d+$/ }).waitFor();
    await t.page.keyboard.press("Escape");
    await t.page.getByRole("button", { name: "Choose a range" }).click();
    await t.page.getByRole("button", { name: "1 year" }).click();
    await t.page.waitForFunction(() => document.querySelectorAll('[data-slot="usage-column"]').length === 73);
    await columns.last().hover();
    expect(await chart.locator("p").innerText()).toMatch(/ – .* · \$5\.00 · 5K tokens · 5 turns$/);
    await t.close();
  }, 30_000);

  test("yellow only when a tenth or less is left", async () => {
    const [credits, minutes] = SUMMARY.allowances;
    for (const [share, low] of [[0.11, false], [0.1, true]]) {
      const allowances = [{ ...credits, remaining: credits.total * share, fractionLeft: share, runsOutFirst: true }, { ...minutes, remaining: minutes.total * share, fractionLeft: share }];
      const t = await open("/settings/usage", { answers: { "/api/usage/summary": { ...SUMMARY, allowances } } });
      const yellow = () => numbers(t).locator(".text-warning-fg").count();
      await number(t, "Credits left").getByText("$").waitFor();
      expect([share, await yellow()]).toEqual([share, low ? 1 : 0]);
      await t.page.getByRole("tab", { name: "Sandboxes" }).click();
      await number(t, "Time left").getByText("h").waitFor();
      expect([share, await yellow()]).toEqual([share, low ? 1 : 0]);
      await t.close();
    }
  }, 30_000);

  test("behind the lists there is only a list with its filter", async () => {
    const t = await open("/settings/usage/turns");
    await t.page.locator('[data-slot="usage-turns"]').getByText("1–20 of 46").waitFor();
    expect(await t.page.locator('[data-slot="settings-layout"] section').count()).toBe(1);
    await t.page.getByRole("tab", { name: "Codex" }).click();
    await t.page.waitForTimeout(200);
    expect(t.asked.filter((p) => p.includes("harness=codex")).length).toBe(1);
    // The longest time of a year keeps its distance from the thread's name.
    const room = await t.page.locator('[data-slot="usage-turns"] tbody tr').first().evaluate((row) => {
      const text = document.createRange();
      row.cells[0].textContent = "Dec 28, 10:58 PM";
      text.selectNodeContents(row.cells[0]);
      return row.cells[1].querySelector("a").getBoundingClientRect().left - text.getBoundingClientRect().right;
    });
    expect(room).toBeGreaterThanOrEqual(24);
    expect(t.errors).toEqual([]);
    await t.close();
    const h = await open("/settings/usage/history");
    const page = h.page.locator('[data-slot="sandbox-history-page"]');
    await page.locator('[data-slot="sandbox-history-row"]').first().waitFor();
    expect(await page.evaluate((el) => [...el.children].map((c) => c.dataset.slot))).toEqual(["settings-page-header", "sandbox-history"]);
    expect(h.asked.filter((p) => p.startsWith("/api/usage"))).toEqual([]);
    const ran = await page.locator('[data-slot="sandbox-history-row"] > span:first-child > span:last-child').allInnerTexts();
    expect([ran.length > 5, ran.filter((x) => !/^(\d+h( \d+m)?|\d+m|\d+s|—)$/.test(x))]).toEqual([true, []]);
    expect(h.errors).toEqual([]);
    await h.close();
  }, 30_000);

  test("what the sandboxes used stands behind their numbers and days", async () => {
    const t = await open("/settings/usage#sandboxes");
    const behind = async (name) => {
      await number(t, name).click();
      const text = await flat(t.page.getByRole("dialog", { name }));
      await t.page.keyboard.press("Escape");
      await t.page.getByRole("dialog", { name }).waitFor({ state: "detached" });
      return text;
    };
    await t.page.locator('[data-slot="usage-sandbox-row"]').first().waitFor();
    expect(await behind("Running")).toBe("Memory 8 of 200 GB Paused 1 Default size Small Crew per sandbox Up to 3");
    expect(await behind("Time used")).toBe("Started 38 Most memory at once 24 GB Estimated cost $4.31 Whole workspace 56h Sizes 2 vCPU · 4 GB 27h 13m 8 vCPU · 16 GB 4h 16m Counted, 3,780 min Plan 3,167 min Free time 613 min");
    expect(await behind("Time left")).toStartWith("Plan 68h 30m of 100h, again Jan 11 Whole workspace, this period 31h 30m Landing page 17h Fix the checkout test 10h 30m Other threads 4h 1 minute =");
    await t.page.locator('[data-slot="usage-column"]').last().click();
    const card = t.page.getByRole("dialog", { name: /^\w+ \d+$/ });
    await card.getByRole("heading", { name: "Threads" }).waitFor();
    expect(await flat(card)).toContain("Started 38 Estimated cost $4.31 Threads Landing page 1h 12m Fix the checkout test 42m");
    const asked = new URL(`https://x.invalid${t.asked.filter((p) => p.startsWith("/api/usage/sandboxes")).at(-1)}`).searchParams;
    expect(Date.parse(asked.get("to")) - Date.parse(asked.get("from"))).toBeLessThanOrEqual(86_400_000);
    await t.close();
  }, 30_000);

  test("all numbers of the page count the same moments, and at most a year", async () => {
    for (const search of ["?range=1y", "?range=7d", "?from=2024-02-01&to=2026-05-01"]) {
      const t = await open(`/settings/usage${search}`);
      await t.page.getByText("Claude Opus 5.6").waitFor();
      await t.page.getByRole("tab", { name: "Sandboxes" }).click();
      await t.page.locator('[data-slot="usage-sandbox-row"]').first().waitFor();
      const bounds = ["/api/usage?", "/api/usage/summary?", "/api/usage/sandboxes?"].map((path) => { const q = new URL(`https://x.invalid${t.asked.find((p) => p.startsWith(path))}`).searchParams; return [q.get("from"), q.get("to")]; });
      expect([search, bounds[1], bounds[2]]).toEqual([search, bounds[0], bounds[0]]);
      expect(Date.parse(bounds[0][1]) - Date.parse(bounds[0][0])).toBeLessThanOrEqual(366 * 86_400_000);
      await t.close();
    }
    const old = await open("/settings/usage?range=7d&sandbox=history");
    await old.page.locator('[data-slot="sandbox-history-row"]').first().waitFor();
    expect(old.where()).toBe("/settings/usage/history?range=7d");
    await old.close();
  }, 30_000);

  test("a read that fails takes only its own part with it", async () => {
    const models = await open("/settings/usage", { answers: { "/api/usage": down } });
    await models.page.getByText("What the models used couldn't load.").waitFor({ timeout: 15_000 });
    await number(models, "Credits left").getByText("$87.40").waitFor();
    expect(await flat(number(models, "Cost"))).toBe("Cost —");
    models.data["/api/usage"] = USAGE;
    await models.page.getByRole("button", { name: "Try again" }).click();
    await number(models, "Cost").getByText("$412.60").waitFor();
    await models.close();
    const boxes = await open("/settings/usage#sandboxes", { answers: { "/api/usage/sandboxes": down, "/api/usage/summary": down } });
    await boxes.page.getByText("Your sandboxes couldn't load.").waitFor({ timeout: 15_000 });
    expect(await flat(numbers(boxes))).toBe("Running 2 of 16 Time used — Time left —");
    expect(await boxes.page.locator('[data-slot="usage-sandbox-row"]').count()).toBe(3);
    await boxes.close();
  }, 50_000);

  test("many models share a row until it is clicked, and nothing used is said in the chart's place", async () => {
    const byModel = Array.from({ length: 12 }, (_, i) => ({ ...USAGE.byModel[0], key: `m${i}`, label: `Model ${i}`, costUsd: 12 - i, tokens: 1000 }));
    const t = await open("/settings/usage", { answers: { "/api/usage": { ...USAGE, byModel } } });
    const list = t.page.locator('[data-slot="usage-models"]'), more = t.page.getByRole("button", { name: "6 more models 6K $21.00" });
    await more.click();
    await list.getByText("Model 11", { exact: true }).waitFor();
    expect((await list.innerText()).split("\n").filter(Boolean).slice(-4)).toEqual(["Model 11", "1K", "$1.00", "All turns"]);
    await t.close();
    const zero = Object.fromEntries(Object.keys(USAGE.totals).map((k) => [k, 0]));
    const none = await open("/settings/usage", { answers: { "/api/usage": { ...USAGE, totals: zero, byModel: [], byHarness: [], daily: [], turns: [] }, "/api/usage/sandboxes": { ...SANDBOX_USAGE, seconds: 0, started: 0, days: [], threads: [], sizes: [], memory: [] }, "/api/cloud/memory": { ...MEMORY, running: 0, usedMb: 0, sandboxes: [] } } });
    await none.page.getByText("No turns in this range").waitFor();
    await none.page.getByRole("tab", { name: "Sandboxes" }).click();
    await none.page.getByText("No sandbox ran in this range").waitFor();
    expect(none.errors).toEqual([]);
    await none.close();
  }, 30_000);

  test("nothing moves when the numbers arrive, and nothing is wider than the window", async () => {
    for (const width of [1440, 768, 390, 320]) {
      for (const address of ["/settings/usage", "/settings/usage#sandboxes"]) {
        const gate = Promise.withResolvers();
        const late = (json) => async (route) => { await gate.promise; await route.fulfill({ json }); };
        const t = await open(address, { width, answers: Object.fromEntries(["/api/usage", "/api/usage/summary", "/api/usage/sandboxes", "/api/cloud/memory"].map((p) => [p, late(ANSWERS[p])])) });
        const tops = () => t.page.evaluate(() => ["usage-numbers", "usage-chart", "settings-card", "usage-models", "usage-sandboxes"].flatMap((slot) => [...document.querySelectorAll(`[data-slot="${slot}"]`)].slice(0, 1).map((el) => Math.round(el.getBoundingClientRect().top))));
        await t.page.getByRole("link", { name: /All turns|History/ }).waitFor();
        await t.page.waitForTimeout(150);
        const before = await tops();
        gate.resolve();
        await t.page.getByText(address.includes("#") ? "68h 30m" : "$412.60").waitFor();
        await t.page.waitForTimeout(150);
        expect([width, address, await tops()]).toEqual([width, address, before]);
        for (const path of [address, address.includes("#") ? "/settings/usage/history" : "/settings/usage/turns"]) {
          if (path !== address) await t.page.goto(`https://fixture.invalid${path}`);
          await t.page.waitForTimeout(300);
          const wide = await t.page.evaluate(() => [...document.querySelectorAll('[data-slot="settings-layout"] *')].filter((el) => el.getBoundingClientRect().width > 0 && el.getBoundingClientRect().right > innerWidth + 0.5 && !el.closest(".overflow-x-auto")).slice(0, 3).map((el) => el.className));
          expect([width, path, wide]).toEqual([width, path, []]);
        }
        await t.close();
      }
    }
  }, 60_000);
});
