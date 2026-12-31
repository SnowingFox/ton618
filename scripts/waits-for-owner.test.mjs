import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium, mountChat, text, turn } from "./chat-motion-browser.mjs";

// TON-499 in a real browser: something that another person set off waits for the captain's owner. One quiet line at the
// end of the chat, and "Read now" sends the owner's own message.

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

const bobs = { id: "n1", kind: "crew_update", threadCode: "TH-12", status: "completed", personName: "Bob" };

describe.skipIf(!hasChromium())("what waits for the captain's owner (TON-499)", () => {
  for (const [width, height, theme] of [[1440, 900, "light"], [1440, 900, "dark"], [390, 844, "light"]]) {
    test(`${width}px ${theme}: one line, and Read now sends a message of the owner`, async () => {
      let sent;
      const onSend = (route) => {
        sent = route.request().postDataJSON();
        return route.fulfill({ status: 201, json: turn("real", sent.message, { status: "running", completedAt: undefined }) });
      };
      const page = await mountChat(browser, { script, css, width, height, onSend });
      try {
        if (theme === "dark") await page.evaluate(() => document.documentElement.classList.add("dark"));
        await page.evaluate(([t, b]) => window.fixture.hydrate(t, b), [[turn("q", "How is the release going?")], [text("q", 1, "Both crews are at work. I'll sum up when they are done.")]]);
        const line = page.locator('[data-slot="waits-for-owner-line"]');
        expect(await line.count()).toBe(0);
        await page.evaluate((items) => window.fixture.waits(items), [bobs]);
        await line.waitFor();
        expect(await line.innerText()).toMatch(/^1 update waiting\s*Read now$/);
        await line.locator('[data-slot="hint"]').hover();
        await page.getByText("Bob's crew TH-12 is done. It is read with your next message.").waitFor();
        await page.mouse.move(0, 0);
        const box = await line.boundingBox();
        expect(box.x).toBeGreaterThanOrEqual(0);
        expect(box.x + box.width).toBeLessThanOrEqual(width);
        await page.waitForTimeout(500);
        if (process.env.SHOTS) await page.screenshot({ path: `${process.env.SHOTS}/waits-${width}-${theme}.png` });

        await line.getByRole("button", { name: "Read now" }).click();
        await page.getByText("Read what is waiting for you.").waitFor();
        await line.waitFor({ state: "detached" });
        expect([sent.message, sent.intent]).toEqual(["Read what is waiting for you.", "read_waiting"]);
      } finally {
        await page.close();
      }
    });
  }

  test("before the first turn too, and a refused Read now leaves the person's draft alone", async () => {
    const onSend = (route) => route.fulfill({ status: 503, json: { error: { code: "unavailable", message: "try again later" } } });
    const page = await mountChat(browser, { script, css, onSend });
    try {
      await page.evaluate(([items]) => {
        window.fixture.hydrate([], []);
        window.fixture.waits(items);
        window.fixture.draft("half a sentence");
      }, [[bobs]]);
      const line = page.locator('[data-slot="waits-for-owner-line"]');
      await line.waitFor();
      await page.getByText("No messages in this thread yet.").waitFor();
      if (process.env.SHOTS) await page.screenshot({ path: `${process.env.SHOTS}/waits-empty.png` });
      const refused = page.waitForResponse((r) => r.status() === 503);
      await line.getByRole("button", { name: "Read now" }).click();
      await refused;
      await line.waitFor();
      await page.waitForTimeout(300);
      expect(await page.evaluate(() => window.fixture.draft())).toBe("half a sentence");
    } finally {
      await page.close();
    }
  });
});
