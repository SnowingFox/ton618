import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";

// TON-618 on the real thread pages: what a card of a failed turn offers, and what its buttons do.

let browser;
let script;
let css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture("packages/views/workspace-panel/__tests__/thread-tabs.fixture.tsx"), buildAppCss()]);
  browser = await chromium.launch();
}, 60_000);
afterAll(() => browser?.close());

const at = new Date(Date.now() - 60_000).toISOString();
const model = (key, name) => ({
  key, name, provider: "anthropic", brand: "anthropic", routeId: "r", routeKind: "byok", routeLabel: "Example", harnesses: ["claude-code", "codex"],
  efforts: ["low", "high"], supportsFastMode: false, contextWindow: 200_000, available: true,
});
const MODELS = [model("claude-opus-5-6", "Claude Opus 5.6"), model("claude-sonnet-5-6", "Claude Sonnet 5.6")];
const thread = (id, n, patch = {}) => ({
  id, code: `TH-${n}`, title: `Example ${n}`, workspaceId: "ws", targetId: "local", cwd: "/repo", harness: "claude-code", modelKey: MODELS[0].key, routeId: "r",
  effort: "high", status: "error", permissionMode: "default", createdByUserId: "u-me", createdAt: at, updatedAt: at, lastActivityAt: at, ...patch,
});
const LIMIT = { code: "user_gateway_error", message: "Your gateway (Example): API Error: Request rejected (429) · quota usage limit has been reached", errorKind: "usage_limit" };

/** The thread's last turn failed with `error`; `block: false` is a turn without an error block. */
function detail(t, error, { block = true, turnPatch } = {}) {
  const turn = { id: `turn-${t.id}`, threadId: t.id, userMessage: "Upgrade the SDK", senderUserId: "u-me", harness: t.harness, modelKey: MODELS[0].key, routeId: "r", status: "failed", errorCode: error.code, errorMessage: error.message, startedAt: at, completedAt: at, ...turnPatch };
  return { thread: t, latestSeq: 5, totalTurns: 1, liveActive: false, turns: [turn], blocks: block ? [{ id: `e-${t.id}`, turnId: turn.id, seq: 3, kind: "error", createdAt: at, updatedAt: at, ...error }] : [] };
}

