import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium, iso, mountChat, shell, turn } from "./chat-motion-browser.mjs";

// TON-363: the handoff between Working and the reply (chat-live-slot.tsx) must always end. It used to wait on
// `height.finished` again and again once that animation had finished in the same frame as the
// fades: an endless microtask loop that froze the tab and ate memory until Chrome killed it.
// One slow frame (a GC pause, a busy tab) during the handoff was enough.
//
// Real transcript, real CSS, real Chromium. Two guards keep a regression from hanging CI:
// - a fuse in the page: reading `Animation.finished` too often in one task throws, which breaks
//   the loop after a few thousand turns instead of gigabytes;
// - a heartbeat from outside: a page that stops answering fails the test, and its browser (one
//   per test) is closed.

const FUSE = 5_000;
const HEARTBEAT_MS = 5_000;
const REPLY = "Everything checks out. The storage fixes are isolated per test, the fixtures stay where the docs link to them, and both suites pass with the race detector on.";

let script;
let css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture(), buildAppCss()]);
}, 180_000);

let open = [];
afterAll(async () => {
  await Promise.all(open.map((browser) => browser.close().catch(() => undefined)));
});

/** Every page call goes through here: a frozen tab fails the test instead of hanging it. */
async function answer(promise, what) {
  let timer;
  const late = new Promise((_, reject) => {
    timer = setTimeout(() => reject(new Error(`the tab stopped answering (${what})`)), HEARTBEAT_MS);
  });
  try {
    return await Promise.race([promise, late]);
  } finally {
    clearTimeout(timer);
  }
}

/** Runs `body` on a live turn that is still Working, in a browser of its own. */
async function withWorkingTurn(options, body) {
  const browser = await chromium.launch();
  open.push(browser);
  try {
    const page = await mountChat(browser, { script, css, width: 900, height: 844, ...options });
    const run = (fn, arg, what = "evaluate") => answer(page.evaluate(fn, arg), what);
    await run((fuse) => {
      const probe = (window.__probe = { ghosts: 0, ended: 0, maxReads: 0, slowFrames: 0, stallMs: 0, errors: [] });
      window.addEventListener("error", (e) => {
        // Chrome's notice that a resize callback changed a size again; the slot follows it next frame.
        if (!/^ResizeObserver loop/.test(e.message)) probe.errors.push(String(e.message));
      });
      window.addEventListener("unhandledrejection", (e) => probe.errors.push(String(e.reason)));
      // The fuse: reads of `finished` between two tasks.
      const finished = Object.getOwnPropertyDescriptor(Animation.prototype, "finished");
      let reads = 0;
      const channel = new MessageChannel();
      channel.port1.onmessage = () => { reads = 0; };
      Object.defineProperty(Animation.prototype, "finished", {
        ...finished,
        get() {
          if (reads === 0) channel.port2.postMessage(0);
          reads += 1;
          probe.maxReads = Math.max(probe.maxReads, reads);
          if (reads > fuse) throw new Error("Animation.finished was read in an endless loop");
          return finished.get.call(this);
        },
      });
      // Each handoff adds one ghost of what was there and removes it once, when it ends.
      const remove = Element.prototype.remove;
      Element.prototype.remove = function () {
        if (this instanceof HTMLElement && this.dataset.liveSlotGhost) probe.ended += 1;
        return remove.call(this);
      };
      new MutationObserver((records) => {
        for (const record of records) {
          for (const node of record.addedNodes) {
            if (!(node instanceof HTMLElement) || !node.dataset.liveSlotGhost) continue;
            probe.ghosts += 1;
            if (!probe.stallMs) continue;
            // One slow frame in the middle of the handoff: every animation is over in the next one.
            requestAnimationFrame(() => requestAnimationFrame(() => {
              probe.slowFrames += 1;
              const until = performance.now() + probe.stallMs;
              while (performance.now() < until);
            }));
          }
        }
      }).observe(document, { subtree: true, childList: true });
    }, FUSE);
    await run(
      ([turns, blocks]) => window.fixture.hydrate(turns, blocks, "lv"),
      [[turn("lv", "Check", { status: "running", completedAt: undefined, startedAt: iso(500) })], [shell("lv", 1, "bun test", "running")]],
    );
    await page.locator('[data-slot="chat-working-summary"]').waitFor();
    await body({
      page,
      run,
      stall: (ms) => run((value) => { window.__probe.stallMs = value; }, ms),
      wait: (ms) => answer(page.waitForTimeout(ms).then(() => page.evaluate(() => true)), `after ${ms} ms`),
      reply: (n, delta) => run(([id, text]) => {
        window.fixture.event({ type: "tool_call_completed", turnId: "lv", callId: id === 1 ? "c-lv-1" : `c${id}`, output: "ok" });
        window.fixture.event({ type: "text_delta", turnId: "lv", blockId: `reply-${id}`, delta: text });
      }, [n, delta]),
      work: (n) => run((id) => {
        window.fixture.event({ type: "tool_call_started", turnId: "lv", callId: `c${id}`, blockId: `tool-${id}`, toolName: "Bash", category: "shell", toolKind: "shell", input: { command: "ls" } });
      }, n),
      /** What the handoff left behind. */
      result: () => run(() => {
        const slots = [...document.querySelectorAll('[data-slot="chat-live-slot"]')];
        const slot = slots.at(-1);
        const inner = slot?.firstElementChild;
        return {
          ...window.__probe,
          ghostsLeft: document.querySelectorAll("[data-live-slot-ghost]").length,
          style: slots.map((el) => el.style.overflow + el.style.position).join(""),
          moving: slots.flatMap((el) => [...el.getAnimations(), ...(el.firstElementChild?.getAnimations() ?? [])]).length,
          clipped: slot && inner ? Math.max(0, inner.getBoundingClientRect().height - slot.getBoundingClientRect().height) : 0,
          state: slot?.dataset.state,
        };
      }),
    });
  } finally {
    await browser.close().catch(() => undefined);
    open = open.filter((other) => other !== browser);
  }
}

