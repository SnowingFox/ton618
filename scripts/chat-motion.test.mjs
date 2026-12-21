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
      await page.waitForFunction(() => document.activeElement?.tagName === "TEXTAREA");
      await editor.fill("");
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

  test("M1a: completed history never re-enters on remount, snapshot restore or another tab", async () => {
    const page = await mountChat(browser, { script, css });
    try {
      // Send, confirm, complete: a normal local send.
      await page.evaluate((t) => window.fixture.addOptimistic(t), running("optimistic-a", "Ship it", { startedAt: iso(0) }));
      await page.evaluate((real) => window.fixture.replaceOptimistic("optimistic-a", real), running("real-a", "Ship it", { startedAt: iso(0) }));
      await page.evaluate(
        ([turns, blocks]) => window.fixture.hydrate(turns, blocks),
        [[turn("real-a", "Ship it", { startedAt: iso(0), completedAt: iso(0) })], [text("real-a", 1, "Shipped.")]],
      );
      await page.waitForTimeout(400);
      // The persisted snapshot carries no local send identity.
      const snap = await page.evaluate(() => window.fixture.snapshot());
      expect(snap).not.toContain("optimistic-a");
      // 1. Remount the transcript after 2.1s: the old row paints settled, no entrance.
      await page.evaluate(() => window.fixture.mount(false));
      await page.waitForTimeout(2100);
      await page.evaluate(() => window.fixture.mount(true));
      await page.locator('[data-transcript-turn="real-a"]').waitFor();
      expect(await enteringRows(page)).toEqual([]);
      // 2. A fresh tab / reload restoring the snapshot: no entrance either.
      await page.evaluate((json) => {
        window.fixture.freshTab();
        window.fixture.restore(json);
      }, snap);
      await page.locator('[data-transcript-turn="real-a"]').waitFor();
      await page.waitForTimeout(20);
      expect(await enteringRows(page)).toEqual([]);

      // 3. Persist through the real IndexedDB cache, then open a second tab on the same origin.
      await page.evaluate(() => window.fixture.persist());
      const tab = await page.context().newPage();
      try {
        await tab.goto("https://fixture.invalid/");
        await tab.waitForFunction(() => Boolean(window.fixture));
        expect(await tab.evaluate(() => window.fixture.loadPersisted())).toBe(true);
        await tab.locator('[data-transcript-turn="real-a"]').waitFor();
        await tab.waitForTimeout(20);
        expect(await enteringRows(tab)).toEqual([]);
      } finally {
        await tab.close();
      }
    } finally {
      await page.close();
    }
  });

  test("L2: another turn starting while my send is pending never takes my row; ambiguous pairs never transfer", async () => {
    const page = await mountChat(browser, { script, css });
    try {
      // My send A is pending; a same-user turn B (another tab) starts with different text.
      await page.evaluate((t) => window.fixture.addOptimistic(t), running("optimistic-a", "Mine", { startedAt: iso(0) }));
      await page.waitForTimeout(20);
      await page.evaluate(() => {
        window.__aNode = document.querySelector('[data-transcript-turn="optimistic-a"]');
      });
      await page.evaluate(() =>
        window.fixture.event({ type: "turn_started", turnId: "turn-b", userMessage: "From another tab", senderUserId: "u-me", startedAt: new Date().toISOString() }),
      );
      await page.locator('[data-transcript-turn="turn-b"]').waitFor();
      // B is a new row (A's node is not reused for it) and does not play A's entrance.
      expect(await page.evaluate(() => window.__aNode?.getAttribute("data-transcript-turn") === "turn-b" && window.__aNode.isConnected)).toBe(false);
      expect((await enteringRows(page)).includes("turn-b")).toBe(false);

      // Detail-first: send C, the active detail lands before the HTTP reply. C keeps its row.
      await page.waitForTimeout(400);
      await page.evaluate((t) => window.fixture.addOptimistic(t), running("optimistic-c", "Third", { startedAt: iso(0) }));
      await page.waitForTimeout(20);
      await page.evaluate(() => {
        window.__cNode = document.querySelector('[data-transcript-turn="optimistic-c"] [data-slot="chat-send-enter"]');
      });
      await page.evaluate(
        ([turns, blocks]) => window.fixture.hydrate(turns, blocks, "real-c"),
        [[turn("turn-b", "From another tab"), running("real-c", "Third", { startedAt: iso(-50) })], []],
      );
      await page.evaluate((real) => window.fixture.replaceOptimistic("optimistic-c", real), running("real-c", "Third", { startedAt: iso(-50) }));
      await page.locator('[data-transcript-turn="real-c"]').waitFor();
      expect(await page.evaluate(() => window.__cNode?.isConnected && window.__cNode.closest("[data-transcript-turn]")?.getAttribute("data-transcript-turn"))).toBe("real-c");
    } finally {
      await page.close();
    }
  });

  test("M1b: crossing the send-registry cap never remounts a row that has an open edit", async () => {
    const page = await mountChat(browser, { script, css });
    try {
      // My send in this thread, confirmed; then 499 more confirmed sends in another thread.
      await page.evaluate((t) => window.fixture.addOptimistic(t), running("optimistic-a", "Consider April", { startedAt: iso(0) }));
      await page.evaluate((real) => window.fixture.replaceOptimistic("optimistic-a", real), turn("real-a", "Consider April", { startedAt: iso(0) }));
      await page.evaluate(([turns, blocks]) => window.fixture.hydrate(turns, blocks), [[turn("real-a", "Consider April", { startedAt: iso(0) })], [text("real-a", 1, "Noted.")]]);
      await page.evaluate(() => window.fixture.sendElsewhere(499));
      await page.waitForTimeout(300);
      // Open Edit on it and type an unsaved draft.
      await page.locator('[data-transcript-turn="real-a"] [data-slot="user-message"]').dblclick();
      const editor = page.locator('[data-transcript-turn="real-a"] textarea');
      await editor.waitFor();
      // The editor seeds its draft and caret in a frame of its own: wait for that, then replace.
      await page.waitForFunction(() => document.activeElement?.tagName === "TEXTAREA");
      await editor.fill("");
      await editor.fill("Unsent note");
      // Two more confirmed sends here push the first mapping out of the registry.
      for (const n of ["b", "c"]) {
        await page.evaluate((t) => window.fixture.addOptimistic(t), running(`optimistic-${n}`, `Next ${n}`, { startedAt: iso(0) }));
        await page.evaluate(([tmp, real]) => window.fixture.replaceOptimistic(tmp, real), [`optimistic-${n}`, running(`real-${n}`, `Next ${n}`, { startedAt: iso(0) })]);
        await page.waitForTimeout(30);
      }
      expect(await editor.count()).toBe(1);
      expect(await editor.inputValue()).toBe("Unsent note");
    } finally {
      await page.close();
    }
  });

  test("L2: detail-first matching needs one candidate on each side and the same sender", async () => {
    const page = await mountChat(browser, { script, css });
    try {
      // 1. My "OK" is pending; a detail arrives with Ana's newer "OK". Ana's row is not mine.
      await page.evaluate(([turns, blocks]) => window.fixture.hydrate(turns, blocks), [[turn("h0", "Hi")], [text("h0", 1, "Hello.")]]);
      await page.evaluate((t) => window.fixture.addOptimistic(t), running("optimistic-a", "OK", { startedAt: iso(0) }));
      await page.waitForTimeout(20);
      await page.evaluate(() => {
        window.__aNode = document.querySelector('[data-transcript-turn="optimistic-a"] [data-slot="chat-send-enter"]');
      });
      await page.evaluate(
        ([turns, blocks]) => window.fixture.hydrate(turns, blocks, "ana-ok"),
        [[turn("h0", "Hi"), running("ana-ok", "OK", { senderUserId: "u-ana", startedAt: iso(-20) })], [text("h0", 1, "Hello.")]],
      );
      await page.locator('[data-transcript-turn="ana-ok"]').waitFor();
      expect(await page.evaluate(() => window.__aNode?.closest("[data-transcript-turn]")?.getAttribute("data-transcript-turn") === "ana-ok")).toBe(false);
      expect((await enteringRows(page)).includes("ana-ok")).toBe(false);

      // 2. Two new equal-text turns from me: ambiguous, nothing transfers; HTTP then links A.
      await page.evaluate(() => window.fixture.freshTab());
      await page.evaluate(([turns, blocks]) => window.fixture.hydrate(turns, blocks), [[turn("h0", "Hi")], [text("h0", 1, "Hello.")]]);
      await page.evaluate((t) => window.fixture.addOptimistic(t), running("optimistic-x", "Same", { startedAt: iso(0) }));
      await page.waitForTimeout(20);
      await page.evaluate(() => {
        window.__xNode = document.querySelector('[data-transcript-turn="optimistic-x"] [data-slot="chat-send-enter"]');
      });
      await page.evaluate(
        ([turns, blocks]) => window.fixture.hydrate(turns, blocks, "real-y"),
        [[turn("h0", "Hi"), turn("real-x", "Same", { startedAt: iso(-10) }), running("real-y", "Same", { startedAt: iso(-20) })], [text("h0", 1, "Hello.")]],
      );
      await page.locator('[data-transcript-turn="real-y"]').waitFor();
      expect(await page.evaluate(() => window.__xNode?.closest("[data-transcript-turn]")?.getAttribute("data-transcript-turn"))).not.toBe("real-y");

      // 3. A turn_started without text never claims my pending send.
      await page.evaluate(() => window.fixture.freshTab());
      await page.evaluate(([turns, blocks]) => window.fixture.hydrate(turns, blocks), [[turn("h0", "Hi")], [text("h0", 1, "Hello.")]]);
      await page.evaluate((t) => window.fixture.addOptimistic(t), running("optimistic-z", "Mine", { startedAt: iso(0) }));
      await page.waitForTimeout(20);
      await page.evaluate(() => window.fixture.event({ type: "turn_started", turnId: "real-z", startedAt: new Date().toISOString() }));
      await page.locator('[data-transcript-turn="real-z"]').waitFor();
      expect((await enteringRows(page)).includes("real-z")).toBe(false);
    } finally {
      await page.close();
    }
  });

  test("L3: a fresh local steer glides its row open; a remote steer does not", async () => {
    const page = await mountChat(browser, { script, css });
    try {
      await page.evaluate(
        ([turns, blocks]) => window.fixture.hydrate(turns, blocks, "lv"),
        [[running("lv", "Check the storage tests")], [shell("lv", 1, "bun test", "running")]],
      );
      await page.locator('[data-slot="chat-working-summary"]').waitFor();
      await page.waitForTimeout(300);
      const steerAnimating = () =>
        page.evaluate(() =>
          [...document.querySelectorAll('[data-slot="chat-send-enter"][data-send-id^="steer:"]')]
            .filter((el) => el.getAnimations().some((a) => a.playState === "running"))
            .map((el) => el.getAttribute("data-send-id")),
        );
      // My steer: queued here, acknowledged, then the event lands.
      await page.evaluate(() => {
        window.fixture.localSteer("local-1", "Also check the README screenshots.");
        window.fixture.ackSteer("local-1", "st-mine");
        window.fixture.event({ type: "turn_steered", turnId: "lv", steerId: "st-mine", text: "Also check the README screenshots.", fromPerson: true });
      });
      await page.waitForTimeout(40);
      expect(await steerAnimating()).toEqual(["steer:st-mine"]);
      // Event before the HTTP reply: claimed by its unique text.
      await page.waitForTimeout(300);
      await page.evaluate(() => {
        window.fixture.localSteer("local-2", "And the docs links.");
        window.fixture.event({ type: "turn_steered", turnId: "lv", steerId: "st-mine-2", text: "And the docs links.", fromPerson: true });
      });
      await page.waitForTimeout(40);
      expect(await steerAnimating()).toEqual(["steer:st-mine-2"]);
      // A running turn reopened (after the entrance window) with steers already in it never
      // glides them again; a remount inside the window resumes, like a send.
      await page.waitForTimeout(250);
      await page.evaluate(() => window.fixture.mount(false));
      await page.waitForTimeout(50);
      await page.evaluate(() => window.fixture.mount(true));
      await page.locator('[data-slot="chat-working-summary"]').waitFor();
      await page.waitForTimeout(20);
      expect(await steerAnimating()).toEqual([]);
      // A steer this tab never sent (another tab or person) gets no glide.
      await page.waitForTimeout(300);
      await page.evaluate(() =>
        window.fixture.event({ type: "turn_steered", turnId: "lv", steerId: "st-remote", text: "From elsewhere.", fromPerson: true }),
      );
      await page.waitForTimeout(40);
      expect(await steerAnimating()).toEqual([]);
    } finally {
      await page.close();
    }
  });

  test("L2: an unstamped or non-person turn never takes my stamped send (event and detail)", async () => {
    const page = await mountChat(browser, { script, css });
    try {
      const enteringFor = async (id) => (await enteringRows(page)).includes(id);
      const sendNode = (id) => page.evaluate((tid) => {
        window.__node = document.querySelector(`[data-transcript-turn="${tid}"] [data-slot="chat-send-enter"]`);
      }, id);
      const tookNode = (id) => page.evaluate((tid) => window.__node?.closest("[data-transcript-turn]")?.getAttribute("data-transcript-turn") === tid, id);
      const cases = [
        ["event, no sender stamp", (id) => window.fixture.event({ type: "turn_started", turnId: id, userMessage: "Continue", startedAt: new Date().toISOString() })],
        ["event, timer source", (id) => window.fixture.event({ type: "turn_started", turnId: id, userMessage: "Continue", senderUserId: "u-me", source: { kind: "timer" }, startedAt: new Date().toISOString() })],
      ];
      for (const [label, fire] of cases) {
        await page.evaluate(() => window.fixture.freshTab());
        await page.evaluate(([turns, blocks]) => window.fixture.hydrate(turns, blocks), [[turn("h0", "Hi")], [text("h0", 1, "Hello.")]]);
        await page.evaluate((t) => window.fixture.addOptimistic(t), running("optimistic-a", "Continue", { startedAt: iso(0) }));
        await page.waitForTimeout(20);
        await sendNode("optimistic-a");
        const id = `real-${label.replace(/\W+/g, "-")}`;
        await page.evaluate(`(${fire.toString()})(${JSON.stringify(id)})`);
        await page.locator(`[data-transcript-turn="${id}"]`).waitFor();
        expect([label, await tookNode(id)]).toEqual([label, false]);
        expect([label, await enteringFor(id)]).toEqual([label, false]);
      }
      for (const [label, patch] of [
        ["detail, no sender stamp", { senderUserId: undefined }],
        ["detail, timer source", { source: { kind: "timer" } }],
      ]) {
        await page.evaluate(() => window.fixture.freshTab());
        await page.evaluate(([turns, blocks]) => window.fixture.hydrate(turns, blocks), [[turn("h0", "Hi")], [text("h0", 1, "Hello.")]]);
        await page.evaluate((t) => window.fixture.addOptimistic(t), running("optimistic-b", "Continue", { startedAt: iso(0) }));
        await page.waitForTimeout(20);
        await sendNode("optimistic-b");
        const id = `real-${label.replace(/\W+/g, "-")}`;
        await page.evaluate(
          ([turns, blocks, active]) => window.fixture.hydrate(turns, blocks, active),
          [[turn("h0", "Hi"), running(id, "Continue", { startedAt: iso(-20), ...patch })], [text("h0", 1, "Hello.")], id],
        );
        await page.locator(`[data-transcript-turn="${id}"]`).waitFor();
        expect([label, await tookNode(id)]).toEqual([label, false]);
        expect([label, await enteringFor(id)]).toEqual([label, false]);
      }
    } finally {
      await page.close();
    }
  });

  for (const order of ["receipt-first", "event-first"]) {
    test(`L3: a /turns send that becomes a steer keeps its original timing (${order}, delayed reply)`, async () => {
      let release;
      const held = new Promise((resolve) => {
        release = resolve;
      });
      const page = await mountChat(browser, {
        script,
        css,
        width: 390,
        height: 844,
        onSend: async (route) => {
          await held;
          return route.fulfill({ status: 202, json: { steered: true, steerId: "st-conv", turnId: "turn-live", status: "delivered" } });
        },
      });
      try {
        await page.evaluate(([turns, blocks]) => window.fixture.hydrate(turns, blocks), [[turn("h0", "Hi")], [text("h0", 1, "Hello.")]]);
        await page.waitForTimeout(200);
        // Submit through the real send hook; the reply is held.
        await page.evaluate(() => window.fixture.send("Follow up."));
        // A different live turn starts meanwhile (another tab), so the server will steer it in.
        await page.evaluate(() =>
          window.fixture.event({ type: "turn_started", turnId: "turn-live", userMessage: "Something else", senderUserId: "u-me", startedAt: new Date().toISOString() }),
        );
        const steerGlide = () =>
          page.evaluate(() =>
            [...document.querySelectorAll('[data-slot="chat-send-enter"][data-send-id^="steer:"]')]
              .some((el) => el.getAnimations().some((a) => a.playState === "running")),
          );
        if (order === "event-first") {
          // Event inside the original 200ms window: the steer glides out its remaining time.
          await page.waitForTimeout(40);
          await page.evaluate(() =>
            window.fixture.event({ type: "turn_steered", turnId: "turn-live", steerId: "st-conv", text: "Follow up.", fromPerson: true }),
          );
          await page.waitForTimeout(25);
          expect(await steerGlide()).toBe(true);
          release();
          await page.waitForTimeout(400);
          expect(await steerGlide()).toBe(false);
        } else {
          // A slow reply (360ms) after the original window: no second glide.
          await page.waitForTimeout(360);
          release();
          await page.waitForTimeout(40);
          await page.evaluate(() =>
            window.fixture.event({ type: "turn_steered", turnId: "turn-live", steerId: "st-conv", text: "Follow up.", fromPerson: true }),
          );
          await page.waitForTimeout(30);
          expect(await steerGlide()).toBe(false);
        }
        expect(await page.locator('[data-slot="turn-steer-message"], [data-transcript-turn="turn-live"] [data-slot="chat-human-message"]').count()).toBeGreaterThan(0);
      } finally {
        await page.close();
      }
    });
  }

  test("L2 v5: with no viewer id (lookup failed), an unstamped turn never takes my send (event and detail)", async () => {
    for (const path of ["event", "detail"]) {
      let release;
      const held = new Promise((resolve) => {
        release = resolve;
      });
      const page = await mountChat(browser, { script, css, width: 390, height: 844, onSend: async (route) => { await held; return route.fulfill({ status: 500, json: { error: "held" } }); } });
      try {
        await page.evaluate(() => window.fixture.unknownViewer());
        await page.evaluate(([turns, blocks]) => window.fixture.hydrate(turns, blocks), [[turn("h0", "Hi")], [text("h0", 1, "Hello.")]]);
        await page.evaluate(() => window.fixture.send("Continue"));
        await page.waitForTimeout(30);
        const tempId = await page.evaluate(() => window.fixture.state().turnOrder.find((id) => id.startsWith("optimistic-")));
        expect(tempId).toBeTruthy();
        await page.evaluate((id) => {
          window.__node = document.querySelector(`[data-transcript-turn="${id}"] [data-slot="chat-send-enter"]`);
        }, tempId);
        if (path === "event") {
          await page.evaluate(() => window.fixture.event({ type: "turn_started", turnId: "former", userMessage: "Continue", startedAt: new Date().toISOString() }));
        } else {
          await page.evaluate(
            ([turns, blocks]) => window.fixture.hydrate(turns, blocks, "former"),
            [[turn("h0", "Hi"), running("former", "Continue", { senderUserId: undefined, startedAt: iso(-20) })], [text("h0", 1, "Hello.")]],
          );
        }
        await page.locator('[data-transcript-turn="former"]').waitFor();
        expect([path, await page.evaluate(() => window.__node?.closest("[data-transcript-turn]")?.getAttribute("data-transcript-turn") === "former")]).toEqual([path, false]);
        expect([path, (await enteringRows(page)).includes("former")]).toEqual([path, false]);
        release();
      } finally {
        await page.close();
      }
    }
  });

  test("L3 v5: a file-only send replaced by another turn keeps its time; a slow steer receipt never glides again", async () => {
    let release;
    const held = new Promise((resolve) => {
      release = resolve;
    });
    const page = await mountChat(browser, {
      script, css, width: 390, height: 844,
      onSend: async (route) => {
        await held;
        return route.fulfill({ status: 202, json: { steered: true, steerId: "st-file", turnId: "turn-live", status: "delivered" } });
      },
    });
    try {
      await page.evaluate(([turns, blocks]) => window.fixture.hydrate(turns, blocks), [[turn("h0", "Hi")], [text("h0", 1, "Hello.")]]);
      await page.waitForTimeout(200);
      await page.evaluate(() => window.fixture.send("", [{ id: "f1", kind: "file", name: "notes.txt", mimeType: "text/plain", size: 12 }]));
      await page.waitForTimeout(20);
      await page.evaluate(() =>
        window.fixture.event({ type: "turn_started", turnId: "turn-live", userMessage: "Something else", senderUserId: "u-me", startedAt: new Date().toISOString() }),
      );
      await page.waitForTimeout(335);
      release();
      await page.waitForTimeout(40);
      await page.evaluate(() =>
        window.fixture.event({ type: "turn_steered", turnId: "turn-live", steerId: "st-file", text: "", fromPerson: true, attachments: [{ id: "f1", kind: "file", name: "notes.txt" }] }),
      );
      await page.waitForTimeout(30);
      const gliding = await page.evaluate(() =>
        [...document.querySelectorAll('[data-slot="chat-send-enter"][data-send-id^="steer:"]')].some((el) => el.getAnimations().some((a) => a.playState === "running")),
      );
      expect(gliding).toBe(false);
    } finally {
      await page.close();
    }
  });

  test("L4 v5: a failed send is not a steer candidate; an event-first retry of the same text glides", async () => {
    let fail;
    const held = new Promise((resolve) => {
      fail = resolve;
    });
    const page = await mountChat(browser, {
      script, css, width: 390, height: 844,
      onSend: async (route) => {
        await held;
        return route.fulfill({ status: 400, json: { error: "bad request", code: "bad_request" } });
      },
    });
    try {
      await page.evaluate(([turns, blocks]) => window.fixture.hydrate(turns, blocks), [[turn("h0", "Hi")], [text("h0", 1, "Hello.")]]);
      await page.waitForTimeout(200);
      await page.evaluate(() => window.fixture.send("Retry me"));
      await page.waitForTimeout(20);
      // A different turn starts while the send is held; then the send fails.
      await page.evaluate(() =>
        window.fixture.event({ type: "turn_started", turnId: "turn-live", userMessage: "Something else", senderUserId: "u-me", startedAt: new Date().toISOString() }),
      );
      fail();
      await page.waitForTimeout(270);
      // Retry the same text as a direct steer; its event lands before the receipt.
      await page.evaluate(() => {
        window.fixture.localSteer("retry-1", "Retry me");
        window.fixture.event({ type: "turn_steered", turnId: "turn-live", steerId: "st-retry", text: "Retry me", fromPerson: true });
      });
      await page.waitForTimeout(30);
      const gliding = await page.evaluate(() =>
        [...document.querySelectorAll('[data-slot="chat-send-enter"][data-send-id="steer:st-retry"]')].some((el) => el.getAnimations().some((a) => a.playState === "running")),
      );
      expect(gliding).toBe(true);
    } finally {
      await page.close();
    }
  });

  for (const [label, reply] of [
    ["failed", { status: 400, json: { error: "bad request", code: "bad_request" } }],
    ["queued", { status: 202, json: { queued: { id: "q1", threadId: "cap-1", text: "Retry me", senderUserId: "u-me", createdAt: new Date().toISOString() } } }],
    ["its own turn", { status: 201, json: { id: "own-turn", threadId: "cap-1", userMessage: "Retry me", senderUserId: "u-me", harness: "claude-code", modelKey: "m", routeId: "r", status: "running", startedAt: new Date().toISOString() } }],
  ]) {
    test(`TON-355 L4: leaving the chat before a ${label} reply still clears the send; an event-first retry glides`, async () => {
      let release;
      const held = new Promise((resolve) => {
        release = resolve;
      });
      const page = await mountChat(browser, {
        script, css, width: 390, height: 844,
        onSend: async (route) => {
          await held;
          return route.fulfill(reply);
        },
      });
      try {
        await page.evaluate(([turns, blocks]) => window.fixture.hydrate(turns, blocks), [[turn("h0", "Hi")], [text("h0", 1, "Hello.")]]);
        await page.waitForTimeout(200);
        await page.evaluate(() => window.fixture.send("Retry me"));
        await page.waitForTimeout(20);
        await page.evaluate(() =>
          window.fixture.event({ type: "turn_started", turnId: "turn-live", userMessage: "Something else", senderUserId: "u-me", startedAt: new Date().toISOString() }),
        );
        // Leave the chat (the send hook unmounts), then the held request resolves.
        await page.evaluate(() => window.fixture.unmountAll());
        await page.waitForTimeout(20);
        release();
        await page.waitForTimeout(250);
        await page.evaluate(() => window.fixture.mount(true));
        await page.locator('[data-transcript-turn="turn-live"]').waitFor();
        // Retry the same text as a steer; its event lands before the receipt.
        await page.evaluate(() => {
          window.fixture.localSteer("retry-1", "Retry me");
          window.fixture.event({ type: "turn_steered", turnId: "turn-live", steerId: "st-retry", text: "Retry me", fromPerson: true });
        });
        await page.waitForTimeout(30);
        const gliding = await page.evaluate(() =>
          [...document.querySelectorAll('[data-slot="chat-send-enter"][data-send-id="steer:st-retry"]')].some((el) => el.getAnimations().some((a) => a.playState === "running")),
        );
        expect(gliding).toBe(true);
      } finally {
        await page.close();
      }
    });
  }

  for (const order of ["event-first", "receipt-first"]) {
    test(`TON-355 L5: a fast 409 fallback to /steer keeps the send's time (${order})`, async () => {
      let releaseSteer;
      const steerHeld = new Promise((resolve) => {
        releaseSteer = resolve;
      });
      const page = await mountChat(browser, {
        script, css, width: 390, height: 844,
        onSend: async (route) => {
          await new Promise((r) => setTimeout(r, 15));
          return route.fulfill({ status: 409, json: { error: "turn already active", code: "turn_already_active" } });
        },
        onSteer: async (route) => {
          await steerHeld;
          return route.fulfill({ status: 202, json: { steerId: "st-fallback", turnId: "turn-live", status: "delivered" } });
        },
      });
      try {
        await page.evaluate(([turns, blocks]) => window.fixture.hydrate(turns, blocks), [[turn("h0", "Hi")], [text("h0", 1, "Hello.")]]);
        await page.waitForTimeout(200);
        await page.evaluate(() => window.fixture.send("Follow up."));
        await page.waitForTimeout(5);
        await page.evaluate(() =>
          window.fixture.event({ type: "turn_started", turnId: "turn-live", userMessage: "Something else", senderUserId: "u-me", startedAt: new Date().toISOString() }),
        );
        await page.waitForTimeout(40);
        const steerGlide = () =>
          page.evaluate(() =>
            [...document.querySelectorAll('[data-slot="chat-send-enter"][data-send-id="steer:st-fallback"]')].some((el) => el.getAnimations().some((a) => a.playState === "running")),
          );
        if (order === "event-first") {
          await page.evaluate(() =>
            window.fixture.event({ type: "turn_steered", turnId: "turn-live", steerId: "st-fallback", text: "Follow up.", fromPerson: true }),
          );
          await page.waitForTimeout(20);
          expect(await steerGlide()).toBe(true);
          releaseSteer();
        } else {
          releaseSteer();
          await page.waitForTimeout(20);
          await page.evaluate(() =>
            window.fixture.event({ type: "turn_steered", turnId: "turn-live", steerId: "st-fallback", text: "Follow up.", fromPerson: true }),
          );
          await page.waitForTimeout(20);
          expect(await steerGlide()).toBe(true);
        }
        // Long after the original window, the steer stays settled.
        await page.waitForTimeout(400);
        expect(await steerGlide()).toBe(false);
      } finally {
        await page.close();
      }
    });
  }

  for (const [label, steerReply] of [
    ["fails", { status: 400, json: { error: "bad request", code: "bad_request" } }],
    ["succeeds", { status: 202, json: { steerId: "st-away", turnId: "turn-live", status: "delivered" } }],
  ]) {
    test(`TON-355 L5a: leaving the chat while the 409 /steer fallback ${label} settles it; a reopened retry glides`, async () => {
      let releaseSteer;
      const steerHeld = new Promise((resolve) => {
        releaseSteer = resolve;
      });
      let steerCalls = 0;
      const page = await mountChat(browser, {
        script, css, width: 390, height: 844,
        onSend: async (route) => {
          await new Promise((r) => setTimeout(r, 15));
          return route.fulfill({ status: 409, json: { error: "turn already active", code: "turn_already_active" } });
        },
        onSteer: async (route) => {
          steerCalls += 1;
          if (steerCalls === 1) {
            await steerHeld;
            return route.fulfill(steerReply);
          }
          return route.fulfill({ status: 202, json: { steerId: "st-retry", turnId: "turn-live", status: "delivered" } });
        },
      });
      try {
        await page.evaluate(([turns, blocks]) => window.fixture.hydrate(turns, blocks), [[turn("h0", "Hi")], [text("h0", 1, "Hello.")]]);
        await page.waitForTimeout(200);
        await page.evaluate(() => window.fixture.send("Retry me"));
        await page.waitForTimeout(5);
        await page.evaluate(() =>
          window.fixture.event({ type: "turn_started", turnId: "turn-live", userMessage: "Something else", senderUserId: "u-me", startedAt: new Date().toISOString() }),
        );
        // The 409 lands and the fallback /steer is in flight; leave the chat, then it resolves.
        await page.waitForFunction(() => true);
        await page.waitForTimeout(60);
        expect(steerCalls).toBe(1);
        await page.evaluate(() => window.fixture.unmountAll());
        await page.waitForTimeout(20);
        releaseSteer();
        await page.waitForTimeout(1100);
        await page.evaluate(() => window.fixture.mount(true));
        await page.locator('[data-transcript-turn="turn-live"]').waitFor();
        // Retry the same text as a steer; its event lands before the receipt.
        await page.evaluate(() => {
          window.fixture.localSteer("retry-1", "Retry me");
          window.fixture.event({ type: "turn_steered", turnId: "turn-live", steerId: "st-retry", text: "Retry me", fromPerson: true });
        });
        await page.waitForTimeout(30);
        const gliding = await page.evaluate(() =>
          [...document.querySelectorAll('[data-slot="chat-send-enter"][data-send-id="steer:st-retry"]')].some((el) => el.getAnimations().some((a) => a.playState === "running")),
        );
        expect(gliding).toBe(true);
      } finally {
        await page.close();
      }
    });
  }

  test("TON-355 L5a: a fallback that failed while away never animates an unrelated equal-text steer", async () => {
    let releaseSteer;
    const steerHeld = new Promise((resolve) => {
      releaseSteer = resolve;
    });
    const page = await mountChat(browser, {
      script, css, width: 390, height: 844,
      onSend: async (route) => {
        await new Promise((r) => setTimeout(r, 15));
        return route.fulfill({ status: 409, json: { error: "turn already active", code: "turn_already_active" } });
      },
      onSteer: async (route) => {
        await steerHeld;
        return route.fulfill({ status: 400, json: { error: "bad request", code: "bad_request" } });
      },
    });
    try {
      await page.evaluate(([turns, blocks]) => window.fixture.hydrate(turns, blocks), [[turn("h0", "Hi")], [text("h0", 1, "Hello.")]]);
      await page.waitForTimeout(200);
      await page.evaluate(() => window.fixture.send("Retry me"));
      await page.waitForTimeout(5);
      await page.evaluate(() =>
        window.fixture.event({ type: "turn_started", turnId: "turn-live", userMessage: "Something else", senderUserId: "u-me", startedAt: new Date().toISOString() }),
      );
      await page.waitForTimeout(60);
      await page.evaluate(() => window.fixture.unmountAll());
      await page.waitForTimeout(20);
      releaseSteer();
      await page.waitForTimeout(150);
      await page.evaluate(() => window.fixture.mount(true));
      await page.locator('[data-transcript-turn="turn-live"]').waitFor();
      // Someone else's steer (no local retry) with the same text: it must not take the dead send.
      await page.evaluate(() =>
        window.fixture.event({ type: "turn_steered", turnId: "turn-live", steerId: "st-other", text: "Retry me", fromPerson: true }),
      );
      await page.waitForTimeout(30);
      const gliding = await page.evaluate(() =>
        [...document.querySelectorAll('[data-slot="chat-send-enter"][data-send-id="steer:st-other"]')].some((el) => el.getAnimations().some((a) => a.playState === "running")),
      );
      expect(gliding).toBe(false);
    } finally {
      await page.close();
    }
  });

  for (const [label, resize] of [
    ["a second delta mid-handoff", false],
    ["a resize mid-handoff", true],
  ]) {
    test(`M2a: the live slot follows the reply (${label}): never clipped, no big one-frame jump`, async () => {
      const window = {};
      const page = await mountChat(browser, { script, css, width: 390, height: 844 });
      try {
        await page.evaluate(
          ([turns, blocks]) => window.fixture.hydrate(turns, blocks, "lv"),
          [[running("lv", "Check")], [shell("lv", 1, "bun test", "running")]],
        );
        await page.locator('[data-slot="chat-working-summary"]').waitFor();
        await page.evaluate(() => {
          window.__s = [];
          const tick = () => {
            const slot = document.querySelector('[data-transcript-turn="lv"] [data-slot="chat-live-slot"]');
            const turnEl = document.querySelector('[data-transcript-turn="lv"]');
            const answer = slot?.querySelector('[data-slot="chat-answer"]');
            window.__s.push({
              turn: turnEl.getBoundingClientRect().height,
              clipped: answer && !slot.querySelector("[data-live-slot-ghost]") ? Math.max(0, answer.getBoundingClientRect().bottom - slot.getBoundingClientRect().bottom) : 0,
            });
            if (window.__s.length < 60) requestAnimationFrame(tick);
          };
          requestAnimationFrame(tick);
        });
        if (resize) {
          // The reviewer's case: a long answer, then a breakpoint change before the swap ends.
          await page.evaluate(() => {
            window.fixture.event({ type: "tool_call_completed", turnId: "lv", callId: "c-lv-1", output: "ok" });
            window.fixture.event({ type: "text_delta", turnId: "lv", blockId: "final", delta: "Everything checks out. The storage fixes are isolated per test, the fixtures stay where the docs link to them, both suites pass with the race detector on, and the screenshots are in Drive for review before we merge #195 into main." });
            window.fixture.event({ type: "turn_completed", turnId: "lv", completedAt: new Date().toISOString() });
          });
          await page.waitForTimeout(70);
          await page.setViewportSize({ width: 850, height: 844 });
          // Two frames after the resize the slot must already fit the rewrapped reply.
          window.__fitAfterResize = await page.evaluate(
            () =>
              new Promise((resolve) =>
                requestAnimationFrame(() =>
                  requestAnimationFrame(() => {
                    const slot = document.querySelector('[data-transcript-turn="lv"] [data-slot="chat-live-slot"]');
                    resolve({ slot: slot.getBoundingClientRect().height, inner: slot.firstElementChild.getBoundingClientRect().height });
                  }),
                ),
              ),
          );
        } else {
          await page.evaluate(() => {
            window.fixture.event({ type: "tool_call_completed", turnId: "lv", callId: "c-lv-1", output: "ok" });
            window.fixture.event({ type: "text_delta", turnId: "lv", blockId: "final", delta: "Yes." });
          });
          await page.waitForTimeout(46);
          await page.evaluate(() =>
            window.fixture.event({ type: "text_delta", turnId: "lv", blockId: "final", delta: " The storage fixes are isolated per test, the fixtures stay where the docs link to them, both suites pass with the race detector on, and the screenshots are in Drive for review before we merge." }),
          );
        }
        await page.waitForFunction(() => window.__s.length >= 60, null, { timeout: 4000 });
        await page.waitForTimeout(200);
        const s = await page.evaluate(() => window.__s);
        const end = s.at(-1).turn;
        // Settled: the slot holds the whole reply.
        const finalClip = await page.evaluate(() => {
          const slot = document.querySelector('[data-transcript-turn="lv"] [data-slot="chat-live-slot"]');
          const a = slot.querySelector('[data-slot="chat-answer"]');
          return Math.max(0, a.getBoundingClientRect().bottom - slot.getBoundingClientRect().bottom);
        });
        expect(finalClip).toBeLessThan(1);
        // While growing at a fixed width the slot never hides more than a sliver of the reply.
        if (!resize) expect(Math.max(...s.map((x) => x.clipped))).toBeLessThan(60);
        // No single frame jumps by more than half of the total change (the reviewer saw 108px/77px).
        const steps = s.slice(1).map((x, i) => Math.abs(x.turn - s[i].turn));
        const total = Math.abs(end - s[0].turn);
        if (!resize) expect(Math.max(...steps)).toBeLessThan(Math.max(40, total / 2));
        // A resize settles to the new geometry at once: right after it the slot already fits the
        // rewrapped reply (no stale height animation that later snaps by tens of px).
        if (resize) {
          const fit = window.__fitAfterResize;
          expect(Math.abs(fit.slot - fit.inner)).toBeLessThan(1);
          const running = await page.evaluate(() =>
            document.querySelector('[data-transcript-turn="lv"] [data-slot="chat-live-slot"]').getAnimations().filter((a) => a.playState === "running").length,
          );
          expect(running).toBe(0);
        }
      } finally {
        await page.close();
      }
    });
  }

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
