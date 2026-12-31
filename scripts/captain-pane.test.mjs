import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";

// TON-612: a linked captain tab in the right pane uses the full captain page's chat visibility
// (silent replies, crew bookkeeping, malformed leading markers), while crew threads stay transcripts.

let browser;
let script;
let css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([
    buildFixture("packages/views/workspace-panel/__tests__/captain-pane.fixture.tsx", { profiling: true }),
    buildAppCss(),
  ]);
  browser = await chromium.launch();
}, 180_000);
afterAll(async () => {
  await browser?.close();
});

function detailPayload(id) {
  const thread = {
    id, code: "TH-74", title: "ton618", isCaptain: true, workspaceId: "ws", targetId: "local",
    cwd: "/Users/lee/dev/acme", harness: "claude-code", modelKey: "m", routeId: "r", effort: "high",
    status: "idle", permissionMode: "default", createdByUserId: "u-me",
    lastActivityAt: new Date().toISOString(), createdAt: "2026-12-28T10:00:00Z", updatedAt: "2026-12-28T10:00:00Z",
  };
  return { thread, turns: [], blocks: [], latestSeq: 1, totalTurns: 0, liveActive: false };
}

async function open(scenario, { width = 820, height = 760, gateThreadId = null, customDetail = null } = {}) {
  const context = await browser.newContext({ viewport: { width, height }, reducedMotion: "reduce" });
  const page = await context.newPage();
  page.setDefaultTimeout(6000);
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  let release = null;
  const gate = gateThreadId ? new Promise((resolve) => { release = resolve; }) : null;
  await context.routeWebSocket(/.*/, () => {});
  await context.route("**/*", async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    if (url.hostname !== "fixture.invalid") return route.abort();
    const p = url.pathname;
    if (p === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (p === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (!p.startsWith("/api/")) {
      return route.fulfill({
        contentType: "text/html",
        body: '<!doctype html><html class="light" data-theme="light"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="stylesheet" href="/app.css"></head><body class="bg-panel"><div id="root"></div><script type="module" src="/fixture.js"></script></body></html>',
      });
    }
    if (gateThreadId && p === `/api/threads/${gateThreadId}`) {
      await gate;
      return route.fulfill({ json: customDetail ?? detailPayload(gateThreadId) });
    }
    if (/^\/api\/threads\/[^/]+$/.test(p)) {
      const id = p.split("/").at(-1);
      return route.fulfill({ json: customDetail ?? detailPayload(id) });
    }
    if (p === "/api/auth/me") return route.fulfill({ json: { userId: "u-me", kind: "user", role: "owner", name: "Me", activeWorkspaceId: "ws" } });
    if (p === "/api/cloud") return route.fulfill({ json: { enabled: false } });
    if (p.includes("/files") || p.includes("/git")) return route.fulfill({ json: [] });
    return route.fulfill({ json: p.endsWith("s") ? [] : {} });
  });
  await page.goto(`https://fixture.invalid/?scenario=${scenario}`);
  await page.waitForFunction(() => Boolean(window.paneFixture));
  return { page, context, errors, releaseDetail: () => release?.() };
}

const pane = (page) => page.locator('[data-slot="side-thread-view"]');

describe.skipIf(!hasChromium())("linked captain tab in the right pane (TON-612)", () => {
  test("hides silent crew work and malformed automation notes, and shows the real reply in chat layout", async () => {
    const { page, context, errors } = await open("history");
    try {
      await page.locator('[data-slot="chat-captain"]').waitFor();
      expect(await page.getByText("Everything is shipped and verified.").count()).toBe(1);
      const text = await pane(page).innerText();
      expect(text).not.toContain("[no-reply]");
      expect(text).not.toContain("已将 FL-40");
      expect(text).not.toContain("Worked for");
      expect(text).not.toContain("[crew update]");
      // The automation prompt row still names the wake-up.
      expect(text).toContain("FL-40 follow-up");
      expect(errors).toEqual([]);
    } finally {
      await context.close();
    }
  }, 20_000);

  test("a live streaming [no-reply] stays out of the right pane", async () => {
    const { page, context, errors } = await open("live");
    try {
      await pane(page).waitFor();
      await page.evaluate(() => window.paneFixture.emitText("[no-"));
      await page.waitForTimeout(80);
      await page.evaluate(() => window.paneFixture.emitText("reply]"));
      await page.waitForTimeout(120);
      expect(await pane(page).innerText()).not.toContain("[no-");
      await page.evaluate(() => window.paneFixture.emitText("[no-reply]已将 FL-40 的步骤"));
      await page.waitForTimeout(120);
      const text = await pane(page).innerText();
      expect(text).not.toContain("[no-reply]");
      expect(text).not.toContain("Worked for");
      expect(errors).toEqual([]);
    } finally {
      await context.close();
    }
  }, 20_000);

  test("warm reopen from a fresh stream hides silent replies before detail arrives", async () => {
    const { page, context, errors, releaseDetail } = await open("warm", { gateThreadId: "cap-warm" });
    try {
      await page.locator('[data-slot="chat-captain"]').waitFor();
      expect(await page.getByText("Everything is shipped and verified.").count()).toBe(1);
      expect(await pane(page).innerText()).not.toContain("[no-reply]");
      releaseDetail();
      await page.waitForTimeout(150);
      expect(await pane(page).innerText()).not.toContain("[no-reply]");
      expect(errors).toEqual([]);
    } finally {
      await context.close();
    }
  }, 20_000);

  test("an unconfirmed snapshot shows a skeleton instead of raw markers until detail confirms", async () => {
    const { page, context, errors } = await open("snapshot", { gateThreadId: "cap-snap" });
    try {
      await page.locator('[data-slot="transcript-skeleton"]').waitFor();
      expect(await pane(page).innerText()).not.toContain("[no-reply]");
      await page.evaluate(() => window.paneFixture.answerDetail());
      await page.locator('[data-slot="chat-captain"]').waitFor();
      expect(await page.getByText("Everything is shipped and verified.").count()).toBe(1);
      expect(await pane(page).innerText()).not.toContain("[no-reply]");
      expect(errors).toEqual([]);
    } finally {
      await context.close();
    }
  }, 20_000);

  test("an ordinary crew thread keeps its transcript rendering", async () => {
    const { page, context, errors } = await open("crew");
    try {
      await page.getByText("All tests pass on this branch.").waitFor();
      expect(await page.locator('[data-slot="chat-captain"]').count()).toBe(0);
      expect(await page.locator('[data-slot="chat-working-summary"]').count()).toBe(0);
      expect(errors).toEqual([]);
    } finally {
      await context.close();
    }
  }, 20_000);

  test("a glued automation note stays hidden between live streaming deltas", async () => {
    const { page, context, errors } = await open("live-auto");
    try {
      await pane(page).waitFor();
      const bodies = [];
      for (const delta of ["[no-", "reply]", "已将进度同步", "，检查结束。"]) {
        await page.evaluate((d) => window.paneFixture.emitText(d), delta);
        await page.waitForTimeout(180);
        bodies.push(await page.locator("body").innerText());
      }
      for (const body of bodies) {
        expect(body).not.toContain("[no-");
        expect(body).not.toContain("已将进度同步");
      }
      expect(errors).toEqual([]);
    } finally {
      await context.close();
    }
  }, 20_000);

  for (const [kind, path, captainKind] of [["captain", "captains", undefined], ["workstream", "workstreams", "workstream"]]) {
    test(`Copy link from a linked ${kind} points at the linked thread, not the parent page`, async () => {
      const id = "cap-detail";
      const base = detailPayload(id);
      const thread = { ...base.thread, id, code: "TH-88", title: "Harbor", isCaptain: true, captainKind };
      const now = new Date().toISOString();
      const customDetail = {
        ...base, thread, totalTurns: 1, latestSeq: 1,
        turns: [{ id: "t", threadId: id, turnIndex: 1, userMessage: "Run report", senderUserId: "u-me", harness: "claude-code", modelKey: "m", routeId: "r", status: "completed", startedAt: now, completedAt: now }],
        blocks: [{ id: "b", turnId: "t", seq: 1, kind: "text", content: "Quarterly results", createdAt: now }],
      };
      const { page, context, errors } = await open("detail", { width: 900, height: 690, customDetail });
      try {
        await page.getByText("Quarterly results", { exact: true }).first().waitFor();
        await page.evaluate(() => {
          history.replaceState(null, "", "/captains/page-1");
          Object.defineProperty(navigator, "clipboard", {
            configurable: true,
            value: { writeText: async (v) => { window.reviewClip = v; } },
          });
        });
        await page.getByText("Quarterly results", { exact: true }).first().hover();
        await page.getByRole("button", { name: "More message actions" }).last().click();
        await page.getByRole("menuitem", { name: "Copy link", exact: true }).click();
        await page.waitForFunction(() => Boolean(window.reviewClip));
        expect(await page.evaluate(() => window.reviewClip)).toBe(`https://fixture.invalid/${path}/cap-detail#turn-t`);
        expect(errors).toEqual([]);
      } finally {
        await context.close();
      }
    }, 20_000);
  }
});

describe.skipIf(!hasChromium())("the hint and the fades of a thread in the pane (TON-616)", () => {
  const hint = (page) => page.locator('[data-slot="side-thread-hint"]');
  const opened = async (page) => {
    await page.locator('[data-slot="transcript-scroll"].opacity-100').waitFor();
    await page.waitForTimeout(300);
  };
  /** Scrolls to `top` (when given) and reads what both fades show once they are settled. */
  const fades = (page, top) => page.evaluate(async (y) => {
    const scroller = document.querySelector('[data-slot="transcript-scroll"]');
    const end = scroller.scrollHeight - scroller.clientHeight;
    if (y !== undefined) scroller.scrollTop = y < 0 ? end + y : y;
    await new Promise((done) => setTimeout(done, 200));
    const opacity = (slot) => Number(getComputedStyle(document.querySelector(`[data-slot="${slot}"]`)).opacity);
    return [opacity("side-thread-top-fade"), opacity("side-thread-bottom-fade")];
  }, top);

  test("one short line names the thread, starts where the messages do and draws no line", async () => {
    const texts = {};
    // A narrow pane, and one wide enough for the messages to stand in the middle.
    for (const [kind, width] of [["crew", 560], ["side", 390], ["other", 1100]]) {
      const { page, context, errors } = await open(`long-${kind}`, { width });
      try {
        await opened(page);
        texts[kind] = (await hint(page).innerText()).replace(/\s+/g, " ").trim();
        const at = await page.evaluate(() => {
          const row = document.querySelector('[data-slot="side-thread-hint"]');
          const word = document.createTreeWalker(row, NodeFilter.SHOW_TEXT).nextNode();
          const range = document.createRange();
          range.selectNodeContents(word);
          const answer = [...document.querySelectorAll('[data-slot="transcript-turns"] p')].find((el) => el.textContent.startsWith("The build")).getBoundingClientRect();
          const lines = [...row.querySelectorAll("*")].filter((el) => el.getBoundingClientRect().height <= 1 && el.getBoundingClientRect().width > 4);
          const icon = row.querySelector("svg.lucide-git-fork");
          return { left: (icon ?? range).getBoundingClientRect().left - answer.left, height: row.offsetHeight, lines: lines.length };
        });
        expect(Math.abs(at.left)).toBeLessThan(6); // the scrollbar takes its share of a centred column
        expect(at).toMatchObject({ height: 28, lines: 0 });
        if (kind !== "other") {
          await hint(page).getByRole("button", { name: "Atlas" }).click();
          expect(await page.evaluate(() => window.paneFixture.openedParent())).toBe(1);
        }
        expect(await hint(page).getByRole("link", { name: "Open full page" }).count()).toBe(kind === "side" ? 0 : 1);
        expect(errors).toEqual([]);
      } finally {
        await context.close();
      }
    }
    expect(texts).toEqual({ crew: "Crew of Atlas", side: "Side thread of Atlas", other: "TH-2832 Slow query on the billing page" });
  }, 30_000);

  test("each edge fades only while something is scrolled past it, without a React render", async () => {
    const { page, context } = await open("long-live");
    const count = () => page.evaluate(() => window.paneFixture.renders());
    try {
      await opened(page);
      // The counter works: it counted the mount, and it counts an update.
      const mounted = await count();
      expect(mounted).toBeGreaterThan(0);
      await page.evaluate(() => window.paneFixture.emitText("On it."));
      await page.getByText("On it.").waitFor();
      expect(await count()).toBeGreaterThan(mounted);

      expect(await fades(page)).toEqual([1, 0]);
      expect(await fades(page, 300)).toEqual([1, 1]);
      const renders = await count();
      expect(await fades(page, 400)).toEqual([1, 1]);
      expect(await fades(page, 12)).toEqual([0.5, 1]);
      expect(await fades(page, 0)).toEqual([0, 1]);
      expect(await count()).toBe(renders);
      expect(await fades(page, -12)).toEqual([1, 0.5]);
      expect(await fades(page, -0.0001)).toEqual([1, 0]);
    } finally {
      await context.close();
    }
  }, 20_000);

  test("a chat that fits has no fade", async () => {
    const { page, context } = await open("crew");
    try {
      await opened(page);
      expect(await fades(page)).toEqual([0, 0]);
    } finally {
      await context.close();
    }
  }, 20_000);

  test("an answer that grows below the reader brings the bottom fade; one that is followed never does", async () => {
    const { page, context } = await open("long-live");
    try {
      await opened(page);
      const followed = await page.evaluate(async () => {
        const fade = document.querySelector('[data-slot="side-thread-bottom-fade"]');
        const scroller = document.querySelector('[data-slot="transcript-scroll"]');
        const before = scroller.scrollHeight;
        let most = 0;
        for (let i = 0; i < 40; i += 1) {
          window.paneFixture.emitText("More of the answer, long enough to wrap onto another line soon. ");
          await new Promise((done) => requestAnimationFrame(done));
          most = Math.max(most, Number(getComputedStyle(fade).opacity));
        }
        return { most, grew: scroller.scrollHeight - before };
      });
      expect(followed.grew).toBeGreaterThan(40);
      expect(followed.most).toBe(0);

      // The reader moves up a little, so the chat stops following: from there growth alone does it.
      await page.locator('[data-slot="transcript-scroll"]').hover();
      await page.mouse.wheel(0, -8);
      const [, little] = await fades(page);
      expect(little).toBeGreaterThan(0);
      expect(little).toBeLessThan(1);
      const top = () => page.locator('[data-slot="transcript-scroll"]').evaluate((el) => el.scrollTop);
      const place = await top();
      await page.evaluate(() => window.paneFixture.emitText("More of the answer, below the reader. ".repeat(20)));
      expect(await fades(page)).toEqual([1, 1]);
      expect(await top()).toBe(place);
    } finally {
      await context.close();
    }
  }, 20_000);

  test("streamed text that adds no line reads no layout for the fades", async () => {
    const { page, context } = await open("long-live");
    try {
      await opened(page);
      const reads = await page.evaluate(async () => {
        const wait = (ms) => new Promise((done) => setTimeout(done, ms));
        window.paneFixture.emitText("Go");
        await wait(500);
        const own = Object.getOwnPropertyDescriptor(Element.prototype, "scrollHeight");
        const count = { fades: 0 };
        Object.defineProperty(Element.prototype, "scrollHeight", {
          ...own,
          get() {
            if (new Error().stack.includes("calculateEdgeFade")) count.fades += 1;
            return own.get.call(this);
          },
        });
        const scroller = document.querySelector('[data-slot="transcript-scroll"]');
        for (let i = 0; i < 20; i += 1) {
          window.paneFixture.emitText(".");
          await wait(20);
        }
        await wait(200);
        const streaming = count.fades;
        // The counter does see the fades: a scroll reads once for each edge.
        scroller.scrollTop -= 100;
        await wait(100);
        return { streaming, scrolled: count.fades - streaming };
      });
      expect(reads.streaming).toBe(0);
      expect(reads.scrolled).toBeGreaterThanOrEqual(2);
    } finally {
      await context.close();
    }
  }, 20_000);
});
