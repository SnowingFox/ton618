import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";

let browser;
let script;
let css;

beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([
    buildFixture("packages/ui/components/ui/__tests__/notice.fixture.tsx"),
    buildAppCss(),
  ]);
  browser = await chromium.launch();
}, 180_000);

afterAll(() => browser?.close());

const SHOTS = process.env.NOTICE_UI_SHOTS;

async function open({ width = 1440, height = 760, dark = false } = {}) {
  const context = await browser.newContext({
    serviceWorkers: "block",
    viewport: { width, height },
    colorScheme: dark ? "dark" : "light",
    deviceScaleFactor: 2,
  });
  const page = await context.newPage();
  page.setDefaultTimeout(6000);
  await context.route("**/*", (route) => {
    const url = new URL(route.request().url());
    if (url.hostname !== "fixture.invalid") return route.abort();
    if (url.pathname === "/") {
      return route.fulfill({
        contentType: "text/html",
        body: `<!doctype html><html class="${dark ? "dark" : ""}"><link rel="stylesheet" href="/app.css"><body><div id="root"></div><script type="module" src="/fixture.js"></script></body></html>`,
      });
    }
    if (url.pathname === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (url.pathname === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    return route.abort();
  });
  await page.goto("https://fixture.invalid/");
  await page.locator('[data-case="single-line"] [data-slot="notice"]').waitFor();
  return { page, close: () => context.close() };
}

describe.skipIf(!hasChromium())("Notice & NoticeAction UI (TON-603)", () => {
  test("actions fire, details toggle cleanly, and nothing overflows on desktop or 390px phone", async () => {
    for (const [width, dark] of [[1440, false], [1440, true], [390, false]]) {
      const t = await open({ width, dark, height: width === 390 ? 900 : 760 });
      try {
        const overflow = await t.page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth);
        expect(overflow).toBe(false);

        if (SHOTS) {
          await t.page.screenshot({
            path: `${SHOTS}/${width}-${dark ? "dark" : "light"}.png`,
            fullPage: true,
          });
        }

        await t.page.getByRole("button", { name: "Retry" }).click();
        await t.page.getByRole("button", { name: "Pick another model" }).click();
        await t.page.getByRole("button", { name: "Save" }).click();
        await t.page.getByRole("button", { name: "Open project" }).click();
        expect(await t.page.locator('[data-slot="fixture-clicks"]').textContent()).toBe(
          "retry,pick-model,save,open-project",
        );

        // Collapse and re-expand details inside the same notice container.
        const detailsCase = t.page.locator('[data-case="details-expanded"]');
        const toggle = detailsCase.locator('[data-slot="notice-details-toggle"]');
        expect(await toggle.getAttribute("aria-expanded")).toBe("true");
        await toggle.click();
        expect(await toggle.getAttribute("aria-expanded")).toBe("false");
        await toggle.click();
        expect(await toggle.getAttribute("aria-expanded")).toBe("true");
      } finally {
        await t.close();
      }
    }
  }, 45_000);
});
