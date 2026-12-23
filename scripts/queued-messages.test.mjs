import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";

// TON-381: many or long waiting messages never take the chat away. On the real thread page in a real
// browser (HTTP and sockets mocked), the transcript and the composer stay on the screen.

let browser;
let script;
let css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture("packages/views/workspace-panel/__tests__/thread-tabs.fixture.tsx"), buildAppCss()]);
  browser = await chromium.launch();
}, 30_000);
afterAll(async () => {
  await browser?.close();
});

const at = "2026-12-22T10:00:00Z";
const lines = (name, n) => Array.from({ length: n }, (_, i) => `${name} line ${i + 1}`).join("\n");
const waiting = (id, message, patch = {}) => ({ id, threadId: "th-a", message, senderUserId: "u-me", createdAt: at, ...patch });
const agents = (n) => Array.from({ length: n }, (_, i) =>
  waiting(`q${i}`, lines(`Agent ${i}`, 3), { source: { kind: "thread", threadId: `agent-${i}`, threadCode: `TH-${i + 10}` } }));

async function open({ width, height, queue, captain = false, dark = false }) {
  const context = await browser.newContext({ viewport: { width, height }, colorScheme: dark ? "dark" : "light" });
  const thread = {
    id: "th-a", code: "TH-1", title: "Running job", workspaceId: "ws", targetId: "local", cwd: "/repo", harness: "codex", modelKey: "m", routeId: "r",
    effort: "high", status: "running", permissionMode: "default", createdByUserId: "u-me", createdAt: at, updatedAt: at, lastActivityAt: at, isCaptain: captain,
  };
  const turn = { id: "turn-1", threadId: "th-a", userMessage: "Work on release", senderUserId: "u-me", harness: "codex", modelKey: "m", routeId: "r", status: "running", startedAt: at };
  await context.routeWebSocket(/.*/, () => {});
  await context.route("**/*", (route) => {
    const p = new URL(route.request().url()).pathname;
    if (p === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (p === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (!p.startsWith("/api/")) return route.fulfill({ contentType: "text/html", body: `<!doctype html><html class="${dark ? "dark" : ""}"><link rel="stylesheet" href="/app.css"><body class="bg-panel"><div id="root"></div><script type="module" src="/fixture.js"></script></body></html>` });
    if (p === "/api/auth/me") return route.fulfill({ json: { userId: "u-me", kind: "user", role: "owner", name: "Me" } });
    if (p === "/api/threads") return route.fulfill({ json: [thread] });
    if (p === "/api/threads/th-a") return route.fulfill({ json: { thread, turns: [turn], blocks: [], latestSeq: 4, liveActive: true, activeTurnId: "turn-1", totalTurns: 1, queuedMessages: queue } });
    if (p === "/api/fleet/summary") return route.fulfill({ json: { threads: [], captains: [], totalThreads: 0, workingCount: 0 } });
    return p.endsWith("s") ? route.fulfill({ json: [] }) : route.fulfill({ status: 404, json: { code: "not_found", error: "not found", message: "not found" } });
  });
  const page = await context.newPage();
  page.setDefaultTimeout(5000);
  await page.goto(`https://fixture.invalid/${captain ? "captains" : "threads"}/th-a`);
  const chat = page.locator('[data-slot="conversation-column"]');
  const list = chat.locator('[data-slot="queued-messages-viewport"]');
  await list.waitFor();
  await page.waitForTimeout(350); // the rows' entrance
  return { context, page, chat, list, texts: chat.locator('[data-slot="queued-text"]') };
}

const shot = async (page, name) => {
  if (process.env.SHOTS) await page.screenshot({ path: `${process.env.SHOTS}/${name}.png` });
};
const height = async (locator) => (await locator.boundingBox())?.height ?? 0;

describe.skipIf(!hasChromium())("messages that wait for the running turn", () => {
  for (const [width, h] of [[1366, 768], [390, 750]]) {
    for (const dark of [false, true]) {
      test(`eight agents wait: the chat stays usable at ${width}px${dark ? ", dark" : ""}`, async () => {
        const { context, page, chat, list, texts } = await open({ width, height: h, queue: agents(8), captain: true, dark });
        try {
          await shot(page, `agents-${width}${dark ? "-dark" : ""}`);
          expect(await height(list)).toBeLessThanOrEqual(240);
          expect(await height(chat.locator('[data-slot="transcript-scroll"]').first())).toBeGreaterThan(h / 4);
          const composer = await chat.locator("textarea").boundingBox();
          expect(composer.y + composer.height).toBeLessThanOrEqual(h);
          expect(await texts.count()).toBe(8);
          // The last one is reached by scrolling inside the list, and its text can be opened.
          await texts.last().scrollIntoViewIfNeeded();
          expect(await height(texts.last())).toBeLessThan(45);
          await texts.last().click();
          expect(await texts.last().getAttribute("aria-expanded")).toBe("true");
          expect(await height(texts.last())).toBeGreaterThan(45);
          expect(await height(list)).toBeLessThanOrEqual(240);
        } finally {
          await context.close();
        }
      }, 20_000);
    }
  }

  test("a long message that could not start: two lines, all of it on a click, Withdraw in reach", async () => {
    const { context, page, chat, list, texts } = await open({ width: 1280, height: 800, queue: [waiting("q", lines("Item", 40), { startError: "Device offline" })] });
    try {
      const text = texts.first();
      expect(await height(text)).toBeLessThan(45);
      await text.focus();
      await page.keyboard.press("Enter");
      expect(await height(text)).toBeGreaterThan(400);
      await shot(page, "long-open");
      expect(await height(list)).toBeLessThanOrEqual(240);
      expect(await height(chat.locator('[data-slot="transcript-scroll"]').first())).toBeGreaterThan(200);
      expect(await chat.getByRole("button", { name: "Withdraw this message" }).count()).toBe(1);
      await text.click({ position: { x: 5, y: 5 } });
      expect(await height(text)).toBeLessThan(45);
    } finally {
      await context.close();
    }
  }, 20_000);

  test("a short message is plain text, and the list is only as high as it needs to be", async () => {
    const { context, page, list, texts } = await open({ width: 1280, height: 800, queue: [waiting("q", "Also run the tests")] });
    try {
      await shot(page, "short");
      expect(await texts.first().getAttribute("role")).toBeNull();
      expect(await height(list)).toBeLessThan(80);
    } finally {
      await context.close();
    }
  }, 20_000);
});
