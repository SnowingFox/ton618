import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium, iso, mountChat, shell, text, turn } from "./chat-motion-browser.mjs";

// TON-357 in a real browser (real TranscriptList/TurnView and history hook, the app's compiled CSS):
// crew messages never draw in the captain chat, a turn that ends silently goes away without a jump,
// and a long run of silent turns never leaves the chat empty, blinking or jumping.

let browser;
let script;
let css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture(), buildAppCss()]);
  browser = await chromium.launch();
}, 30_000);
afterAll(async () => {
  await browser?.close();
});

const SIZES = [
  [1440, 900],
  [390, 844],
];
const crew = { kind: "thread", threadId: "crew-7", threadCode: "TH-7", title: "Fix migrations" };
const fromCrew = (id, patch = {}) => turn(id, '[message from TH-7 "Fix migrations"]\nPR is up.', { senderUserId: undefined, source: crew, ...patch });

describe.skipIf(!hasChromium())("crew messages stay out of the captain chat (TON-357)", () => {
  for (const [width, h] of SIZES) {
    test(`${width}px: a running crew turn shows only Working, and a silent end moves nothing above it`, async () => {
      const page = await mountChat(browser, { script, css, width, height: h });
      try {
        const history = Array.from({ length: 5 }, (_, i) => turn(`q${i}`, `Question ${i}`));
        const answers = history.map((t, i) => text(t.id, i + 1, `Answer ${i}. ${"word ".repeat(120)}`));
        const live = fromCrew("cw", { status: "running", completedAt: undefined, startedAt: iso(3000) });
        await page.evaluate(([t, b]) => window.fixture.hydrate(t, b, "cw"), [[...history, live], answers]);
        const row = page.locator('[data-transcript-turn="cw"]');
        await page.evaluate(([src]) => {
          window.fixture.event({ type: "tool_call_started", turnId: "cw", callId: "c1", toolName: "Bash", input: { command: "ton threads peek TH-7" }, startedAt: new Date().toISOString() });
          window.fixture.event({ type: "turn_steered", turnId: "cw", steerId: "s1", text: '[message from TH-7 "Fix migrations"]\nCI is red.', source: src, ts: new Date().toISOString() });
        }, [crew]);
        await row.getByText("Working").first().waitFor();
        expect(await row.innerText()).not.toMatch(/TH-7|Fix migrations|CI is red/);
        expect(await row.locator('[data-slot="chat-captain"]').count()).toBe(1);

        // At the end of the chat, sampled every frame while the turn ends with [no-reply].
        await page.waitForTimeout(300);
        await page.evaluate(() => {
          const scroller = document.querySelector('[data-slot="transcript-scroll"]');
          const answer = [...document.querySelectorAll('[data-slot="chat-answer"]')].at(-1);
          window.trace = [];
          const look = () => {
            const row = document.querySelector('[data-transcript-turn="cw"]');
            window.trace.push({ y: answer.getBoundingClientRect().top, fromEnd: scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight, text: row.innerText.trim(), height: row.offsetHeight });
            window.tracing = requestAnimationFrame(look);
          };
          look();
        });
        await page.evaluate(() => {
          window.fixture.event({ type: "text_delta", turnId: "cw", blockId: "end", delta: "[no-" });
          window.fixture.event({ type: "text_delta", turnId: "cw", blockId: "end", delta: "reply]" });
          window.fixture.event({ type: "turn_completed", turnId: "cw", completedAt: new Date().toISOString(), durationMs: 4000 });
        });
        await page.waitForFunction(() => document.querySelector('[data-transcript-turn="cw"] > [data-quiet]'));
        await page.waitForTimeout(500);
        const trace = await page.evaluate(() => (cancelAnimationFrame(window.tracing), window.trace));
        expect(trace.some((f) => f.text.includes("reply"))).toBe(false);
        expect(trace.at(-1).height).toBe(0);
        // The answers above glide down as the room closes: never more than a small step per frame,
        // never back up, and the chat stays at its end.
        const steps = trace.slice(1).map((f, i) => f.y - trace[i].y);
        const total = trace.at(-1).y - trace[0].y;
        expect(total).toBeGreaterThan(20);
        expect(Math.min(...steps)).toBeGreaterThanOrEqual(-1);
        expect(Math.max(...steps)).toBeLessThan(total * 0.75);
        expect(trace.at(-1).fromEnd).toBeLessThanOrEqual(2);
      } finally {
        await page.close();
      }
    });

    test(`${width}px: reading further up, a silent end does not move the page`, async () => {
      const page = await mountChat(browser, { script, css, width, height: h });
      try {
        const history = Array.from({ length: 6 }, (_, i) => turn(`q${i}`, `Question ${i}`));
        const answers = history.map((t, i) => text(t.id, i + 1, `Answer ${i}. ${"word ".repeat(200)}`));
        const live = fromCrew("cw", { status: "running", completedAt: undefined, startedAt: iso(3000) });
        await page.evaluate(([t, b]) => window.fixture.hydrate(t, b, "cw"), [[...history, live], answers]);
        await page.locator('[data-slot="transcript-scroll"]').hover();
        await page.waitForTimeout(300);
        await page.mouse.wheel(0, -500);
        await page.waitForTimeout(400);
        const top = () => page.evaluate(() => document.querySelector('[data-slot="transcript-scroll"]').scrollTop);
        const before = await top();
        await page.evaluate(() => {
          window.fixture.event({ type: "text_delta", turnId: "cw", blockId: "end", delta: "[no-reply]" });
          window.fixture.event({ type: "turn_completed", turnId: "cw", completedAt: new Date().toISOString(), durationMs: 4000 });
        });
        await page.waitForFunction(() => document.querySelector('[data-transcript-turn="cw"] > [data-quiet]'));
        await page.waitForTimeout(500);
        expect(Math.abs((await top()) - before)).toBeLessThanOrEqual(1);
      } finally {
        await page.close();
      }
    });

    test(`${width}px: image-10 draws nothing, the next message knows who spoke last, the trace has the steps`, async () => {
      const page = await mountChat(browser, { script, css, width, height: h });
      try {
        const update = { kind: "crew_update", items: [{ threadId: "crew-8", threadCode: "TH-8", title: "Top fade", status: "completed", summary: "Shots are in Drive." }] };
        const turns = [
          turn("own", "Ship the batch"),
          fromCrew("a", { source: update, userMessage: "[crew update]" }), fromCrew("b"), fromCrew("c", { source: update, userMessage: "[crew update]" }),
          fromCrew("said"), turn("next", "Thanks"),
        ];
        const blocks = [
          text("own", 1, "Three crew started."),
          ...["a", "b", "c"].flatMap((id, i) => [shell(id, 10 + i * 2, "ton threads peek TH-7"), text(id, 11 + i * 2, "[no-reply]")]),
          text("said", 20, "Checking CI first."), shell("said", 21, "gh run list"), text("said", 22, "PR 321 is up."),
        ];
        await page.evaluate(([t, b]) => window.fixture.hydrate(t, b), [turns, blocks]);
        await page.getByText("Thanks").waitFor();
        for (const id of ["a", "b", "c"]) expect(await page.locator(`[data-transcript-turn="${id}"]`).evaluate((el) => el.offsetHeight)).toBe(0);
        const shown = await page.locator('[data-slot="transcript-turns"]').innerText();
        expect(shown).toContain("PR 321 is up.");
        expect(shown).not.toMatch(/TH-7|TH-8|Top fade|Fix migrations|Checking CI first/);
        expect(await page.locator('[data-transcript-turn="next"] [data-slot="chat-row-gap"]').count()).toBe(1);
        if (width > 640) {
          await page.locator('[data-transcript-turn="said"] [data-slot="chat-answer"]').hover();
          await page.locator('[data-transcript-turn="said"] [aria-label="More message actions"]').click();
          await page.getByText("View trace").click();
          await page.getByRole("dialog").getByText("Checking CI first.").waitFor();
        }
      } finally {
        await page.close();
      }
    });

    test(`${width}px: image-14: silent turns that hold working notes take no room at all (TON-379)`, async () => {
      const page = await mountChat(browser, { script, css, width, height: h });
      try {
        const note = (id, n) => [text(id, n, `Note of ${id}.`), shell(id, n + 1, "ton threads list"), text(id, n + 2, "[no-reply]")];
        const quiet = ["n1", "n2", "n3", "short", "long", "alone"];
        const turns = [turn("own", "How is it going?"), ...quiet.map((id) => fromCrew(id)), fromCrew("said"), fromCrew("file"), fromCrew("warned")];
        await page.evaluate(([t, b]) => window.fixture.hydrate(t, b), [turns, [text("own", 1, "All good."), ...note("n1", 10), ...note("n2", 20), ...note("n3", 30),
          // Review of #331: length and place don't make a note a message (M2), files always show (M1).
          text("short", 40, `Note of ${"S".repeat(271)}`), shell("short", 41, "pwd"), text("long", 50, `Note of ${"S".repeat(272)}`), shell("long", 51, "pwd"),
          text("alone", 60, "Note of alone."), text("alone", 61, "[no-reply]"),
          shell("said", 70, "pwd"), text("said", 71, "REPLYFINAL"), { ...text("said", 72, "hm"), kind: "thinking" },
          text("file", 80, "The export:\n\n```files\nreports/q4.csv\n```"), shell("file", 81, "pwd"), text("file", 82, "[no-reply]"), text("file", 83, "  "),
          // Turn 851: a finished answer before more crew news, then [no-reply].
          text("warned", 90, "Note of warned."), shell("warned", 91, "gh pr view"), text("warned", 92, "Found a bug that is live now."),
          { id: "st-warned", kind: "steer", steerId: "sw", turnId: "warned", seq: 93, text: '[message from TH-7 "Fix migrations"]\nCI is red.', source: crew, createdAt: iso(1000) },
          text("warned", 94, "Note of the second part."), shell("warned", 95, "pwd"), text("warned", 96, "[no-reply]")]]);
        await page.getByText("All good.").waitFor();
        for (const id of quiet) expect(await page.locator(`[data-transcript-turn="${id}"]`).evaluate((el) => el.offsetHeight)).toBe(0);
        expect(await page.locator('[data-slot="transcript-turns"]').innerText()).not.toMatch(/TH-7|Note of|View|wrote/);
        await page.getByText("q4.csv").first().waitFor();
        await page.getByText("Found a bug that is live now.").waitFor();
        expect(await page.locator('[data-transcript-turn="warned"] [data-slot="chat-answer"]').count()).toBe(1);
        if (width > 640) {
          // The trace doesn't repeat the answer in the bubble (L1).
          await page.locator('[data-transcript-turn="said"] [data-slot="chat-answer"]').hover();
          await page.locator('[data-transcript-turn="said"] [aria-label="More message actions"]').click();
          await page.getByText("View trace").click();
          await page.getByRole("dialog").getByText("pwd").first().waitFor();
          expect(await page.getByRole("dialog").innerText()).not.toContain("REPLYFINAL");
        }
      } finally {
        await page.close();
      }
    });

    test(`${width}px: a retry timer that fires a little early still retries, once per failure (review L1)`, async () => {
      const requests = [];
      const at = (i) => ({ turn: i > 6 ? fromCrew(`t${i}`, { turnIndex: i }) : turn(`t${i}`, `Question ${i}`, { turnIndex: i }), blocks: [text(`t${i}`, i * 10, i > 6 ? "[no-reply]" : `Answer ${i}.`)] });
      const range = (from, to) => Array.from({ length: to - from + 1 }, (_, k) => at(from + k));
      const page = await mountChat(browser, {
        script, css, width, height: h,
        onHistory: (route, params) => {
          requests.push(Date.now());
          if (requests.length <= 2) return route.fulfill({ status: 503, json: { error: "x" } });
          const before = Number(params.get("beforeTurnIndex"));
          const from = Math.max(1, before - Number(params.get("limit")));
          const rows = range(from, before - 1);
          return route.fulfill({ json: { turns: rows.map((p) => p.turn), blocks: rows.flatMap((p) => p.blocks), hasMoreTurns: from > 1, oldestTurnIndex: from, totalTurns: 24 } });
        },
      });
      try {
        await page.evaluate(() => {
          const real = window.setTimeout.bind(window);
          window.setTimeout = (fn, ms, ...rest) => real(fn, ms === 1500 ? 1480 : ms, ...rest);
        });
        const latest = range(19, 24);
        await page.evaluate(([t, b]) => window.fixture.hydrateLatest(t, b, 24), [latest.map((p) => p.turn), latest.flatMap((p) => p.blocks)]);
        await page.getByText("Answer 6.").waitFor({ timeout: 8000 });
        // Two failures, each followed by one retry about 1.5 s later.
        expect(requests[1] - requests[0]).toBeGreaterThan(1300);
        expect(requests[2] - requests[1]).toBeGreaterThan(1300);
        const settled = requests.length;
        await page.waitForTimeout(1800);
        expect(requests.length).toBe(settled);
      } finally {
        await page.close();
      }
    }, 20_000);

    test.each([120, 420])(`${width}px: %i silent turns load through to the last message, with no blink, gap or jump`, async (silentTurns) => {
      const total = silentTurns + 6;
      const at = (i) => {
        const id = `t${i}`;
        const silent = i > 6;
        return {
          turn: silent ? fromCrew(id, { turnIndex: i }) : turn(id, `Question ${i}`, { turnIndex: i }),
          // Every other one holds a working note (TON-379).
          blocks: silent ? [...(i % 2 ? [text(id, i * 10, `Note ${i}.`)] : []), shell(id, i * 10 + 1, "ton threads peek TH-7"), text(id, i * 10 + 2, "[no-reply]")] : [text(id, i * 10, `Answer ${i}. ${"word ".repeat(300)}`)],
        };
      };
      const range = (from, to) => Array.from({ length: Math.max(0, to - from + 1) }, (_, k) => at(from + k));
      const requests = [];
      let failNext = false;
      const page = await mountChat(browser, {
        script, css, width, height: h,
        onHistory: async (route, params) => {
          const before = Number(params.get("beforeTurnIndex"));
          const limit = Number(params.get("limit"));
          requests.push(limit);
          await new Promise((r) => setTimeout(r, 40));
          if (failNext) {
            failNext = false;
            return route.fulfill({ status: 500, json: { error: "x" } });
          }
          const from = Math.max(1, before - limit);
          const page = range(from, before - 1);
          return route.fulfill({ json: { turns: page.map((p) => p.turn), blocks: page.flatMap((p) => p.blocks), hasMoreTurns: from > 1, oldestTurnIndex: from, totalTurns: total } });
        },
      });
      try {
        failNext = true; // One failed page on the way: retried on its own.
        await page.evaluate(() => {
          window.seen = [];
          const look = () => {
            const button = [...document.querySelectorAll("button")].some((b) => b.textContent.startsWith("Load earlier"));
            const loading = document.body.innerText.includes("Loading earlier turns");
            const cover = Boolean(document.querySelector('[data-slot="transcript-scroll"]')?.parentElement?.querySelector('[data-slot*="skeleton"]'));
            const answers = document.querySelectorAll('[data-slot="chat-answer"]').length;
            const state = answers ? "chat" : cover ? "placeholder" : loading ? "loading" : button ? "button" : "empty";
            if (window.seen.at(-1) !== state) window.seen.push(state);
            requestAnimationFrame(look);
          };
          requestAnimationFrame(look);
        });
        const latest = range(total - 5, total);
        await page.evaluate(([t, b, n]) => window.fixture.hydrateLatest(t, b, n), [latest.map((p) => p.turn), latest.flatMap((p) => p.blocks), total]);
        await page.getByText("Answer 6.").waitFor({ timeout: 8000 }).catch(async (err) => {
          const rows = await page.evaluate(() => ({ seen: window.seen, rows: document.querySelectorAll("[data-transcript-turn]").length, quiet: document.querySelectorAll("[data-quiet]").length, loaded: window.fixture.state()?.turnOrder.length }));
          throw new Error(`${err.message}\n${JSON.stringify({ requests, ...rows })}`);
        });
        await page.waitForTimeout(400);

        const seen = await page.evaluate(() => window.seen);
        expect(seen.at(-1)).toBe("chat");
        // One failure hands the button back once; nothing else may blink between pages.
        expect(seen.filter((s) => s === "button").length).toBeLessThanOrEqual(1);
        expect(seen.filter((s) => s === "empty").length).toBeLessThanOrEqual(1);
        expect(requests.length).toBeLessThanOrEqual(silentTurns / 50 + 6);

        // Opened at the newest message; the silent rows take no room under it.
        const box = await page.evaluate(() => {
          const el = document.querySelector('[data-slot="transcript-scroll"]');
          const answers = [...document.querySelectorAll('[data-slot="chat-answer"]')];
          return { fromEnd: el.scrollHeight - el.scrollTop - el.clientHeight, gap: el.querySelector('[data-slot="transcript-turns"]').getBoundingClientRect().bottom - answers.at(-1).getBoundingClientRect().bottom };
        });
        expect(box.fromEnd).toBeLessThanOrEqual(2);
        expect(box.gap).toBeLessThanOrEqual(8);
        const settled = requests.length;
        await page.waitForTimeout(500);
        expect(requests.length).toBe(settled); // No request loop once something shows.

        // Reading upwards keeps the place while the rest loads.
        const anchor = page.getByText("Question 6", { exact: true });
        await anchor.scrollIntoViewIfNeeded();
        await page.locator('[data-slot="transcript-scroll"]').hover();
        await page.mouse.wheel(0, -200);
        await page.waitForTimeout(80);
        const y = (await anchor.boundingBox())?.y;
        await page.waitForTimeout(700);
        const moved = Math.abs(((await anchor.boundingBox())?.y ?? 0) - (y ?? 0));
        expect(moved).toBeLessThanOrEqual(2);
      } finally {
        await page.close();
      }
    }, 30_000);
  }
});
