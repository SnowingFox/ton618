import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";

// Ending a sandbox that several threads share (TON-430), with live events and invented data. Nobody ends work that they
// were not told about, and a name that a person may no longer see goes away, also out of an open question.
let browser, script, css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture("packages/views/workspace-panel/__tests__/thread-tabs.fixture.tsx"), buildAppCss()]);
  browser = await chromium.launch();
}, 60_000);
afterAll(() => browser?.close());

const at = new Date(Date.now() - 60_000).toISOString();
const OWNER = { id: "owner", code: "TH-1", title: "Checkout" }, GUEST = { id: "guest", code: "TH-2", title: "Prices" };
const PROVIDER = { id: "agent37", label: "Agent37", available: true, pause: true, metrics: false, logs: false };
const CONFIG = { enabled: true, provider: PROVIDER, sizes: [{ id: "small", label: "Small", vcpu: 2, memoryMb: 4096, diskMb: 20480 }], defaultSize: "small", limits: {}, running: 1, services: [] };
const DISK = { id: "sbx_1", kind: "thread", threadId: OWNER.id, thread: OWNER, ownerUserId: "u-me", workspaceId: "ws", provider: "agent37", requestId: "req_1", size: "small", state: "running", display: "running", used: true, savesFirst: true, busy: true, useCount: 2, failure: 0, requestedAt: at, startedAt: at, runs: 1, runSeconds: 60, costMicros: 0 };
const EVENTS = [{ id: 1, at, sandboxId: DISK.id, type: "turn_started", turnId: "t1" }];
const thread = (t) => ({ workspaceId: "ws", targetId: "", runOn: "cloud", cwd: "/repo", harness: "claude-code", modelKey: "m", routeId: "r", status: "idle", permissionMode: "default", createdByUserId: "u-me", editorUserIds: [], visibility: "private", createdAt: at, updatedAt: at, lastActivityAt: at, ...t });
const THREADS = { [OWNER.id]: thread(OWNER), [GUEST.id]: thread(GUEST) };

