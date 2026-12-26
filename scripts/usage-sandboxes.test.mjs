import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";

// Settings › Usage › Sandboxes and the History behind it, on the app's real routes, with invented data (TON-425, TON-536).
let browser, script, css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture("packages/views/workspace-panel/__tests__/thread-tabs.fixture.tsx"), buildAppCss()]);
  browser = await chromium.launch();
}, 60_000);
afterAll(() => browser?.close());

const at = (min) => new Date(Date.now() - min * 60_000).toISOString();
const day = (n) => at(n * 1440).slice(0, 10);
const TITLES = ["Readme", "Checkout", "Prices", "Search", "Payments", "Emails", "Uploads"];
const row = (i, patch = {}) => ({ id: `sbx_${i}`, threadId: `th-${i}`, threadCode: `TH-${i}`, threadTitle: TITLES[i], memoryMb: 4096, state: "running", working: i === 0, since: at(5), used: true, useCount: 3, failure: 0, savesFirst: true, ...patch });
const paused = row(6, { state: "paused", working: false, keepUntil: "2096-12-30T10:00:00Z" });
const MEMORY = { usedMb: 24576, allowedMb: 204800, running: 6, allowedRunning: 16, sandboxes: [...Array.from({ length: 6 }, (_, i) => row(i)), paused] };
const USAGE = {
  from: at(2880), to: at(0), seconds: 3900, unitSeconds: 7800, freeUnitSeconds: 7800, planUnitSeconds: 0, paidUnitSeconds: 0, started: 5, peakMemoryMb: 12288, micros: 88_000,
  days: [{ date: day(1), seconds: 1200, sandboxes: 1 }, { date: day(0), seconds: 2700, sandboxes: 4 }],
  threads: [...Array.from({ length: 6 }, (_, i) => ({ threadId: `th-${i}`, threadCode: `TH-${i}`, threadTitle: TITLES[i], seconds: 600, unitSeconds: 1200, sandboxes: 1, micros: 10_000, lastSandboxId: `sbx_${i}` })), { seconds: 300, unitSeconds: 600, sandboxes: 2, micros: 0 }],
  sizes: [{ vcpu: 2, memoryMb: 4096, seconds: 3900, sandboxes: 5 }],
};
const sandbox = (id, patch = {}) => ({ id, kind: "thread", threadId: "th-1", thread: { id: "th-1", code: "TH-1", title: TITLES[1] }, provider: "agent37", requestId: `req_${id}`, size: "small", state: "killed", display: "ended", requestedAt: at(90), startedAt: at(90), endedAt: at(30), endReason: "request", runSeconds: 600, costMicros: 0, runs: 1, ...patch });
const SUMMARY = {
  from: at(2880), to: at(0), bucket: "day", source: "all", timeZone: "UTC", planId: "free", planName: "Free", period: { start: at(2880), end: at(-2880), daysLeft: 2 },
  allowances: [], totals: { billedMicros: 0, modelBilledMicros: 0, machineBilledMicros: 0, estApiMicros: 0, tokens: 0, cacheReadShare: 0, unpricedTokens: 0, unpricedModels: [] }, buckets: [], splits: { model: [], member: [], private: [] },
  cloud: { seconds: 36_000, sandboxes: 12, micros: 0, secondsSeries: [], microsSeries: [], includedSeconds: 0, includedRemaining: 0 },
};
const CONFIG = { enabled: true, provider: { id: "agent37", label: "Agent37", available: true, pause: true, metrics: false, logs: false }, sizes: [{ id: "small", label: "Small", vcpu: 2, memoryMb: 4096, diskMb: 20480 }], defaultSize: "small", limits: {}, running: 1, services: [] };

