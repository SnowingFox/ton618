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
    buildFixture("packages/views/workspace-panel/__tests__/captain-pane.fixture.tsx"),
    buildAppCss(),
  ]);
  browser = await chromium.launch();
}, 60_000);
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
