import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium, iso, mountChat, shell, turn } from "./chat-motion-browser.mjs";

// TON-349 M9 in a real browser (real TranscriptList/TurnView, the app's compiled CSS):
// a crew-started captain turn streams through the normal live path while it runs (text visible
// after the first deltas) and keeps only what the captain wrote once it has ended (TON-357).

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

const crewUpdate = {
  kind: "crew_update",
  items: [{ threadId: "crew-7", threadCode: "TH-7", title: "Fix migrations", status: "completed", summary: "Merged TON-342." }],
};

describe.skipIf(!hasChromium())("a crew-started turn while it is live (TON-349 M9)", () => {
  for (const [width, height] of [
    [1440, 900],
    [390, 844],
  ]) {
    test(`${width}px: two deltas are visible while live; completion keeps just the owner bubble`, async () => {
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
        // Live: the owner-facing text streams in place.
        await page.waitForFunction(() => document.body.innerText.includes("TON-342 merged"), null, { timeout: 4000 });

        await page.evaluate(() => window.fixture.event({ type: "turn_completed", turnId: "cw", completedAt: new Date().toISOString(), durationMs: 4000 }));
        // Ended: the owner text stays a captain bubble, with no crew line above it (TON-357).
        await page.waitForTimeout(400);
        const turnText = await page.locator('[data-transcript-turn="cw"]').innerText();
        expect(turnText).toContain("TON-342 merged; TON-345 is next.");
        expect(await page.locator('[data-transcript-turn="cw"] [data-slot="chat-answer"]').count()).toBe(1);
        expect(await page.locator('[data-slot="inbound-message"]').count()).toBe(0);
      } finally {
        await page.close();
      }
    });
  }
});

// TON-496: a crew that failed has a line only when the captain's turn ends without having dealt with it.
describe.skipIf(!hasChromium())("a failed crew in a real browser (TON-496)", () => {
  const failed = { kind: "crew_update", items: [{ threadId: "crew-7", threadCode: "TH-7", title: "Fix migrations", status: "failed", summary: "Out of credits." }] };
  for (const [width, height] of [
    [1440, 900],
    [390, 844],
  ]) {
    for (const [how, text, rows] of [["with [no-reply]: nothing at any time", "[no-reply]", 0], ["without a word: one quiet line", "", 1]]) {
      test(`${width}px: the turn ends ${how}`, async () => {
        const page = await mountChat(browser, { script, css, width, height });
        try {
          const live = turn("cf", '[crew update]\n- TH-7 "Fix migrations" [failed]', { status: "running", completedAt: undefined, startedAt: iso(3000), senderUserId: undefined, source: failed });
          await page.evaluate(([t]) => window.fixture.hydrate([t], [], "cf"), [live]);
          await page.locator('[data-transcript-turn="cf"]').waitFor();
          await page.evaluate(() => {
            window.most = 0;
            const count = () => { window.most = Math.max(window.most, document.querySelectorAll('[data-slot="inbound-message"]').length); requestAnimationFrame(count); };
            count();
          });
          await page.evaluate((delta) => delta && window.fixture.event({ type: "text_delta", turnId: "cf", blockId: "own", delta }), text);
          await page.waitForTimeout(300);
          expect(await page.evaluate(() => window.most)).toBe(0);
          await page.evaluate(() => window.fixture.event({ type: "turn_completed", turnId: "cf", completedAt: new Date().toISOString(), durationMs: 4000 }));
          await page.waitForTimeout(500);
          expect(await page.evaluate(() => window.most)).toBe(rows);
          const line = page.locator('[data-transcript-turn="cf"] [data-slot="inbound-message"]');
          expect(await line.count()).toBe(rows);
          if (rows) {
            expect(await line.innerText()).toContain("failed");
            expect((await line.boundingBox()).height).toBeLessThan(32);
          }
          expect(await page.locator('[data-slot^="crew-update"]').count()).toBe(0);
        } finally {
          await page.close();
        }
      });
    }

    test(`${width}px: in a large batch every crew can be read, the ones that need a look first`, async () => {
      const page = await mountChat(browser, { script, css, width, height });
      try {
        const item = (n, status) => ({ threadId: `crew-${n}`, threadCode: `TH-28${n}`, title: `Work ${n}`, status });
        const source = { kind: "crew_update", items: [item(10, "completed"), item(11, "completed"), item(12, "completed"), item(13, "completed"), item(14, "question_requested"), item(15, "failed")] };
        await page.evaluate(([t]) => window.fixture.hydrate([t], []), [turn("cb", "[crew update]", { senderUserId: undefined, source })]);
        const items = page.locator('[data-transcript-turn="cb"] [data-slot="inbound-crew"] > span');
        await items.first().waitFor();
        const texts = await items.allInnerTexts();
        expect(texts.map((t) => t.replace(/\s+/g, " ").trim())).toEqual(["TH-2814 question requested", "TH-2815 failed", "TH-2810", "TH-2811", "TH-2812", "TH-2813"]);
        // Nothing is cut off: every one lies within each box around it.
        const cut = await items.evaluateAll((els) => els.filter((el) => {
          const r = el.getBoundingClientRect();
          for (let up = el.parentElement; up && up !== document.body; up = up.parentElement) {
            const box = up.getBoundingClientRect();
            if (getComputedStyle(up).overflowX !== "visible" && (r.left < box.left - 1 || r.right > box.right + 1)) return true;
          }
          return r.left < 0 || r.right > innerWidth;
        }).length);
        expect(cut).toBe(0);
      } finally {
        await page.close();
      }
    });
  }
});