async function open(path, { role = "member", answers = {}, width = 1440, workspaces, timezoneId, before } = {}) {
  const context = await browser.newContext({ viewport: { width, height: 900 }, reducedMotion: "reduce", timezoneId });
  const posts = [], asked = [], answered = [], errors = [];
  const api = { "/api/cloud": CONFIG, "/api/cloud/memory": MEMORY, "/api/usage/sandboxes": USAGE, "/api/usage/summary": SUMMARY, "/api/cloud/sandboxes": { sandboxes: [sandbox("sbx_1"), sandbox("sbx_9")] }, "/api/cloud/sandboxes/sbx_1": { sandbox: sandbox("sbx_1"), events: [], canManage: false, provider: CONFIG.provider }, ...answers };
  await context.routeWebSocket(/.*/, () => undefined);
  await context.route("**/*", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const p = url.pathname;
    if (p === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (p === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (!p.startsWith("/api/")) return route.fulfill({ contentType: "text/html", body: `<!doctype html><link rel="stylesheet" href="/app.css"><body class="bg-panel"><div id="root"></div><script type="module" src="/fixture.js"></script></body>` });
    if (request.method() !== "GET") {
      posts.push([p, request.postDataJSON(), request.headers()["x-workspace-id"]]);
      return route.fulfill({ json: p === "/api/workspaces/switch" ? workspaces.find((w) => w.id === request.postDataJSON().workspaceId) : {} });
    }
    asked.push(p + url.search);
    if (p === "/api/auth/me") return route.fulfill({ json: { userId: "u-me", kind: "user", role, name: "Me", workspaces, workspaceId: workspaces?.[0].id } });
    if (p === "/api/workspaces" && workspaces) return route.fulfill({ json: workspaces });
    if (p in answers && answers[p] !== api[p]) return route.fulfill({ status: 503, json: { code: "internal_error", error: "The database is away" } }); // changed since
    if (api[p]) return route.fulfill({ json: api[p] });
    if (p in api) return route.fulfill({ status: 404, json: { code: "not_found", error: "not found" } }); // a server without this route
    return p.endsWith("s") ? route.fulfill({ json: [] }) : route.fulfill({ status: 404, json: { code: "not_found", error: "not found" } });
  });
  const page = await context.newPage();
  page.setDefaultTimeout(6000);
  page.on("pageerror", (e) => errors.push(e.message));
  page.on("response", (r) => { const u = new URL(r.url()); answered.push(u.pathname + u.search); });
  await before?.(page);
  await page.goto(`https://fixture.invalid${path}`);
  return { page, posts, asked, answered, errors, section: page.locator("#sandboxes"), history: page.locator('[data-slot="sandbox-history-page"]'), rows: page.locator('[data-slot="usage-sandbox-row"]'), behind: (name) => details(page, name), where: () => { const u = new URL(page.url()); return u.pathname + u.search + u.hash; }, close: () => context.close() };
}

const flat = async (l) => (await l.innerText()).replace(/\s+/g, " ");
/** Opens what stands behind a number, reads it and closes it again. */
async function details(page, name) {
  const number = page.locator('[data-slot="usage-numbers"]').getByRole("button", { name: new RegExp(`^${name}`) });
  await number.click();
  const text = await flat(page.getByRole("dialog", { name }));
  await page.keyboard.press("Escape");
  await page.getByRole("dialog", { name }).waitFor({ state: "detached" });
  return { number: await flat(number), text };
}

describe.skipIf(!hasChromium())("Settings › Usage › Sandboxes", () => {
  test("a member sees their own sandboxes and what they used, without the operator's or an admin's part", async () => {
    const t = await open("/settings/usage#sandboxes");
    await t.rows.first().waitFor();
    expect(await t.rows.count()).toBe(6); // all that run; the paused one stands in the history
    expect(await t.rows.getByRole("img", { name: "Running" }).count()).toBe(6);
    expect(await t.behind("Running")).toEqual({ number: "Running 6 of 16", text: "Memory 24 of 200 GB Paused 1" });
    expect(await t.behind("Time used")).toEqual({ number: "Time used 1h 5m", text: "Started 5 Counted 130 min Most memory at once 12 GB Estimated cost $0.09 Whole workspace 10h" });
    expect((await t.behind("Time left")).text).toContain("1 minute = 1 vCPU or 4 GB for a minute, whichever is more. A small sandbox (2 vCPU, 4 GB) uses 2.");
    await t.section.getByRole("link", { name: "History" }).click();
    await t.history.getByText("of 200 GB in use").waitFor();
    expect(await t.history.locator('[data-slot="sandbox-memory-row"]').count()).toBe(6); // 5 running and the paused one
    await t.history.getByRole("region", { name: "Running" }).getByText("Show 1 more").click();
    expect(await t.history.locator('[data-slot="sandbox-memory-row"]').count()).toBe(7);
    await t.history.getByText("kept until Dec 30").waitFor();
    await t.history.getByText("Show 2 more").click();
    await t.history.getByText("Your other threads").waitFor();
    expect(await t.page.getByText("Default size").count()).toBe(0);
    expect(await t.page.locator('[data-slot="cloud-service-memory"]').count()).toBe(0);
    expect(t.errors).toEqual([]);
    await t.close();
  }, 30_000);

  test("how many run stands beside the memory, only where there is a limit, and fits on a phone", async () => {
    for (const [width, memory, want] of [[1440, { ...MEMORY, running: 16 }, "16 of 16 running"], [320, { ...MEMORY, usedMb: 190_000, running: 16 }, "16 of 16 running"], [1440, { ...MEMORY, allowedRunning: 0 }, null], [1440, { ...MEMORY, running: undefined, allowedRunning: undefined }, null]]) {
      const t = await open("/settings/usage/history", { width, answers: { "/api/cloud/memory": memory } });
      const card = t.history.locator('[data-slot="cloud-memory"]'), count = card.locator('[data-slot="cloud-running"]');
      await card.getByText("GB in use").waitFor();
      expect(await count.allInnerTexts()).toEqual(want ? [want] : []);
      if (want) {
        const [a, b, c] = [await card.getByText("GB in use").boundingBox(), await count.boundingBox(), await card.boundingBox()];
        expect([width, "no overlap", a.x + a.width <= b.x || a.y + a.height <= b.y]).toEqual([width, "no overlap", true]);
        expect([width, "inside", b.x + b.width <= c.x + c.width + 0.5, b.height < 24]).toEqual([width, "inside", true, true]);
      }
      expect(t.errors).toEqual([]);
      await t.close();
    }
  }, 30_000);

  test("the memory chart ends where the range ends, and its last step is as wide as the others", async () => {
    // 30 days in steps of 7.2 hours. Seen at 02:26 on Dec 24 the last step began on Dec 23, seen at 23:30 the range ends at midnight.
    const step = 7.2 * 3_600_000;
    for (const [to, first] of [[Date.parse("2026-12-23T19:00:00Z"), "Nov 24"], [Date.parse("2026-12-24T16:00:00Z"), "Nov 25"]]) {
      const memory = Array.from({ length: 100 }, (_, i) => ({ at: new Date(to - (100 - i) * step).toISOString(), usedMb: i === 99 ? 4096 : 0 }));
      const t = await open("/settings/usage/history", { timezoneId: "Asia/Shanghai", answers: { "/api/usage/sandboxes": { ...USAGE, from: memory[0].at, to: new Date(to).toISOString(), peakMemoryMb: 4096, memory } } });
      const chart = t.history.getByLabel("Memory over time, peak 4 GB");
      await chart.waitFor();
      expect(await chart.locator("path").last().getAttribute("d")).toMatch(/H396V0H400$/);
      const card = chart.locator("xpath=../..");
      expect((await card.innerText()).split("\n").filter(Boolean)).toEqual([first, "Dec 24"]);
      await t.close();
    }
  }, 30_000);

  test("free hours are those of the default size, in the number and behind it", async () => {
    const free = { usedMinutes: 8, allowedMinutes: 1200, startsAgainAt: "2027-01-01T00:00:00Z" };
    const cloudPeriod = { from: at(2880), to: at(0), seconds: 240, unitSeconds: 480, freeUnitSeconds: 480, planUnitSeconds: 0, paidUnitSeconds: 0, threads: [], free };
    const minutes = (total) => ({ key: "machine_minutes", unit: "minutes", label: "Machine minutes", remaining: 0, total, fractionLeft: 0, resetsAt: at(-2880), runsOutFirst: false });
    // How far a text reaches out of the nearest box that cuts it off.
    const cut = (l) => l.evaluate((el) => {
      const range = document.createRange(); range.selectNodeContents(el);
      let edge = innerWidth;
      for (let p = el; p; p = p.parentElement) if (getComputedStyle(p).overflowX !== "visible") edge = Math.min(edge, p.getBoundingClientRect().right);
      return range.getBoundingClientRect().right - edge;
    });
    for (const [width, total] of [[1440, 0], [1024, 0], [710, 0], [390, 0], [320, 0], [1440, 600]]) {
      const t = await open("/settings/usage#sandboxes", { width, answers: { "/api/usage/summary": { ...SUMMARY, allowances: [minutes(total)], cloudPeriod } } });
      const left = t.page.locator('[data-slot="usage-numbers"]').getByText("9h 56m", { exact: true });
      await left.waitFor();
      expect([width, "number", await cut(left) <= 0.5]).toEqual([width, "number", true]);
      const { text } = await t.behind("Time left");
      expect(text).toContain("Free 9h 56m of 10h, again Jan 1");
      expect(text.includes("Plan 0h of 5h")).toBe(total > 0);
      expect(text).toContain("1 minute = 1 vCPU or 4 GB for a minute, whichever is more. A small sandbox (2 vCPU, 4 GB) uses 2.");
      // The counted minutes / 60, as before. Only next to the unit: a row can say "Idle since 12:20".
      expect(await t.page.locator("body").innerText()).not.toMatch(/\b(19\.9|20) ?(free )?(h|hours)\b/);
      await t.close();
    }
  }, 40_000);

  test("End asks first and sends what the person saw; a working one can't be paused", async () => {
    const now = sandbox("sbx_0", { threadId: "th-0", thread: { id: "th-0", code: "TH-0", title: TITLES[0] }, state: "running", display: "running", used: true, useCount: 4, savesFirst: true });
    const t = await open("/settings/usage#sandboxes", { answers: { "/api/cloud/sandboxes/sbx_0": { sandbox: now, events: [], canManage: true } } });
    await t.section.getByRole("button", { name: "Actions for Readme" }).click();
    expect(await t.page.getByRole("menuitem", { name: /Pause/ }).getAttribute("aria-disabled")).toBe("true");
    await t.page.getByRole("menuitem", { name: "End" }).click();
    expect(t.posts.filter(([p]) => p.includes("/kill"))).toEqual([]);
    await t.page.getByRole("menuitem", { name: "Confirm: end" }).click();
    await t.page.waitForFunction(() => !document.querySelector('[role="menu"]'));
    expect(t.posts.filter(([p]) => p.includes("/kill")).map(([p, body]) => [p, body])).toEqual([["/api/cloud/sandboxes/sbx_0/kill", { id: "sbx_0", use: 4, failure: 0, noSave: false }]]);
    await t.close();
  }, 30_000);

  // Nothing else names it: an ended sandbox is not in the memory list.
  for (const [what, patch, stays] of [
    ["is hidden", {}, false],
    ["is hidden and another one, too", { sharedHidden: 1 }, false],
    ["is another one now", { threadId: "th-9", thread: { id: "th-9", code: "TH-9", title: "Release" } }, true],
    ["is gone from it", { noThread: true }, true],
  ]) {
    test(`an ended sandbox that was shared: when its thread ${what}, the usage by thread ${stays ? "keeps" : "drops"} the name`, async () => {
      const answers = { "/api/cloud/memory": { ...MEMORY, sandboxes: [] }, "/api/cloud/sandboxes": { sandboxes: [] }, "/api/cloud/sandboxes/sbx_1": { sandbox: sandbox("sbx_1", { threadId: undefined, thread: undefined, wasShared: true, ...patch }), events: [], canManage: true, provider: CONFIG.provider } };
      const t = await open("/settings/usage/history", { answers });
      const name = t.history.locator('a[href="/threads/th-1"]'); // by its address: roles are hidden behind the open drawer
      await name.waitFor();
      const reads = () => t.asked.filter((p) => p.startsWith("/api/usage/sandboxes")).length;
      const before = reads();
      if (!stays) answers["/api/usage/sandboxes"] = null;
      await t.history.getByRole("button", { name: "Details of the last sandbox of Checkout" }).click();
      await t.page.getByRole("dialog").locator('[data-slot="cloud-sandbox-detail"]').waitFor();
      await t.page.waitForTimeout(400);
      expect([await name.count(), reads() - before]).toEqual(stays ? [1, 0] : [0, 1]);
      expect(t.errors).toEqual([]);
      await t.close();
    }, 30_000);
  }

  test("the first usage report was asked for before the history hid a thread: its name never shows", async () => {
    const wait = Promise.withResolvers();
    const hidden = sandbox("sbx_1", { threadId: undefined, thread: undefined });
    const answers = { "/api/cloud/memory": { ...MEMORY, sandboxes: [] }, "/api/cloud/sandboxes": { sandboxes: [hidden] } };
    const t = await open("/settings/usage/history", { answers, before: async (page) => {
      let reads = 0;
      await page.route("**/api/usage/sandboxes?*", async (route) => {
        const first = ++reads === 1;
        if (first) await wait.promise;
        await route.fulfill({ json: first ? USAGE : { ...USAGE, threads: [{ seconds: 3900, unitSeconds: 7800, sandboxes: 5, micros: 0 }] } });
      });
    } });
    const reads = () => t.answered.filter((p) => p.startsWith("/api/usage/sandboxes")).length;
    await t.page.locator('[data-slot="sandbox-history-row"]').getByText("A thread you can't open").waitFor();
    await t.page.evaluate(() => { window.named = 0; new MutationObserver(() => { if (document.querySelector('a[href="/threads/th-1"]')) window.named++; }).observe(document.body, { childList: true, subtree: true }); });
    wait.resolve();
    await t.history.getByText("Your other threads").waitFor();
    await t.page.waitForTimeout(300);
    expect([await t.page.evaluate(() => window.named), reads()]).toEqual([0, 2]);
    expect(t.errors).toEqual([]);
    await t.close();
  }, 30_000);

  test("the history is a page, a sandbox opens over it, and the way back is the tab", async () => {
    const t = await open("/settings/usage?range=7d#sandboxes");
    await t.section.getByRole("link", { name: "History" }).click();
    const first = t.page.locator('[data-slot="sandbox-history-row"]').first();
    await first.waitFor();
    expect(t.where()).toBe("/settings/usage/history?range=7d");
    expect(await first.innerText()).toContain("Ended · ");
    await first.click();
    const drawer = t.page.getByRole("dialog");
    await drawer.locator('[data-slot="cloud-sandbox-detail"]').waitFor();
    // The same word as in the list, once, with the reason beside it.
    expect(await drawer.locator('[data-slot="cloud-properties"]').innerText()).toMatch(/^Ended\s+by you\s/);
    expect(await drawer.getByText("Sleeping").count()).toBe(0);
    expect(t.where()).toBe("/settings/usage/history?range=7d&sandbox=sbx_1");
    await t.page.keyboard.press("Escape");
    await drawer.waitFor({ state: "detached" });
    expect(t.where()).toBe("/settings/usage/history?range=7d");
    await t.history.getByRole("button", { name: "Filter by state" }).click();
    await t.page.getByRole("menuitemradio", { name: "Ended" }).click();
    await t.page.waitForTimeout(300);
    expect(t.asked.at(-1)).toContain("state=killing%2Cended%2Cfailed");
    await t.page.getByRole("link", { name: "Usage" }).last().click();
    await t.section.waitFor();
    expect(t.where()).toBe("/settings/usage?range=7d#sandboxes");
    await t.close();
  }, 30_000);

  test("the details say which folder the disk number counts, where the provider counts only that one", async () => {
    for (const [provider, mb, width, text] of [["agent37", 2, 1440, "2.0 MB in /workspace"], ["agent37", 1023, 320, "1023 MB in /workspace"], ["e2b", 2, 320, "2.0 MB used"]]) {
      const live = sandbox("sbx_1", { provider, state: "running", display: "running", endedAt: undefined, endReason: undefined });
      const metric = { at: at(0), cpuCount: 2, cpuUsedPct: 1, memUsed: 9e7, memTotal: 4 * 1024 ** 3, diskUsed: mb * 1024 ** 2, diskTotal: 20 * 1024 ** 3 };
      const t = await open("/settings/usage?sandbox=sbx_1#sandboxes", { width, answers: { "/api/cloud/sandboxes/sbx_1": { sandbox: live, events: [], canManage: false, provider: { ...CONFIG.provider, metrics: true } }, "/api/cloud/sandboxes/sbx_1/metrics": [metric] } });
      const used = t.page.locator('[data-slot="cloud-resources"]').getByText(text, { exact: true });
      await used.waitFor();
      await t.page.waitForTimeout(400); // the drawer slides in
      expect(await used.evaluate((el) => el.getBoundingClientRect().right - el.closest(".overflow-hidden").getBoundingClientRect().right)).toBeLessThanOrEqual(0);
      await t.close();
    }
  }, 30_000);

  test("an admin's history asks for their own sandboxes, in every filter", async () => {
    const t = await open("/settings/usage?sandbox=history#sandboxes", { role: "admin" });
    await t.history.locator('[data-slot="sandbox-history-row"]').first().waitFor();
    expect(t.where()).toBe("/settings/usage/history"); // the old address
    await t.history.getByRole("button", { name: "Filter by state" }).click();
    await t.page.getByRole("menuitemradio", { name: "Paused" }).click();
    await t.page.waitForTimeout(300);
    const lists = t.asked.filter((p) => p.startsWith("/api/cloud/sandboxes?"));
    expect(lists.length).toBeGreaterThan(1);
    expect(lists.filter((p) => !p.includes("ownerId=u-me"))).toEqual([]);
    await t.close();
  }, 30_000);

  test("a sandbox in another workspace offers only the way there", async () => {
    const t = await open("/settings/usage/history", { workspaces: [{ id: "ws-a", name: "Acme" }, { id: "ws-b", name: "Home" }], answers: { "/api/cloud/memory": { ...MEMORY, sandboxes: [row(1, { workspaceId: "ws-a" }), row(2, { workspaceId: "ws-b" })] } } });
    const line = (text) => t.history.locator('[data-slot="sandbox-memory-row"]').filter({ hasText: text });
    await line("in Home").waitFor();
    expect(await line("in Home").innerText()).toContain("Prices");
    expect(await line("in Home").getByRole("link").count()).toBe(0);
    expect(await line("Checkout").getByRole("link").count()).toBe(1);
    await t.history.getByRole("button", { name: "Actions for Prices" }).click();
    await t.page.getByRole("menuitem", { name: "Switch to Home" }).waitFor();
    expect(await t.page.getByRole("menuitem").count()).toBe(1);
    await t.page.getByRole("menuitem", { name: "Switch to Home" }).click();
    await line("in Acme").waitFor();
    expect(t.where()).toBe("/settings/usage/history");
    await t.history.getByRole("button", { name: "Actions for Prices" }).click();
    await t.page.getByRole("menuitem", { name: "Pause" }).click();
    await t.page.waitForTimeout(300);
    expect(t.posts.map(([p, , ws]) => [p, ws])).toEqual([["/api/workspaces/switch", "ws-a"], ["/api/cloud/sandboxes/sbx_2/pause", "ws-b"]]);
    // The tab says it, too.
    await t.page.goto("https://fixture.invalid/settings/usage#sandboxes");
    const there = t.rows.filter({ hasText: "Checkout" });
    await there.waitFor();
    expect([await flat(there), await there.getByRole("link").count()]).toEqual(["Checkout Acme 10m", 0]);
    await t.close();
  }, 30_000);

  test("a shared sandbox is one row with its other threads below it, and End names whose work goes too", async () => {
    const thread = (i) => ({ id: `th-${i}`, code: `TH-${i}`, title: TITLES[i] });
    const long = { ...thread(1), title: "Check the wording of all empty states against the design rules" };
    const shared = row(1, { working: true, sharedWith: [thread(2), thread(3)], sharedHidden: 1, leftUnsaved: [thread(4)] });
    const alone = row(5, { threadId: undefined, threadCode: undefined, threadTitle: undefined, noThread: true, leftUnsaved: [thread(6)], leftUnsavedHidden: 1 });
    const record = sandbox("sbx_1", { state: "running", display: "running", endedAt: undefined, endReason: undefined, busy: true, used: true, savesFirst: true, sharedWith: shared.sharedWith, sharedHidden: 1, leftUnsaved: shared.leftUnsaved });
    const turn = (id, i, over = {}) => ({ id, sandboxId: "sbx_1", type: "turn_started", turnId: `t${id}`, at: at(60 - id), ...(i ? { thread: thread(i) } : {}), ...over });
    const events = [turn(1, 1, { thread: long }), turn(2, 2), turn(3)];
    for (const width of [1440, 390, 320]) {
      const t = await open("/settings/usage/history", { width, answers: { "/api/cloud/memory": { ...MEMORY, sandboxes: [shared, alone, row(0)] }, "/api/cloud/sandboxes/sbx_1": { sandbox: record, events, canManage: true, provider: CONFIG.provider } } });
      const rows = t.history.locator('[data-slot="sandbox-memory-row"]');
      const first = rows.filter({ hasText: "Checkout" });
      await first.getByText("shared by 4 threads, its time counts for the first").waitFor();
      expect(await rows.count()).toBe(3);
      expect(await first.getByRole("listitem").allTextContents()).toEqual(["Prices", "Search", "1 more you can't open", "Paymentsleft, its work isn't saved yet"]);
      expect(await first.getByRole("link").evaluateAll((l) => l.map((a) => a.getAttribute("href")))).toEqual(["/threads/th-1", "/threads/th-2", "/threads/th-3", "/threads/th-4"]);
      await rows.filter({ hasText: "No thread uses it any more" }).getByText("1 more left, work isn't saved yet").waitFor();
      expect(await rows.filter({ hasText: "Readme" }).getByRole("listitem").count()).toBe(0);
      expect([width, await t.page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), await first.getByRole("listitem").evaluateAll((l) => l.every((el) => [el, ...el.children].every((c) => c.getBoundingClientRect().right <= el.closest("ul").parentElement.getBoundingClientRect().right + 0.5)))]).toEqual([width, true, true]);
      if (width === 1440) {
        await first.getByRole("button", { name: "Actions for Checkout" }).click();
        await t.page.getByRole("menuitem", { name: "End" }).click();
        await t.page.getByText('It also holds work of "Prices", "Search", "Payments" and 1 more thread. Every turn that runs in it stops.').waitFor();
        await t.page.getByRole("menuitem", { name: "Details" }).click();
        const drawer = t.page.locator('[data-slot="cloud-sandbox-detail"]');
        await drawer.getByText("Also in this sandbox").waitFor();
        const turns = drawer.locator('[data-slot="cloud-turns"]');
        await turns.getByText("Prices").waitFor();
        expect(await turns.getByRole("link").evaluateAll((l) => l.map((a) => a.getAttribute("href")))).toEqual(["/threads/th-2", "/threads/th-1"]);
        expect(await turns.getByText("A thread you can't open").count()).toBe(1);
        // The time of a running turn doesn't run into the name beside it.
        const gaps = await turns.locator(".h-9").evaluateAll((l) => l.map((el) => { const boxes = [...el.children].map((c) => { return [c.getBoundingClientRect().left, Math.max(...[...c.querySelectorAll("*"), c].map((x) => x.getBoundingClientRect().right))]; }); return Math.min(...boxes.slice(1).map(([left], i) => left - boxes[i][1])); }));
        expect([gaps.length, gaps.every((g) => g >= 0)]).toEqual([3, true]);
      }
      expect(t.errors).toEqual([]);
      await t.close();
    }
  }, 40_000);

  test("the list is read again after Pause, also when no event comes", async () => {
    const t = await open("/settings/usage#sandboxes");
    const reads = () => t.asked.filter((p) => p === "/api/cloud/memory").length;
    await t.section.getByRole("button", { name: "Actions for Checkout" }).click();
    const before = reads();
    await t.page.getByRole("menuitem", { name: "Pause" }).click();
    await t.page.waitForTimeout(400);
    expect(reads()).toBe(before + 1);
    await t.close();
  }, 30_000);

  test("old addresses of the Cloud page lead here, and Devices has one row that does", async () => {
    const t = await open("/devices/cloud/sbx_1");
    await t.page.getByRole("dialog").locator('[data-slot="cloud-sandbox-detail"]').waitFor();
    expect(t.where()).toBe("/settings/usage?sandbox=sbx_1#sandboxes");
    await t.page.goto("https://fixture.invalid/devices/cloud");
    await t.section.getByText("6 of 16").waitFor();
    expect(t.where()).toBe("/settings/usage#sandboxes");
    await t.page.goto("https://fixture.invalid/devices");
    const cloudRow = t.page.locator('[data-slot="devices-cloud-row"]');
    expect((await cloudRow.innerText()).split("\n")).toEqual(["Sandbox", "Available"]);
    await cloudRow.click();
    await t.section.waitFor();
    await t.close();
  }, 30_000);

  test("the credits line names Cloud only when the server says it is there", async () => {
    const plan = { id: "free", name: "Free", monthlyPriceMicros: 0, includedMachineMinutes: 0, includedModelMicros: 0, memoryCapGb: 0, maxSize: "", apiRpm: 30, sortOrder: 0 };
    const account = { workspaceId: "ws-a", planId: "free", plan, balanceMicros: 0, billingEnforced: true, outOfCredits: true, outOfCreditsPolicy: "block", officialRoutes: true, checkout: "stripe" };
    const models = [{ id: "official:a/b", key: "official/a/b", routeKind: "official", routeId: "official", name: "B", maker: "a", provider: "a", harnesses: ["claude-code"], badge: "Official", routeLabel: "Official", providerModelId: "a/b", efforts: [] }];
    const only = "Official models need credits", both = "Official models and Cloud pause until you add credits or your plan renews.";
    for (const [name, cloud, official, words] of [["on", CONFIG, true, both], ["off", { ...CONFIG, enabled: false }, true, only], ["no answer", undefined, true, only], ["no answer, no Official models", undefined, false, ""]]) {
      const t = await open("/settings/usage", { answers: { "/api/cloud": cloud, "/api/models": models, "/api/billing/account": { ...account, officialRoutes: official } } });
      await t.page.getByRole("link", { name: "All turns" }).waitFor();
      const line = t.page.locator('[data-slot="usage-credits-notice"]');
      if (words) await line.getByText(words).waitFor();
      else await t.page.waitForLoadState("networkidle");
      expect([name, await line.count(), (await line.allTextContents()).join().includes("Cloud")]).toEqual([name, words ? 1 : 0, words === both]);
      expect(t.asked).toContain("/api/billing/account");
      await t.close();
    }
  }, 30_000);

  test("the operator's account and an admin's settings stand behind Running; without Cloud there is no tab, without the new route only no usage", async () => {
    const service = { name: "Agent37", usedMb: 16384, allowedMb: 32768, balanceMicros: 4_990_000 };
    const admin = await open("/settings/usage#sandboxes", { role: "owner", answers: { "/api/cloud": { ...CONFIG, canSetDefaultSize: true }, "/api/cloud/memory": { ...MEMORY, service }, "/api/usage/sandboxes": undefined } });
    await admin.rows.first().waitFor();
    const { text } = await admin.behind("Running");
    for (const part of ["Agent37 16 of 32 GB", "Agent37 balance $4.99", "Default size Small"]) expect(text).toContain(part);
    await admin.page.waitForTimeout(300);
    expect([await admin.page.getByText("Time used").count(), await admin.page.locator('[data-slot="usage-chart"]').count()]).toEqual([0, 0]);
    await admin.close();
    for (const path of ["/settings/usage#sandboxes", "/settings/usage/history"]) {
      const off = await open(path, { answers: { "/api/cloud": { ...CONFIG, enabled: false } } });
      await off.page.getByRole("link", { name: "All turns" }).waitFor();
      expect([path, await off.section.count(), await off.page.getByRole("tab", { name: "Sandboxes" }).count()]).toEqual([path, 0, 0]);
      expect(off.asked.filter((p) => p.startsWith("/api/cloud/memory") || p.startsWith("/api/usage/sandboxes"))).toEqual([]);
      await off.close();
    }
  }, 30_000);
});
