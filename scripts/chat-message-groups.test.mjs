import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium, iso, mountChat, shell, text, turn } from "./chat-motion-browser.mjs";

// TON-382 in a real browser (real transcript, the app's compiled CSS): messages in a row from the same
// sender show the name once, on top, and the avatar once, at the bottom. The avatar follows the live
// line and the reply without a blank or double frame, and older messages load without a jump.

let browser;
let script;
let css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture(), buildAppCss()]);
  browser = await chromium.launch();
}, 60_000);
afterAll(async () => {
  await browser?.close();
});

const crew = { kind: "thread", threadId: "crew-7", threadCode: "TH-7", title: "Fix migrations" };
/** A turn a crew message started: its row stays out of the chat, so the captain's rows meet. */
const woken = (id, patch = {}) => turn(id, '[message from TH-7 "Fix migrations"]\nPR is up.', { senderUserId: undefined, source: crew, ...patch });

/** Every chat row in drawn order: its bubble, and whether a name, an avatar and a time are on it. */
const rows = (page) =>
  page.evaluate(() =>
    [...document.querySelectorAll('[data-slot="chat-captain"], [data-slot="chat-human-message"]')].map((row) => {
      const bubble = row.querySelector('[data-slot="chat-answer"], [data-slot="user-message"]')?.getBoundingClientRect();
      const label = row.querySelector(".text-micro .font-medium");
      return {
        turn: row.closest("[data-transcript-turn]").dataset.transcriptTurn,
        name: label?.textContent ?? "",
        reads: row.innerText.trim().split("\n")[0],
        avatar: Boolean(row.querySelector('[data-slot="chat-avatar"]')?.childElementCount),
        left: bubble && Math.round(bubble.left),
        top: bubble?.top,
        bottom: bubble?.bottom,
      };
    }),
  );

