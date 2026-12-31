import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";

// TON-360 on the real thread routes in a real browser (HTTP and sockets mocked): the server says with
// an id-only `thread.updated` that somebody may not see a thread any more. Its text leaves every place
// at once, before the server answers the next read, and its copy leaves the disk.

let browser;
let script;
let css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture("packages/views/workspace-panel/__tests__/thread-tabs.fixture.tsx"), buildAppCss()]);
  browser = await chromium.launch();
}, 180_000);
afterAll(async () => {
  await browser?.close();
});

const at = "2026-12-22T10:00:00Z";
const thread = (id, n, title, patch = {}) => ({
  id, code: `TH-${n}`, title, workspaceId: "ws", targetId: "local", cwd: "/repo", harness: "claude-code", modelKey: "m", routeId: "r",
  effort: "high", status: "idle", permissionMode: "default", createdByUserId: "u-other", editorUserIds: ["u-me"], visibility: "private",
  createdAt: at, updatedAt: at, lastActivityAt: at, ...patch,
});
const THREADS = {
  mine: thread("mine", 1, "My own work", { createdByUserId: "u-me", editorUserIds: [] }),
  shared: thread("shared", 2, "SECRET plan"),
  room: thread("room", 3, "SECRET room", { isCaptain: true, captainKind: "workstream", botConfig: { chatLayout: "chat" } }),
};
const detail = (t) => ({
  thread: t, latestSeq: 5, totalTurns: 1, liveActive: false,
  turns: [{ id: `turn-${t.id}`, threadId: t.id, userMessage: `Question to ${t.title}`, senderUserId: t.createdByUserId, harness: "claude-code", modelKey: "m", routeId: "r", status: "completed", startedAt: at, completedAt: at }],
  blocks: [{ id: `text-${t.id}`, turnId: `turn-${t.id}`, seq: 2, kind: "text", content: t.id === "mine" ? "See TH-2." : `Answer of ${t.title}`, createdAt: at, updatedAt: at }],
});

