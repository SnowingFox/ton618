import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium, iso, mountChat, turn } from "./chat-motion-browser.mjs";

// TON-349 review v2 M9 in a real browser (real TranscriptList/TurnView, the app's compiled CSS):
// a crew-started captain turn streams through the normal live path while it runs (text visible
// after the first deltas), and folds into the compact crew update line only once it has ended.

let browser;
let script;
let css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture(), buildAppCss()]);
  browser = await chromium.launch();
});
afterAll(async () => {
  await browser?.close();
});

const crewUpdate = {
  kind: "crew_update",
  items: [{ threadId: "crew-7", threadCode: "TH-7", title: "Fix migrations", status: "completed", summary: "Merged TON-342." }],
};

describe.skipIf(!hasChromium())("crew update line while the turn is live (TON-349 M9)", () => {
  for (const [width, height] of [
    [1440, 900],
    [390, 844],
  ]) {
    test(`${width}px: two deltas are visible while live; completion folds into the line + owner bubble`, async () => {
      const page = await mountChat(browser, { script, css, width, height });
      try {
        const live = turn("cw", '[crew update]\n- TH-7 "Fix migrations" [completed] — Merged TON-342.', {
          status: "running", completedAt: undefined, startedAt: iso(3000), senderUserId: undefined, source: crewUpdate,
        });
        await page.evaluate(([t]) => window.fixture.hydrate([t], [], "cw"), [live]);
        await page.locator('[data-transcript-turn="cw"]').waitFor();

        await page.evaluate(() => {
          window.fixture.event({ type: "text_delta", turnId: "cw", blockId: "own", delta: "TON-342 merged; " });
          window.fixture.event({ type: "text_delta", turnId: "cw", blockId: "own", delta: "TON-345 is next." });
        });
        // Live: the owner-facing text streams in place, no compact line yet.
        await page.waitForFunction(() => document.body.innerText.includes("TON-342 merged"), null, { timeout: 4000 });
        expect(await page.locator('[data-slot="crew-update-row"]').count()).toBe(0);

        await page.evaluate(() => window.fixture.event({ type: "turn_completed", turnId: "cw", completedAt: new Date().toISOString(), durationMs: 4000 }));
        // Ended + qualifies: the compact line, with the owner text kept as a captain bubble.
        await page.locator('[data-slot="crew-update-row"]').waitFor({ timeout: 4000 });
        const turnText = await page.locator('[data-transcript-turn="cw"]').innerText();
        expect(turnText).toContain("TON-342 merged; TON-345 is next.");
        expect(await page.locator('[data-transcript-turn="cw"] [data-slot="chat-answer"]').count()).toBe(1);
        // The line fits the column (no horizontal overflow at either width).
        const overflow = await page.locator('[data-slot="crew-update-row"]').evaluate((el) => el.scrollWidth - el.clientWidth);
        expect(overflow).toBeLessThanOrEqual(1);
      } finally {
        await page.close();
      }
    });
  }
});
