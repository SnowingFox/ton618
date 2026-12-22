// TON-389 in a real browser: streamed text fades in piece by piece, its bubble and the rows follow
// smoothly, the end changes nothing on screen, and none of it gets in the reader's way.
import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium, iso, mountChat, shell, text, turn } from "./chat-motion-browser.mjs";

const REPLY = `The importer now reads files up to **50 MB** without loading them into memory, and says which column is wrong.

- Rows are read as a *stream*, so memory stays low
- The upload stops with \`Esc\` and [the guide](https://example.com/guide) says how

| File | Rows |
| --- | --- |
| customers | 120000 |
| orders | 410000 |

One thing is open: very old files use a different separator, so I would ask for it once and remember the answer.`;

let browser;
let script;
let css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css, browser] = await Promise.all([buildFixture(), buildAppCss(), chromium.launch()]);
}, 60_000);
afterAll(async () => {
  await browser?.close();
});

const ANSWER = '[data-transcript-turn="b"] [data-slot="chat-answer"]';
const running = (id, message) => turn(id, message, { status: "running", completedAt: undefined, startedAt: iso(4000) });

/** A chat whose last turn is live, with every painted frame recorded. */
async function withLiveTurn(options, body) {
  const page = await mountChat(browser, { script, css, width: 900, height: 844, ...options });
  try {
    const history = options.history ?? [turn("a", "Hi")];
    await page.evaluate(
      ([turns, blocks]) => window.fixture.hydrate(turns, blocks, "b"),
      [[...history, running("b", "How is it going?")], [...history.map((t, i) => text(t.id, i + 1, options.answer ?? "Good morning.")), ...(options.blocks ?? [])]],
    );
    await page.waitForTimeout(400);
    await page.evaluate((selector) => {
      const frames = (window.__frames = []);
      const born = (window.__born = []);
      const seen = new WeakSet();
      const read = () => {
        const answer = [...document.querySelectorAll(selector)].at(-1);
        const row = document.querySelector('[data-transcript-turn="b"]');
        const scroller = document.querySelector('[data-slot="transcript-scroll"]');
        for (const span of answer?.querySelectorAll(".sd-fade-in") ?? []) {
          if (seen.has(span)) continue;
          seen.add(span);
          born.push({ text: span.textContent, opacity: Number(getComputedStyle(span).opacity) });
        }
        const box = answer?.getBoundingClientRect();
        frames.push({ at: performance.now(), w: box?.width ?? 0, h: box?.height ?? 0, chars: answer?.textContent.length ?? 0, row: row.getBoundingClientRect().height, fromEnd: scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight });
      };
      // A fresh observer reports after every other one: the last step before paint.
      const next = () => requestAnimationFrame(() => {
        const last = new ResizeObserver(() => {
          last.disconnect();
          read();
          next();
        });
        last.observe(document.body);
      });
      next();
    }, ANSWER);
    await body({
      page,
      stream: (value, size = 34, wait = 60) => page.evaluate(async ([all, size, wait]) => {
        for (let i = 0; i < all.length; i += size) {
          window.fixture.event({ type: "text_delta", turnId: "b", blockId: "x", delta: all.slice(i, i + size) });
          await new Promise((resolve) => setTimeout(resolve, wait));
        }
      }, [value, size, wait]),
      end: () => page.evaluate(() => window.fixture.event({ type: "turn_completed", turnId: "b", completedAt: new Date().toISOString(), durationMs: 4000 })),
      frames: () => page.evaluate(() => window.__frames),
      born: () => page.evaluate(() => window.__born),
    });
  } finally {
    await page.close();
  }
}

const steps = (frames, key) => frames.slice(1).map((frame, i) => Math.abs(frame[key] - frames[i][key]));