/** Every handoff ended exactly once and left a plain, unclipped slot. */
function expectSettled(result, handoffs) {
  expect(result.errors).toEqual([]);
  expect(result.maxReads).toBeLessThan(100);
  expect({ ghosts: result.ghosts, ended: result.ended, ghostsLeft: result.ghostsLeft }).toEqual({ ghosts: handoffs, ended: handoffs, ghostsLeft: 0 });
  expect({ style: result.style, moving: result.moving }).toEqual({ style: "", moving: 0 });
  expect(result.clipped).toBeLessThan(1);
}

describe.skipIf(!hasChromium())("the Working → reply handoff always ends (TON-363)", () => {
  test("one 300 ms slow frame during the handoff does not freeze the tab", async () => {
    await withWorkingTurn({}, async ({ stall, reply, wait, result }) => {
      await stall(300);
      await reply(1, REPLY);
      await wait(900);
      const r = await result();
      expect(r.slowFrames).toBe(1);
      expect(r.state).toBe("reply");
      expectSettled(r, 1);
    });
  }, 20_000);

  test("several handoffs in a row, each with a slow frame, each end once", async () => {
    await withWorkingTurn({}, async ({ page, stall, reply, work, wait, result }) => {
      await stall(300);
      await reply(1, REPLY);
      await wait(900);
      for (let n = 2; n <= 4; n += 1) {
        await work(n);
        await page.locator('[data-slot="chat-live-slot"][data-state="working"]').waitFor();
        await wait(60);
        await reply(n, `${REPLY} Round ${n}.`);
        await wait(900);
      }
      const r = await result();
      // Four replies, and three times back to Working: each of them is a handoff.
      expect(r.slowFrames).toBe(7);
      expectSettled(r, 7);
    });
  }, 30_000);

  test("a new handoff that starts before the last one ended takes over cleanly", async () => {
    await withWorkingTurn({}, async ({ page, reply, work, wait, result }) => {
      await reply(1, REPLY);
      await wait(40);
      await work(2);
      await page.locator('[data-slot="chat-live-slot"][data-state="working"]').waitFor();
      await reply(2, "Yes.");
      await wait(700);
      expectSettled(await result(), 3);
    });
  }, 20_000);

  for (const [label, ms] of [["at full speed", 0], ["with a slow frame", 300]]) {
    test(`a reply that keeps growing restarts the ease and still ends once (${label})`, async () => {
      await withWorkingTurn({}, async ({ run, stall, reply, wait, result }) => {
        await stall(ms);
        await reply(1, "Yes.");
        // Grows on every frame, well past the 180 ms handoff.
        await run(() => new Promise((resolve) => {
          let left = 40;
          const grow = () => {
            window.fixture.event({ type: "text_delta", turnId: "lv", blockId: "reply-1", delta: " and the fixtures stay where the docs link to them" });
            left -= 1;
            if (left > 0) requestAnimationFrame(grow);
            else resolve();
          };
          requestAnimationFrame(grow);
        }));
        await wait(1200);
        expectSettled(await result(), 1);
      });
    }, 20_000);
  }

  test("a width change during the handoff ends it once", async () => {
    await withWorkingTurn({}, async ({ page, reply, wait, result }) => {
      await reply(1, REPLY);
      await wait(50);
      await answer(page.setViewportSize({ width: 500, height: 844 }), "resize");
      await wait(600);
      expectSettled(await result(), 1);
    });
  }, 20_000);

  for (const target of ["the slot's own animations", "every animation"]) {
    test(`cancelling ${target} from outside ends the handoff once`, async () => {
      await withWorkingTurn({}, async ({ run, reply, wait, result }) => {
        await reply(1, REPLY);
        await wait(40);
        await run((all) => {
          const slot = [...document.querySelectorAll('[data-slot="chat-live-slot"]')].at(-1);
          for (const animation of slot.getAnimations({ subtree: all })) animation.cancel();
        }, target === "every animation");
        await wait(700);
        expectSettled(await result(), 1);
      });
    }, 20_000);
  }

  test("leaving the chat during the handoff cleans up, and the next one works", async () => {
    await withWorkingTurn({}, async ({ page, run, stall, reply, work, wait, result }) => {
      await stall(300);
      await reply(1, REPLY);
      await run(() => window.fixture.mount(false));
      await wait(700);
      expectSettled(await result(), 1);
      await run(() => window.fixture.mount(true));
      await work(2);
      await page.locator('[data-slot="chat-live-slot"][data-state="working"]').waitFor();
      await wait(60);
      await reply(2, REPLY);
      await wait(900);
      expectSettled(await result(), 3);
    });
  }, 20_000);

  test("reduced motion swaps at once, slow frame or not", async () => {
    await withWorkingTurn({ reducedMotion: "reduce" }, async ({ stall, reply, wait, result }) => {
      await stall(300);
      await reply(1, REPLY);
      await wait(60);
      const r = await result();
      expect(r.state).toBe("reply");
      expectSettled(r, 0);
    });
  }, 20_000);
});
