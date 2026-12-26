import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";

// TON-433: a message that waits for its turn is a normal message at the end of the conversation. On the real
// thread page in a real browser (HTTP and sockets mocked): who it is from, what it can do, and, frame by frame,
// that nothing jumps and nothing is there twice when its turn starts.

let browser;
let script;
let css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture("packages/views/workspace-panel/__tests__/thread-tabs.fixture.tsx"), buildAppCss()]);
  browser = await chromium.launch();
}, 60_000);
afterAll(async () => {
  await browser?.close();
});

const ago = (s) => new Date(Date.now() - s * 1000).toISOString();
const base = { workspaceId: "ws", targetId: "local", cwd: "/repo", modelKey: "m", routeId: "r", effort: "high", permissionMode: "default", createdByUserId: "u-me", createdAt: ago(900), updatedAt: ago(60), lastActivityAt: ago(60) };
const crew = { ...base, id: "th-11", code: "TH-11", title: "Tidy the sidebar", harness: "codex", status: "idle" };
const fromCrew = { kind: "thread", threadId: "th-11", threadCode: "TH-11", title: "Tidy the sidebar" };
const envelope = (text) => `[message from TH-11 "Tidy the sidebar"]\n${text}`;
const waiting = (id, message, patch = {}) => ({ id, threadId: "th-a", message, senderUserId: "u-me", createdAt: ago(20), ...patch });
const report = (id, text, patch = {}) => waiting(id, envelope(text), { source: fromCrew, ...patch });