describe.skipIf(!hasChromium())("streamed text and its bubble (TON-389)", () => {
  for (const width of [900, 390]) {
    test(`${width}px: every piece starts its own fade, and none is left after the end`, async () => {
      await withLiveTurn({ width }, async ({ page, stream, end, born }) => {
        await stream(REPLY);
        await end();
        await page.waitForTimeout(900);
        const pieces = await born();
        expect(pieces.length).toBeGreaterThan(20);
        expect(pieces.filter((piece) => piece.opacity > 0.4)).toEqual([]);
        // Everything that arrived went through a piece, formatted text and table cells too.
        const faded = pieces.map((piece) => piece.text).join("").replace(/\s+/g, "");
        for (const words of ["50MB", "stream", "Esc", "theguide", "customers", "410000", "remembertheanswer."]) expect(faded).toContain(words);
        expect(await page.locator(`${ANSWER} .sd-fade-in`).count()).toBe(0);
      });
    }, 20_000);

    test(`${width}px: the bubble grows in small steps and has no size of its own at rest`, async () => {
      await withLiveTurn({ width }, async ({ page, stream, end, frames }) => {
        await stream(REPLY);
        await end();
        await page.waitForTimeout(900);
        const seen = (await frames()).filter((frame) => frame.h > 0);
        expect(Math.max(...steps(seen, "h"))).toBeLessThan(26);
        expect(Math.max(...steps(seen, "w"))).toBeLessThan(56);
        expect(await page.locator(ANSWER).last().evaluate((el) => el.style.width + el.style.height)).toBe("");
      });
    }, 20_000);
  }

  test("the end of the stream shows the rest quickly and then changes nothing", async () => {
    await withLiveTurn({}, async ({ page, stream, end, frames }) => {
      await stream(REPLY, 60, 40);
      const endedAt = await page.evaluate(() => performance.now());
      await end();
      await page.waitForTimeout(900);
      const seen = await frames();
      const full = seen.at(-1).chars;
      expect(seen.find((frame) => frame.chars === full).at - endedAt).toBeLessThan(400);
      expect(Math.max(...steps(seen.filter((frame) => frame.at > endedAt), "h"))).toBeLessThan(26);
      const streamed = await page.locator(ANSWER).last().innerHTML();
      await page.evaluate(() => window.fixture.mount(false));
      await page.evaluate(() => window.fixture.mount(true));
      await page.locator(ANSWER).last().waitFor();
      await page.waitForTimeout(300);
      expect(await page.locator(ANSWER).last().innerHTML()).toBe(streamed);
    });
  }, 20_000);

  test("a target that changes in the middle does not stop the bubble or start it over", async () => {
    await withLiveTurn({ width: 390 }, async ({ page, stream, frames }) => {
      await stream("First. ", 7, 200);
      const long = "A sentence that wraps onto more lines in a narrow chat, so the bubble has to grow. ".repeat(3);
      await page.evaluate((delta) => window.fixture.event({ type: "text_delta", turnId: "b", blockId: "x", delta }), long);
      await page.waitForTimeout(120);
      await page.evaluate((delta) => window.fixture.event({ type: "text_delta", turnId: "b", blockId: "x", delta }), long);
      await page.waitForTimeout(900);
      const heights = (await frames()).filter((frame) => frame.h > 0).map((frame) => frame.h);
      const from = heights.findIndex((h) => h > heights[0] + 1);
      const until = heights.findIndex((h) => h > heights.at(-1) - 4);
      const growing = heights.slice(from, until);
      expect(growing.length).toBeGreaterThan(8);
      const deltas = growing.slice(1).map((h, i) => h - growing[i]);
      expect(Math.min(...deltas)).toBeGreaterThanOrEqual(0); // Never back.
      expect(deltas.filter((d) => d === 0).length).toBeLessThanOrEqual(1); // Never halts on the way.
      expect(Math.max(...deltas)).toBeLessThan(26);
    });
  }, 20_000);

  test("under reduced motion text and sizes are there at once", async () => {
    await withLiveTurn({ reducedMotion: "reduce" }, async ({ page, stream, born }) => {
      await stream(REPLY, 120, 30);
      const shown = await page.locator(ANSWER).last().evaluate((el) => ({ text: el.textContent, style: el.style.cssText }));
      expect(shown.text).toContain("remember the answer.");
      expect(shown.style).toBe("");
      expect(await born()).toEqual([]);
      expect(await page.locator('[data-transcript-turn][style*="height"]').count()).toBe(0);
    });
  }, 20_000);
});

