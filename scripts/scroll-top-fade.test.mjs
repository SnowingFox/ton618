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
});
afterAll(async () => {
  await browser?.close();
});

async function openChat(turnCount, patch = {}) {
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
    return route.fulfill({ json: pathname.endsWith("s") ? [] : {} });
  });
  await page.goto("https://fixture.invalid/");
  await page.waitForFunction(() => Boolean(window.fade));
  const ids = Array.from({ length: turnCount }, (_, i) => `t${i}`);
  const turns = ids.map((id, i) => turn(id, `Question ${i}`, { threadId: "th-fade", turnIndex: i }));
  const blocks = ids.map((id, i) => text(id, i + 1, "The build is green and the release is tagged. ".repeat(turnCount === 1 ? 1 : 40)));
  await page.evaluate((detail) => window.fade.hydrate(detail), { turns, blocks, totalTurns: turnCount, hasMoreTurns: false, ...patch });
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
    const page = await openChat(1);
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

  test("the fade stays at the very top while older turns are not loaded, and goes once they are", async () => {
    const page = await openChat(5, { hasMoreTurns: true, totalTurns: 9 });
    try {
      expect(await fadeAt(page, 0)).toEqual({ scrollTop: 0, opacity: 1 });
      await page.evaluate(() => window.fade.hydrate({ turns: [], blocks: [], totalTurns: 5, hasMoreTurns: false }));
      expect(await fadeAt(page, 0)).toEqual({ scrollTop: 0, opacity: 0 });
    } finally {
      await page.close();
    }
  });
});