async function run({ error = LIMIT, patch, block, turnPatch, role = "owner", path = "/threads/th-a", width = 1440, others = [] }, body) {
  const context = await browser.newContext({ viewport: { width, height: 900 }, reducedMotion: "reduce" });
  const all = { "th-a": detail(thread("th-a", 1, patch), error, { block, turnPatch }), cap: detail(thread("cap", 4, { isCaptain: true }), error), ...Object.fromEntries(others.map((d) => [d.thread.id, d])) };
  const posts = [];
  const errors = [];
  await context.routeWebSocket(/.*/, () => {});
  await context.route("**/*", (route) => {
    const request = route.request();
    const p = new URL(request.url()).pathname;
    if (p === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (p === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (!p.startsWith("/api/")) return route.fulfill({ contentType: "text/html", body: '<!doctype html><link rel="stylesheet" href="/app.css"><body class="bg-panel"><div id="root"></div><script type="module" src="/fixture.js"></script></body>' });
    if (request.method() !== "GET") {
      posts.push([p, request.postDataJSON()]);
      // A send is answered with the new turn, as the server does.
      const sent = /^\/api\/threads\/([^/]+)\/turns$/.exec(p);
      return route.fulfill({ json: sent ? { id: "turn-new", threadId: sent[1], userMessage: request.postDataJSON().message, harness: "claude-code", modelKey: MODELS[0].key, routeId: "r", status: "running", startedAt: new Date().toISOString() } : {} });
    }
    if (p === "/api/auth/me") return route.fulfill({ json: { userId: "u-me", kind: "user", role, name: "Me" } });
    if (p === "/api/models") return route.fulfill({ json: MODELS });
    if (p === "/api/threads") return route.fulfill({ json: Object.values(all).map((d) => d.thread) });
    const id = /^\/api\/threads\/([^/]+)$/.exec(p)?.[1];
    if (id && all[id]) return route.fulfill({ json: all[id] });
    return p.endsWith("s") ? route.fulfill({ json: [] }) : route.fulfill({ status: 404, json: { code: "not_found", error: "not found" } });
  });
  const page = await context.newPage();
  page.setDefaultTimeout(5000);
  page.on("pageerror", (e) => errors.push(e.message));
  try {
    await page.goto(`https://fixture.invalid${path}`);
    const card = page.locator('[data-slot="conversation-column"] [data-slot="turn-error-card"]');
    await card.waitFor();
    await body({ page, card, posts, buttons: (of = card) => of.locator('[data-slot="error-card-action"]').allInnerTexts() });
    expect(errors).toEqual([]);
  } finally {
    await context.close();
  }
}
const turnsSent = (posts) => posts.filter(([p]) => /\/(turns|retry|compact)$/.test(p));

describe.skipIf(!hasChromium())("the card of a failed turn (TON-618)", () => {
  test("a different model sends nothing by itself; then Retry names it and runs the same turn with it", () => run({}, async ({ page, card, posts, buttons }) => {
    expect(await buttons()).toEqual(["Retry", "Use a different model"]);
    await card.getByRole("button", { name: "Use a different model" }).click();
    const search = page.getByPlaceholder("Search models");
    await search.waitFor();
    await search.fill("Sonnet");
    await page.getByText("Claude Sonnet 5.6", { exact: true }).first().click();
    await card.getByRole("button", { name: "Retry with Claude Sonnet 5.6" }).waitFor();
    expect(turnsSent(posts)).toEqual([]);
    expect(await buttons()).toEqual(["Retry with Claude Sonnet 5.6", "Use a different model"]);
    await card.getByRole("button", { name: "Retry with" }).click();
    await page.waitForTimeout(200);
    const sent = turnsSent(posts);
    expect(sent).toHaveLength(1);
    expect(sent[0][0]).toBe("/api/threads/th-a/turns/turn-th-a/retry");
    expect(sent[0][1]).toMatchObject({ modelKey: "claude-sonnet-5-6", dropWork: true });
  }), 20_000);

  test("before a limit ends another model comes first, and the time is on the card", () => run({ error: { ...LIMIT, resetsAt: new Date(Date.now() + 3_600_000).toISOString() } }, async ({ card, buttons }) => {
    expect(await card.innerText()).toMatch(/Usage limit reached\s+Resets /);
    expect(await buttons()).toEqual(["Use a different model", "Retry"]);
  }), 20_000);

  test("Compact asks the thread to compact; another agent has no such command, so it gets none", async () => {
    const error = { code: "context_length_exceeded", message: "prompt is too long: 210000 tokens > 200000 maximum", errorKind: "context_too_long" };
    await run({ error }, async ({ page, card, posts, buttons }) => {
      expect(await buttons()).toEqual(["Compact", "Use a different model"]);
      await card.getByRole("button", { name: "Compact" }).click();
      await page.waitForTimeout(150);
      expect(turnsSent(posts).map(([p]) => p)).toEqual(["/api/threads/th-a/compact"]);
    });
    await run({ error, patch: { harness: "codex" } }, async ({ buttons }) => expect(await buttons()).toEqual(["Use a different model"]));
  }, 30_000);

  test("one failure is one card with one Retry, also without a stored error block", async () => {
    for (const block of [true, false]) {
      await run({ block, error: { code: "user_gateway_error", message: "Your gateway (Example): API Error: 400 no idea" } }, async ({ page, card, buttons }) => {
        expect(await card.count()).toBe(1);
        expect(await buttons()).toEqual(["Retry", "Use a different model"]);
        expect(await card.innerText()).toContain("API Error: 400 no idea");
        expect(await page.locator('[data-slot="turn-retry"]').count()).toBe(0);
      });
    }
  }, 30_000);

  test("a kind of a newer server leaves the thread on the page", () => run({ error: { ...LIMIT, errorKind: "billing_hold" } }, async ({ page, card, buttons }) => {
    expect(await card.innerText()).toContain("The model call failed");
    expect(await buttons()).toEqual(["Retry", "Use a different model"]);
    expect(await page.getByText("Upgrade the SDK").count()).toBeGreaterThan(0);
  }), 20_000);

  test("the provider's whole message is one click away and copied with its model", () => run({}, async ({ card }) => {
    const message = card.getByText("API Error: Request rejected (429)");
    expect(await card.getByRole("button", { name: "Details" }).getAttribute("aria-expanded")).toBe("false");
    await card.getByRole("button", { name: "Details" }).click();
    await message.waitFor();
    expect(await card.locator('[data-slot="notice-details"]').innerText()).toContain("Claude Opus 5.6");
  }), 20_000);

  test("beside another thread the card opens the picker of its own thread and sends its own turn", () => run({
    path: "/threads/page",
    others: [{ ...detail(thread("page", 9, { status: "idle" }), LIMIT), blocks: [{ id: "x", turnId: "turn-page", seq: 2, kind: "text", content: "See TH-1.", createdAt: at, updatedAt: at }, { id: "e-page", turnId: "turn-page", seq: 3, kind: "error", createdAt: at, updatedAt: at, ...LIMIT }] }],
  }, async ({ page, posts, buttons }) => {
    await page.locator('[data-slot="conversation-column"] [data-thread-id="th-a"]').first().click();
    const pane = page.locator('[data-slot="side-thread-view"]');
    const card = pane.locator('[data-slot="turn-error-card"]');
    await card.getByRole("button", { name: "Use a different model" }).click();
    const search = page.getByPlaceholder("Search models");
    await search.waitFor();
    expect(await search.count()).toBe(1); // the page's own picker stays shut
    await search.fill("Sonnet");
    await page.getByText("Claude Sonnet 5.6", { exact: true }).first().click();
    await card.getByRole("button", { name: "Retry with Claude Sonnet 5.6" }).click();
    await page.waitForTimeout(200);
    expect(turnsSent(posts).map(([p]) => p)).toEqual(["/api/threads/th-a/turns/turn-th-a/retry"]);
    expect(await buttons()).toEqual(["Retry", "Use a different model"]); // the page's card knows nothing of it
  }), 20_000);

  describe("credits and spending caps", () => {
    const people = { raisedBy: [{ userId: "a", name: "Ada" }, { userId: "b", name: "Bo" }], resetsAt: "2096-01-01T00:00:00Z" };
    const cap = { code: "member_cap", message: "A personal spending cap is reached. New work of this person waits until Jan 1, or until an owner or admin raises it", errorKind: "unknown", ...people };

    test("an admin can raise the cap from the card; the others read whom to ask", async () => {
      await run({ error: cap }, async ({ page, card, buttons }) => {
        expect(await card.innerText()).toContain("Ada or Bo can raise it. It starts again on Jan 1.");
        expect(await card.innerText()).not.toContain("$");
        expect(await buttons()).toEqual(["Raise the cap", "Use a different model", "Continue"]);
        await card.getByRole("button", { name: "Raise the cap" }).click();
        await page.waitForURL("**/settings/billing");
      });
      await run({ error: cap, role: "member" }, async ({ card, buttons }) => {
        expect(await card.innerText()).toContain("Ada or Bo can raise it.");
        expect(await buttons()).toEqual(["Use a different model", "Continue"]);
      });
    }, 30_000);

    test("a stopped sandbox goes on with a message, and drops nothing", () => run({
      role: "member", turnPatch: { sandboxRequestId: "req_1" },
      error: { code: "organization_cap", message: "The spending cap of this workspace is reached, so the agent stopped. The files are kept. Send a message to continue once it is raised, or on Jan 1. Ada or Bo can raise it.", ...people },
    }, async ({ page, card, posts, buttons }) => {
      expect(await card.innerText()).toMatch(/The workspace's spending cap is reached\s+Ada or Bo can raise it\. It starts again on Jan 1\. The files are kept\./);
      expect(await buttons()).toEqual(["Continue"]);
      await card.getByRole("button", { name: "Continue" }).click();
      await page.waitForTimeout(250);
      expect(turnsSent(posts)).toHaveLength(1);
      expect(turnsSent(posts)[0]).toMatchObject(["/api/threads/th-a/turns", { message: "Continue where you stopped." }]);
    }), 20_000);
  });

  test("in a captain chat and on a phone the card has the same look, keeps its text and fits", async () => {
    const error = { code: "user_gateway_error", message: `Your gateway (Example): API Error: 403 ${"model-not-allowed".repeat(12)}`, errorKind: "model_access" };
    for (const [path, width] of [["/threads/th-a", 390], ["/captains/cap", 390], ["/captains/cap", 1440]]) {
      await run({ path, width, error }, async ({ page, card, buttons }) => {
        expect(await buttons()).toEqual(["Use a different model", "Open model settings", "Retry"]);
        await card.getByRole("button", { name: "Details" }).click();
        await page.waitForTimeout(250);
        const box = await card.boundingBox();
        expect(box.x).toBeGreaterThanOrEqual(0);
        expect(box.x + box.width).toBeLessThanOrEqual(width);
        expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBe(0);
        const style = await card.evaluate((el) => { const s = getComputedStyle(el); return [s.borderTopLeftRadius, s.boxShadow]; });
        expect(style).toEqual(["8px", "none"]);
      });
    }
  }, 40_000);
});
