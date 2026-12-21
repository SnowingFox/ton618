import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium, iso, mountChat, shell, turn } from "./chat-motion-browser.mjs";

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

// Review v5 M15: nothing about the crew line may take the turn (or the transcript) down with it.
const question = {
  kind: "crew_update",
  items: [{ threadId: "crew-7", threadCode: "TH-7", title: "Fix migrations", status: "question_requested", summary: "Which migration number?" }],
};
const crewTurn = () => turn("cq", '[crew update]\n- TH-7 "Fix migrations" [question_requested] — Which migration number?', { senderUserId: undefined, source: question });
const fullTurnShown = () => {
  const t = document.querySelector('[data-transcript-turn="cq"]');
  return Boolean(t?.querySelector('[data-slot="turn-view"]:not([data-crew-update])')) && !t.querySelector('[data-slot="crew-update-row"]');
};

describe.skipIf(!hasChromium())("crew update line never drops a turn (TON-349 v5 M15)", () => {
  for (const [width, height] of [
    [1440, 900],
    [390, 844],
  ]) {
    test(`${width}px: a mixed-case shell send keeps the turn, as Needs captain`, async () => {
      const page = await mountChat(browser, { script, css, width, height });
      try {
        const blocks = [shell("cq", 1, 'ton threads Tell TH-7 "hello"'), { id: "tx-cq-2", turnId: "cq", seq: 2, kind: "text", content: "[no-reply]", createdAt: iso(1000) }];
        await page.evaluate(([t, b]) => window.fixture.hydrate([t], b), [crewTurn(), blocks]);
        await page.locator('[data-transcript-turn="cq"] [data-slot="crew-update-row"]').waitFor();
        expect(await page.locator('[data-transcript-turn]').count()).toBe(1);
        expect(await page.locator('[data-slot="crew-update-label"]').getAttribute("data-label")).toBe("needs_captain");
      } finally {
        await page.close();
      }
    });

    test(`${width}px: an error while drawing the line shows the full turn instead`, async () => {
      const page = await mountChat(browser, { script, css, width, height });
      try {
        // A malformed reply payload (text that is not a string) breaks the line's preview.
        await page.route("**/crew-replies/**", (route) => route.fulfill({ json: { threadId: "crew-7", via: "tell", status: "delivered", text: { bad: true } } }));
        const record = {
          id: "rec-cq", callId: "crew-reply-cq", turnId: "cq", seq: 1, kind: "tool_call", toolName: "ton618_crew_reply", toolKind: "crew_reply",
          display: "hidden", category: "other", status: "completed", input: { threadId: "crew-7", via: "tell" }, startedAt: iso(2000), createdAt: iso(2000),
        };
        const blocks = [record, { id: "tx-cq-2", turnId: "cq", seq: 2, kind: "text", content: "[no-reply]", createdAt: iso(1000) }];
        await page.evaluate(([t, b]) => window.fixture.hydrate([t], b), [crewTurn(), blocks]);
        await page.waitForFunction(fullTurnShown, null, { timeout: 4000 });
        expect(await page.locator('[data-transcript-turn]').count()).toBe(1);
        expect(await page.locator('[data-transcript-turn="cq"]').innerText()).toContain("Crew update from");
        expect(await page.locator('[data-slot="error-boundary"]').count()).toBe(0);
      } finally {
        await page.close();
      }
    });
  }
});
