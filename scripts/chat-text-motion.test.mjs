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
}, 180_000);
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
        // Now and then a line breaks elsewhere under a word that is visible already: the bubble then
        // takes one larger step, because it always contains its text.
        const [largest, next] = steps(seen, "h").sort((x, y) => y - x);
        expect(largest).toBeLessThan(32);
        expect(next).toBeLessThan(26);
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

  test("an image that loads widens its bubble in small steps", async () => {
    await withLiveTurn({ blocks: [shell("b", 5, "bun test", "running")] }, async ({ page, frames }) => {
      await page.context().route("**/proof.svg", async (route) => {
        await new Promise((resolve) => setTimeout(resolve, 250));
        await route.fulfill({ contentType: "image/svg+xml", body: '<svg xmlns="http://www.w3.org/2000/svg" width="300" height="180"><rect width="300" height="180"/></svg>' });
      });
      await page.evaluate(() => window.fixture.event({ type: "text_delta", turnId: "b", blockId: "x", delta: "![proof](https://fixture.invalid/proof.svg)\n" }));
      await page.waitForTimeout(1300);
      const seen = (await frames()).filter((frame) => frame.w > 0);
      expect(seen.at(-1).w).toBeGreaterThan(250);
      expect(Math.max(...steps(seen, "w"))).toBeLessThan(56);
    });
  }, 20_000);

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

const CHINESE = `导入功能现在可以读取最大 **50 MB** 的文件，不用全部放进内存，页面会先显示前面的错误，其余的继续检查。

- 每一行错误都会说明是*哪一列*，并链接到 [导入指南](https://example.com/guide)
- 按 \`Esc\` 可以停止上传

| 文件 | 行数 |
| --- | --- |
| 客户 | 120000 |

很旧的文件用的是另一种分隔符，我建议只问一次并记住答案。`;

/** Text a reader can see: its fade has begun. */
const VISIBLE = `window.visibleText = (root) => {
  let out = "";
  const walk = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
  for (let node = walk.nextNode(); node; node = walk.nextNode()) if (!node.parentElement.closest(".sd-fade-wait")) out += node.data;
  return out;
}`;

/** Sends text at a speed (characters per second), the way a model does. */
const sendAt = (page, all, rate) => page.evaluate(async ([all, rate]) => {
  const t0 = performance.now();
  for (let sent = 0; sent < all.length; ) {
    const due = Math.min(all.length, Math.ceil(((performance.now() - t0 + 16) * rate) / 1000));
    if (due > sent) window.fixture.event({ type: "text_delta", turnId: "b", blockId: "x", delta: all.slice(sent, due) });
    sent = Math.max(sent, due);
    await new Promise((resolve) => setTimeout(resolve, 16));
  }
}, [all, rate]);