describe.skipIf(!hasChromium())("rows that gain something (TON-389)", () => {
  const cards = {
    "an error": { type: "turn_failed", turnId: "b", code: "x", message: "The model returned an error.", completedAt: new Date().toISOString() },
    "an approval": { type: "approval_requested", turnId: "b", approvalId: "p", blockId: "approval-p", toolName: "Bash", input: { command: "ls" } },
  };
  for (const [name, event] of Object.entries(cards)) {
    test(`${name} opens or closes its space in small steps`, async () => {
      await withLiveTurn({ blocks: [shell("b", 5, "bun test", "running")] }, async ({ page, frames }) => {
        await page.waitForTimeout(1100);
        const before = (await frames()).length;
        await page.evaluate((e) => window.fixture.event(e), event);
        await page.waitForTimeout(700);
        const seen = (await frames()).slice(before - 1);
        expect(Math.abs(seen.at(-1).row - seen[0].row)).toBeGreaterThan(20);
        expect(Math.max(...steps(seen, "row"))).toBeLessThan(16);
        expect(await page.locator('[data-transcript-turn="b"]').evaluate((el) => el.style.height)).toBe("");
      });
    }, 20_000);
  }

  test("someone else's message opens from nothing; opening the chat moves nothing", async () => {
    await withLiveTurn({}, async ({ page, frames }) => {
      await page.waitForTimeout(300);
      expect(new Set((await frames()).map((frame) => frame.row)).size).toBe(1);
      const heights = await page.evaluate(async () => {
        window.fixture.event({ type: "turn_started", turnId: "n", userMessage: "Can you also check the import?", senderUserId: "u-ana", startedAt: new Date().toISOString() });
        const seen = [];
        for (let i = 0; i < 40; i++) {
          await new Promise((resolve) => requestAnimationFrame(() => {
            const last = new ResizeObserver(() => {
              last.disconnect();
              resolve();
            });
            last.observe(document.body);
          }));
          const row = document.querySelector('[data-transcript-turn="n"]');
          if (row) seen.push(row.getBoundingClientRect().height);
        }
        return seen;
      });
      const deltas = heights.slice(1).map((h, i) => h - heights[i]);
      expect(heights[0]).toBeLessThan(30);
      expect(heights.at(-1)).toBeGreaterThan(80);
      expect(Math.max(...deltas)).toBeLessThan(32);
    });
  }, 20_000);
});

describe.skipIf(!hasChromium())("reading while it streams (TON-389)", () => {
  const history = Array.from({ length: 10 }, (_, i) => turn(`h${i}`, `Question ${i}`, { turnIndex: i, startedAt: iso(900_000 - i * 60_000) }));

  test("the end stays in view while a reply grows", async () => {
    await withLiveTurn({ history, answer: REPLY, height: 600 }, async ({ page, stream, end, frames }) => {
      await stream(REPLY);
      await end();
      await page.waitForTimeout(600);
      const gaps = (await frames()).map((frame) => frame.fromEnd);
      expect(gaps.filter((gap) => gap > 12).length).toBeLessThanOrEqual(2);
      expect(gaps.at(-1)).toBeLessThanOrEqual(2);
    });
  }, 20_000);

  test("scrolled up, nothing pulls the reader down", async () => {
    await withLiveTurn({ history, answer: REPLY, height: 600 }, async ({ page, stream, end }) => {
      await page.mouse.move(450, 300);
      await page.mouse.wheel(0, -700);
      await page.waitForTimeout(500);
      const top = () => page.locator('[data-transcript-turn="h7"]').evaluate((el) => el.getBoundingClientRect().top);
      const before = await top();
      await stream(REPLY, 60, 30);
      await end();
      await page.waitForTimeout(500);
      expect(Math.abs((await top()) - before)).toBeLessThanOrEqual(1);
    });
  }, 20_000);

  test("a selection survives the rest of the reply, and its spans go once it is let go", async () => {
    await withLiveTurn({}, async ({ page, stream, end }) => {
      const cut = REPLY.indexOf("- Rows");
      await stream(REPLY.slice(0, cut));
      const box = await page.locator(`${ANSWER} p`).first().boundingBox();
      await page.mouse.move(box.x + 4, box.y + 8);
      await page.mouse.down();
      await page.mouse.move(box.x + 220, box.y + 8, { steps: 5 });
      await page.mouse.up();
      const selection = () => page.evaluate(() => getSelection().toString());
      const chosen = await selection();
      expect(chosen.length).toBeGreaterThan(10);
      await stream(REPLY.slice(cut));
      await end();
      await page.waitForTimeout(700);
      expect(await selection()).toBe(chosen);
      await page.evaluate(() => getSelection().removeAllRanges());
      await page.waitForTimeout(200);
      expect(await page.locator(`${ANSWER} .sd-fade-in`).count()).toBe(0);
    });
  }, 20_000);
});
