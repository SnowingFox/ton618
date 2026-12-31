import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";

// The events on the page of a sandbox (TON-530), with invented data: the newest on top, older ones when somebody asks.
let browser, script, css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture("packages/views/cloud/__tests__/sandbox-drawer.fixture.tsx"), buildAppCss()]);
  browser = await chromium.launch();
}, 180_000);
afterAll(() => browser?.close());

const start = Date.now() - 3_600_000;
const SANDBOX = { id: "sbx_1", kind: "thread", workspaceId: "ws", ownerUserId: "ada", provider: "agent37", providerLabel: "Agent37", requestId: "req_1", size: "small", state: "running", display: "running", busy: false, requestedAt: new Date(start).toISOString(), startedAt: new Date(start).toISOString(), runs: 1, runSeconds: 60, costMicros: 0, threadId: "t", thread: { id: "t", code: "TH-1", title: "Readme" } };
const event = (i) => ({ id: i, sandboxId: "sbx_1", type: `step_${i}`, at: new Date(start + i * 1000).toISOString(), thread: i === 2 ? { id: "secret", code: "TH-9", title: "Secret" } : undefined, ...(i === 6 ? { type: "paused", actorKind: "user", actorName: "Maple" } : {}) });

async function open(count, { width = 1280, dark = false, logs = false } = {}) {
  const page = await browser.newPage({ reducedMotion: "reduce", viewport: { width, height: 900 }, colorScheme: dark ? "dark" : "light" });
  page.setDefaultTimeout(6000);
  const errors = [], asked = [];
  page.on("pageerror", (e) => errors.push(e.message));
  const server = { count, fails: false, wait: undefined, refuses: undefined, reads: 0, down: false };
  const REFUSED = { code: "not_found", error: "sandbox not found" };
  const slice = (before, limit) => {
    const all = Array.from({ length: before - 1 }, (_, i) => event(i + 1));
    const events = all.slice(-limit);
    return { events, older: all.length > limit ? String(events[0].id) : undefined };
  };
  await page.routeWebSocket(/.*/, () => undefined);
  await page.route("**/*", async (route) => {
    const url = new URL(route.request().url()), p = url.pathname;
    const json = (body, status = 200) => route.fulfill({ status, json: body }).catch(() => undefined);
    if (p === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (p === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (!p.startsWith("/api/")) return route.fulfill({ contentType: "text/html", body: `<!doctype html><html class="${dark ? "dark" : ""}"><meta name="viewport" content="width=device-width"><link rel="stylesheet" href="/app.css"><body class="bg-panel"><div id="root"></div><script type="module" src="/fixture.js"></script></body></html>` });
    if (p === "/api/auth/me") return json({ userId: "ada", kind: "user", role: "admin", workspaceId: "ws", activeWorkspaceId: "ws" });
    if (p === "/api/cloud") return json({ enabled: true, provider: { id: "agent37", label: "Agent37", available: true, metrics: false, logs }, sizes: [], limits: {} });
    if (p === "/api/cloud/sandboxes/sbx_1") {
      server.reads += 1;
      if (server.down) return json({ code: "internal_error", error: "The database is away" }, 503);
      if (server.refuses === "all") return json(REFUSED, 404);
      if (server.refuses) return json({ sandbox: { ...SANDBOX, thread: undefined, threadId: undefined }, events: [], canManage: true });
      return json({ sandbox: SANDBOX, ...slice(server.count + 1, 5), canManage: true });
    }
    if (p === "/api/cloud/sandboxes/sbx_1/logs") return server.refuses ? json(REFUSED, 404) : json({ lines: [{ at: SANDBOX.startedAt, level: "error", message: "Maple wrote this" }] });
    if (p === "/api/cloud/sandboxes/sbx_1/events") {
      const before = Number(url.searchParams.get("before"));
      asked.push(before);
      const { refuses } = server;
      await server.wait;
      if (refuses) return json(REFUSED, 404);
      return server.fails ? json({ code: "x", error: "The database is away" }, 400) : json(slice(before, 5));
    }
    return json(p.endsWith("s") ? [] : {});
  });
  await page.goto("https://fixture.invalid/settings/usage#sandboxes");
  const rows = page.locator('[data-slot="cloud-timeline"] li');
  await rows.first().waitFor();
  const steps = async () => (await rows.allInnerTexts()).map((text) => Number(/Step (\d+)/.exec(text)?.[1] ?? 6)); // 6 is the pause
  const older = page.getByRole("button", { name: "Show older" });
  const until = async (n) => { await page.waitForFunction((n) => document.querySelectorAll('[data-slot="cloud-timeline"] li').length === n, n); };
  return { page, server, asked, steps, older, until, close: async () => { expect(errors).toEqual([]); await page.close(); } };
}
const down = (from, to) => Array.from({ length: from - to + 1 }, (_, i) => from - i);

describe.skipIf(!hasChromium())("the events of a sandbox", () => {
  test("the newest first, the older ones page by page, each once", async () => {
    const t = await open(12);
    expect(await t.steps()).toEqual(down(12, 8));
    await t.older.click();
    await t.until(10);
    await t.older.click();
    await t.until(12);
    expect(await t.steps()).toEqual(down(12, 1));
    expect(await t.older.count()).toBe(0);
    expect(t.asked).toEqual([8, 3]);
    await t.close();
  }, 30_000);

  test("without older ones there is nothing to ask for", async () => {
    const t = await open(5);
    expect([await t.steps(), await t.older.count()]).toEqual([down(5, 1), 0]);
    await t.close();
  }, 30_000);

  test("new events come on top of what was read, also while older ones are on their way", async () => {
    const t = await open(12);
    await t.older.click();
    await t.until(10);
    t.server.count = 14;
    await t.page.evaluate(() => window.drawer.reread());
    await t.until(12);
    expect(await t.steps()).toEqual(down(14, 3));
    let go;
    t.server.wait = new Promise((resolve) => (go = resolve));
    await t.older.click();
    t.server.count = 15;
    await t.page.evaluate(() => window.drawer.reread());
    await t.until(13);
    go();
    await t.until(15);
    expect(await t.steps()).toEqual(down(15, 1));
    await t.close();
  }, 30_000);

  test("so many new ones that some are missing between: only the newest, and all can be read again", async () => {
    const t = await open(12);
    await t.older.click();
    await t.until(10);
    t.server.count = 30;
    await t.page.evaluate(() => window.drawer.reread());
    await t.until(5);
    expect(await t.steps()).toEqual(down(30, 26));
    await t.older.click();
    await t.until(10);
    expect(await t.steps()).toEqual(down(30, 21));
    await t.close();
  }, 30_000);

  test("a failure is said, and it can be tried again", async () => {
    const t = await open(12);
    t.server.fails = true;
    await t.older.click();
    await t.page.getByText("Couldn't load them. The database is away").waitFor();
    expect(await t.steps()).toEqual(down(12, 8));
    t.server.fails = false;
    await t.older.click();
    await t.until(10);
    expect(await t.page.getByText("Couldn't load them").count()).toBe(0);
    await t.close();
  }, 30_000);

  test("a thread that the reader can't open any more takes the older events with it", async () => {
    const t = await open(12);
    await t.older.click();
    await t.until(10);
    await t.older.click();
    await t.until(12);
    await t.page.evaluate(() => window.drawer.forget("secret"));
    await t.until(5);
    expect(await t.steps()).toEqual(down(12, 8));
    await t.close();
  }, 30_000);

  // The server refuses, and no notice about the lost access came.
  const names = (t) => t.page.locator("body").innerText().then((text) => text.match(/Readme|Maple/g) ?? []);
  for (const refuses of ["the names", "all"]) {
    for (const [when, pages] of [["at the first older page", 0], ["after some", 1]]) {
      test(`refused ${when}, ${refuses === "all" ? "nothing" : "only its state"} is theirs to see: every name goes at once`, async () => {
        const t = await open(12);
        if (pages) {
          await t.older.click();
          await t.until(10);
          expect(await names(t)).toContain("Maple");
        }
        t.server.refuses = refuses;
        const reads = t.server.reads;
        await t.older.click();
        await t.page.getByText(refuses === "all" ? /isn't yours to see/ : "A thread you can't open").first().waitFor();
        await t.page.waitForTimeout(400);
        expect([await names(t), t.server.reads - reads, t.asked.length]).toEqual([[], 1, pages + 1]);
        await t.close();
      }, 30_000);
    }

    test(`the page itself is refused ${refuses === "all" ? "as a whole" : "its names"} while older ones are on their way`, async () => {
      const t = await open(12);
      await t.older.click();
      await t.until(10);
      let go;
      t.server.wait = new Promise((resolve) => (go = resolve));
      await t.older.click();
      await t.page.waitForTimeout(100);
      t.server.refuses = refuses;
      await t.page.evaluate(() => window.drawer.reread());
      await t.page.getByText(refuses === "all" ? /isn't yours to see/ : "A thread you can't open").first().waitFor();
      go();
      await t.page.waitForTimeout(400);
      expect(await names(t)).toEqual([]);
      await t.close();
    }, 30_000);

    // End reads the page once more before it asks.
    for (const pending of [false, true]) {
      test(`End is refused ${refuses === "all" ? "as a whole" : "the names"}${pending ? " while older ones are on their way" : ""}`, async () => {
        const t = await open(12);
        await t.older.click();
        await t.until(10);
        let go;
        if (pending) {
          t.server.wait = new Promise((resolve) => (go = resolve));
          await t.older.click();
          await t.page.waitForTimeout(100);
        }
        t.server.refuses = refuses;
        const reads = t.server.reads;
        await end(t);
        await t.page.getByText(refuses === "all" ? /isn't yours to see/ : "A thread you can't open").first().waitFor();
        go?.();
        await t.page.waitForTimeout(400);
        expect([await names(t), t.server.reads - reads]).toEqual([[], 2]);
        expect(await t.page.getByText("End this sandbox?").count()).toBe(refuses === "all" ? 0 : 1);
        await t.close();
      }, 30_000);
    }
  }

  const end = async (t) => {
    await t.page.getByRole("button", { name: "More sandbox actions" }).click();
    await t.page.getByRole("menuitem", { name: "End sandbox", exact: true }).click();
  };
  // Logs stay in the browser for each level, also while they are closed.
  const openLogs = (t) => t.page.locator('[data-slot="cloud-logs"] button').click();
  const sheet = (t) => t.page.locator('[data-slot="cloud-logs-sheet"]');
  const closeLogs = async (t) => { await t.page.keyboard.press("Escape"); await sheet(t).waitFor({ state: "detached" }); };
  for (const [what, lose] of [
    ["the read before End", async (t) => { await end(t); await t.page.getByText("End this sandbox?").waitFor(); await t.page.keyboard.press("Escape"); }],
    ["a new read of the page", (t) => t.page.evaluate(() => window.drawer.reread())],
  ]) {
    test(`after ${what} shows less, the logs that were read before are gone, too`, async () => {
      const t = await open(12, { logs: true });
      await openLogs(t);
      await sheet(t).getByText("Maple wrote this").waitFor();
      await closeLogs(t);
      t.server.refuses = "the names";
      await lose(t);
      await t.page.getByText("A thread you can't open").first().waitFor();
      await openLogs(t);
      await sheet(t).waitFor();
      await t.page.waitForTimeout(400);
      expect(await names(t)).toEqual([]);
      await t.close();
    }, 30_000);
  }

  test("another level of the logs is refused: the lines and names from before go", async () => {
    const t = await open(12, { logs: true });
    await openLogs(t);
    await sheet(t).getByText("Maple wrote this").waitFor();
    t.server.refuses = "the names";
    const reads = t.server.reads;
    await sheet(t).getByRole("button", { name: "Errors", exact: true }).click();
    await t.page.getByText("A thread you can't open").first().waitFor(); // the logs closed with the page that showed the names
    await openLogs(t);
    await sheet(t).waitFor();
    await t.page.waitForTimeout(400);
    expect([await names(t), t.server.reads - reads]).toEqual([[], 1]);
    await t.close();
  }, 30_000);

  test("End takes nothing away from somebody who still sees it all, or when the server is away", async () => {
    const t = await open(12);
    await t.older.click();
    await t.until(10);
    const reads = t.server.reads;
    await end(t);
    await t.page.getByText("End this sandbox?").waitFor();
    await t.page.waitForTimeout(300);
    expect([await t.steps(), t.server.reads - reads]).toEqual([down(12, 3), 1]);
    await t.page.getByRole("button", { name: "Cancel" }).click();
    t.server.down = true;
    const answer = t.page.waitForResponse((r) => r.status() === 503);
    await end(t);
    await (await answer).finished();
    await t.page.waitForTimeout(400);
    expect([await t.steps(), await t.page.getByText("End this sandbox?").count()]).toEqual([down(12, 3), 0]);
    await t.close();
  }, 30_000);
});
