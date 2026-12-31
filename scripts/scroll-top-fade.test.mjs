import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import path from "node:path";
import { chromium } from "playwright";
import { appStylesheet } from "./app-stylesheet.mjs";
import { hasChromium, text, turn } from "./chat-motion-browser.mjs";

// TON-364: the fade under a chat's top bar dimmed the first message while nothing was scrolled.
// Real transcript, real CSS, real Chromium.

const VIEWS = "packages/views/thread";
let browser;
let script;
let css;
beforeAll(async () => {
  if (!hasChromium()) return;
  const out = await Bun.build({
    entrypoints: [path.resolve(import.meta.dir, "..", VIEWS, "__tests__/scroll-top-fade.fixture.tsx")],
    target: "browser",
    format: "esm",
    define: { "process.env.NODE_ENV": '"production"' },
  });
  if (!out.success) throw new AggregateError(out.logs);
  script = await out.outputs.find((file) => file.path.endsWith(".js")).text();
  css = await appStylesheet([`${VIEWS}/scroll-top-fade.tsx`, `${VIEWS}/transcript-list.tsx`, `${VIEWS}/__tests__/scroll-top-fade.fixture.tsx`]);
  browser = await chromium.launch();
}, 180_000);
afterAll(async () => {
  await browser?.close();
});

const LONG = "The build is green and the release is tagged. ".repeat(40);

/** Turns `from`..`to - 1`, each with one answer. */
function history(from, to, answer) {
  const indexes = Array.from({ length: to - from }, (_, i) => from + i);
  return {
    turns: indexes.map((i) => turn(`t${i}`, `Question ${i}`, { threadId: "th-fade", turnIndex: i })),
    blocks: indexes.map((i) => text(`t${i}`, i + 1, answer)),
  };
}

async function openChat(turnCount, { answer = LONG, from = 0, onHistory, ...patch } = {}) {
  const page = await browser.newPage({ viewport: { width: 900, height: 600 }, reducedMotion: "reduce" });
  page.setDefaultTimeout(4000);
  await page.route("**/*", (route) => {
    const { pathname } = new URL(route.request().url());
    if (pathname === "/") {
      return route.fulfill({
        contentType: "text/html",
        body: `<!doctype html><link rel="stylesheet" href="/app.css"><body class="bg-panel"><div id="root"></div><script type="module" src="/fixture.js"></script>`,
      });
    }
    if (pathname === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (pathname === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (onHistory && pathname.endsWith("/history")) return onHistory(route);
    return route.fulfill({ json: pathname.endsWith("s") ? [] : {} });
  });
  await page.goto("https://fixture.invalid/");
  await page.waitForFunction(() => Boolean(window.fade));
  const detail = { ...history(from, from + turnCount, answer), totalTurns: turnCount, hasMoreTurns: false, ...patch };
  await page.evaluate((d) => window.fade.hydrate(d), detail);
  await page.locator('[data-slot="transcript-scroll"].opacity-100').waitFor();
  await page.waitForTimeout(150);
  return page;
}

/** Scrolls to `top` (when given) and reads the painted fade two frames later. */
const fadeAt = (page, top) =>
  page.evaluate(async (y) => {
    const scroller = document.querySelector('[data-slot="transcript-scroll"]');
    if (y !== undefined) scroller.scrollTop = y;
    await new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done)));
    const fade = document.querySelector('[data-slot="transcript-top-fade"]');
    return { scrollTop: scroller.scrollTop, opacity: Number(getComputedStyle(fade).opacity) };
  }, top);

describe.skipIf(!hasChromium())("chat top fade in Chromium (TON-364)", () => {
  test("a chat with nothing scrolled has no fade", async () => {
    const page = await openChat(1, { answer: "Done." });
    try {
      expect(await fadeAt(page)).toEqual({ scrollTop: 0, opacity: 0 });
    } finally {
      await page.close();
    }
  });

  test("the fade grows in over the first pixels of scrolling, without a React render", async () => {
    const page = await openChat(5);
    try {
      // A long chat opens at its end, so the fade is on.
      expect((await fadeAt(page)).opacity).toBe(1);
      await fadeAt(page, 200);
      const renders = await page.evaluate(() => window.fade.renders());
      expect((await fadeAt(page, 12)).opacity).toBe(0.5);
      expect((await fadeAt(page, 24)).opacity).toBe(1);
      expect(await fadeAt(page, 0)).toEqual({ scrollTop: 0, opacity: 0 });
      expect(await page.evaluate(() => window.fade.renders())).toBe(renders);
    } finally {
      await page.close();
    }
  });

  test("older turns that are loading, or failed to load, put no fade over the top of a short chat", async () => {
    const held = [];
    const page = await openChat(2, {
      answer: "Done.",
      from: 6,
      totalTurns: 8,
      oldestTurnIndex: 6,
      hasMoreTurns: true,
      onHistory: (route) => void held.push(route),
    });
    const row = page.locator('[data-slot="transcript-load-earlier"]');
    const room = () => page.locator('[data-slot="transcript-scroll"]').evaluate((el) => el.scrollHeight - el.clientHeight);
    const rest = { scrollTop: 0, opacity: 0 };
    try {
      // Held: the chat is shorter than its viewport and says it is loading.
      await row.getByText("Loading earlier turns…").waitFor();
      expect(await room()).toBe(0);
      const loading = await fadeAt(page);
      // Failed: the button to try again takes that row's place.
      await held.shift().fulfill({ status: 503, json: { error: "unavailable" } });
      await row.getByText("Load earlier turns").waitFor();
      expect(await room()).toBe(0);
      expect({ loading, failed: await fadeAt(page) }).toEqual({ loading: rest, failed: rest });

      // The retry brings the page in above: the chat now scrolls, and the fade follows that.
      await row.getByText("Loading earlier turns…").waitFor();
      await held.shift().fulfill({ json: { ...history(0, 6, LONG), hasMoreTurns: false, oldestTurnIndex: 0, totalTurns: 8 } });
      await row.waitFor({ state: "detached" });
      expect((await fadeAt(page, 24)).opacity).toBe(1);
      expect(await fadeAt(page, 0)).toEqual(rest);
    } finally {
      await page.close();
    }
  });
});
