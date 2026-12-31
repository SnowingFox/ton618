import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium, iso, mountChat, shell, turn } from "./chat-motion-browser.mjs";

// TON-375: the live line of a chat turn says for how long, rolls its digits and eases its width.
// Real transcript, real CSS, real Chromium.

const LINE = '[data-slot="chat-working-summary"]';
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

const read = (seq, file) => ({ ...shell("lv", seq, ""), toolName: "Read", category: "read", toolKind: "read", input: { file_path: file } });

/** A live turn that began `ago` ms ago, with the steps given. */
async function openLive(options, ago, steps = []) {
  const page = await mountChat(browser, { script, css, ...options });
  const live = turn("lv", "Go", { status: "running", completedAt: undefined, startedAt: iso(ago) });
  await page.evaluate(([turns, blocks]) => window.fixture.hydrate(turns, blocks, "lv"), [[live], steps]);
  await page.locator(LINE).waitFor();
  return page;
}

const addStep = (page, n) =>
  page.evaluate((id) => window.fixture.event({ type: "tool_call_started", turnId: "lv", callId: id, toolName: "Bash", category: "shell", input: { command: "ls" } }), `new-${n}`);

/** Every frame for `ms`: the row's width, the chevron's place, the time and what is rolling. */
const record = (page, ms) =>
  page.evaluate(
    ([line, span]) =>
      new Promise((resolve) => {
        const frames = [];
        const root = document.querySelector(line);
        const until = performance.now() + span;
        const tick = () => {
          const box = root.querySelector('[data-slot="auto-width"]');
          const chevron = root.querySelector("svg.lucide-chevron-right");
          frames.push({
            width: box.getBoundingClientRect().width,
            chevron: chevron ? chevron.getBoundingClientRect().left - box.getBoundingClientRect().right : null,
            timeLeft: root.querySelector('[role="timer"]').getBoundingClientRect().left,
            time: root.querySelector('[role="timer"]').getAttribute("aria-label"),
            digits: root.querySelectorAll('[role="timer"] .glass-number-roll-exit').length,
            counts: root.querySelectorAll('[data-slot="chat-working-steps"] .glass-number-roll-exit').length,
            words: root.querySelectorAll(".glass-text-roll-exit").length,
            moving: root.getAnimations({ subtree: true }).filter((a) => a.playState === "running" && !/shimmer/.test(a.animationName ?? "")).length,
          });
          if (performance.now() < until) requestAnimationFrame(tick);
          else resolve(frames);
        };
        tick();
      }),
    [LINE, ms],
  );

/** The width gets from its first to its last value in several steps, not one jump. */
function expectEased(frames) {
  const widths = frames.map((f) => f.width);
  const total = Math.abs(widths.at(-1) - widths[0]);
  expect(total).toBeGreaterThan(2);
  const steps = widths.slice(1).map((w, i) => Math.abs(w - widths[i]));
  expect(Math.max(...steps)).toBeLessThan(total);
  expect(steps.filter((d) => d > 0.05).length).toBeGreaterThan(3);
}