/** A browser of `u-me`. `lose(id)` ends their access: every later read is refused, and only once `answer()` lets it. */
async function open(path) {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const threads = structuredClone(THREADS);
  const lost = new Set();
  const errors = [];
  let events;
  let answer;
  const answered = new Promise((resolve) => { answer = resolve; });
  await context.addInitScript(() => { window.liveWorkspace = true; });
  await context.routeWebSocket(/.*/, (ws) => {
    if (new URL(ws.url()).pathname === "/ws/events") events = ws;
  });
  await context.route("**/*", async (route) => {
    const p = new URL(route.request().url()).pathname;
    if (p === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (p === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (!p.startsWith("/api/")) return route.fulfill({ contentType: "text/html", body: `<!doctype html><link rel="stylesheet" href="/app.css"><body class="bg-panel"><div id="root"></div><script type="module" src="/fixture.js"></script></body>` });
    if (route.request().method() !== "GET") return route.fulfill({ json: {} });
    if (p === "/api/auth/me") return route.fulfill({ json: { userId: "u-me", workspaceId: "ws", kind: "user", role: "member", name: "Me" } });
    if (p === "/api/threads") {
      if (lost.size > 0) await answered;
      return route.fulfill({ json: Object.values(threads).filter((t) => !lost.has(t.id)) });
    }
    const ref = /^\/api\/threads\/([^/]+)$/.exec(p)?.[1];
    const found = Object.values(threads).find((t) => t.id === ref || t.code === ref);
    if (found) {
      if (!lost.has(found.id)) return route.fulfill({ json: detail(found) });
      await answered;
      return route.fulfill({ status: 404, json: { code: "not_found", error: "thread not found", message: "thread not found" } });
    }
    if (p === "/api/fleet/summary") return route.fulfill({ json: { threads: [], captains: [], totalThreads: 0, workingCount: 0 } });
    return p.endsWith("s") ? route.fulfill({ json: [] }) : route.fulfill({ status: 404, json: { code: "not_found", error: "not found", message: "not found" } });
  });
  const page = await context.newPage();
  page.setDefaultTimeout(5000);
  page.on("pageerror", (e) => errors.push(e.message));
  await page.goto(`https://fixture.invalid${path}`);
  const send = (event) => events.send(JSON.stringify({ workspaceId: "ws", ...event }));
  return {
    context, page, errors, answer: () => answer(),
    pane: page.locator('[data-slot="side-thread-view"]'),
    rename: (id, title) => { threads[id] = { ...threads[id], title }; send({ type: "thread.updated", threadId: id, thread: threads[id] }); },
    lose: (id) => { lost.add(id); send({ type: "thread.updated", threadId: id }); },
    /** Every text of the thread that is on screen. */
    secrets: () => page.evaluate(() => document.body.innerText.match(/SECRET \w+/g) ?? []),
    /** The threads with a copy on this browser's disk: its entry in the list, its text, or both. */
    saved: () => page.evaluate(async () => {
      if (!(await indexedDB.databases()).some((d) => d.name === "ton618-thread-snapshots")) return [];
      const db = await new Promise((resolve, reject) => {
        const request = indexedDB.open("ton618-thread-snapshots");
        request.onsuccess = () => resolve(request.result);
        request.onerror = () => reject(request.error);
      });
      const tx = db.transaction(["meta", "payload"]);
      const keys = await Promise.all(["meta", "payload"].map((store) => new Promise((resolve, reject) => {
        const request = tx.objectStore(store).getAllKeys();
        request.onsuccess = () => resolve(request.result);
        request.onerror = () => reject(request.error);
      })));
      db.close();
      // A key is the scope, a NUL and the thread's id.
      return [...new Set(keys.flat().map((key) => key.split("\u0000").at(-1)))].sort();
    }),
  };
}

const TIMEOUT = 20_000;
async function run(path, body) {
  const app = await open(path);
  try {
    await body(app);
    expect(app.errors).toEqual([]);
  } finally {
    app.answer();
    await app.context.close();
  }
}

/** Waits up to 4 s until `read` gives `wanted`, and returns what it gave last. */
async function until(read, wanted) {
  let last;
  for (let i = 0; i < 80; i++) {
    last = await read();
    if (JSON.stringify(last) === JSON.stringify(wanted)) break;
    await new Promise((resolve) => setTimeout(resolve, 50));
  }
  return last;
}

/** The thread is open and saved; then access ends while every next read still hangs. */
async function losesIt(app, id, savedBefore, savedAfter) {
  expect(await until(app.saved, savedBefore)).toEqual(savedBefore);
  expect((await app.secrets()).length).toBeGreaterThan(0);
  app.lose(id);
  expect(await until(app.secrets, [])).toEqual([]);
  expect(await until(app.saved, savedAfter)).toEqual(savedAfter);
  app.answer();
  // The refusal brings nothing back either, on screen or on disk.
  await app.page.waitForTimeout(1_200);
  expect([await app.secrets(), await app.saved()]).toEqual([[], savedAfter]);
}

describe.skipIf(!hasChromium())("a thread somebody may not see any more (TON-360)", () => {
  for (const [name, path, id] of [
    ["on its page", "/threads/shared", "shared"],
    ["on its page, opened by its short code", "/threads/TH-2", "shared"],
    ["as a workstream", "/workstreams/room", "room"],
  ]) {
    test(`${name}: leaves the screen and the disk at once`, () => run(path, async (app) => {
      await app.page.getByText(`Answer of ${THREADS[id].title}`).first().waitFor();
      await losesIt(app, id, [id], []);
      await app.page.getByText("This thread was deleted, or it isn't shared with you.").waitFor();
    }), TIMEOUT);
  }

  test("in a tab beside another thread: leaves the tab, and the page's own thread stays", () => run("/threads/mine", async (app) => {
    const { page, pane } = app;
    await page.locator('[data-slot="conversation-column"] [data-slot="thread-entity-chip"][data-thread-id="shared"]').first().click();
    await pane.getByText("Answer of SECRET plan").waitFor();
    await losesIt(app, "shared", ["mine", "shared"], ["mine"]);
    await pane.getByText("This thread is unavailable").waitFor();
    expect(await page.getByText("Question to My own work").first().isVisible()).toBe(true);
  }), TIMEOUT);

  test("saved on disk while another thread is open: the copy goes, and opening it shows nothing of it", () => run("/threads/shared", async (app) => {
    const { page } = app;
    expect(await until(app.saved, ["shared"])).toEqual(["shared"]);
    await page.goto("https://fixture.invalid/threads/mine");
    await page.getByText("Question to My own work").first().waitFor();
    expect(await until(app.saved, ["mine", "shared"])).toEqual(["mine", "shared"]);
    app.lose("shared");
    expect(await until(app.saved, ["mine"])).toEqual(["mine"]);
    // The next read still hangs, so the only thing that could be drawn is the copy.
    await page.goto("https://fixture.invalid/threads/shared");
    await page.locator('[data-slot="thread-page"]').waitFor();
    const shown = new Set();
    for (let i = 0; i < 20; i++) {
      for (const text of await app.secrets()) shown.add(text);
      await page.waitForTimeout(50);
    }
    expect([...shown]).toEqual([]);
  }), TIMEOUT);

  test("an ordinary change takes nothing away", () => run("/threads/shared", async (app) => {
    await app.page.getByText("Answer of SECRET plan").first().waitFor();
    expect(await until(app.saved, ["shared"])).toEqual(["shared"]);
    app.rename("shared", "SECRET plan two");
    await app.page.getByText("SECRET plan two", { exact: true }).first().waitFor();
    // Longer than the wait for the next read: the conversation is still there after it.
    await app.page.waitForTimeout(1_200);
    expect(await app.page.getByText("Question to SECRET plan").first().isVisible()).toBe(true);
    expect(await app.saved()).toEqual(["shared"]);
  }), TIMEOUT);
});