describe.skipIf(!hasChromium())("the bubble always contains its text (TON-389)", () => {
  for (const [language, reply] of [["English", REPLY], ["Chinese", CHINESE]]) {
    for (const [width, rate] of [[1440, 60], [1440, 300], [1440, 3000], [390, 300]]) {
      test(`${language}, ${width}px, ${rate} characters per second`, async () => {
        await withLiveTurn({ width, blocks: [shell("b", 5, "bun test", "running")] }, async ({ page, end }) => {
          await page.evaluate((selector) => {
            window.__past = { right: 0, below: 0, frames: 0 };
            const read = () => {
              const box = [...document.querySelectorAll(selector)].at(-1);
              if (!box) return;
              window.__past.frames += 1;
              const style = getComputedStyle(box);
              const edge = box.getBoundingClientRect();
              const opacity = (el) => (el === box ? 1 : Number(getComputedStyle(el).opacity) * opacity(el.parentElement));
              const range = document.createRange();
              const walk = document.createTreeWalker(box, NodeFilter.SHOW_TEXT);
              for (let node = walk.nextNode(); node; node = walk.nextNode()) {
                if (!node.data.trim() || opacity(node.parentElement) <= 0.05) continue;
                range.setStart(node, 0);
                range.setEnd(node, node.data.trimEnd().length);
                for (const rect of range.getClientRects()) {
                  window.__past.right = Math.max(window.__past.right, rect.right - edge.right + Number.parseFloat(style.paddingRight));
                  window.__past.below = Math.max(window.__past.below, rect.bottom - edge.bottom + Number.parseFloat(style.paddingBottom));
                }
              }
            };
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
          await page.evaluate(() => window.fixture.event({ type: "tool_call_completed", turnId: "b", callId: "c-b-5", output: "ok" }));
          await sendAt(page, rate === 60 ? reply.slice(0, 110) : reply, rate);
          await end();
          await page.waitForTimeout(600);
          const past = await page.evaluate(() => window.__past);
          expect(past.frames).toBeGreaterThan(30);
          expect(past.right).toBeLessThan(4);
          expect(past.below).toBeLessThan(4);
        });
      }, 20_000);
    }
  }
});

describe.skipIf(!hasChromium())("nothing waits long, and nothing is changed (TON-389)", () => {
  /** When each delta's text became visible, in ms after it was sent. */
  const delays = (page, before, deltas, every) => page.evaluate(async ([selector, before, deltas, every, visible]) => {
    (0, eval)(visible);
    const shown = () => window.visibleText([...document.querySelectorAll(selector)].at(-1) ?? document.createElement("p"));
    window.fixture.event({ type: "text_delta", turnId: "b", blockId: "x", delta: before });
    await new Promise((resolve) => setTimeout(resolve, 600));
    const sent = [];
    const out = deltas.map(() => null);
    let running = true;
    const look = () => {
      const text = shown();
      let upTo = before.trimEnd();
      deltas.forEach((delta, i) => {
        upTo = i === 0 ? before + delta : upTo + delta;
        if (out[i] === null && sent[i] !== undefined && text.startsWith(upTo.trimEnd())) out[i] = performance.now() - sent[i];
      });
      if (running) requestAnimationFrame(look);
    };
    look();
    for (const [i, delta] of deltas.entries()) {
      sent[i] = performance.now();
      window.fixture.event({ type: "text_delta", turnId: "b", blockId: "x", delta });
      await new Promise((resolve) => setTimeout(resolve, every));
    }
    await new Promise((resolve) => setTimeout(resolve, 700));
    running = false;
    return out;
  }, [ANSWER, before, deltas, every, VISIBLE]);

  for (const [name, before, deltas] of [
    ["a long path", "The file is ", ["packages/", "views/", "thread/", "fixtures/", "captain-", "requests", ".fixture", ".tsx"]],
    ["Thai", "Translation follows. ", ["ระบบ", "จะ", "บันทึก", "ข้อความ", "ของคุณ", "โดย", "อัตโนมัติ"]],
    ["Chinese", "说明：", ["导入", "功能", "现在", "可以", "读取", "更大", "的文件"]],
    ["one long word", "See ", ["Donau", "dampf", "schiff", "fahrts"]],
  ]) {
    test(`${name}: every piece becomes visible soon after it came`, async () => {
      await withLiveTurn({}, async ({ page }) => {
        const seen = await delays(page, before, deltas, 110);
        expect(seen).not.toContain(null);
        expect(Math.max(...seen)).toBeLessThan(450);
      });
    }, 20_000);
  }

  test("a short word after a long path does not wait at the end of the stream", async () => {
    await withLiveTurn({}, async ({ page, stream }) => {
      await stream("Ready. ", 40, 520);
      const lag = await page.evaluate(async ([selector, visible]) => {
        (0, eval)(visible);
        const path = "packages/views/thread/fixtures/captain-requests.fixture.tsx";
        const shown = () => window.visibleText([...document.querySelectorAll(selector)].at(-1));
        const until = async (done) => { while (!done() && performance.now() < 60_000) await new Promise((resolve) => requestAnimationFrame(resolve)); };
        window.fixture.event({ type: "text_delta", turnId: "b", blockId: "x", delta: `${path} OK` });
        await until(() => shown().includes(path));
        const at = performance.now();
        window.fixture.event({ type: "turn_completed", turnId: "b", completedAt: new Date().toISOString(), durationMs: 4000 });
        await until(() => shown().endsWith("OK"));
        return performance.now() - at;
      }, [ANSWER, VISIBLE]);
      expect(lag).toBeLessThan(200);
    });
  }, 20_000);

  for (const reply of ["Done.", "好的。", "All done."]) {
    test(`"${reply}" as the only delta leaves nothing behind`, async () => {
      await withLiveTurn({}, async ({ page, stream, end }) => {
        await stream(reply, 40, 300);
        await end();
        await page.waitForTimeout(700);
        expect(await page.locator(ANSWER).last().evaluate((el) => [el.textContent, el.querySelectorAll('[class*="sd-fade"]').length, el.querySelectorAll("p span").length])).toEqual([reply, 0, 0]);
        const idle = await page.evaluate(async () => {
          let calls = 0;
          const real = window.requestAnimationFrame;
          window.requestAnimationFrame = (run) => {
            if (!String(run).includes("ResizeObserver")) calls += 1;
            return real(run);
          };
          await new Promise((resolve) => setTimeout(resolve, 300));
          window.requestAnimationFrame = real;
          return calls;
        });
        expect(idle).toBe(0);
      });
    }, 20_000);
  }

  test("copied code is the code that came, also before its block is closed", async () => {
    await withLiveTurn({}, async ({ page, stream, end }) => {
      await page.evaluate(() => Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText: async (value) => { window.copied = value; } } }));
      const copy = async () => {
        await page.locator(ANSWER).last().getByRole("button", { name: "Copy code", exact: true }).click();
        return page.evaluate(() => window.copied);
      };
      const code = 'echo "$USER" _config\nif (a * b > __dirname) `x` **y';
      await stream(`Here is the command.\n\n\`\`\`sh\n${code}`, 200, 500);
      expect(await copy()).toBe(code);
      await stream("\n```\n", 200, 300);
      await end();
      await page.waitForTimeout(500);
      expect(await copy()).toBe(code);
    });
  }, 20_000);

  for (const [name, before, code, after] of [
    ["code after a rule", "Run:\n\n---\n    echo first\n    ", "echo **flag", "\n\nAll done."],
    ["code after an underlined heading", "Commands\n========\n    echo first\n    ", "echo ~~flag", "\n\nAll done."],
    ["backticks in a tilde block", "~~~md\necho first\n", "```", "\n~~~\n"],
    ["tildes in a backtick block", "```txt\necho first\n", "~~~", "\n```\n"],
  ]) {
    test(`${name}: seen and copied as it came`, async () => {
      await withLiveTurn({}, async ({ page, stream, end }) => {
        await page.evaluate(() => Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText: async (value) => { window.copied = value; } } }));
        await stream(before, 200, 400);
        await stream(code, 200, 900);
        const answer = page.locator(ANSWER).last();
        const visible = await answer.locator("pre").last().evaluate((el, visibleText) => {
          (0, eval)(visibleText);
          return window.visibleText(el);
        }, VISIBLE);
        await answer.getByRole("button", { name: "Copy code", exact: true }).click();
        expect([visible.trimEnd(), await page.evaluate(() => window.copied)]).toEqual([`echo first\n${code}`, `echo first\n${code}`]);
        await stream(after, 200, 300);
        await end();
        await page.waitForTimeout(400);
        expect((await answer.locator("pre").last().textContent()).trimEnd()).toBe(`echo first\n${code}`);
      });
    }, 20_000);
  }

  for (const [name, header] of [["an escaped bar", "| A\\|B | Notes |"], ["an entity", "| A &amp; B | Notes |"]]) {
    test(`a table with ${name} in its first row does not take the chat down`, async () => {
      await withLiveTurn({}, async ({ page, stream, end }) => {
        const errors = [];
        page.on("pageerror", (error) => errors.push(error.message));
        await stream(`Cost report\n\n${header}`, 200, 500);
        await stream("\n| --- | --- |\n| Plane | Arrived |\n\nDelivery complete.", 200, 300);
        await end();
        await page.waitForTimeout(500);
        const answer = page.locator(ANSWER).last();
        expect(await answer.locator("td").allTextContents()).toEqual(["Plane", "Arrived"]);
        expect(await answer.textContent()).toContain("Delivery complete.");
        expect(errors).toEqual([]);
      });
    }, 20_000);
  }

  for (const [name, definition] of [["a quote", "> [guide]: https://example.org/guide"], ["a list", "- [guide]: https://example.org/guide"]]) {
    test(`a link whose address is in ${name} works without opening the chat again`, async () => {
      await withLiveTurn({}, async ({ page, stream, end }) => {
        await stream("Read [the guide][guide] today.\n\n", 200, 300);
        await stream(`${definition}\n\nThank you.`, 200, 300);
        await end();
        await page.waitForTimeout(500);
        const answer = page.locator(ANSWER).last();
        expect(await answer.locator("a").evaluateAll((links) => links.map((link) => link.getAttribute("href")))).toEqual(["https://example.org/guide"]);
        expect(await answer.textContent()).not.toContain("[");
      });
    }, 20_000);
  }

  test("a busy moment right after the first word does not hide it", async () => {
    await withLiveTurn({}, async ({ page }) => {
      const seen = await page.evaluate(async ([selector, visibleText]) => {
        (0, eval)(visibleText);
        // In the layout phase of the first draw, longer than a word waits for its end.
        const real = Element.prototype.querySelectorAll;
        Element.prototype.querySelectorAll = function (what) {
          if (what.includes("sd-fade-wait") && this.textContent.includes("Hello")) {
            Element.prototype.querySelectorAll = real;
            const until = performance.now() + 320;
            while (performance.now() < until);
          }
          return real.call(this, what);
        };
        window.fixture.event({ type: "text_delta", turnId: "b", blockId: "x", delta: "Hello" });
        await new Promise((resolve) => setTimeout(resolve, 650));
        return window.visibleText(document.querySelector(selector));
      }, [ANSWER, VISIBLE]);
      expect(seen).toBe("Hello");
    });
  }, 20_000);

  for (const reducedMotion of ["no-preference", "reduce"]) {
    test(`text that nothing makes visible becomes visible by itself (${reducedMotion})`, async () => {
      await withLiveTurn({ reducedMotion }, async ({ page }) => {
        const look = () => page.evaluate(() => {
          const style = getComputedStyle(document.querySelector("#alone"));
          return [style.visibility, Number(style.opacity)];
        });
        await page.evaluate(() => document.body.insertAdjacentHTML("beforeend", '<span id="alone" class="sd-fade-wait">text</span>'));
        expect(await look()).toEqual(reducedMotion === "reduce" ? ["visible", 1] : ["hidden", 0]);
        await page.waitForTimeout(1300);
        expect(await look()).toEqual(["visible", 1]);
      });
    }, 20_000);
  }

  test("a long code block is read line by line once", async () => {
    await withLiveTurn({}, async ({ page, stream, end }) => {
      await stream("Here is a script.\n\n```js\nlet a = 0;\n", 200, 900);
      await page.evaluate(() => {
        window.__matches = 0;
        for (const method of ["querySelectorAll"]) {
          const real = Element.prototype[method];
          Element.prototype[method] = function (selector) {
            const found = real.call(this, selector);
            if (selector.includes(".line")) window.__matches += found.length;
            return found;
          };
        }
      });
      await stream(`${"a += 1;\n".repeat(1500)}\`\`\`\n`, 20_000, 1500);
      await end();
      await page.waitForTimeout(700);
      expect(await page.locator(`${ANSWER} .line`).count()).toBeGreaterThan(1500);
      expect(await page.evaluate(() => window.__matches)).toBeLessThan(1500 * 12);
    });
  }, 30_000);
});
