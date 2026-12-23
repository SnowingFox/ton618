import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";

// TON-219 on the real thread routes in a real browser (HTTP and sockets mocked): where a click on a
// thread goes, what the tabs do, whose question an answer belongs to, and what a second live thread
// costs in requests and sockets.

let browser;
let script;
let css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture("packages/views/workspace-panel/__tests__/thread-tabs.fixture.tsx"), buildAppCss()]);
  browser = await chromium.launch();
}, 30_000);
afterAll(async () => {
  await browser?.close();
});

const at = "2026-12-22T10:00:00Z";
const thread = (id, n, title, patch = {}) => ({
  id, code: `TH-${n}`, title, workspaceId: "ws", targetId: "local", cwd: "/repo", harness: "claude-code", modelKey: "m", routeId: "r",
  effort: "high", status: "idle", permissionMode: "default", createdByUserId: "u-me", createdAt: at, updatedAt: at, lastActivityAt: at, ...patch,
});
const threads = () => ({
  "th-a": thread("th-a", 1, "Checkout release"),
  "th-b": thread("th-b", 2, "Fix uploads", { captainId: "cap", permissionMode: "bypassPermissions", modelKey: "other-model" }),
  "th-c": thread("th-c", 3, "Slow query"),
  cap: thread("cap", 4, "Atlas", { isCaptain: true }),
  gone: thread("gone", 5, "Private notes"),
  old: thread("old", 6, "Old work", { archived: true }),
});
const SAID = "See TH-2 and TH-3. Also TH-1, TH-4 and TH-5.";
const detail = (t, said = SAID) => ({
  thread: t, latestSeq: 5, totalTurns: 1, liveActive: t.setup?.phase === "cloning",
  turns: [{ id: `turn-${t.id}`, threadId: t.id, userMessage: `Question to ${t.title}`, senderUserId: "u-me", harness: "claude-code", modelKey: "m", routeId: "r", ...(t.setup?.phase === "cloning" ? { status: "running", startedAt: t.setup.startedAt } : { status: "completed", startedAt: at, completedAt: at }), setupStatus: t.setup }],
  blocks: t.setup?.phase === "cloning" ? [] : [{ id: `text-${t.id}`, turnId: `turn-${t.id}`, seq: 2, kind: "text", content: said, createdAt: at, updatedAt: at }],
});

/** An outcome the captain Atlas started from its chat. */
const outcome = {
  outcome: {
    id: "out", code: "OUT-1", captainId: "cap", title: "Faster checkout", metric: "Checkout time", unit: "s", direction: "down", kind: "one_time",
    baseline: 9, target: 4, current: 7, status: "running", budget: {}, tasks: [], readings: [], links: [], createdAt: at, updatedAt: at,
  },
  readings: [],
  events: [{ id: "ev", kind: "started_from_chat", threadId: "cap", turnId: "turn-cap", actorKind: "user", createdAt: at }],
};