async function open(path, sharing) {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, reducedMotion: "reduce" });
  await context.addInitScript(() => { window.liveWorkspace = true; });
  const kills = [], asked = [], errors = [];
  const server = { sharing, refuses: undefined, slowMemory: 0, details: undefined, refusesActions: false };
  let events;
  await context.routeWebSocket(/.*/, (socket) => { if (new URL(socket.url()).pathname === "/ws/events") events = socket; });
  await context.route("**/*", async (route) => {
    const request = route.request();
    const p = new URL(request.url()).pathname;
    const json = (value, status = 200) => route.fulfill({ status, json: value }).catch(() => undefined);
    const missing = () => json({ code: "not_found", error: "not found" }, 404);
    if (p === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (p === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (!p.startsWith("/api/")) return route.fulfill({ contentType: "text/html", body: `<!doctype html><link rel="stylesheet" href="/app.css"><body><div id="root"></div><script type="module" src="/fixture.js"></script></body>` });
    const disk = { ...DISK, ...server.sharing };
    if (request.method() !== "GET") {
      if (p.endsWith("/kill")) kills.push(request.postDataJSON());
      if (server.refusesActions) return json({ code: "cloud_action_failed", error: "the sandbox is paused" }, 409);
      return json(disk);
    }
    asked.push(p);
    if (p === "/api/auth/me" || p === "/api/auth/whoami") return json({ userId: "u-me", workspaceId: "ws", kind: "user", role: "owner", name: "Me" });
    if (p === "/api/cloud") return json(CONFIG);
    if (p === "/api/cloud/memory") {
      if (server.memoryDown) return json({ code: "internal_error", error: "The database is away" }, 503);
      if (server.slowMemory) await new Promise((r) => setTimeout(r, server.slowMemory));
      return json({ usedMb: 4096, allowedMb: 32768, sandboxes: [{ ...disk, thread: undefined, threadCode: disk.thread?.code, threadTitle: disk.thread?.title, memoryMb: 4096, working: disk.busy, since: at }] });
    }
    if (p === "/api/cloud/sandboxes") return json({ sandboxes: [disk] });
    if (p === "/api/admin/cloud") return json({ providers: [], sizes: CONFIG.sizes, defaultSize: "small" });
    if (p === "/api/admin/cloud/sandboxes") return json({ sandboxes: [disk] });
    if (p === "/api/admin/cloud/sandboxes/sbx_1") return json({ sandbox: disk, events: EVENTS, canManage: true, provider: PROVIDER });
    if (p === "/api/usage/sandboxes") return json({ from: at, to: at, seconds: 60, unitSeconds: 60, freeUnitSeconds: 60, planUnitSeconds: 0, paidUnitSeconds: 0, started: 1, peakMemoryMb: 0, micros: 0, days: [], threads: [disk.thread ? { threadId: OWNER.id, threadCode: OWNER.code, threadTitle: OWNER.title, lastSandboxId: disk.id, seconds: 60, unitSeconds: 60, sandboxes: 1, micros: 0 } : { seconds: 60, unitSeconds: 60, sandboxes: 1, micros: 0 }], sizes: [] });
    if (p === "/api/cloud/sandboxes/sbx_1" && server.details) return json({ sandbox: await server.details(), events: EVENTS, canManage: true, provider: PROVIDER });
    if (p === "/api/cloud/sandboxes/sbx_1") return json({ sandbox: disk, events: disk.thread ? EVENTS : [], canManage: true, provider: PROVIDER });
    if (/^\/api\/threads\/[^/]+\/sandbox$/.test(p)) return json(disk);
    if (p === "/api/threads") return json([THREADS[OWNER.id]]);
    const id = p.replace("/api/threads/", "");
    if (THREADS[id]) return server.refuses === id ? missing() : json({ thread: THREADS[id], turns: [], blocks: [], latestSeq: 0, totalTurns: 0, liveActive: false });
    if (p === "/api/fleet/summary") return json({ threads: [], captains: [], totalThreads: 0, workingCount: 0 });
    return p.endsWith("s") ? json([]) : missing();
  });
  const page = await context.newPage();
  page.setDefaultTimeout(6000);
  page.on("pageerror", (e) => errors.push(e.message));
  await page.goto(`https://fixture.invalid${path}`);
  const send = (event) => events.send(JSON.stringify({ workspaceId: "ws", ...event }));
  return {
    page, kills, asked, server, send,
    item: (name) => page.getByRole("menuitem", { name, exact: true }),
    /** The server's answer changes, and the live event says so as the server does: without the shared fields. */
    change: (next, sandbox = DISK) => { server.sharing = next; send({ type: "cloud_sandbox.updated", threadId: OWNER.id, sandbox }); },
    text: () => page.locator("body").innerText(),
    close: async () => { expect(errors).toEqual([]); await context.close(); },
  };
}

const named = { sharedWith: [GUEST] }, hidden = { sharedHidden: 1 };
const row = (t) => t.page.locator('[data-slot="sandbox-memory-row"]').first();
const PLACES = {
  "the Sandboxes tab": ["/settings/usage#sandboxes", async (t) => { await t.page.locator('[data-slot="usage-sandbox-row"]').first().getByRole("button", { name: "Actions for Checkout" }).click(); await t.item("End").click(); }],
  "the memory row": ["/settings/usage/history", async (t) => { await row(t).getByRole("button", { name: "Actions for Checkout" }).click(); await t.item("End").click(); }],
  "the details": ["/settings/usage?sandbox=sbx_1#sandboxes", async (t) => { await t.page.getByRole("button", { name: "More sandbox actions" }).click(); await t.item("End sandbox").click(); }],
  "the operator's page": ["/admin/cloud", async (t) => {
    if (!(await t.page.locator('[data-slot="cloud-sandbox-detail"]').count())) await t.page.locator('[data-slot="admin-cloud-sandbox-row"]').click();
    await PLACES["the details"][1](t);
  }],
  "the thread's Cloud popover": ["/threads/owner", async (t) => { await t.page.locator('[data-slot="composer-target-footer"][data-cloud-state]').first().click(); await t.page.locator('[data-slot="footer-cloud-menu"]').click(); await t.item("End sandbox").click(); }],
};

describe.skipIf(!hasChromium())("Ending a shared sandbox", () => {
  for (const [place, [path, end]] of Object.entries(PLACES)) {
    test(`${place}: a name that is hidden meanwhile leaves the open question, and End asks again`, async () => {
      const t = await open(path, named);
      await end(t);
      await t.page.getByText('It also holds work of "Prices". Every turn that runs in it stops.').waitFor();
      t.change(hidden);
      await t.page.getByText("It also holds work of").waitFor({ state: "detached" });
      await t.page.waitForFunction((name) => !document.body.innerText.includes(name), GUEST.title);
      expect(t.kills).toEqual([]);
      await t.close();
    }, 30_000);
  }

  test("the operator's page: a name that was hidden while the connection was gone leaves the open question", async () => {
    const t = await open("/admin/cloud", named);
    await PLACES["the operator's page"][1](t);
    await t.page.getByText('It also holds work of "Prices".').waitFor();
    await t.page.evaluate(() => window.dispatchEvent(new Event("offline")));
    t.server.sharing = hidden;
    await t.page.evaluate(() => window.dispatchEvent(new Event("online")));
    await t.page.waitForFunction((name) => !document.body.innerText.includes(name), GUEST.title);
    await t.page.locator('[data-slot="cloud-sandbox-detail"]').getByText("1 more you can't open").waitFor();
    expect(t.kills).toEqual([]);
    await t.close();
  }, 30_000);

  test("a refused +1h shows what the sandbox is now, in the details of its person and of an operator", async () => {
    for (const [path, open1] of [["/settings/usage?sandbox=sbx_1#sandboxes", async () => {}], ["/admin/cloud", (t) => t.page.locator('[data-slot="admin-cloud-sandbox-row"]').click()]]) {
      const t = await open(path, named);
      await open1(t);
      const more = t.page.getByRole("button", { name: "+1h" });
      await more.waitFor();
      // It paused, and the event got lost.
      Object.assign(t.server, { sharing: { ...hidden, state: "paused", display: "paused", busy: false }, refusesActions: true });
      await more.click();
      await t.page.getByText("the sandbox is paused").first().waitFor();
      await t.page.getByRole("button", { name: "Resume" }).waitFor();
      expect([path, await more.count(), (await t.page.locator('[data-slot="cloud-sandbox-detail"]').innerText()).includes(GUEST.title)]).toEqual([path, 0, false]);
      await t.close();
    }
  }, 30_000);

  const PAUSED = { ...named, state: "paused", display: "paused", busy: false };

  test("after a refused action the list behind the details says what the sandbox is now, too", async () => {
    for (const [path, list, back] of [
      ["/admin/cloud", '[data-slot="admin-cloud-sandbox-row"]', (t) => t.page.keyboard.press("Escape")],
      ["/settings/usage?sandbox=history#sandboxes", '[data-slot="sandbox-history-row"]', (t) => t.page.keyboard.press("Escape")],
    ]) {
      const t = await open(path, named);
      const line = t.page.locator(list).first();
      await line.click();
      const more = t.page.getByRole("button", { name: "+1h" });
      await more.waitFor();
      Object.assign(t.server, { sharing: PAUSED, refusesActions: true });
      await more.click();
      await t.page.getByRole("button", { name: "Resume" }).waitFor();
      await back(t);
      await line.waitFor();
      await t.page.waitForTimeout(300);
      expect([path, /Paused|Sleeping/.test(await line.innerText())]).toEqual([path, true]);
      await t.close();
    }
  }, 30_000);

  test("a refused Pause reads each answer once", async () => {
    const idle = { ...named, busy: false };
    for (const [path, pause, read] of [
      ["/settings/usage/history", async (t) => { await row(t).getByRole("button", { name: "Actions for Checkout" }).click(); await t.item("Pause").click(); }, "/api/cloud/memory"],
      ["/threads/owner", async (t) => { await t.page.locator('[data-slot="composer-target-footer"][data-cloud-state]').first().click(); await t.page.locator('[data-slot="footer-cloud-menu"]').click(); await t.item("Pause now").click(); }, "/api/threads/owner/sandbox"],
    ]) {
      const t = await open(path, idle);
      const reads = () => t.asked.filter((p) => p === read).length;
      let before = -1;
      await t.page.route("**/pause", async (route) => { before = reads(); await route.fulfill({ status: 409, json: { code: "cloud_action_failed", error: "the sandbox is paused" } }); });
      await pause(t);
      await t.page.getByText("the sandbox is paused").first().waitFor();
      await t.page.waitForTimeout(500);
      expect([path, reads() - before]).toEqual([path, 1]);
      await t.close();
    }
  }, 30_000);

  test("the first guest of a sandbox is named, although the event brings only its use", async () => {
    const t = await open("/threads/owner", {});
    await t.page.locator('[data-slot="composer-target-footer"][data-cloud-state]').first().click();
    await t.page.locator('[data-slot="footer-cloud-menu"]').click();
    await t.item("End sandbox").waitFor();
    t.change({ ...named, useCount: 3 }, { ...DISK, useCount: 3 });
    t.send({ type: "cloud_sandbox.updated", threadId: GUEST.id });
    await t.item("End sandbox").click();
    await t.page.getByText('It also holds work of "Prices".').waitFor();
    await t.item("Confirm: end sandbox").click();
    await t.page.waitForFunction(() => !document.querySelector('[role="menu"]'));
    expect(t.kills).toEqual([{ id: "sbx_1", use: 3, failure: 0, noSave: false }]);
    await t.close();
  }, 30_000);

  test("a use that begins while the question is open takes it back", async () => {
    const t = await open("/settings/usage/history", {});
    await PLACES["the memory row"][1](t);
    await t.item("Confirm: end").waitFor();
    t.change({ ...named, useCount: 3 }, { ...DISK, useCount: 3 });
    await t.item("End").waitFor();
    expect(await t.item("Confirm: end").count()).toBe(0);
    expect(t.kills).toEqual([]);
    await t.close();
  }, 30_000);

  test("a pause while the question is open takes it back, and the next one says what a paused sandbox does", async () => {
    const t = await open("/settings/usage?sandbox=sbx_1#sandboxes", named);
    await PLACES["the details"][1](t);
    await t.page.getByText("the sandbox is paused instead").waitFor();
    const paused = { state: "paused", display: "paused", busy: false };
    t.change({ ...named, ...paused }, { ...DISK, ...paused });
    await t.page.getByText("the sandbox is paused instead").waitFor({ state: "detached" });
    await PLACES["the details"][1](t);
    await t.page.getByText('It also holds work of "Prices". Its work is saved first, and it may have to wake up for that.').waitFor();
    expect(t.kills).toEqual([]);
    await t.close();
  }, 30_000);

  /** End is clicked in the thread's popover, and the server's answer waits until `release`. */
  async function held(t, answer) {
    let release, reads = 0;
    const gate = new Promise((done) => { release = done; });
    await t.page.locator('[data-slot="composer-target-footer"][data-cloud-state]').first().click();
    await t.page.locator('[data-slot="footer-cloud-menu"]').click();
    await t.item("End sandbox").waitFor();
    t.server.details = async () => { reads += 1; await gate; return answer; };
    await t.item("End sandbox").click();
    for (let i = 0; i < 100 && reads === 0; i++) await t.page.waitForTimeout(20);
    return { release, reads: () => reads };
  }

  test("a thread that moves to another sandbox during the read is not asked about the old one", async () => {
    const t = await open("/threads/guest", named);
    const old = await held(t, { ...DISK, wasShared: true, useCount: 3 });
    const next = { ...DISK, id: "sbx_2", threadId: GUEST.id, thread: GUEST, requestId: "req_2", requestedAt: new Date().toISOString(), vcpu: 4, memoryMb: 8192, useCount: 1 };
    t.server.sharing = next;
    t.send({ type: "cloud_sandbox.updated", threadId: GUEST.id, sandbox: next });
    await t.page.locator('[data-slot="footer-cloud-summary"]').getByText(/4 vCPU/).waitFor();
    old.release();
    await t.page.waitForTimeout(400);
    expect([old.reads(), await t.item("Confirm: end sandbox").count(), await t.item("End sandbox").count(), t.kills]).toEqual([1, 0, 1, []]);
    await t.close();
  }, 30_000);

  test("a thread that is lost during the read is not named by its late answer", async () => {
    const t = await open("/threads/owner", {});
    const late = await held(t, { ...DISK, ...named });
    t.server.sharing = hidden;
    t.send({ type: "thread.updated", threadId: GUEST.id });
    await t.page.waitForTimeout(200);
    late.release();
    await t.page.waitForTimeout(400);
    expect([(await t.text()).includes(GUEST.title), t.kills]).toEqual([false, []]);
    await t.close();
  }, 30_000);

  test("a name that only the question shows goes when that thread is lost, or when the list still only counts it", async () => {
    for (const [before, lose] of [[{}, (t) => { t.server.sharing = hidden; t.send({ type: "thread.updated", threadId: GUEST.id }); }], [hidden, (t) => t.change(hidden)]]) {
      const t = await open("/settings/usage/history", before);
      await row(t).waitFor();
      t.server.sharing = named;
      await PLACES["the memory row"][1](t);
      await t.page.getByText('It also holds work of "Prices".').waitFor();
      lose(t);
      await t.page.waitForFunction((name) => !document.body.innerText.includes(name), GUEST.title);
      expect(t.kills).toEqual([]);
      await t.close();
    }
  }, 30_000);

  test("End asks nothing when the sandbox can't be read", async () => {
    const t = await open("/settings/usage/history", named);
    await row(t).waitFor();
    await t.page.route("**/api/cloud/sandboxes/sbx_1", (route) => route.fulfill({ status: 403, json: { code: "forbidden", error: "not yours to see" } }));
    await PLACES["the memory row"][1](t);
    await t.page.getByText("not yours to see").first().waitFor();
    await row(t).waitFor(); // read again, and the menu closed with the old one
    expect([await t.item("Confirm: end").count(), t.kills]).toEqual([0, []]);
    await t.close();
  }, 30_000);

  for (const memoryDown of [false, true]) {
    test(`a thread that End no longer names leaves the row and the list of threads${memoryDown ? ", also when they can't be read again" : ""}`, async () => {
      const t = await open("/settings/usage/history", {});
      await t.page.getByRole("button", { name: "Details of the last sandbox of Checkout" }).waitFor();
      Object.assign(t.server, { sharing: { thread: undefined, threadId: undefined }, memoryDown });
      await PLACES["the memory row"][1](t);
      await t.page.waitForFunction((name) => !document.body.innerText.includes(name), OWNER.title);
      await t.item("Confirm: end").waitFor();
      await t.page.waitForTimeout(300);
      expect([(await t.text()).includes(OWNER.title), await t.item("Confirm: end").count(), t.kills]).toEqual([false, 1, []]);
      await t.close();
    }, 30_000);
  }

  test("the operator's page keeps the question when it names less than the answer", async () => {
    const t = await open("/admin/cloud", { ...hidden, thread: undefined, threadId: undefined });
    t.server.details = async () => ({ ...DISK, ...hidden });
    await PLACES["the operator's page"][1](t);
    await t.page.getByText("End this sandbox?").waitFor();
    await t.page.waitForTimeout(500);
    expect([await t.page.getByText("End this sandbox?").count(), t.kills]).toEqual([1, []]);
    await t.close();
  }, 30_000);

  test("a guest thread that is refused when it opens is not named on the way back", async () => {
    const t = await open("/settings/usage/history", named);
    const link = row(t).getByRole("link", { name: GUEST.title });
    await link.waitFor();
    Object.assign(t.server, { sharing: hidden, refuses: GUEST.id });
    await link.click();
    for (let i = 0; i < 100 && !t.asked.includes(`/api/threads/${GUEST.id}`); i++) await t.page.waitForTimeout(30);
    await t.page.waitForTimeout(200);
    t.server.slowMemory = 1500;
    await t.page.goBack();
    await t.page.getByRole("heading", { name: "History", exact: true }).waitFor();
    expect(await t.text()).not.toContain(GUEST.title);
    t.server.slowMemory = 0;
    await row(t).getByText("1 more you can't open").waitFor();
    await t.close();
  }, 30_000);

  test("a turn without a name links to the sandbox's thread only when it was never shared", async () => {
    for (const [sharing, links] of [[{}, ["/threads/owner"]], [{ wasShared: true }, []], [{ sharedClosed: true }, []], [hidden, []]]) {
      const t = await open("/settings/usage?sandbox=sbx_1#sandboxes", sharing);
      const turns = t.page.locator('[data-slot="cloud-turns"]');
      await turns.getByText("Turn 1", { exact: true }).waitFor();
      expect([sharing, await turns.getByRole("link").evaluateAll((l) => l.map((a) => a.getAttribute("href")))]).toEqual([sharing, links]);
      await t.close();
    }
  }, 40_000);
});
