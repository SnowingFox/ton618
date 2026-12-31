import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";

// TON-357, review of #321: a crew chip follows the same rule as every other link to a crew thread,
// and a thread the viewer can't load says so instead of looking like a new, empty side thread.

let browser;
let script;
let css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture("packages/views/workspace-panel/__tests__/crew-pane.fixture.tsx"), buildAppCss()]);
  browser = await chromium.launch();
}, 180_000);
afterAll(async () => {
  await browser?.close();
});

async function open(width, detail) {
  const context = await browser.newContext({ viewport: { width, height: 800 } });
  const page = await context.newPage();
  page.setDefaultTimeout(4000);
  page.on("close", () => void context.close().catch(() => undefined));
  await context.route("**/*", (route) => {
    const { pathname } = new URL(route.request().url());
    if (pathname === "/") return route.fulfill({ contentType: "text/html", body: `<!doctype html><link rel="stylesheet" href="/app.css"><body class="bg-panel"><div id="root"></div><script type="module" src="/fixture.js"></script></body>` });
    if (pathname === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (pathname === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (pathname === "/api/auth/me") return route.fulfill({ json: { userId: "u-me", kind: "user", role: "owner", name: "Me" } });
    if (pathname === "/api/threads/crew-7") return route.fulfill(detail);
    return route.fulfill({ json: pathname.endsWith("s") ? [] : {} });
  });
  await page.goto("https://fixture.invalid/");
  await page.waitForFunction(() => Boolean(window.crewPane));
  return page;
}
const thread = { id: "crew-7", code: "TH-7", title: "Fix migrations", captainId: "cap-1", harness: "claude-code", modelKey: "m", routeId: "r", targetId: "t", cwd: "/", status: "idle" };
const loaded = { json: { thread, turns: [], blocks: [], latestSeq: 0, totalTurns: 0 } };

describe.skipIf(!hasChromium())("crew threads from the captain's page (TON-357)", () => {
  test("a crew chip opens the pane on a wide window and the full page on a phone", async () => {
    for (const [width, pane, path] of [[1440, "crew-7", []], [390, null, ["/threads/crew-7"]]]) {
      const page = await open(width, loaded);
      try {
        await page.getByText("Fix migrations").first().click();
        expect(await page.evaluate(() => ({ opened: window.crewPane.opened(), pushed: window.crewPane.pushed }))).toEqual({ opened: pane, pushed: path });
      } finally {
        await page.close();
      }
    }
  });

  for (const status of [404, 403]) {
    test(`a crew thread that answers ${status} is unavailable, with no composer`, async () => {
      const page = await open(1440, { status, json: { code: "not_found", error: "thread not found", message: "thread not found" } });
      try {
        await page.getByText("This thread is unavailable").waitFor();
        await page.waitForTimeout(400); // The socket has reported its status by now.
        const pane = page.locator('[data-slot="side-thread-view"]');
        const shown = await pane.innerText();
        expect(shown).toContain("This thread is unavailable");
        expect(shown).not.toMatch(/Ask about the main thread|Side thread of|No messages yet/);
        expect(await pane.locator('textarea, [contenteditable="true"]').count()).toBe(0);
      } finally {
        await page.close();
      }
    });
  }

  test("a thread that failed to load for another reason shows that error", async () => {
    const page = await open(1440, { status: 500, json: { code: "internal", error: "database is starting", message: "database is starting" } });
    try {
      await page.getByText("Couldn't load this thread").waitFor();
      await page.waitForTimeout(400);
      const shown = await page.locator('[data-slot="side-thread-view"]').innerText();
      expect(shown).toContain("database is starting");
      expect(shown).not.toContain("Ask about the main thread");
    } finally {
      await page.close();
    }
  });

  test("a crew thread with no messages keeps its own empty state and composer", async () => {
    const page = await open(1440, loaded);
    try {
      await page.getByText("No messages yet").waitFor();
      expect(await page.locator('[data-slot="side-thread-view"]').locator('textarea, [contenteditable="true"]').count()).toBeGreaterThan(0);
    } finally {
      await page.close();
    }
  });
});