/** One browser profile on `/threads/th-a`, with every request and open socket on record. */
async function open({ width = 1440, height = 900, path = "/threads/th-a", all = threads(), status = {}, goals = [], prs = [] } = {}) {
  const context = await browser.newContext({ viewport: { width, height } });
  const app = { context, all, status, requests: [], posts: [], sockets: [], errors: [] };
  await context.routeWebSocket(/.*/, (ws) => {
    const socket = { path: new URL(ws.url()).pathname, open: true };
    app.sockets.push(socket);
    ws.onClose(() => { socket.open = false; });
  });
  await context.route("**/*", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const p = url.pathname;
    if (p === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (p === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (!p.startsWith("/api/")) return route.fulfill({ contentType: "text/html", body: `<!doctype html><link rel="stylesheet" href="/app.css"><body class="bg-panel"><div id="root"></div><script type="module" src="/fixture.js"></script></body>` });
    if (request.method() !== "GET") {
      app.posts.push({ path: p, method: request.method(), body: request.postDataJSON() });
      return route.fulfill({ status: 200, json: {} });
    }
    app.requests.push(p + url.search);
    if (p === "/api/auth/me") return route.fulfill({ json: { userId: "u-me", kind: "user", role: "owner", name: "Me" } });
    if (p === "/api/threads") return route.fulfill({ json: Object.values(app.all).filter((t) => !t.archived && !app.status[t.id]) });
    const id = /^\/api\/threads\/([^/]+)$/.exec(p)?.[1];
    if (id) {
      if (app.status[id]) return route.fulfill({ status: app.status[id], json: { code: "not_found", error: "thread not found", message: "thread not found" } });
      return route.fulfill({ json: detail(app.all[id]) });
    }
    if (p === "/api/captains/cap/crew") return route.fulfill({ json: [] });
    if (p === "/api/bots/cap/prs") return route.fulfill({ json: { pullRequests: prs } });
    if (p === "/api/outcomes") return route.fulfill({ json: goals });
    if (p === "/api/bots/cap/integrations") return route.fulfill({ json: { providers: [] } });
    if (p === "/api/captains/cap/memory") return route.fulfill({ json: { entries: [], counts: { active: 0 } } });
    if (p === "/api/drive/cap/summary") return route.fulfill({ json: { fileCount: 0, folderCount: 0, recent: [] } });
    if (p === "/api/outcomes/OUT-1") return route.fulfill({ json: outcome });
    if (p === "/api/fleet/summary") return route.fulfill({ json: { threads: [], captains: [], totalThreads: 0, workingCount: 0 } });
    return p.endsWith("s") ? route.fulfill({ json: [] }) : route.fulfill({ status: 404, json: { code: "not_found", error: "not found", message: "not found" } });
  });
  const page = await context.newPage();
  page.setDefaultTimeout(5000);
  page.on("pageerror", (e) => app.errors.push(e.message));
  Object.assign(app, {
    page,
    chat: page.locator('[data-slot="conversation-column"]'),
    pane: page.locator('[data-slot="side-thread-view"]'),
    chip: (scope, id) => scope.locator(`[data-slot="thread-entity-chip"][data-thread-id="${id}"]`).first(),
    tab: (id) => page.locator(`[data-tab="side:${id}"]`),
    tabs: () => page.locator('[data-slot="workspace-panel-strip"] [data-tab]').evaluateAll((els) => els.map((el) => el.dataset.tab)),
    path: () => new URL(page.url()).pathname,
    live: () => app.sockets.filter((s) => s.open).map((s) => s.path.split("/").at(-1)).sort(),
    lists: () => app.requests.filter((r) => r.startsWith("/api/threads?")).length,
  });
  await page.goto(`https://fixture.invalid${path}`);
  if (path === "/threads/th-a") await app.chip(app.chat, "th-b").waitFor();
  return app;
}
const TIMEOUT = 20_000;
async function run(options, body) {
  const app = await open(options);
  try {
    await body(app);
    expect(app.errors).toEqual([]);
  } finally {
    await app.context.close();
  }
}

describe.skipIf(!hasChromium())("a thread the server can't send (TON-407)", () => {
  test("says so instead of \"No messages\", and Try again loads it", () => run({ path: "/threads/th-c", status: { "th-c": 503 } }, async ({ page, status }) => {
    await page.getByText("This thread could not load.").waitFor();
    expect(await page.getByText("No messages in this thread yet").count()).toBe(0);
    delete status["th-c"];
    await page.getByRole("button", { name: "Try again" }).click();
    await page.getByText("Question to Slow query").waitFor();
  }), TIMEOUT);
});

describe.skipIf(!hasChromium())("the setup line on a phone (TON-425)", () => {
  test("a long reason ends in an ellipsis, and the time beside it stays visible", () => run({
    path: "/threads/th-c", width: 390, height: 844,
    all: { ...threads(), "th-c": thread("th-c", 3, "Slow query", { setup: {
      phase: "ready", elapsedMs: 14_000, sandbox: { sandboxId: "s", requestId: "r", noCode: true, noCodeReason: "the thread has no project, so there is nothing to check out" },
      steps: [{ id: "sandbox_start", label: "Start sandbox", status: "completed", detail: "Agent37 · default · Small, started from a snapshot of the main branch", durationMs: 880 }],
    } }) },
  }, async ({ page }) => {
    const reason = page.locator('[data-slot="setup-no-code"]');
    await reason.waitFor();
    expect(await reason.evaluate((el) => el.scrollWidth > el.clientWidth)).toBe(true);
    const right = (l) => l.evaluate((el) => el.getBoundingClientRect().right);
    const line = await right(page.locator('[data-slot="setup-environment"]'));
    expect(await right(reason.locator("xpath=following-sibling::span"))).toBeLessThanOrEqual(line);
    await page.getByRole("button", { name: /Set up environment/ }).click();
    const took = page.locator('[data-slot="setup-environment"]').getByText("0.9s");
    await took.waitFor();
    expect(await right(took)).toBeLessThanOrEqual(line);
  }), TIMEOUT);
});

describe.skipIf(!hasChromium())("the running setup line on the narrowest phone (TON-425)", () => {
  test("the bar gives way first: the step, its percentage and the time stay in sight", () => run({
    path: "/threads/th-c", width: 320, height: 700,
    all: { ...threads(), "th-c": thread("th-c", 3, "Slow query", { setup: {
      phase: "cloning", percent: 78, repo: "acme/a-very-long-repository-name", startedAt: new Date(Date.now() - 14_000).toISOString(), updatedAt: new Date().toISOString(),
      steps: [{ id: "clone", label: "Clone", status: "running", detail: "acme/a-very-long-repository-name", percent: 78 }],
    } }) },
  }, async ({ page }) => {
    const line = page.locator('[data-slot="setup-environment-current"]');
    await line.waitFor();
    const seen = await line.evaluate((el) => {
      const edge = el.parentElement.getBoundingClientRect().right; // this element clips
      return {
        label: el.querySelector(".truncate").clientWidth,
        time: el.querySelector('[data-slot="setup-environment-elapsed"]').getBoundingClientRect().right <= edge + 0.5,
      };
    });
    expect(seen.label).toBeGreaterThan(20);
    expect(seen.time).toBe(true);
  }), TIMEOUT);
});

describe.skipIf(!hasChromium())("Overview sections (TON-4)", () => {
  test("Overview and + show the same launcher, with a real trend and keyboard search", () => run({
    path: "/captains/cap",
    goals: [{ ...outcome.outcome, status: "paused", direction: "lower",
      budget: { approved: true, totalUsd: 100, spentUsd: 25 },
      readings: [9, 8, 7].map((value, i) => ({ id: `r${i}`, value, measuredAt: `2026-12-2${i}T10:00:00Z` })),
    }],
    prs: [{ title: "Check totals", number: 42, url: "https://example.org/pull/42", state: "open" }],
  }, async ({ page, tabs, pane }) => {
    const home = page.locator('[data-slot="panel-home"]');
    const search = home.getByRole("combobox");
    const goal = home.getByRole("button", { name: /Faster checkout/ });
    await goal.waitFor();
    expect(await home.getByRole("table", { name: /Faster checkout/ }).locator("tbody tr").count()).toBe(3);
    expect(await tabs()).toEqual(["overview"]);
    expect(await home.locator('[data-slot="panel-section-header"]').evaluateAll((els) => els.map((el) => el.textContent))).toEqual(["Outcomes1", "More"]);
    expect(await home.getByText("7 of 4 s").isVisible()).toBe(true);
    expect(await home.getByText(/Limits|Budget/).count()).toBe(0);
    expect(await home.locator('[data-page="files"]').evaluate((el) => [el.offsetHeight, el.querySelector("svg").clientWidth])).toEqual([28, 14]);
    expect(await home.locator('[data-page="threads"] svg').evaluate((el) => el.clientWidth)).toBe(16);
    const trend = home.locator('[data-slot="outcome-trend"]');
    expect(await trend.evaluate((svg) => [svg.clientWidth, svg.clientHeight, svg.querySelector("polyline").points.length])).toEqual([64, 20, 3]);
    await home.getByRole("button", { name: "More" }).click();
    await page.keyboard.press("/");
    expect(await search.evaluate((el) => el === document.activeElement)).toBe(true);
    await search.fill("#42");
    await search.press("Enter");
    expect(await page.evaluate(() => window.externalUrl)).toBe("https://example.org/pull/42");
    expect(await home.getByRole("button", { name: "More" }).getAttribute("aria-expanded")).toBe("false");
    await page.locator('[data-slot="workspace-panel-add"]').click();
    await page.locator('[data-tab="new"] [aria-selected=true]').waitFor();
    expect(await search.evaluate((el) => el === document.activeElement)).toBe(true);
    expect(await home.getByText(/Limits|Budget/).count()).toBe(0);
    await goal.click();
    await page.locator('[data-tab="outcomes"] [aria-selected=true]').waitFor();
    await page.locator('[data-tab="new"] [role=tab]').click();
    await search.fill("files");
    await search.press("Enter");
    await page.locator('[data-tab="files"] [aria-selected=true]').waitFor();
    await page.locator('[data-slot="workspace-panel-add"]').click();
    await search.fill("TH-");
    await home.getByText("Fix uploads").waitFor();
    await search.press("ArrowDown");
    await search.press("Enter");
    await pane.getByText("Question to Fix uploads").waitFor();
    expect(await tabs()).toContain("side:th-b");
  }), TIMEOUT);

  test("Outcomes title, count and arrow leave the previously viewed goal and open the list", () => run({
    path: "/captains/cap", goals: [outcome.outcome],
  }, async ({ page }) => {
    const home = page.locator('[data-slot="panel-home"]');
    const header = home.getByRole("button", { name: "Outcomes 1", exact: true });
    const goal = home.getByRole("button", { name: /Faster checkout/ });
    const detail = page.locator('[data-slot="outcome-detail"][data-outcome="OUT-1"]');
    const list = page.locator('[data-slot="outcomes-tab"] [data-slot="outcome-card"]');
    expect(await header.getAttribute("aria-expanded")).toBeNull();
    expect(await header.locator("svg").count()).toBe(1);
    for (const part of ["title", "count", "arrow"]) {
      await goal.press("Enter");
      await detail.waitFor();
      expect(await detail.getByRole("heading", { name: "Budget", exact: true }).isVisible()).toBe(true);
      await page.locator('[data-tab="overview"] [role="tab"]').click();
      if (part === "arrow") await header.locator("svg").click();
      else await header.getByText(part === "title" ? "Outcomes" : "1", { exact: true }).click();
      await list.waitFor();
      expect(await detail.count()).toBe(0);
      await page.locator('[data-tab="overview"] [role="tab"]').click();
    }
    await goal.click();
    await detail.waitFor();
    await page.locator('[data-slot="workspace-panel-add"]').click();
    await header.press("Space");
    await list.waitFor();
  }), TIMEOUT);

  test("an empty Outcomes heading opens the empty list with Enter", () => run({ path: "/captains/cap" }, async ({ page }) => {
    const header = page.getByRole("button", { name: "Outcomes 0", exact: true });
    await header.press("Enter");
    await page.locator('[data-slot="outcomes-tab"][data-empty="true"] [data-slot="outcomes-track-goal"]').waitFor();
  }), TIMEOUT);

  test("read-only workstreams omit editing shortcuts and personal captain views", () => run({
    path: "/workstreams/cap", all: { ...threads(), cap: { ...threads().cap, captainKind: "workstream", createdByUserId: "someone-else" } },
  }, async ({ page }) => {
    const home = page.locator('[data-slot="panel-home"]');
    await home.locator('[data-page="files"]').waitFor();
    expect(await home.locator('[data-page="thread"], [data-page="shell"], [data-page="browser"]').count()).toBe(0);
    expect(await home.locator('[data-page="files"]').count()).toBe(1);
    await home.locator('[data-page="views"]').click();
    await home.getByRole("listbox").waitFor();
    expect(await home.getByRole("option", { name: /Integrations|Outcomes/ }).count()).toBe(0);
    await home.getByRole("combobox").press("Escape");
    expect(await home.locator('[data-page="activity"]').isVisible()).toBe(true);
  }), TIMEOUT);

  test("ordinary threads hide empty subagents and keep PR failures and retry visible", () => run({}, async ({ page }) => {
    const overview = page.locator('[data-slot="workspace-overview-tab"]');
    // The page prefetches PRs even with its panel closed. Fail that request and the panel's read.
    const prs = "**/api/threads/th-a/prs*";
    await page.route(prs, (route) => route.fulfill({ status: 500, json: { message: "Unavailable" } }));
    await page.reload();
    await page.locator('[data-slot="workspace-panel-toggle"]').click();
    await page.locator('[data-page="activity"]').click();
    expect(await overview.getByRole("button", { name: "Subagents 0" }).getAttribute("aria-expanded")).toBe("false");
    const retry = overview.getByRole("button", { name: "Retry" });
    await retry.waitFor();
    await page.unroute(prs);
    await retry.click();
    await overview.locator('[data-section="pull-requests"] button[aria-expanded="false"]').waitFor();
    expect(await retry.count()).toBe(0);
  }), TIMEOUT);

  test("empty sections keep actions, live crew opens once and keyboard choices survive updates", () => run({ path: "/captains/cap" }, async ({ page, all }) => {
    await page.locator('[data-page="activity"]').click();
    const overview = page.locator('[data-slot="bot-overview"]');
    await overview.waitFor();
    for (const label of ["Threads", "In progress", "Pull requests", "Drive", "Memory"]) {
      const toggle = overview.getByRole("button", { name: `${label} 0`, exact: true });
      expect(await toggle.getAttribute("aria-expanded")).toBe("false");
      const panel = page.locator(`[id="${await toggle.getAttribute("aria-controls")}"]`);
      expect(await panel.evaluate((el) => [el.inert, el.offsetHeight, el.textContent])).toEqual([true, 0, ""]);
    }
    await overview.getByRole("button", { name: "Sorted by status" }).click();
    expect(await overview.getByRole("button", { name: "Sorted by most recent" }).isVisible()).toBe(true);
    expect(await overview.getByRole("button", { name: "Open Drive" }).isEnabled()).toBe(true);
    expect(await overview.getByRole("button", { name: "Open Memory" }).isEnabled()).toBe(true);

    const group = overview.locator('[data-section="threads"]');
    const trigger = group.locator("button[aria-controls][aria-expanded]").first();
    const panel = group.locator('[data-slot="collapsible-group"]');
    const timing = () => panel.evaluate((el) => getComputedStyle(el).transitionDuration);
    await page.evaluate((crew) => window.tabs.crew("cap", crew), [all["th-b"]]);
    await group.getByText("Fix uploads").waitFor();
    expect(await trigger.getAttribute("aria-expanded")).toBe("true");
    expect(await timing()).toBe("0.15s");
    await trigger.press("Enter");
    expect(await panel.evaluate((el) => el.inert)).toBe(true);
    expect(await timing()).toBe("0.12s");
    await page.evaluate((crew) => window.tabs.crew("cap", crew), [all["th-b"], all["th-c"]]);
    await group.getByText("Slow query").waitFor({ state: "attached" });
    expect(await trigger.getAttribute("aria-expanded")).toBe("false");
    await page.emulateMedia({ reducedMotion: "reduce" });
    await trigger.press("Space");
    expect(await trigger.getAttribute("aria-expanded")).toBe("true");
    expect(await timing()).toBe("0s");
    expect(await trigger.locator("svg").evaluate((el) => getComputedStyle(el).transitionProperty)).toBe("none");
  }), TIMEOUT);
});

describe.skipIf(!hasChromium())("another thread beside the page's (TON-219)", () => {
  test("a click opens it as a tab, a second one beside it, and an open one is focused", () => run({}, async (app) => {
    const { page, chat, chip, pane, tab, tabs, path } = app;
    await chat.locator("textarea").fill("Half a thought about the release");
    await chip(chat, "th-b").click();
    await pane.getByText("Question to Fix uploads").waitFor();
    expect([path(), await tabs()]).toEqual(["/threads/th-a", ["overview", "side:th-b"]]);
    await chip(chat, "th-c").click();
    await pane.getByText("Question to Slow query").waitFor();
    await chip(chat, "th-b").click();
    await pane.getByText("Question to Fix uploads").waitFor();
    expect(await tabs()).toEqual(["overview", "side:th-b", "side:th-c"]);
    expect(await tab("th-b").getByRole("tab").getAttribute("aria-selected")).toBe("true");
    // What was typed to the page's thread is still there.
    expect(await chat.locator("textarea").inputValue()).toBe("Half a thought about the release");
    // A link to the thread of the page opens no tab, and the way out of the pane is the full page.
    await chip(chat, "th-a").click();
    expect([path(), (await tabs()).length]).toEqual(["/threads/th-a", 3]);
    await pane.getByRole("link", { name: "Open full page" }).click();
    await page.waitForURL("**/threads/th-b");
    await page.goBack();
    await chip(chat, "th-b").waitFor();
    expect(await chat.locator("textarea").inputValue()).toBe("Half a thought about the release");
  }), TIMEOUT);

  test("links in the pane, links outside the page and a phone use the full page; Cmd or Ctrl a browser tab", async () => {
    await run({}, async ({ context, page, chat, chip, pane, path, tabs }) => {
      await chip(chat, "th-b").click();
      await pane.getByText("Question to Fix uploads").waitFor();
      const [popup] = await Promise.all([context.waitForEvent("page"), chip(chat, "th-c").click({ modifiers: ["ControlOrMeta"] })]);
      expect(new URL(popup.url()).pathname).toBe("/threads/th-c");
      expect([path(), await tabs()]).toEqual(["/threads/th-a", ["overview", "side:th-b"]]);
      await chip(pane, "th-c").click();
      await page.waitForURL("**/threads/th-c");
      await chip(page.locator('[data-slot="outside"]'), "th-b").click();
      await page.waitForURL("**/threads/th-b");
    });
    await run({ width: 390, height: 844 }, async ({ page, chat, chip, pane }) => {
      await chip(chat, "th-b").click();
      await page.waitForURL("**/threads/th-b");
      expect(await pane.count()).toBe(0);
    });
  }, TIMEOUT);

  test("the hover card stays away after a click, so the next link is free; it is back on the next visit", () => run({}, async ({ page, chat, chip, pane }) => {
    const card = page.locator('[data-slot="preview-card-content"]');
    const over = async (id) => {
      const box = await chip(chat, id).boundingBox();
      await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2, { steps: 5 });
    };
    // With the pane already open the chat keeps its width, so the link stays under the pointer.
    await chip(chat, "th-c").click();
    await pane.getByText("Question to Slow query").waitFor();
    await page.mouse.move(300, 700);
    await page.waitForTimeout(400);
    await over("th-b");
    await page.mouse.down();
    await page.mouse.up();
    await pane.getByText("Question to Fix uploads").waitFor();
    await page.waitForTimeout(600);
    expect(await card.count()).toBe(0);
    await over("th-c");
    await page.mouse.down();
    await page.mouse.up();
    await pane.getByText("Question to Slow query").waitFor();
    await page.mouse.move(300, 700);
    await over("th-b");
    await card.waitFor();
  }), TIMEOUT);

  test("one socket for the shown thread, closed with its tab; no list is read again", () => run({}, async ({ page, chat, chip, pane, tab, live, lists, requests }) => {
    const settled = async (want) => {
      await page.waitForTimeout(250);
      expect(live()).toEqual(want);
    };
    await settled(["th-a"]);
    const before = lists();
    await chip(chat, "th-b").click();
    await pane.getByText("Question to Fix uploads").waitFor();
    await settled(["th-a", "th-b"]);
    await chip(chat, "th-c").click();
    await pane.getByText("Question to Slow query").waitFor();
    await settled(["th-a", "th-c"]);
    await tab("th-c").hover();
    await tab("th-c").getByRole("button", { name: "Close Slow query tab" }).click();
    await tab("th-b").getByRole("button", { name: "Close Fix uploads tab" }).focus();
    await page.keyboard.press("Enter");
    await settled(["th-a"]);
    expect(lists()).toBe(before);
    expect(requests.filter((r) => r.startsWith("/api/threads/th-b?")).length).toBeLessThanOrEqual(2);
  }), TIMEOUT);

  test("the tab shows what the thread does, and the close button on hover and focus", () => run({}, async ({ page, chat, chip, pane, tab }) => {
    await chip(chat, "th-b").click();
    await pane.getByText("Question to Fix uploads").waitFor();
    const end = tab("th-b").locator('[data-slot="thread-tab-end"]');
    const width = () => tab("th-b").evaluate((el) => el.getBoundingClientRect().width);
    await page.mouse.move(400, 500);
    await page.waitForTimeout(250);
    const rest = await width();
    const opacity = (sel) => end.locator(sel).evaluate((el) => Number(getComputedStyle(el).opacity));
    for (const [status, tone] of [["running", "working"], ["awaiting_question", "needs-you"], ["error", "error"]]) {
      await page.evaluate((s) => window.tabs.status("th-b", s), status);
      const mark = end.locator(`[data-slot="thread-tab-status"][data-tone="${tone}"]`);
      await mark.waitFor();
      await page.waitForTimeout(250);
      expect([await width(), await opacity("button")]).toEqual([rest, 0]);
    }
    await tab("th-b").hover();
    await page.waitForTimeout(250);
    expect([await opacity("button"), await opacity('[data-slot="thread-tab-status"]')]).toEqual([1, 0]);
    await page.mouse.move(400, 500);
    await tab("th-b").getByRole("tab").focus();
    await page.keyboard.press("Tab");
    await page.waitForTimeout(250);
    expect([await opacity("button"), await opacity('[data-slot="thread-tab-status"]')]).toEqual([1, 0]);
    expect(await width()).toBe(rest);
  }), TIMEOUT);

  test("an answer in the pane goes to the pane's thread; keys pressed on the page never do", () => run({}, async ({ page, chat, chip, pane, posts }) => {
    await chip(chat, "th-c").click();
    await pane.getByText("Question to Slow query").waitFor();
    // Not the page's crew or side thread: the pane names it.
    expect(await pane.locator('[data-slot="side-thread-divider"]').innerText()).toMatch(/TH-3\s*Slow query/);
    const ask = (id, questionId, options) => page.evaluate(([threadId, q, labels]) => {
      window.tabs.event(threadId, { type: "turn_started", turnId: `live-${threadId}`, userMessage: "go", harness: "claude-code", modelKey: "m", routeId: "r" });
      window.tabs.event(threadId, { type: "question_requested", turnId: `live-${threadId}`, questionId: q, questions: [{ id: "one", header: "Region", prompt: `Where for ${threadId}?`, options: labels.map((label) => ({ label })), allowOther: false }] });
    }, [id, questionId, options]);
    await ask("th-c", "q-pane", ["EU", "US"]);
    await pane.getByText("Where for th-c?").waitFor();
    await page.evaluate(() => document.activeElement?.blur?.());
    await page.keyboard.press("1");
    await page.waitForTimeout(300);
    expect(posts.filter((p) => p.path.includes("question"))).toEqual([]);
    await pane.getByText("US", { exact: true }).click();
    await page.waitForTimeout(400);
    const answers = posts.filter((p) => p.path.includes("q-pane"));
    expect(answers).toHaveLength(1);
    expect(answers[0].path.startsWith("/api/threads/th-c/")).toBe(true);
    expect(JSON.stringify(answers[0].body)).toContain("US");
    expect(await chat.locator('[data-slot="question-tray"]').count()).toBe(0);
  }), TIMEOUT);

  test("an approval and a plan in the pane count for its thread, and the page's composer keeps its settings", () => run({}, async ({ page, chat, chip, pane, posts }) => {
    await chip(chat, "th-c").click();
    await pane.getByText("Question to Slow query").waitFor();
    await page.evaluate(() => window.tabs.startPlanMode());
    const before = await page.evaluate(() => window.tabs.composer());
    await page.evaluate(() => {
      window.tabs.event("th-c", { type: "turn_started", turnId: "live", userMessage: "go", harness: "claude-code", modelKey: "m", routeId: "r" });
      window.tabs.event("th-c", { type: "approval_requested", turnId: "live", approvalId: "ap-1", toolName: "Bash", input: { command: "psql -f index.sql" } });
    });
    await pane.getByRole("button", { name: "Allow", exact: true }).click();
    await page.evaluate(() => {
      window.tabs.event("th-c", { type: "approval_resolved", turnId: "live", approvalId: "ap-1", decision: "approve" });
      window.tabs.event("th-c", { type: "plan_proposed", turnId: "live", planId: "plan-1", title: "Add the index", markdown: "# Add the index" });
    });
    await pane.locator('[data-slot="plan-tray"]').getByRole("button", { name: /^(Build|Approve)/ }).first().click();
    await page.waitForTimeout(300);
    const decided = posts.filter((p) => /approvals|plans?\//.test(p.path)).map((p) => p.path);
    expect(decided).toHaveLength(2);
    expect(decided.every((p) => p.startsWith("/api/threads/th-c/"))).toBe(true);
    expect(before[0]).toBe(true);
    expect(await page.evaluate(() => window.tabs.composer())).toEqual(before);
    expect(await chat.locator('[data-slot="approval-tray"], [data-slot="plan-tray"]').count()).toBe(0);
  }), TIMEOUT);

  test("a subagent of the pane's thread opens on that thread's own page", () => run({}, async ({ page, chat, chip, pane }) => {
    await chip(chat, "th-c").click();
    await pane.getByText("Question to Slow query").waitFor();
    await page.evaluate(() => window.tabs.subagent("th-c"));
    await page.waitForURL("**/threads/th-c");
    await page.locator('[data-tab="subagent"]').waitFor();
  }), TIMEOUT);

  test("a message refused after its tab was left comes back to its own thread", () => run({}, async ({ page, chat, chip, pane, tab }) => {
    const written = "TH-2 Check the order before I ship\nA second line.";
    await chat.locator("textarea").fill("Notes for the page");
    await chip(chat, "th-b").click();
    await pane.getByText("Question to Fix uploads").waitFor();
    const refusal = Promise.withResolvers();
    await page.route("**/api/threads/th-b/turns", async (route) => {
      await refusal.promise;
      await route.fulfill({ status: 503, json: { code: "busy", error: "Try again later", message: "Try again later" } });
    });
    await pane.locator("textarea").fill(written);
    const sent = page.waitForRequest("**/api/threads/th-b/turns");
    await pane.locator("textarea").press("Enter");
    await sent;
    await chip(chat, "th-c").click();
    await pane.getByText("Question to Slow query").waitFor();
    refusal.resolve();
    await page.getByText("Try again later").first().waitFor();
    expect(await pane.locator("textarea").inputValue()).toBe("");
    await tab("th-b").getByRole("tab").click();
    await pane.getByText("Question to Fix uploads").waitFor();
    expect(await pane.locator("textarea").inputValue()).toBe(written);
    await page.waitForTimeout(400); // The draft is saved with a short delay.
    await page.reload();
    await pane.getByText("Question to Fix uploads").waitFor();
    expect(await pane.locator("textarea").inputValue()).toBe(written);
    expect(await chat.locator("textarea").inputValue()).toBe("Notes for the page");
  }), TIMEOUT);

  test("an outcome's Started from chat is a real link to that turn", () => run({ path: "/captains/outcomes/OUT-1" }, async ({ context, page, path }) => {
    const link = page.locator('[data-slot="outcome-activity-turn"]');
    await link.waitFor();
    for (const how of [{ button: "middle" }, { modifiers: ["ControlOrMeta"] }]) {
      const [popup] = await Promise.all([context.waitForEvent("page"), link.click(how)]);
      const url = new URL(popup.url());
      expect([url.pathname + url.hash, path()]).toEqual(["/captains/cap#turn-turn-cap", "/captains/outcomes/OUT-1"]);
      await popup.close();
    }
    await link.click();
    await page.waitForURL("**/captains/cap**");
    await page.locator('[data-turn-id="turn-cap"][data-focus-ring]').waitFor();
  }), TIMEOUT);

  test("a jump to a turn waits for a slow thread, says so when the turn is gone, and ends with the page", () => run({ path: "/captains/outcomes/OUT-1" }, async ({ page, all }) => {
    const link = page.locator('[data-slot="outcome-activity-turn"]');
    const missing = page.getByText("The original message is no longer in this thread");
    let answer = () => detail(all.cap);
    await page.route(/\/api\/threads\/cap(\?|$)/, async (route) => {
      await new Promise((done) => setTimeout(done, 950));
      await route.fulfill({ json: answer() }).catch(() => undefined);
    });
    const goBack = async () => {
      await page.goto("https://fixture.invalid/captains/outcomes/OUT-1");
      await link.click();
      await page.waitForURL("**/captains/cap#turn-turn-cap");
    };
    await goBack();
    await page.locator('[data-turn-id="turn-cap"][data-focus-ring]').waitFor();
    expect(await missing.count()).toBe(0);
    // Left before the thread answered: nothing is said about it on the next page.
    await goBack();
    await page.goBack();
    await link.waitFor();
    await page.waitForTimeout(1800);
    expect(await missing.count()).toBe(0);
    answer = () => ({ ...detail(all.cap), turns: [], blocks: [], totalTurns: 0 });
    await page.evaluate(() => indexedDB.databases().then((all) => Promise.all(all.map((db) => indexedDB.deleteDatabase(db.name)))));
    await goBack();
    await missing.waitFor();
  }), TIMEOUT);

  // TON-396: the browser holds the newest turns, the wanted one is older, and the server takes its time.
  test("a jump past the cached part of a thread waits for the server instead of calling the turn missing", () => run({ path: "/captains/outcomes/OUT-1" }, async ({ page, all }) => {
    const [turn] = detail(all.cap).turns;
    const [block] = detail(all.cap).blocks;
    const newest = [2, 3, 4].map((n) => ({ ...turn, id: `turn-${n}`, turnIndex: n }));
    const long = "A long answer. ".repeat(200); // fills the screen, so the page doesn't load older turns by itself
    let delay = 0;
    let answered = false;
    await page.route(/\/api\/threads\/cap(\?|$)/, async (route) => {
      await new Promise((done) => setTimeout(done, delay));
      answered = delay > 0;
      await route.fulfill({ json: {
        ...detail(all.cap), latestSeq: 9, totalTurns: 4, hasMoreTurns: true, oldestTurnIndex: 2, turns: newest,
        blocks: newest.map((t) => ({ ...block, id: `text-${t.id}`, turnId: t.id, seq: t.turnIndex * 2, content: long })),
      } }).catch(() => undefined);
    });
    await page.route(/\/api\/threads\/cap\/history(\?|$)/, (route) => route.fulfill({ json: { turns: [{ ...turn, turnIndex: 1 }], blocks: [{ ...block, seq: 1 }], hasMoreTurns: false, totalTurns: 4, oldestTurnIndex: 1 } }));
    await page.goto("https://fixture.invalid/captains/cap");
    await page.locator('[data-turn-id="turn-4"]').waitFor();
    await page.waitForTimeout(1700); // the copy is written after a pause
    await page.goto("https://fixture.invalid/captains/outcomes/OUT-1");
    delay = 6000;
    await page.locator('[data-slot="outcome-activity-turn"]').click();
    await page.locator('[data-turn-id="turn-4"]').waitFor();
    expect(answered).toBe(false); // what is on screen is the copy, without the wanted turn
    expect(await page.locator('[data-turn-id="turn-cap"]').count()).toBe(0);
    await page.locator('[data-turn-id="turn-cap"][data-focus-ring]').waitFor({ timeout: 10_000 });
    expect(answered).toBe(true);
    expect(await page.getByText("The original message is no longer in this thread").count()).toBe(0);
  }), 30_000);

  test("a refused answer, approval or plan is reported after its tab was left, and the answer keeps its text", () => run({}, async ({ page, chat, chip, pane, tab, all }) => {
    const waiting = (block) => {
      const d = detail(all["th-b"]);
      d.turns.push({ ...d.turns[0], id: "live", userMessage: "go", status: "running", completedAt: undefined });
      d.blocks.push({ id: "wait", turnId: "live", seq: 7, status: "pending", createdAt: at, updatedAt: at, ...block });
      return { ...d, liveActive: true, activeTurnId: "live", latestSeq: 8, totalTurns: 2 };
    };
    let now;
    await page.route(/\/api\/threads\/th-b(\?|$)/, (route) => route.fulfill({ json: now }));
    const cases = [
      [{ kind: "question", questionId: "q1", questions: [{ id: "one", header: "Region", prompt: "Where first?", options: [{ label: "EU" }], allowOther: true }] }, "questions/q1", async () => {
        await pane.locator('[data-slot="composer-card"] textarea').fill("East Asia");
        await pane.locator('[data-slot="composer-card"] textarea').press("Enter");
      }],
      [{ kind: "approval", approvalId: "ap1", toolName: "Bash", input: { command: "ls" } }, "approvals/ap1", () => pane.getByRole("button", { name: "Allow", exact: true }).click()],
      [{ kind: "plan", planId: "p1", status: "proposed", title: "Add the index", markdown: "# Add the index" }, "plan", () => pane.locator('[data-slot="plan-tray"]').getByRole("button", { name: /^(Build|Approve)/ }).first().click()],
    ];
    for (const [block, part, decide] of cases) {
      now = waiting(block);
      await page.goto("https://fixture.invalid/threads/th-a");
      await chip(chat, "th-b").click();
      await pane.getByText("Question to Fix uploads").waitFor();
      const refusal = Promise.withResolvers();
      const text = `Refused ${block.kind}`;
      const url = new RegExp(`/api/threads/th-b/${part}`);
      await page.route(url, async (route) => {
        await refusal.promise;
        await route.fulfill({ status: 503, json: { code: "busy", error: text, message: text } });
      });
      const sent = page.waitForRequest(url);
      await decide();
      await sent;
      await chip(chat, "th-c").click();
      await pane.getByText("Question to Slow query").waitFor();
      refusal.resolve();
      // Plans have their own wording for a refusal.
      await page.getByText(block.kind === "plan" ? "Couldn't apply your decision on the plan" : text).first().waitFor();
      if (block.kind !== "question") continue;
      await tab("th-b").getByRole("tab").click();
      await pane.getByText("Where first?").waitFor();
      expect(await pane.locator('[data-slot="question-tray"] input').inputValue()).toBe("East Asia");
    }
  }), 30_000);

  test("tabs survive a reload; a thread closed since then drops out without a word", () => run({}, async (app) => {
    const { page, chat, chip, pane, tabs, all, status } = app;
    for (const id of ["th-b", "gone", "th-c"]) {
      await chip(chat, id).click();
      await pane.getByText(`Question to ${all[id].title}`).waitFor();
    }
    expect(await tabs()).toEqual(["overview", "side:th-c", "side:gone", "side:th-b"]);
    status.gone = 404;
    all["th-b"].archived = true;
    await page.reload();
    await pane.getByText("Question to Slow query").waitFor();
    await page.locator('[data-tab="side:gone"]').waitFor({ state: "detached" });
    await page.locator('[data-tab="side:th-b"]').waitFor({ state: "detached" });
    expect(await tabs()).toEqual(["overview", "side:th-c"]);
    expect(await page.getByText("This thread is unavailable").count()).toBe(0);
  }), TIMEOUT);

  test("a thread that can't be shown says so: refused, or archived", () => run({ status: { gone: 403 } }, async ({ page, chat, pane, all }) => {
    all["th-b"].archived = true;
    await chat.locator('[data-thread-id="th-b"]').first().click();
    await pane.getByText("It is archived.").waitFor();
    expect(await pane.locator("textarea").count()).toBe(0);
    expect(await pane.getByRole("link", { name: "Open full page" }).count()).toBe(1);
  }), TIMEOUT);
});
