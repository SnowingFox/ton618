import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium, iso, mountChat, shell, text, turn } from "./chat-motion-browser.mjs";

// TON-459: a provider that asks for a long wait is one quiet line with the time and Stop, in a thread and in a captain's chat.
// Real transcript, real CSS, real Chromium. SHOTS=<folder> also saves pictures.

const LINE = '[data-slot="notice"][data-wait="model"]';
let browser;
let script;
let css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture(), buildAppCss()]);
  browser = await chromium.launch();
}, 180_000);
afterAll(async () => {
  await browser?.close();
});

/** A turn that has said and done something, and now waits. */
async function open({ chat = false, reader = false, seconds = 600, width = 900, stop } = {}) {
  const page = await mountChat(browser, { script, css, width, height: 520 });
  const cancels = [];
  await page.context().route("**/cancel", (route) => {
    cancels.push(new URL(route.request().url()).pathname);
    return route.fulfill(stop ?? { status: 204 });
  });
  await page.evaluate(([chat, reader]) => { if (!chat) window.fixture.asCrewThread(); if (reader) window.fixture.asReader(); }, [chat, reader]);
  const live = turn("lv", "Tidy up the imports", { status: "running", completedAt: undefined, startedAt: iso(40_000) });
  await page.evaluate(([turns, blocks]) => window.fixture.hydrate(turns, blocks, "lv"), [[live], [text("lv", 1, "I'll look at the files first."), shell("lv", 2, "ls packages")]]);
  await wait(page, seconds);
  return { page, cancels };
}

const wait = (page, seconds) =>
  page.evaluate((s) => window.fixture.event({ type: "turn_retrying", turnId: "lv", errorStatus: 429, message: "Rate limited by the model provider", retryAfterMs: s * 1000, retryAt: new Date(Date.now() + s * 1000).toISOString() }), seconds);
const said = (page) => page.locator(LINE).innerText();

async function shots(page, name) {
  if (!process.env.SHOTS) return;
  for (const [look, width] of [["light", 900], ["dark", 900], ["phone", 390]]) {
    await page.setViewportSize({ width, height: 520 });
    await page.evaluate((dark) => document.documentElement.classList.toggle("dark", dark), look === "dark");
    await page.waitForTimeout(300);
    await page.screenshot({ path: `${process.env.SHOTS}/${name}-${look}.png` });
  }
}

describe.skipIf(!hasChromium())("the wait a model provider asks for (TON-459)", () => {
  for (const chat of [false, true]) {
    test(`${chat ? "a chat" : "a thread"} says until when, below the work so far, and Stop ends the turn`, async () => {
      const { page, cancels } = await open({ chat });
      try {
        await page.locator(LINE).waitFor();
        expect(await said(page)).toMatch(/^The model provider asks to wait until \d{1,2}:\d{2}(\s[AP]M)?\.\s*Stop$/);
        expect(await page.locator(LINE).count()).toBe(1);
        expect(await page.locator('[data-slot="turn-retry-line"]').count()).toBe(0);
        expect(await page.locator('[data-slot="work-group-live-activity"]').count()).toBe(0); // it only waits
        const lineTop = (await page.locator(LINE).boundingBox()).y;
        const above = chat ? page.getByText("Tidy up the imports") : page.getByText(/^(Working|Ran 1 command)/).first();
        expect(lineTop).toBeGreaterThan((await above.boundingBox()).y);
        await shots(page, chat ? "chat" : "thread");
        await page.getByRole("button", { name: "Stop" }).click();
        await page.getByRole("button", { name: "Stopping" }).waitFor();
        expect(cancels).toEqual(["/api/threads/cap-1/cancel"]);
      } finally {
        await page.close();
      }
    });
  }

  test("the line goes when the model answers, before it has said a word", async () => {
    const { page } = await open();
    try {
      await page.locator(LINE).waitFor();
      await page.evaluate(() => window.fixture.event({ type: "turn_waiting", turnId: "lv", waitingOn: 0, retrying: false }));
      await page.locator(LINE).waitFor({ state: "detached" });
      await page.locator('[data-slot="work-group-live-activity"]').waitFor();
    } finally {
      await page.close();
    }
  });

  test("a short wait stays the line with the seconds, and a long one turns into it when it is over", async () => {
    const { page } = await open({ seconds: 30 });
    try {
      await page.locator('[data-slot="turn-retry-line"]').waitFor();
      expect(await page.locator(LINE).count()).toBe(0);
      await page.evaluate(() => window.fixture.event({ type: "turn_retrying", turnId: "lv", errorStatus: 429, retryAfterMs: 600_000, retryAt: new Date(Date.now() + 1500).toISOString() }));
      await page.locator(LINE).waitFor();
      await page.getByText("retrying now").waitFor();
      expect(await page.locator(LINE).count()).toBe(0);
    } finally {
      await page.close();
    }
  });

  test("somebody who may only read sees the time and no Stop", async () => {
    const { page } = await open({ reader: true });
    try {
      await page.locator(LINE).waitFor();
      expect(await said(page)).toContain("asks to wait until");
      expect(await page.getByRole("button", { name: "Stop" }).count()).toBe(0);
    } finally {
      await page.close();
    }
  });

  test("Stop can be pressed again when it didn't get through", async () => {
    const { page, cancels } = await open({ stop: { status: 500, json: { error: "boom" } } });
    try {
      await page.getByRole("button", { name: "Stop" }).click();
      await page.waitForTimeout(400);
      await page.getByRole("button", { name: "Stop", exact: true }).click();
      await page.waitForTimeout(200);
      expect(cancels.length).toBe(2);
    } finally {
      await page.close();
    }
  });
});
