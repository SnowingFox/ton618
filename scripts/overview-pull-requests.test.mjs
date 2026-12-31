import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";

// TON-485 on the real captain page in a real browser (HTTP and sockets mocked): the pull requests come from GitHub
// and take seconds. The rest of the Overview doesn't wait for them, and nothing jumps when they are there.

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

const at = new Date(Date.now() - 600_000).toISOString();
const cap = { id: "cap", code: "TH-4", title: "Atlas", isCaptain: true, workspaceId: "ws", targetId: "local", cwd: "/repo", harness: "claude-code", modelKey: "m", routeId: "r", effort: "high", status: "idle", permissionMode: "default", createdByUserId: "u-me", createdAt: at, updatedAt: at, lastActivityAt: at };
const pull = (number) => ({ number, title: `Change ${number}`, url: `https://example.org/pull/${number}`, state: "open", additions: 3, deletions: 1, updatedAt: at });
const five = [1, 2, 3, 4, 5].map(pull);

/** The captain's page. `answer()` lets the held list of pull requests go. */
async function open(context, prs, { status = 200 } = {}) {
  const page = await context.newPage();
  page.setDefaultTimeout(8000);
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  let answer;
  const held = new Promise((resolve) => { answer = resolve; });
  await page.routeWebSocket(/.*/, () => {});
  await page.route("**/*", async (route) => {
    const p = new URL(route.request().url()).pathname;
    if (p === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (p === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (!p.startsWith("/api/")) return route.fulfill({ contentType: "text/html", body: `<!doctype html><link rel="stylesheet" href="/app.css"><body class="bg-panel"><div id="root"></div><script type="module" src="/fixture.js"></script></body>` });
    if (p === "/api/auth/me") return route.fulfill({ json: { userId: "u-me", kind: "user", role: "owner", name: "Me" } });
    if (p === "/api/threads") return route.fulfill({ json: [cap] });
    if (p === "/api/threads/cap") return route.fulfill({ json: { thread: cap, latestSeq: 5, totalTurns: 0, liveActive: false, turns: [], blocks: [] } });
    if (p === "/api/bots/cap/prs") {
      await held;
      return route.fulfill(status === 200 ? { json: { pullRequests: prs } } : { status, json: { message: "Unavailable" } }).catch(() => {});
    }
    if (p === "/api/captains/cap/crew" || p === "/api/outcomes") return route.fulfill({ json: [] });
    if (p === "/api/bots/cap/integrations") return route.fulfill({ json: { providers: [] } });
    if (p === "/api/captains/cap/memory") return route.fulfill({ json: { entries: [], counts: { active: 0 } } });
    if (p === "/api/drive/cap/summary") return route.fulfill({ json: { fileCount: 0, folderCount: 0, recent: [] } });
    if (p === "/api/fleet/summary") return route.fulfill({ json: { threads: [], captains: [], totalThreads: 0, workingCount: 0 } });
    return p.endsWith("s") ? route.fulfill({ json: [] }) : route.fulfill({ status: 404, json: { code: "not_found", error: "not found", message: "not found" } });
  });
  await page.goto("https://fixture.invalid/captains/cap");
  const overview = page.locator('[data-slot="bot-overview"]');
  // Everything but the pull requests is there while GitHub has not answered.
  for (const text of ["Nothing in progress.", "No crew threads yet. Spawn one or recruit an existing thread.", "No saved memories yet."]) await overview.getByText(text).waitFor();
  expect(await page.locator('[data-slot="bot-overview-skeleton"]').count()).toBe(0);
  expect(await overview.locator('[data-slot="pr-stacks-skeleton"]').count()).toBe(1);
  return { page, overview, errors, answer, below: overview.getByText("No saved memories yet.") };
}

/** Where `below` stands in every painted frame, from now until 700 ms after the list is there. */
async function positions({ page, overview, answer, below }, there) {
  await below.evaluate((el) => {
    window.tops = [];
    const read = () => { window.tops.push(Math.round(el.getBoundingClientRect().top * 10) / 10); window.reading = requestAnimationFrame(read); };
    read();
  });
  await page.waitForTimeout(100);
  answer();
  await overview.getByText(there, { exact: true }).waitFor();
  await page.waitForTimeout(700);
  return page.evaluate(() => { cancelAnimationFrame(window.reading); return window.tops; });
}
const steps = (tops) => tops.slice(1).map((top, i) => Math.abs(top - tops[i]));

describe.skipIf(!hasChromium())("the pull requests of the Overview (TON-485)", () => {
  test("load alone, and open their space smoothly; the next time nothing moves at all", async () => {
    const context = await browser.newContext({ viewport: { width: 1440, height: 1100 } });
    try {
      const first = await open(context, five);
      const tops = await positions(first, "Change 5");
      const way = Math.abs(tops.at(-1) - tops[0]);
      expect(way).toBeGreaterThan(60); // three placeholder rows, five pull requests
      expect(Math.max(...steps(tops))).toBeLessThan(way * 0.6);
      expect(await first.overview.locator('[data-section="pull-requests"] [data-slot="pr-stack-row"]').count()).toBe(5);
      expect(first.errors).toEqual([]);
      await first.page.close();

      const second = await open(context, five);
      expect(Math.max(...steps(await positions(second, "Change 5")))).toBeLessThan(0.5);
      expect(second.errors).toEqual([]);
    } finally {
      await context.close();
    }
  }, 40_000);

  test("say that there are none, or that they could not be read, in their own place", async () => {
    for (const [prs, options, there] of [[[], {}, "No recent pull requests"], [[], { status: 500 }, "Retry"]]) {
      const context = await browser.newContext({ viewport: { width: 1440, height: 1100 } });
      try {
        const app = await open(context, prs, options);
        const tops = await positions(app, there);
        expect(Math.max(...steps(tops))).toBeLessThan(Math.max(1, Math.abs(tops.at(-1) - tops[0]) * 0.6));
        expect(await app.overview.getByText("Nothing in progress.").count()).toBe(1);
        expect(app.errors).toEqual([]);
      } finally {
        await context.close();
      }
    }
  }, 40_000);
});