async function open({ firstMessage = "Work on the release", width = 1280, height = 800, queue = [], captain = false, touch = false, live = true, settle = 300, onWithdraw, onSend } = {}) {
  const context = await browser.newContext({ viewport: { width, height }, hasTouch: touch });
  const thread = { ...base, id: "th-a", code: "TH-1", title: captain ? "Atlas" : "Running job", harness: "codex", status: live ? "running" : "idle", isCaptain: captain };
  const turn = { id: "turn-1", threadId: "th-a", turnIndex: 1, userMessage: firstMessage, senderUserId: "u-me", harness: "codex", modelKey: "m", routeId: "r", status: live ? "running" : "cancelled", startedAt: ago(100), ...(live ? {} : { completedAt: ago(90) }) };
  const answer = { id: "tx", turnId: "turn-1", seq: 2, kind: "text", content: "I start with the notes.", createdAt: ago(95), updatedAt: ago(95) };
  const calls = [];
  const errors = [];
  let events;
  let socket;
  let held;
  await context.addInitScript(() => { window.liveWorkspace = true; });
  await context.routeWebSocket(/.*/, (ws) => {
    if (new URL(ws.url()).pathname === "/ws/events") events = ws;
    if (new URL(ws.url()).pathname === "/ws/threads/th-a") socket = ws;
  });
  await context.route("**/*", async (route) => {
    const p = new URL(route.request().url()).pathname;
    const method = route.request().method();
    if (p === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (p === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (!p.startsWith("/api/")) return route.fulfill({ contentType: "text/html", body: `<!doctype html><link rel="stylesheet" href="/app.css"><body class="bg-panel"><div id="root"></div><script type="module" src="/fixture.js"></script></body>` });
    if (method !== "GET") {
      calls.push(`${method} ${p}`);
      if (method === "DELETE" && onWithdraw) return onWithdraw(route);
      if (p.endsWith("/turns") && onSend) return onSend(route);
      return route.fulfill({ json: {} });
    }
    if (p === "/api/auth/me") return route.fulfill({ json: { userId: "u-me", kind: "user", role: "owner", name: "Me" } });
    if (p === "/api/threads") return route.fulfill({ json: [thread, crew] });
    // What the server saw when it was asked, also when the answer takes its time.
    const seen = queue;
    if (p === "/api/threads/th-a" && held) await held.promise;
    if (p === "/api/threads/th-a") return route.fulfill({ json: { thread, turns: [turn], blocks: [answer], latestSeq: 4, liveActive: live, activeTurnId: live ? "turn-1" : undefined, totalTurns: 1, queuedMessages: seen } });
    if (p === "/api/fleet/summary") return route.fulfill({ json: { threads: [], captains: [], totalThreads: 0, workingCount: 0 } });
    return p.endsWith("s") ? route.fulfill({ json: [] }) : route.fulfill({ status: 404, json: { code: "not_found", error: "not found", message: "not found" } });
  });
  const page = await context.newPage();
  page.setDefaultTimeout(5000);
  page.on("pageerror", (e) => errors.push(e.message));
  await page.goto(`https://fixture.invalid/${captain ? "captains" : "threads"}/th-a`);
  const chat = page.locator('[data-slot="conversation-column"]');
  await chat.locator('[data-transcript-turn="turn-1"]').waitFor();
  // Rows that were there when the page opened find their size for a second, without motion.
  await page.waitForTimeout(settle);
  return {
    page, chat, calls, errors, close: () => context.close(),
    rows: chat.locator('[data-transcript-turn^="optimistic-queued"]'),
    /** From here on the thread is read, but its answer waits until `answer()`. */
    holdAnswers: () => {
      held = Promise.withResolvers();
      events.send(JSON.stringify({ workspaceId: "ws", type: "thread.updated", threadId: "th-a", thread }));
      return () => { held?.resolve(); held = undefined; };
    },
    /** An event as the thread's own socket brings it. */
    send: (seq, event) => socket.send(JSON.stringify({ type: "event", seq, ts: new Date().toISOString(), event })),
    // The server's next answer lists the same.
    setQueue: (next) => void (queue = next) || events.send(JSON.stringify({ workspaceId: "ws", type: "thread.queue", threadId: "th-a", queue: next })),
    /** The running turn ends and the next one starts with `message`. */
    start: (message, source) => page.evaluate(([text, src]) => {
      window.tabs.event("th-a", { type: "turn_completed", turnId: "turn-1" });
      window.tabs.event("th-a", { type: "turn_started", turnId: "turn-2", userMessage: text, source: src, senderUserId: "u-me", startedAt: new Date().toISOString() });
    }, [message, source]),
    /** Notes in every frame where `texts` stand and how often each is there. */
    watch: (texts) => page.evaluate((list) => {
      const scroller = document.querySelector('[data-slot="transcript-scroll"]');
      window.frames433 = [];
      const note = () => window.frames433.push(list.map((text) => {
        const found = [...scroller.querySelectorAll("p")].filter((el) => el.textContent.trim() === text);
        const box = found[0]?.getBoundingClientRect();
        return { n: found.length, y: box ? box.top : null };
      }));
      // Read as the last step before the frame is painted: rows correct their height in a ResizeObserver.
      const look = () => {
        const last = new ResizeObserver(() => { last.disconnect(); note(); });
        last.observe(scroller);
        window.looking = requestAnimationFrame(look);
      };
      look();
    }, texts),
    frames: () => page.evaluate(() => { cancelAnimationFrame(window.looking); return window.frames433; }),
  };
}
/** The biggest step of one text between two frames. */
/** How far it went against its way: `up` is where it ends. */
const against = (frames, i) => Math.max(0, ...frames.map((f) => (f[i].y ?? 0) - frames[0][i].y));
const biggestStep = (frames, i) => Math.max(0, ...frames.slice(1).map((f, k) => (f[i].y === null || frames[k][i].y === null ? 0 : Math.abs(f[i].y - frames[k][i].y))));

describe.skipIf(!hasChromium())("messages that wait for their turn", () => {
  test("a crew message shows its thread, not the owner and not the envelope; your own is your bubble", async () => {
    for (const captain of [true, false]) {
      const app = await open({ captain, queue: [report("q1", "The tree has its new width."), waiting("q2", "Leave the line as it is")] });
      try {
        const [theirs, mine] = [app.rows.nth(0), app.rows.nth(1)];
        expect(await theirs.innerText()).toMatch(/Tidy the sidebar\s+TH-11\s+waiting\s+The tree has its new width\./);
        expect(await theirs.locator('[data-slot="thread-avatar"]').getAttribute("data-harness")).toBe("codex");
        expect(await theirs.locator('[data-slot="person-face"]').count()).toBe(0);
        expect(await mine.innerText()).toMatch(/waiting/);
        expect(await mine.locator('[data-slot="user-message"]').innerText()).toBe("Leave the line as it is");
        expect(await app.chat.innerText()).not.toMatch(/message from|Up next/);
        const [left, right] = [await theirs.locator('[data-slot="chat-answer"]').boundingBox(), await mine.locator('[data-slot="user-message"]').boundingBox()];
        expect(left.x).toBeLessThan(right.x);
        expect(app.errors).toEqual([]);
      } finally {
        await app.close();
      }
    }
  }, 30_000);

  for (const first of ["turn", "queue"]) {
    test(`your message stays where it is when its turn starts (${first} first)`, async () => {
      const own = waiting("q1", "Also run the tests");
      const app = await open({ queue: [own], settle: 1200 });
      try {
        await app.rows.first().evaluate((el) => { window.row433 = el; });
        await app.watch([own.message]);
        if (first === "queue") app.setQueue([]);
        await app.page.waitForTimeout(80);
        await app.start(own.message);
        await app.page.waitForTimeout(80);
        if (first === "turn") app.setQueue([]);
        await app.page.waitForTimeout(500);
        const frames = await app.frames();
        expect(frames.length).toBeGreaterThan(20);
        expect(new Set(frames.map((f) => f[0].n))).toEqual(new Set([1]));
        // The answer above loses its Working line, which glides; the message never leaps.
        expect(biggestStep(frames, 0)).toBeLessThan(16);
        expect(await app.page.evaluate(() => window.row433.isConnected && window.row433.dataset.transcriptTurn)).toBe("turn-2");
        expect(await app.chat.locator('[data-slot="waiting-word"]').count()).toBe(0);
      } finally {
        await app.close();
      }
    }, 20_000);
  }

  test("in a captain's chat a crew message fades out when its turn starts, and yours glides up", async () => {
    const own = waiting("q2", "Leave the line as it is");
    const app = await open({ captain: true, settle: 1200, queue: [report("q1", "The tree has its new width."), own] });
    try {
      await app.watch(["The tree has its new width.", own.message]);
      await app.start(envelope("The tree has its new width."), fromCrew);
      app.setQueue([own]);
      await app.page.waitForTimeout(900);
      const frames = await app.frames();
      expect(Math.max(...frames.map((f) => f[0].n))).toBe(1);
      expect(frames.at(-1)[0].n).toBe(0);
      // Several frames with the row on its way out: a fade, not a cut.
      expect(frames.filter((f, i) => i > 0 && f[0].n === 1).length).toBeGreaterThan(8);
      expect(new Set(frames.map((f) => f[1].n))).toEqual(new Set([1]));
      expect(biggestStep(frames, 1)).toBeLessThan(16);
      expect(against(frames, 1)).toBeLessThan(6);
      expect(await app.rows.count()).toBe(1);
    } finally {
      await app.close();
    }
  }, 20_000);

  test("messages of one sender become one turn in the place of the first", async () => {
    const app = await open({ queue: [waiting("q1", "One"), waiting("q2", "Two"), waiting("q3", "Three")] });
    try {
      const before = await app.rows.first().boundingBox();
      await app.start("One\n\nTwo\n\nThree");
      app.setQueue([]);
      await app.page.waitForTimeout(700);
      const after = await app.chat.locator('[data-transcript-turn="turn-2"]').boundingBox();
      expect(await app.rows.count()).toBe(0);
      expect(await app.chat.getByText("Three").count()).toBe(1);
      expect(Math.abs(after.y - before.y)).toBeLessThan(80);
    } finally {
      await app.close();
    }
  }, 20_000);

  for (const [width, height] of [[1366, 768], [390, 750]]) {
    test(`${width}px: twelve waiting messages scroll with the conversation, long ones fold to three lines`, async () => {
      const long = Array.from({ length: 30 }, (_, i) => `Line ${i + 1} of the report.`).join("\n\n");
      const app = await open({ width, height, captain: true, queue: Array.from({ length: 12 }, (_, i) => report(`q${i}`, i === 11 ? long : `Report ${i}`)) });
      try {
        expect(await app.rows.count()).toBe(12);
        const composer = await app.chat.locator("textarea").boundingBox();
        expect(composer.y + composer.height).toBeLessThanOrEqual(height);
        const inner = await app.page.evaluate(() => [...document.querySelectorAll('[data-transcript-turn^="optimistic-queued"] *')].filter((el) => /auto|scroll/.test(getComputedStyle(el).overflowY) && el.scrollHeight > el.clientHeight + 1).length);
        expect(inner).toBe(0);
        const last = app.rows.last();
        expect((await last.boundingBox()).height).toBeLessThan(170);
        const folded = last.locator('[data-slot="message-collapsible"][data-collapsed]');
        const lines = await folded.evaluate((el) =>
          el.clientHeight / parseFloat(getComputedStyle(el.querySelector(".markdown-content")).lineHeight),
        );
        expect(lines).toBeCloseTo(3, 1);
        await last.getByRole("button", { name: "Show more" }).click();
        await app.page.waitForTimeout(400);
        expect((await last.boundingBox()).height).toBeGreaterThan(400);
      } finally {
        await app.close();
      }
    }, 20_000);
  }

  test("Withdraw: on hover, always on touch, and the message comes back when the server fails", async () => {
    const own = waiting("q1", "Also run the tests");
    const phone = await open({ width: 390, height: 750, touch: true, queue: [own] });
    try {
      const button = phone.rows.getByRole("button", { name: "Withdraw this message" });
      expect(await button.evaluate((el) => getComputedStyle(el.parentElement).opacity)).toBe("1");
      await button.click();
      await phone.rows.waitFor({ state: "detached" });
      expect(phone.calls).toContain("DELETE /api/threads/th-a/queue/q1");
    } finally {
      await phone.close();
    }
    const desk = await open({ queue: [own], onWithdraw: (route) => route.fulfill({ status: 500, json: { code: "withdraw_failed", message: "try again" } }) });
    try {
      const button = desk.rows.getByRole("button", { name: "Withdraw this message" });
      expect(await button.evaluate((el) => getComputedStyle(el.parentElement).opacity)).toBe("0");
      await desk.rows.hover();
      await button.click();
      await desk.page.getByText("Couldn't withdraw").first().waitFor();
      expect(await desk.rows.getByText("Also run the tests").count()).toBe(1);
      expect(await desk.rows.locator("xpath=self::*[@data-leaving]").count()).toBe(0);
    } finally {
      await desk.close();
    }
  }, 30_000);

  test("behind a cut run: one quiet line with Remove and Send, and another person's message without Withdraw", async () => {
    const app = await open({ live: false, queue: [waiting("q1", "Theirs", { senderUserId: "u-ana", afterCut: "turn-1" }), waiting("q2", "Mine", { afterCut: "turn-1" })] });
    try {
      const notice = app.chat.locator('[data-slot="after-cut-notice"]');
      expect(await notice.innerText()).toMatch(/Check what the last run did, then send\s+Remove\s+Send/);
      expect(await app.rows.nth(0).innerText()).toMatch(/Another editor · waiting/);
      expect(await app.rows.nth(0).getByRole("button", { name: "Withdraw this message" }).count()).toBe(0);
      await notice.getByRole("button", { name: "Send" }).click();
      await app.page.waitForTimeout(50);
      expect(app.calls.some((c) => c.startsWith("POST /api/threads/th-a/"))).toBe(true);
      await notice.getByRole("button", { name: "Remove" }).click();
      await app.page.waitForTimeout(600);
      expect(app.calls).toContain("DELETE /api/threads/th-a/queue/q2");
      expect(app.calls).not.toContain("DELETE /api/threads/th-a/queue/q1");
    } finally {
      await app.close();
    }
  }, 20_000);

  test("a message that could not start says so, and an image without an address still shows", async () => {
    const image = { id: "img", kind: "image", name: "shot.png", mimeType: "image/png", blobId: "b1" };
    const app = await open({ queue: [waiting("q1", "Look at this", { startError: "Device offline", attachments: [image] })] });
    try {
      expect(await app.rows.first().innerText()).toMatch(/not sent\s+Couldn't start: Device offline\. Copy the text and send it again\./);
      expect(await app.rows.first().locator("img").getAttribute("src")).toContain("/api/threads/th-a/attachments/img");
    } finally {
      await app.close();
    }
  }, 20_000);

  const shot = { id: "shot", kind: "image", name: "shot.png", mimeType: "image/png", blobId: "b1" };
  const heads = { "a command": waiting("q1", "/review"), "a reply": waiting("q1", "I'll review", { replyTo: { turnId: "turn-1", senderName: "Me", preview: "Work on the release" } }), "a plain message": waiting("q1", "Look at this") };
  for (const [name, head] of Object.entries(heads)) for (const first of ["turn", "queue"]) {
    test(`an image behind ${name} that waits on can be withdrawn, and says why it could not start (${first} first)`, async () => {
      const file = waiting("q2", "", { attachments: [shot] });
      const app = await open({ queue: [head, file] });
      try {
        if (first === "queue") app.setQueue([file]);
        await app.page.waitForTimeout(80);
        await app.start(head.message);
        await app.page.waitForTimeout(80);
        if (first === "turn") app.setQueue([file]);
        await app.page.waitForTimeout(300);
        expect(await app.chat.locator('[data-transcript-turn="turn-2"] img[src*="/attachments/shot"]').count()).toBe(0);
        expect(await app.rows.getByRole("button", { name: "Withdraw this message" }).count()).toBe(1);
        app.setQueue([{ ...file, startError: "Device offline" }]);
        await app.rows.getByText("Couldn't start: Device offline").waitFor();
        expect(app.errors).toEqual([]);
      } finally {
        await app.close();
      }
    }, 20_000);
  }

  test("of two equal commands the one that still waits has its image, and only it", async () => {
    const second = waiting("later", "/review", { createdAt: ago(110), attachments: [shot] });
    const app = await open({ firstMessage: "/review", queue: [second] });
    try {
      await app.rows.getByRole("button", { name: "Withdraw this message" }).waitFor();
      await app.page.waitForTimeout(300);
      expect(await app.rows.locator('img[src*="/attachments/shot"]').count()).toBe(1);
      expect(await app.chat.locator('[data-transcript-turn="turn-1"] img').count()).toBe(0);
      expect(app.errors).toEqual([]);
    } finally {
      await app.close();
    }
  }, 20_000);

  test("an image that goes with the message before it shows in that turn, once", async () => {
    const app = await open({ queue: [heads["a plain message"], waiting("q2", "", { attachments: [shot] })] });
    try {
      await app.start("Look at this");
      await app.page.waitForTimeout(80);
      expect(await app.chat.locator('img[src*="/attachments/shot"]').count()).toBe(1);
      app.setQueue([]);
      await app.page.waitForTimeout(500);
      expect(await app.chat.locator('img[src*="/attachments/shot"]').count()).toBe(1);
      expect(await app.chat.locator('[data-transcript-turn="turn-2"] img[src*="/attachments/shot"]').count()).toBe(1);
      expect(await app.rows.count()).toBe(0);
    } finally {
      await app.close();
    }
  }, 20_000);

  test("the sender line of a message stays in a code example, on screen and in Copy", async () => {
    const body = 'Example\n\n```text\nfirst\n\n[message from TH-11 "Tidy the sidebar"]\nlast\n```';
    const app = await open({ queue: [report("q1", body)] });
    try {
      await app.page.evaluate(() => Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText: async (t) => { window.copied433 = t; } } }));
      await app.rows.hover();
      await app.rows.getByRole("button", { name: "Copy message" }).click();
      expect(await app.page.evaluate(() => window.copied433)).toBe(body);
      expect(await app.rows.textContent()).toContain("[message from TH-11");
    } finally {
      await app.close();
    }
  }, 20_000);

  test("an answer that was read before the turn started doesn't take its row away", async () => {
    const own = waiting("q1", "Resume after the update", { held: true });
    const app = await open({ live: false, queue: [own] });
    try {
      const answer = app.holdAnswers();
      await app.page.waitForTimeout(900);
      app.send(5, { type: "turn_started", turnId: "turn-2", userMessage: own.message, startedAt: new Date().toISOString() });
      await app.chat.locator('[data-transcript-turn="turn-2"]').waitFor();
      app.setQueue([]);
      answer();
      await app.page.waitForTimeout(1500);
      expect(await app.chat.locator('[data-transcript-turn="turn-2"]').count()).toBe(1);
      expect(await app.chat.getByText(own.message).count()).toBe(1);
    } finally {
      await app.close();
    }
  }, 20_000);

  test("a refused Withdraw keeps a message that came meanwhile", async () => {
    const [own, later] = [waiting("q1", "Also run the tests"), waiting("q2", "And the docs", { createdAt: ago(1) })];
    const gate = Promise.withResolvers();
    const app = await open({ queue: [own], onWithdraw: async (route) => { await gate.promise; return route.fulfill({ status: 500, json: { code: "withdraw_failed", message: "try again" } }); } });
    try {
      await app.rows.hover();
      await app.rows.getByRole("button", { name: "Withdraw this message" }).click();
      app.setQueue([own, later]);
      await app.rows.getByText(later.message).waitFor();
      gate.resolve();
      await app.page.getByText("Couldn't withdraw").first().waitFor();
      await app.page.waitForTimeout(1500);
      expect((await app.rows.allInnerTexts()).join(" ")).toMatch(/Also run the tests[^]*And the docs/);
      expect(await app.rows.count()).toBe(2);
    } finally {
      await app.close();
    }
  }, 20_000);

  for (const first of ["answer", "queue"]) {
    test(`a message that comes while the thread is read stays (${first} first)`, async () => {
      const [own, later] = [waiting("q1", "Also run the tests"), waiting("q2", "And the docs", { createdAt: ago(1) })];
      const app = await open({ queue: [own] });
      try {
        const answer = app.holdAnswers();
        await app.page.waitForTimeout(900);
        if (first === "answer") {
          answer();
          await app.page.waitForTimeout(150);
        }
        app.setQueue([own, later]);
        await app.rows.getByText(later.message).waitFor();
        answer();
        await app.page.waitForTimeout(1500);
        expect(await app.rows.count()).toBe(2);
        expect(await app.rows.nth(1).getByRole("button", { name: "Withdraw this message" }).count()).toBe(1);
      } finally {
        await app.close();
      }
    }, 20_000);
  }

  test("a plan sent while the agent works waits as a plan, and nothing is steered", async () => {
    let sent;
    const app = await open({ onSend: (route) => {
      sent = route.request().postDataJSON();
      const queued = waiting("q9", sent.message, { planMode: sent.planMode, createdAt: new Date().toISOString() });
      app.setQueue([queued]);
      return route.fulfill({ status: 202, json: { queued } });
    } });
    try {
      await app.chat.locator("textarea").fill("/plan Split the release in two");
      await app.watch(["/planSplit the release in two"]);
      await app.page.keyboard.press("Enter");
      await app.rows.waitFor();
      await app.page.waitForTimeout(400);
      expect([sent.message, sent.planMode]).toEqual(["Split the release in two", true]);
      expect(app.calls.filter((c) => c.endsWith("/steer"))).toEqual([]);
      expect(await app.rows.innerText()).toMatch(/\/plan\s*Split the release in two\s+waiting/);
      expect(await app.chat.locator("textarea").inputValue()).toBe("");
      const frames = await app.frames();
      const from = frames.findIndex((f) => f[0].n > 0);
      expect(from).toBeGreaterThan(-1);
      expect(new Set(frames.slice(from).map((f) => f[0].n))).toEqual(new Set([1]));
    } finally {
      await app.close();
    }
  }, 20_000);

  test("a plan is never the answer to an open question, also when the question came while it was typed", async () => {
    for (const typedBefore of [true, false]) {
      let sent;
      const app = await open({ onSend: (route) => {
        sent = route.request().postDataJSON();
        return route.fulfill({ status: 202, json: { queued: waiting("q9", sent.message, { planMode: true }) } });
      } });
      try {
        const box = app.chat.locator("textarea").first();
        if (typedBefore) await box.fill("/plan Research only");
        await app.page.evaluate(() => window.tabs.event("th-a", { type: "question_requested", turnId: "turn-1", questionId: "q-1", questions: [{ id: "one", header: "Region", prompt: "Which region?", options: [{ label: "US" }, { label: "EU" }], allowOther: true }] }));
        await app.page.getByText("Which region?").first().waitFor();
        if (!typedBefore) await box.fill("/plan Research only");
        await box.press("Enter");
        await app.page.waitForTimeout(400);
        expect([sent?.message, sent?.planMode]).toEqual(["Research only", true]);
        expect(app.calls.filter((c) => c.endsWith("/answer"))).toEqual([]);
      } finally {
        await app.close();
      }
    }
  }, 30_000);

  test("a send that turns out to wait keeps its row", async () => {
    const app = await open({ live: false, onSend: (route) => route.fulfill({ status: 202, json: { queued: waiting("q9", route.request().postDataJSON().message, { held: true, createdAt: new Date().toISOString() }) } }) });
    try {
      await app.chat.locator("textarea").fill("Ship it tomorrow");
      await app.watch(["Ship it tomorrow"]);
      await app.page.keyboard.press("Enter");
      await app.chat.locator('[data-slot="turn-hold-notice"]').waitFor();
      await app.page.waitForTimeout(400);
      const frames = await app.frames();
      const from = frames.findIndex((f) => f[0].n > 0);
      expect(new Set(frames.slice(from).map((f) => f[0].n))).toEqual(new Set([1]));
      expect(await app.rows.innerText()).toMatch(/Ship it tomorrow\s+waiting/);
    } finally {
      await app.close();
    }
  }, 20_000);
});