describe.skipIf(!hasChromium())("message groups in Chromium (TON-382)", () => {
  for (const [width, height] of [[1440, 900], [390, 844]]) {
    test(`${width}px: name on the first, avatar on the last, 4px apart, one left edge, every time reachable`, async () => {
      const page = await mountChat(browser, { script, css, width, height });
      try {
        await page.evaluate(([t, b]) => window.fixture.hydrate(t, b), [
          [
            turn("ask", "Ship the batch"), woken("w1"), woken("w2"),
            turn("ana1", "Looks good", { senderUserId: "u-ana" }), turn("ana2", "Merging", { senderUserId: "u-ana" }), woken("w3"),
          ],
          [text("ask", 1, "Three crew started."), text("w1", 2, "PR 321 is up."), text("w2", 3, "Checks are green."), text("ana1", 4, "[no-reply]"), text("w3", 6, "Merged.")],
        ]);
        await page.getByText("Merged.").waitFor();
        const all = (await rows(page)).filter((r) => r.reads !== "Ship the batch");
        expect(all.map((r) => [r.turn, r.name, r.avatar])).toEqual([
          ["ask", "Atlas", false], ["w1", "", false], ["w2", "", true],
          ["ana1", "Ana", false], ["ana2", "", true],
          ["w3", "Atlas", true],
        ]);
        // A screen reader still hears the sender of every message.
        expect(all.map((r) => r.reads)).toEqual(["Atlas", "Atlas", "Atlas", "Ana", "Ana", "Atlas"]);
        expect(new Set(all.map((r) => r.left)).size).toBe(1);
        for (const [a, b] of [[0, 1], [1, 2], [3, 4]]) expect(Math.abs(all[b].top - all[a].bottom - 4)).toBeLessThan(0.6);

        const time = page.locator('[data-transcript-turn="w1"] time').first();
        const seen = () => time.evaluate((el) => {
          let o = 1;
          for (let n = el; n; n = n.parentElement) o *= Number(getComputedStyle(n).opacity);
          return el.offsetParent !== null && o > 0.9;
        });
        expect(await seen()).toBe(false);
        const bubble = page.locator('[data-transcript-turn="w1"] [data-slot="chat-answer"]');
        if (width > 640) await bubble.hover();
        else {
          await bubble.dispatchEvent("pointerdown", { pointerType: "touch" });
          await page.waitForTimeout(500);
          await bubble.dispatchEvent("pointerup", { pointerType: "touch" });
        }
        await page.waitForTimeout(250);
        expect(await seen()).toBe(true);
        expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBe(0);
      } finally {
        await page.close();
      }
    }, 20_000);
  }

  test("the avatar follows the live line and the reply, and comes back after a silent end", async () => {
    const page = await mountChat(browser, { script, css, width: 900, height: 900 });
    try {
      const history = [[turn("ask", "Ship the batch")], [text("ask", 1, "Three crew started.")]];
      await page.evaluate(([t, b]) => window.fixture.hydrate(t, b), history);
      await page.getByText("Three crew started.").waitFor();
      await page.waitForTimeout(200);
      // Every frame: which rows carry the captain's avatar, and where the first answer is in its turn.
      await page.evaluate(() => {
        window.frames_ = [];
        const look = () => {
          const first = document.querySelector('[data-transcript-turn="ask"]');
          window.frames_.push({
            avatars: [...document.querySelectorAll('[data-slot="chat-captain"] [data-slot="chat-avatar"]')].filter((el) => el.childElementCount).map((el) => el.closest("[data-transcript-turn]").dataset.transcriptTurn).join(),
            names: [...document.querySelectorAll('[data-slot="chat-captain"] .text-micro .font-medium')].length,
            answer: Math.round(first.querySelector('[data-slot="chat-answer"]').getBoundingClientRect().top - first.getBoundingClientRect().top),
            height: first.offsetHeight,
          });
          window.looking = requestAnimationFrame(look);
        };
        look();
      });
      const running = (id) => woken(id, { status: "running", completedAt: undefined, startedAt: iso(500) });
      await page.evaluate(([t, b]) => window.fixture.hydrate(t, b, "live"), [[...history[0], running("live")], [...history[1], shell("live", 2, "gh run list", "running")]]);
      await page.getByText("Working").first().waitFor();
      await page.waitForTimeout(250);
      await page.evaluate(() => { window.liveAvatar = document.querySelector('[data-transcript-turn="live"] [data-slot="chat-avatar"]').firstElementChild; });
      await page.evaluate(() => {
        window.fixture.event({ type: "tool_call_completed", turnId: "live", callId: "c-live-2", output: "ok" });
        window.fixture.event({ type: "text_delta", turnId: "live", blockId: "end", delta: "Checks are green, merging now." });
        window.fixture.event({ type: "turn_completed", turnId: "live", completedAt: new Date().toISOString(), durationMs: 4000 });
      });
      await page.getByText("Checks are green").waitFor();
      await page.waitForTimeout(500);
      // The very same avatar element: it never left the screen during the handoff.
      expect(await page.evaluate(() => window.liveAvatar.isConnected && window.liveAvatar === document.querySelector('[data-transcript-turn="live"] [data-slot="chat-avatar"]').firstElementChild)).toBe(true);

      await page.evaluate((t) => window.fixture.addOptimistic(t), running("quiet"));
      await page.locator('[data-transcript-turn="quiet"] [data-slot="chat-avatar"] > *').waitFor();
      await page.waitForTimeout(150);
      await page.evaluate(() => {
        window.fixture.event({ type: "text_delta", turnId: "quiet", blockId: "none", delta: "[no-reply]" });
        window.fixture.event({ type: "turn_completed", turnId: "quiet", completedAt: new Date().toISOString(), durationMs: 900 });
      });
      await page.waitForFunction(() => document.querySelector('[data-transcript-turn="quiet"] > [data-quiet]'));
      await page.waitForTimeout(350);
      const frames = await page.evaluate(() => (cancelAnimationFrame(window.looking), window.frames_));
      const order = frames.map((f) => f.avatars).filter((a, i, list) => a !== list[i - 1]);
      expect(order).toEqual(["ask", "live", "quiet", "live"]);
      // One name for the whole group, and the first answer's row never changes size.
      expect(new Set(frames.map((f) => `${f.names}/${f.answer}/${f.height}`)).size).toBe(1);
    } finally {
      await page.close();
    }
  }, 20_000);

  test("a captain's messages into its crew thread group the same way, until the crew does something", async () => {
    const page = await mountChat(browser, { script, css, width: 900, height: 900 });
    try {
      const captain = { kind: "thread", relation: "captain", threadId: "cap", threadCode: "TH-1", title: "Atlas", isBot: true };
      const said = (body) => `[message from TH-1 "Atlas"]\n${body}`;
      const steer = (n, body) => ({ id: `st${n}`, kind: "steer", turnId: "brief", seq: n, steerId: `s${n}`, text: said(body), steerText: said(body), source: captain, createdAt: iso(600_000 - n * 1000), updatedAt: iso(0) });
      await page.evaluate(() => window.fixture.asCrewThread());
      await page.evaluate(([t, b]) => window.fixture.hydrate(t, b), [
        [turn("brief", said("Fix the migration."), { senderUserId: undefined, source: captain })],
        [steer(1, "Check the lock timeout too."), steer(2, "And add a test."), shell("brief", 3, "git status"), steer(4, "How is it going?"), text("brief", 5, "Done.")],
      ]);
      await page.getByText("How is it going?").waitFor();
      const all = await rows(page);
      expect(all.map((r) => [r.name, r.avatar])).toEqual([["Atlas", false], ["", false], ["", true], ["Atlas", true]]);
      expect(new Set(all.map((r) => r.left)).size).toBe(1);
      for (const i of [0, 1]) expect(Math.abs(all[i + 1].top - all[i].bottom - 4)).toBeLessThan(0.6);
    } finally {
      await page.close();
    }
  }, 20_000);

  for (const [width, first] of [[1440, "t21"], [390, "t21"], [1440, "t22"], [390, "t22"]]) {
    // With t22 first, t21 right below the button is silent: a turn of no height is no anchor.
    test(`${width}px: loading older messages from the same sender moves nothing on screen (first message ${first})`, async () => {
      const silent = first === "t22" ? 21 : 0;
      const at = (i) => ({ turn: woken(`t${i}`, { turnIndex: i }), blocks: [text(`t${i}`, i * 10, i === silent ? "[no-reply]" : `Update ${i}. ${"word ".repeat(i % 3 ? 60 : 200)}`)] });
      const range = (from, to) => Array.from({ length: to - from + 1 }, (_, k) => at(from + k));
      let release;
      const page = await mountChat(browser, {
        script, css, width, height: 800,
        onHistory: async (route, params) => {
          const before = Number(params.get("beforeTurnIndex"));
          const from = Math.max(1, before - 10);
          const page_ = range(from, before - 1);
          await new Promise((resolve) => { release = resolve; });
          return route.fulfill({ json: { turns: page_.map((p) => p.turn), blocks: page_.flatMap((p) => p.blocks), hasMoreTurns: from > 1, oldestTurnIndex: from, totalTurns: 30 } });
        },
      });
      try {
        const latest = range(21, 30);
        await page.evaluate(([t, b]) => window.fixture.hydrateLatest(t, b, 30), [latest.map((p) => p.turn), latest.flatMap((p) => p.blocks)]);
        await page.getByText("Update 30.").waitFor();
        await page.waitForTimeout(250);
        const scroller = page.locator('[data-slot="transcript-scroll"]');
        await scroller.hover();
        for (let i = 0; i < 20 && !release; i++) {
          await page.mouse.wheel(0, -500);
          await page.waitForTimeout(40);
        }
        await scroller.evaluate((el) => { el.scrollTop = 0; });
        await page.waitForTimeout(250);
        const answers = () => page.evaluate(() => {
          const box = document.querySelector('[data-slot="transcript-scroll"]').getBoundingClientRect();
          return Object.fromEntries([...document.querySelectorAll('[data-slot="chat-answer"]')]
            .map((el) => [el.closest("[data-transcript-turn]").dataset.transcriptTurn, el.getBoundingClientRect()])
            .filter(([, r]) => r.bottom > box.top && r.top < box.bottom).map(([id, r]) => [id, r.top]));
        });
        const before = await answers();
        expect(before[first]).toBeDefined();
        if (silent) expect(await page.locator('[data-transcript-turn="t21"]').evaluate((el) => el.offsetHeight)).toBe(0);
        expect(await scroller.evaluate((el) => el.scrollHeight - el.clientHeight)).toBeGreaterThan(200);
        expect((await rows(page))[0]).toMatchObject({ turn: first, name: "Atlas" });
        release();
        await page.locator('[data-transcript-turn="t20"]').waitFor({ state: "attached" });
        await page.waitForTimeout(300);
        const after = await answers();
        for (const id of Object.keys(before)) expect([id, Math.abs(after[id] - before[id]) <= 1]).toEqual([id, true]);
        expect((await rows(page)).find((r) => r.turn === first).name).toBe("");
      } finally {
        await page.close();
      }
    }, 20_000);
  }
});