describe.skipIf(!hasChromium())("the live line's time in Chromium (TON-375)", () => {
  test("mobile cloud startup hands back to Thinking without a resize or an empty reply slot (TON-18)", async () => {
    const page = await openLive({ width: 393, height: 380 }, 1_000);
    try {
      const stage = (status) => page.evaluate((status) => {
        window.fixture.event({ type: "sandbox_status", turnId: "lv", status });
      }, status);
      const slot = page.locator('[data-slot="chat-live-slot"]');
      await stage("starting");
      await page.locator('[data-slot="sandbox-status-line"]').waitFor();
      // An empty slot hidden with :has(>div:empty) can stay display:none in WebKit 18.4
      // after the summary mounts. Check its absence even on engines that repaint correctly.
      expect(await slot.count()).toBe(0);
      await stage("ready");
      await page.locator(`${LINE} [role=timer]`).waitFor();
      expect(await slot.count()).toBe(1);
      expect(await slot.getAttribute("data-state")).toBe("working");
      expect(await page.locator(`${LINE} [data-slot="chat-working-live"]`).innerText()).toContain("Thinking");
      expect(await page.locator(`${LINE} [data-slot="chat-working-live"]`).innerText()).toContain(" for ");
      expect(await page.locator('[data-slot="sandbox-status-line"], [data-live-slot-ghost]').count()).toBe(0);
    } finally {
      await page.close();
    }
  });

  test("Thinking becomes Working on the same clock: the word rolls and the row eases", async () => {
    const page = await openLive({}, 8_100);
    try {
      expect(await page.locator(`${LINE} [role=timer]`).getAttribute("aria-label")).toBe("8s");
      const frames = record(page, 700);
      await addStep(page, 1);
      const seen = await frames;
      expect(seen.some((f) => f.words > 0)).toBe(true);
      expectEased(seen);
      expect(["8s", "9s"]).toContain(seen.at(-1).time);
      // The time stays where it is while the word before it changes.
      expect(new Set(seen.map((f) => Math.round(f.timeLeft * 10))).size).toBe(1);
    } finally {
      await page.close();
    }
  });

  test("59s to 1m 0s and one more command roll and ease, and the chevron keeps its place", async () => {
    const page = await openLive({}, 58_600, [shell("lv", 1, "ls")]);
    try {
      const minute = await record(page, 2_000);
      expect([...new Set(minute.map((f) => f.time))]).toEqual(["58s", "59s", "1m 0s"]);
      expect(minute.some((f) => f.digits > 0)).toBe(true);
      expectEased(minute);
      const frames = record(page, 700);
      await addStep(page, 2);
      const counted = await frames;
      expect(counted.some((f) => f.counts > 0)).toBe(true);
      expectEased(counted);
      for (const f of [...minute, ...counted]) expect(Math.abs(f.chevron - 2)).toBeLessThan(0.6);
    } finally {
      await page.close();
    }
  });

  test("the arrow stands as far from the text as the dot does (TON-615)", async () => {
    const page = await openLive({ reducedMotion: "reduce" }, 35_100, [shell("lv", 1, "ls")]);
    try {
      await page.waitForTimeout(400);
      // The painted distance: pixels of the row that differ from its background, column by column.
      const row = await page.locator(`${LINE} [data-slot="chat-working-live"]`).boundingBox();
      const at = await page.locator(LINE).evaluate((root) => {
        const steps = root.querySelector('[data-slot="chat-working-steps"]').getBoundingClientRect();
        const time = root.querySelector('[role="timer"]').getBoundingClientRect();
        return { time: time.right, steps: steps.left, end: steps.right };
      });
      const shot = (await page.screenshot({ clip: row })).toString("base64");
      const inked = await page.evaluate(async (data) => {
        const image = new Image();
        image.src = `data:image/png;base64,${data}`;
        await image.decode();
        const canvas = new OffscreenCanvas(image.width, image.height).getContext("2d");
        canvas.drawImage(image, 0, 0);
        const { data: px, width, height } = canvas.getImageData(0, 0, image.width, image.height);
        return Array.from({ length: width }, (_, x) => {
          for (let y = 0; y < height; y += 1) if (Math.abs(px[(y * width + x) * 4] - px[0]) > 24) return true;
          return false;
        });
      }, shot);
      /** Empty columns between the last ink before `x` and the first ink after it. */
      const gapAt = (x) => {
        let left = Math.round(x - row.x);
        let right = left;
        while (left >= 0 && !inked[left]) left -= 1;
        while (right < inked.length && !inked[right]) right += 1;
        return right - left - 1;
      };
      const dot = gapAt(at.time + 3);
      expect(dot).toBeGreaterThan(3);
      expect(Math.abs(gapAt(at.end + 2) - dot)).toBeLessThanOrEqual(1);
    } finally {
      await page.close();
    }
  });

  test("a second passes without touching the transcript outside the time", async () => {
    const page = await openLive({}, 20_000, [shell("lv", 1, "ls")]);
    try {
      await page.waitForTimeout(500);
      const outside = await page.evaluate(
        (line) =>
          new Promise((resolve) => {
            const timer = document.querySelector(`${line} [role="timer"]`);
            let inside = 0;
            const out = [];
            new MutationObserver((records) => {
              for (const r of records) timer.contains(r.target) ? (inside += 1) : out.push(r.target.nodeName);
            }).observe(document.querySelector('[data-slot="transcript-scroll"]'), { subtree: true, childList: true, attributes: true, characterData: true });
            setTimeout(() => resolve({ inside, out }), 2_300);
          }),
        LINE,
      );
      expect(outside.inside).toBeGreaterThan(1);
      expect(outside.out).toEqual([]);
    } finally {
      await page.close();
    }
  });

  test("a second mount shows the same time", async () => {
    const page = await openLive({}, 72_300, [shell("lv", 1, "ls")]);
    try {
      await page.evaluate(() => window.fixture.mount(false));
      await page.evaluate(() => window.fixture.mount(true));
      await page.locator(LINE).waitFor();
      expect(["1m 12s", "1m 13s"]).toContain(await page.locator(`${LINE} [role=timer]`).getAttribute("aria-label"));
    } finally {
      await page.close();
    }
  });

  test("at 390px the time stays whole and the summary truncates; the row still opens", async () => {
    const steps = [read(1, "a.ts"), ...[2, 3, 4].map((n) => shell("lv", n, "ls")),
      { ...shell("lv", 5, ""), toolName: "Grep", category: "search", toolKind: "search", input: { pattern: "x" } },
      { ...shell("lv", 6, ""), toolName: "Edit", category: "edit", toolKind: "edit", input: { file_path: "a.ts" } }];
    const page = await openLive({ width: 390, height: 844 }, 3_725_000, steps);
    try {
      await page.waitForTimeout(400);
      const box = await page.locator(LINE).evaluate((root) => {
        const rect = (el) => el.getBoundingClientRect();
        const steps = root.querySelector('[data-slot="chat-working-steps"]');
        const time = rect(root.querySelector('[role="timer"]'));
        return {
          time: root.querySelector('[role="timer"]').getAttribute("aria-label"),
          gap: rect(steps).left - time.right,
          cut: steps.scrollWidth > steps.clientWidth,
          // An unbreakable part would vanish whole at the cut and leave a hole before the chevron.
          blocks: [...steps.querySelectorAll('[data-slot="number-roll"]')].filter((n) => getComputedStyle(n.parentElement).display !== "inline").length,
          over: rect(root.querySelector("svg.lucide-chevron-right")).right - rect(root).right,
          page: document.documentElement.scrollWidth - innerWidth,
        };
      });
      expect(box.time).toMatch(/^1h 2m \d+s$/);
      expect(box.gap).toBeGreaterThan(0);
      expect(box.cut).toBe(true);
      expect(box.blocks).toBe(0);
      expect(box.over).toBeLessThanOrEqual(0);
      expect(box.page).toBeLessThanOrEqual(0);
      await page.locator(`${LINE} [aria-expanded]`).first().click();
      await page.locator('[data-slot="chat-working-trace"]').waitFor();
    } finally {
      await page.close();
    }
  });

  test("reduced motion: the values change with nothing animating", async () => {
    const page = await openLive({ reducedMotion: "reduce" }, 58_600, [shell("lv", 1, "ls")]);
    try {
      const frames = record(page, 1_900);
      await addStep(page, 2);
      const seen = await frames;
      expect(seen.at(-1).time).toBe("1m 0s");
      expect(seen.reduce((most, f) => Math.max(most, f.moving), 0)).toBe(0);
      expect(await page.locator(`${LINE} [data-slot="chat-working-steps"]`).textContent()).toContain("2");
      const live = await page.locator(`${LINE} [data-slot="chat-working-live"]`).evaluate((el) => {
        const s = getComputedStyle(el);
        return { anim: s.animationName, mask: s.maskImage || s.webkitMaskImage };
      });
      expect(live.anim).toBe("none");
      expect(live.mask).toBe("none");
    } finally {
      await page.close();
    }
  });
});

