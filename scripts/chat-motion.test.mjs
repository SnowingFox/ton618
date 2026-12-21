import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium, iso, mountChat, shell, text, turn } from "./chat-motion-browser.mjs";

// TON-335 review (TH-2783, reports/ton-335-review.md) in a real browser with the app's compiled
// CSS and the real transcript: M1 a send's entrance belongs to that send only (history keeps its
// DOM and an open edit draft; equal-text sends each enter); M2 Working and the reply never stack
// during the handoff; L1 streaming growth keeps easing at a fixed width.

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

const running = (id, msg, patch = {}) => turn(id, msg, { status: "running", completedAt: undefined, startedAt: iso(500), ...patch });

/** Rows with a running send entrance (height animation on the wrapper). */
const enteringRows = (page) =>
  page.evaluate(() =>
    [...document.querySelectorAll('[data-slot="chat-send-enter"]')]
      .filter((el) => el.getAnimations().some((a) => a.playState === "running"))
      .map((el) => el.closest("[data-transcript-turn]")?.getAttribute("data-transcript-turn")),
  );

describe.skipIf(!hasChromium())("chat motion in Chromium (TON-335 review)", () => {
  test("M1: a send enters once, by its own id; equal-text history never re-enters or remounts", async () => {
    const page = await mountChat(browser, { script, css });
    try {
      // History: a teammate and I both said "OK" before.
      await page.evaluate(
        ([turns, blocks]) => window.fixture.hydrate(turns, blocks),
        [
          [
            turn("h-ana", "OK", { senderUserId: "u-ana", startedAt: iso(900_000) }),
            turn("h-me", "OK", { startedAt: iso(800_000) }),
          ],
          [text("h-ana", 1, "Noted."), text("h-me", 2, "Done.")],
        ],
      );
      const anaRow = page.locator('[data-transcript-turn="h-ana"]');
      await anaRow.waitFor();
      await page.evaluate(() => {
        window.__anaNode = document.querySelector('[data-transcript-turn="h-ana"] [data-slot="chat-human-message"]');
      });
      // Open Edit on my earlier "OK" and type an unsaved draft.
      await page.locator('[data-transcript-turn="h-me"] [data-slot="user-message"]').dblclick();
      const editor = page.locator('[data-transcript-turn="h-me"] textarea');
      await editor.waitFor();
      await editor.fill("OK, but wait for CI");

      // Send "OK" again: optimistic, then confirmed, with a history refetch in between.
      await page.evaluate((t) => window.fixture.addOptimistic(t), running("optimistic-a", "OK", { startedAt: iso(0) }));
      await page.waitForTimeout(30);
      expect(await enteringRows(page)).toEqual(["optimistic-a"]);
      await page.evaluate(
        ([real, turns, blocks]) => {
          window.fixture.replaceOptimistic("optimistic-a", real);
          window.fixture.hydrate(turns, blocks, real.id);
        },
        [
          running("real-a", "OK", { startedAt: iso(0) }),
          [
            turn("h-ana", "OK", { senderUserId: "u-ana", startedAt: iso(900_000) }),
            turn("h-me", "OK", { startedAt: iso(800_000) }),
            running("real-a", "OK", { startedAt: iso(0) }),
          ],
          [text("h-ana", 1, "Noted."), text("h-me", 2, "Done.")],
        ],
      );
      await page.waitForTimeout(30);
      // Only the new send is entering (it resumed, it did not restart); history never animates.
      expect(await enteringRows(page)).toEqual(["real-a"]);
      // The teammate's row kept its DOM node and my open draft survived the swap and refetch.
      expect(await page.evaluate(() => window.__anaNode?.isConnected)).toBe(true);
      expect(await editor.inputValue()).toBe("OK, but wait for CI");

      // A second identical send 255ms later gets its own entrance.
      await page.waitForTimeout(255);
      await page.evaluate((t) => window.fixture.addOptimistic(t), running("optimistic-b", "OK", { startedAt: iso(0) }));
      await page.waitForTimeout(30);
      expect(await enteringRows(page)).toEqual(["optimistic-b"]);
      // And two equal attachment-only sends inside 200ms each enter on their own.
      await page.waitForTimeout(400);
      const att = [{ id: "f1", kind: "image", name: "a.png", mimeType: "image/png", size: 10 }];
      await page.evaluate(
        ([a, b]) => {
          window.fixture.addOptimistic(a);
          window.fixture.addOptimistic(b);
        },
        [running("optimistic-c", "", { attachments: att, startedAt: iso(0) }), running("optimistic-d", "", { attachments: att, startedAt: iso(0) })],
      );
      await page.waitForTimeout(30);
      expect((await enteringRows(page)).sort()).toEqual(["optimistic-c", "optimistic-d"]);
    } finally {
      await page.close();
    }
  });

  for (const [label, width, expand] of [
    ["collapsed at 1440", 1440, false],
    ["expanded at 390", 390, true],
  ]) {
    test(`M2: Working → reply shows one live state with no overshoot (${label})`, async () => {
      const page = await mountChat(browser, { script, css, width, height: 844 });
      try {
        const live = [shell("lv", 1, "git fetch"), shell("lv", 2, "bun test"), shell("lv", 3, "bun run typecheck"), shell("lv", 4, "ls", "running")];
        await page.evaluate(
          ([turns, blocks]) => window.fixture.hydrate(turns, blocks, "lv"),
          [[turn("h1", "Earlier"), running("lv", "Double-check before we merge.")], [text("h1", 1, "Earlier answer."), ...live]],
        );
        await page.locator('[data-slot="chat-working-summary"]').waitFor();
        if (expand) {
          await page.locator('[data-slot="chat-working-summary"] [aria-expanded]').first().click();
          await page.locator('[data-slot="chat-working-trace"]').waitFor();
          await page.waitForTimeout(350);
        }
        const turnBox = () => page.locator('[data-transcript-turn="lv"]').boundingBox();
        const before = (await turnBox()).height;
        // Sample every frame: how many live states are visible, and the turn's height.
        await page.evaluate(() => {
          window.__samples = [];
          const visible = (el) => {
            if (!el) return false;
            const r = el.getBoundingClientRect();
            if (r.height < 1) return false;
            let o = 1;
            for (let n = el; n && n !== document.body; n = n.parentElement) o *= Number(getComputedStyle(n).opacity);
            return o > 0.02;
          };
          const tick = () => {
            const turnEl = document.querySelector('[data-transcript-turn="lv"]');
            const working = document.querySelector('[data-transcript-turn="lv"] [data-slot="chat-working-summary"]');
            const answer = document.querySelector('[data-transcript-turn="lv"] [data-slot="chat-answer"]');
            window.__samples.push({ h: turnEl.getBoundingClientRect().height, both: visible(working) && visible(answer) });
            if (window.__samples.length < 45) requestAnimationFrame(tick);
          };
          requestAnimationFrame(tick);
        });
        await page.evaluate(() => {
          window.fixture.event({ type: "tool_call_completed", turnId: "lv", callId: "c-lv-4", output: "ok" });
          window.fixture.event({ type: "text_delta", turnId: "lv", blockId: "final", delta: "Everything checks out. The storage fixes are isolated per test and both suites pass with -race." });
          window.fixture.event({ type: "turn_completed", turnId: "lv", completedAt: new Date().toISOString(), durationMs: 120000 });
        });
        await page.waitForFunction(() => window.__samples.length >= 45, null, { timeout: 3000 });
        await page.waitForTimeout(300);
        const after = (await turnBox()).height;
        const samples = await page.evaluate(() => window.__samples);
        expect(samples.filter((s) => s.both)).toEqual([]);
        const hi = Math.max(before, after) + 1;
        const lo = Math.min(before, after) - 1;
        expect(samples.filter((s) => s.h > hi || s.h < lo).map((s) => Math.round(s.h))).toEqual([]);
      } finally {
        await page.close();
      }
    });
  }

  test("M2: under reduced motion the swap is immediate", async () => {
    const page = await mountChat(browser, { script, css, reducedMotion: "reduce" });
    try {
      await page.evaluate(
        ([turns, blocks]) => window.fixture.hydrate(turns, blocks, "lv"),
        [[running("lv", "Check")], [shell("lv", 1, "bun test", "running")]],
      );
      await page.locator('[data-slot="chat-working-summary"]').waitFor();
      await page.evaluate(() => {
        window.fixture.event({ type: "text_delta", turnId: "lv", blockId: "final", delta: "All good." });
        window.fixture.event({ type: "turn_completed", turnId: "lv", completedAt: new Date().toISOString() });
      });
      await page.waitForTimeout(40);
      expect(await page.locator('[data-slot="chat-working-summary"]').count()).toBe(0);
      expect(await page.locator('[data-slot="chat-answer"]').count()).toBe(1);
    } finally {
      await page.close();
    }
  });

  test("L1: streaming growth eases at a fixed width; a real resize settles at once", async () => {
    const page = await mountChat(browser, { script, css, width: 390, height: 844 });
    try {
      await page.evaluate(
        ([turns, blocks]) => window.fixture.hydrate(turns, blocks, "lv"),
        [[running("lv", "Go")], [text("lv", 1, "Everything checks out so far: the storage fixes", { streaming: true })]],
      );
      const bubble = page.locator('[data-slot="chat-answer"]');
      await bubble.waitFor();
      await page.waitForTimeout(400);
      await page.evaluate(() => {
        window.__tx = [];
        window.__h = [];
        const el = document.querySelector('[data-slot="chat-answer"]');
        for (const type of ["transitionrun", "transitionend", "transitioncancel"]) {
          el.addEventListener(type, (e) => window.__tx.push(`${type}:${e.propertyName}`));
        }
        const tick = () => {
          window.__h.push(el.getBoundingClientRect().height);
          if (window.__h.length < 40) requestAnimationFrame(tick);
        };
        requestAnimationFrame(tick);
      });
      // More text wraps the bubble onto more lines at the same viewport width.
      await page.evaluate(() =>
        window.fixture.event({ type: "text_delta", turnId: "lv", blockId: "tx-lv-1", delta: " are isolated per test, the old fixtures stay where the docs link to them, and both suites pass." }),
      );
      await page.waitForFunction(() => window.__h.length >= 40, null, { timeout: 3000 });
      const { tx, h } = await page.evaluate(() => ({ tx: window.__tx, h: window.__h }));
      // The height eases to its end (a retarget mid-way is fine) instead of being cut off after
      // one frame: it ends with transitionend, and no single frame jumps more than half the growth.
      expect(tx).toContain("transitionrun:height");
      expect(tx.at(-1) === "transitionend:height" || tx.includes("transitionend:height")).toBe(true);
      expect(tx.filter((e) => e === "transitioncancel:height").length).toBeLessThan(tx.filter((e) => e === "transitionrun:height").length);
      const growth = h.at(-1) - h[0];
      expect(growth).toBeGreaterThan(10);
      const steps = h.slice(1).map((v, i) => v - h[i]);
      expect(Math.max(...steps)).toBeLessThan(growth / 2);
      expect(steps.filter((d) => d > 0.5).length).toBeGreaterThan(3);

      // A genuine viewport resize recaps immediately (no lingering size transition).
      await page.setViewportSize({ width: 850, height: 844 });
      await page.waitForTimeout(60);
      const moving = await page.evaluate(() =>
        document.querySelector('[data-slot="chat-answer"]').getAnimations().filter((a) => a.playState === "running").length,
      );
      expect(moving).toBe(0);
    } finally {
      await page.close();
    }
  });
});
