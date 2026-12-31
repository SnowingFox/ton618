import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";

// What the drawer of Usage > Sandboxes shows when Pause, Resume, End or +1h answers (TON-468), with invented data: the new
// state at once, and everything else from reads.
let browser, script, css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture("packages/views/cloud/__tests__/sandbox-drawer.fixture.tsx"), buildAppCss()]);
  browser = await chromium.launch();
}, 180_000);
afterAll(() => browser?.close());

const at = new Date(Date.now() - 120_000).toISOString();
const PROVIDER = { id: "agent37", label: "Agent37", available: true, pause: true, metrics: false, logs: false };
const LIMITED = { id: "sbx_1", kind: "thread", workspaceId: "ws", ownerUserId: "u-1", providerLabel: "Agent37", size: "small", state: "running", display: "running", used: true, savesFirst: true, busy: false, useCount: 2, failure: 0, requestedAt: at, startedAt: at };
const FULL = { ...LIMITED, provider: "agent37", requestId: "req_1", runs: 1, runSeconds: 60, costMicros: 0, lastRunningAt: at, threadId: "own-thread", thread: { id: "own-thread", code: "TH-1", title: "Readme" } };
const PAUSED = { state: "paused", display: "paused", pausedAt: at }, ENDED = { state: "killed", display: "ended", endReason: "request", endedAt: at };
const ACTIONS = { Pause: ["pause", {}, PAUSED, "Paused"], Resume: ["resume", PAUSED, {}, "Idle"], End: ["kill", {}, ENDED, "Ended"], "+1h": ["timeout", {}, {}, "Idle"] };
const NO_NAME = "A thread you can't open";

async function open(label) {
  const [action, before, after] = ACTIONS[label];
  const page = await browser.newPage({ reducedMotion: "reduce", viewport: { width: 1280, height: 800 } });
  page.setDefaultTimeout(6000);
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  const server = { user: "ada", workspace: "ws", sandbox: { ...FULL, ...before }, read: undefined, posts: 0 };
  let answer;
  const answered = new Promise((done) => { answer = done; });
  await page.routeWebSocket(/.*/, () => undefined);
  await page.route("**/*", async (route) => {
    const request = route.request(), p = new URL(request.url()).pathname;
    const json = (body, status = 200) => route.fulfill({ status, json: body }).catch(() => undefined);
    if (p === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (p === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (!p.startsWith("/api/")) return route.fulfill({ contentType: "text/html", body: `<!doctype html><link rel="stylesheet" href="/app.css"><body><div id="root"></div><script type="module" src="/fixture.js"></script></body>` });
    if (request.method() === "POST") { server.posts += 1; await answered; return json({ ...FULL, ...after }); }
    if (p === "/api/auth/me") return json({ userId: server.user, kind: "user", role: "admin", workspaceId: server.workspace, activeWorkspaceId: server.workspace });
    if (p === "/api/cloud") return json({ enabled: true, provider: PROVIDER, sizes: [], limits: {} });
    if (p === "/api/cloud/sandboxes/sbx_1") {
      if (server.read) return server.read(json);
      return server.workspace === "ws" ? json({ sandbox: server.sandbox, events: [], provider: PROVIDER, canManage: true }) : json({ code: "not_found", error: "not found" }, 404);
    }
    return json(p.endsWith("s") ? [] : {});
  });
  await page.goto("https://fixture.invalid/settings/usage#sandboxes");
  const heading = page.locator('[data-slot="cloud-sandbox-detail"] h2').first();
  const title = async () => ((await heading.count()) ? heading.innerText() : "");
  await page.getByRole("heading", { name: "Readme" }).waitFor();
  const sent = page.waitForRequest(`**/api/cloud/sandboxes/sbx_1/${action}`);
  if (label === "End") {
    await page.getByRole("button", { name: "More sandbox actions" }).click();
    await page.getByRole("menuitem", { name: "End sandbox" }).click();
    await page.getByRole("button", { name: "End sandbox", exact: true }).click();
  } else await page.getByRole("button", { name: label, exact: true }).click();
  await sent;
  return { page, server, after, answer, title, close: async () => { answer(); expect(errors).toEqual([]); await page.close(); } };
}

describe.skipIf(!hasChromium())("the answer of an action in the drawer", () => {
  for (const label of Object.keys(ACTIONS)) {
    test(`${label}: the new state is there before the next read`, async () => {
      const t = await open(label);
      t.server.read = () => undefined; // never answers
      t.answer();
      await t.page.locator('[data-slot="cloud-properties"]').getByText(ACTIONS[label][3], { exact: true }).waitFor();
      expect([await t.title(), t.server.posts]).toEqual(["Readme", 1]);
      await t.close();
    }, 30_000);

    test(`${label}: the title stays the one of the last read`, async () => {
      for (const change of ["account", "access", "account and back"]) {
        for (const failing of [false, true]) {
          const t = await open(label);
          Object.assign(t.server, { sandbox: { ...LIMITED, ...t.after } });
          if (change === "access") await t.page.evaluate(() => window.drawer.forget("own-thread"));
          else {
            for (const user of change === "account" ? ["bea"] : ["bea", "ada"]) {
              await t.page.evaluate(() => window.drawer.leave());
              t.server.user = user;
              await t.page.evaluate((id) => window.drawer.enter(id), user);
            }
          }
          await t.page.getByRole("heading", { name: NO_NAME }).waitFor();
          t.server.read = failing ? (json) => json({ code: "not_found", error: "not found" }, 404) : () => undefined;
          t.answer();
          const seen = [];
          for (let i = 0; i < 8; i++) { await t.page.waitForTimeout(50); seen.push(await t.title()); }
          // Refused as a whole, not even the state is shown any more (TON-530).
          expect([change, failing, seen.filter((title) => title && title !== NO_NAME), seen.at(-1), t.server.posts]).toEqual([change, failing, [], failing ? "" : NO_NAME, 1]);
          await t.close();
        }
      }
    }, 60_000);
  }

  test("another workspace shows nothing of it", async () => {
    const t = await open("Pause");
    t.server.workspace = "other";
    await t.page.evaluate(() => window.drawer.move());
    await t.page.getByText(/This sandbox couldn't load/).waitFor();
    t.answer();
    await t.page.waitForTimeout(400);
    expect(await t.title()).toBe("");
    await t.close();
  }, 30_000);
});