describe.skipIf(!hasChromium())("whole-row live shimmer in Chromium (TON-613)", () => {
  test("one alpha mask sweeps the whole live row: text, timer, steps and Lucide icons together", async () => {
    const mcp = { ...shell("lv", 3, ""), toolName: "mcp__fs__read", toolKind: "mcp", category: "mcp" };
    const page = await openLive({}, 8_100, [read(1, "a.ts"), shell("lv", 2, "ls"), mcp]);
    try {
      const live = page.locator(`${LINE} [data-slot="chat-working-live"]`);
      await live.waitFor();
      const style = await live.evaluate((el) => {
        const s = getComputedStyle(el);
        return {
          mask: s.maskImage || s.webkitMaskImage,
          maskSize: s.maskSize || s.webkitMaskSize,
          animation: s.animationName,
          text: el.textContent,
          chevron: el.querySelectorAll("svg.lucide-chevron-right").length,
          cable: el.querySelectorAll("svg.lucide-cable").length,
          triggerInside: el.querySelectorAll("[aria-expanded]").length,
          oldShimmer: el.querySelectorAll(".ton-shimmer, .ton-shimmer-sweep").length,
          color: s.color,
        };
      });
      expect(style.mask).toContain("linear-gradient(105deg");
      expect(style.mask).toContain("0.54");
      expect(style.maskSize).toBe("300% 100%");
      expect(style.animation).toBe("ton-live-shimmer");
      expect(style.text).toContain("Working");
      expect(style.text).toMatch(/8\s*s/);
      expect(style.text).toContain("1 file");
      expect(style.chevron).toBe(1);
      expect(style.cable).toBe(1);
      expect(style.triggerInside).toBe(0);
      expect(style.oldShimmer).toBe(0);
      // The click/focus overlay stays outside the mask.
      expect(await page.locator(`${LINE} [aria-expanded]`).count()).toBe(1);
    } finally {
      await page.close();
    }
  }, 20_000);

  test("the mask sweeps continuously across a timer tick without restarting or shifting layout", async () => {
    const page = await openLive({}, 8_400, [shell("lv", 1, "ls")]);
    try {
      const live = page.locator(`${LINE} [data-slot="chat-working-live"]`);
      await live.waitFor();
      const sample = () => live.evaluate((el) => {
        const s = getComputedStyle(el);
        const row = el.closest('[data-slot="chat-working-summary"]');
        const box = row.querySelector('[data-slot="auto-width"]').getBoundingClientRect();
        const chevron = row.querySelector("svg.lucide-chevron-right").getBoundingClientRect();
        const anim = el.getAnimations().find((a) => a.animationName === "ton-live-shimmer");
        return {
          pos: s.maskPosition || s.webkitMaskPosition,
          start: anim?.startTime,
          time: row.querySelector('[role="timer"]').getAttribute("aria-label"),
          width: box.width,
          chevronLeft: chevron.left - box.left,
        };
      });
      const frames = [];
      for (let i = 0; i < 14; i += 1) {
        frames.push(await sample());
        await page.waitForTimeout(150);
      }
      expect(new Set(frames.map((f) => f.pos)).size).toBeGreaterThan(4);
      expect(new Set(frames.map((f) => f.time)).size).toBeGreaterThan(1);
      expect(new Set(frames.map((f) => f.start)).size).toBe(1);
      expect(frames.at(-1).width).toBeCloseTo(frames[0].width, 1);
      expect(frames.at(-1).chevronLeft).toBeCloseTo(frames[0].chevronLeft, 1);
    } finally {
      await page.close();
    }
  }, 20_000);

  test("pixels of the live row and its icons change as the mask band sweeps, and stay static with reduced motion", async () => {
    const mcp = { ...shell("lv", 3, ""), toolName: "mcp__fs__read", toolKind: "mcp", category: "mcp" };
    for (const reducedMotion of ["no-preference", "reduce"]) {
      const page = await openLive({ reducedMotion }, 35_100, [shell("lv", 1, "ls"), mcp]);
      try {
        const live = page.locator(`${LINE} [data-slot="chat-working-live"]`);
        await live.waitFor();
        await page.waitForTimeout(900);
        const targets = {
          word: await page.locator(`${LINE} [data-slot="text-roll"]`).boundingBox(),
          chevron: await page.locator(`${LINE} svg.lucide-chevron-right`).boundingBox(),
          cable: await page.locator(`${LINE} svg.lucide-cable`).boundingBox(),
        };
        const clips = Object.fromEntries(
          Object.entries(targets).map(([k, b]) => [k, { x: Math.ceil(b.x + 1), y: Math.ceil(b.y + 1), width: Math.max(1, Math.floor(b.width - 2)), height: Math.max(1, Math.floor(b.height - 2)) }]),
        );
        const seen = { word: new Set(), chevron: new Set(), cable: new Set() };
        for (let i = 0; i < 12; i += 1) {
          for (const [key, clip] of Object.entries(clips)) {
            seen[key].add((await page.screenshot({ clip })).toString("base64"));
          }
          await page.waitForTimeout(190);
        }
        for (const key of Object.keys(seen)) {
          if (reducedMotion === "reduce") expect(seen[key].size).toBe(1);
          else expect(seen[key].size).toBeGreaterThan(1);
        }
      } finally {
        await page.close();
      }
    }
  }, 45_000);
});
