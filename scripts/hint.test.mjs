import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";

// An explanation that doesn't stand on the page (TON-535), with a mouse, the keyboard and a finger.
let browser, script, css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture("packages/ui/__tests__/hint.fixture.tsx"), buildAppCss()]);
  browser = await chromium.launch();
}, 180_000);
afterAll(() => browser?.close());

async function open(touch) {
  const context = await browser.newContext({ viewport: { width: 500, height: 500 }, hasTouch: touch, isMobile: touch, reducedMotion: "reduce" });
  const page = await context.newPage();
  page.setDefaultTimeout(4000);
  await page.route("**/*", (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (path === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    return route.fulfill({ contentType: "text/html", body: '<!doctype html><meta name="viewport" content="width=device-width"><link rel="stylesheet" href="/app.css"><div id="root"></div><script type="module" src="/fixture.js"></script>' });
  });
  await page.goto("https://fixture.invalid/");
  const word = page.locator('[data-slot="hint"]', { hasText: "Allow private threads" });
  await word.waitFor();
  return { page, word, tip: page.getByText("Only its creator sees a private thread"), close: () => context.close() };
}

describe.skipIf(!hasChromium())("Hint", () => {
  test("a mouse: nothing stands on the page, hovering shows it, leaving hides it", async () => {
    const t = await open(false);
    expect([await t.tip.count(), await t.word.locator("svg").isVisible()]).toEqual([0, false]);
    await t.word.hover();
    await t.tip.waitFor();
    await t.page.mouse.move(490, 490);
    await t.tip.waitFor({ state: "detached" });
    await t.close();
  }, 20_000);

  test("the keyboard: focus shows it, Escape hides it", async () => {
    const t = await open(false);
    await t.page.keyboard.press("Tab");
    await t.tip.waitFor();
    await t.page.keyboard.press("Escape");
    await t.tip.waitFor({ state: "detached" });
    await t.close();
  }, 20_000);

  test("a finger: an \"i\" says that there is more, a tap shows it, the next one hides it, and so does a tap elsewhere", async () => {
    const t = await open(true);
    expect(await t.word.locator("svg").isVisible()).toBe(true);
    for (let i = 0; i < 2; i++) {
      await t.word.tap();
      await t.tip.waitFor();
      await t.page.waitForTimeout(300);
      expect(await t.tip.count()).toBe(1); // it stays until the next tap
      await t.word.tap();
      await t.tip.waitFor({ state: "detached" });
    }
    await t.word.tap();
    await t.tip.waitFor();
    await t.page.getByText("elsewhere").tap();
    await t.tip.waitFor({ state: "detached" });
    await t.close();
  }, 20_000);

  test("in a label a tap on it explains, and doesn't tick the box", async () => {
    const t = await open(true);
    await t.page.locator('[data-slot="hint"]', { hasText: "Threads" }).last().tap();
    await t.page.getByText("Start threads and send messages").waitFor();
    expect(await t.page.getByRole("checkbox").isChecked()).toBe(false);
    await t.close();
  }, 20_000);

  test("after a finger the keyboard still shows it", async () => {
    const t = await open(true);
    await t.word.tap();
    await t.tip.waitFor();
    await t.page.keyboard.press("Tab");
    await t.tip.waitFor({ state: "detached" });
    await t.page.keyboard.press("Shift+Tab");
    await t.tip.waitFor();
    await t.close();
  }, 20_000);
});
