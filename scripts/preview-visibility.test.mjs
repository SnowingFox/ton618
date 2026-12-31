import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";

// TON-511 on the real thread route in a real browser (HTTP and sockets mocked): who can open a port
// preview is chosen in the ⋯ menu of its tab, by people who may change it.

let browser;
let script;
let css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture("packages/views/workspace-panel/__tests__/thread-tabs.fixture.tsx"), buildAppCss()]);
  browser = await chromium.launch();
}, 180_000);
afterAll(async () => {
  await browser?.close();
});

const at = "2026-12-26T00:00:00Z";
const ID = "AbCdEfGhIjKlMnOpQrStUvWxYz012345";
const thread = (patch) => ({
  id: "th-a", code: "TH-1", title: "Checkout", workspaceId: "ws", targetId: "cloud", runOn: "cloud", cwd: "/workspace", harness: "claude-code", modelKey: "m", routeId: "r", effort: "high",
  status: "idle", permissionMode: "default", createdByUserId: "me", createdAt: at, updatedAt: at, lastActivityAt: at, ...patch,
});
const card = {
  id: "b1", turnId: "t1", seq: 2, kind: "tool_call", callId: "c1", toolName: "ton618_action_card", toolKind: "action_card", category: "other", status: "completed", startedAt: at, createdAt: at, updatedAt: at,
  input: { domain: "preview", entityId: ID, requestId: ID, kind: "port", title: "Checkout", port: 3000 },
};

async function run({ width = 1440, preview = {}, owner = "me", refuse }, body) {
  const context = await browser.newContext({ viewport: { width, height: 844 } });
  try {
    const shown = { id: ID, workspaceId: "ws", threadId: "th-a", ownerUserId: owner, kind: "port", port: 3000, title: "Checkout", visibility: "workspace", url: `/sandbox-preview/${ID}`, path: `/sandbox-preview/${ID}`, state: "awake", isOwner: owner === "me", createdAt: at, updatedAt: at, ...preview };
    const app = { shown, patches: [], frames: 0 };
    await context.routeWebSocket(/.*/, () => {});
    await context.route("**/*", (route) => {
      const request = route.request();
      const p = new URL(request.url()).pathname;
      if (p.startsWith("/sandbox-preview/")) {
        app.frames += 1;
        return route.fulfill({ contentType: "text/html", body: "<h1>Checkout</h1>" });
      }
      if (p === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
      if (p === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
      if (!p.startsWith("/api/")) return route.fulfill({ contentType: "text/html", body: '<!doctype html><meta name="viewport" content="width=device-width"><link rel="stylesheet" href="/app.css"><div id="root"></div><script type="module" src="/fixture.js"></script>' });
      if (p === `/api/previews/${ID}`) {
        if (request.method() === "PATCH") {
          app.patches.push(request.postDataJSON());
          if (refuse) return route.fulfill({ status: 409, json: { code: "sandbox_shared", error: refuse, message: refuse } });
          shown.visibility = request.postDataJSON().visibility;
        }
        return route.fulfill({ json: shown });
      }
      if (p === "/api/auth/me") return route.fulfill({ json: { userId: "me", kind: "user", role: "member", name: "Me" } });
      if (p === "/api/threads") return route.fulfill({ json: [thread({ createdByUserId: owner })] });
      if (p === "/api/threads/th-a") {
        return route.fulfill({ json: { thread: thread({ createdByUserId: owner }), latestSeq: 2, totalTurns: 1, blocks: [card],
          turns: [{ id: "t1", threadId: "th-a", userMessage: "Show it", senderUserId: "me", harness: "claude-code", modelKey: "m", routeId: "r", status: "completed", startedAt: at, completedAt: at }] } });
      }
      if (p === "/api/threads/th-a/previews") return route.fulfill({ json: { previews: [shown] } });
      return p.endsWith("s") ? route.fulfill({ json: [] }) : route.fulfill({ status: 404, json: { code: "not_found", error: "not found", message: "not found" } });
    });
    const page = await context.newPage();
    page.setDefaultTimeout(5000);
    await page.goto("https://fixture.invalid/threads/th-a");
    await page.locator('[data-slot="preview-action-card"] button').last().click();
    await page.locator('[data-slot="preview-tab"]').waitFor();
    const options = page.getByRole("button", { name: "Preview options" });
    await body({
      page, app, options,
      choices: async () => {
        await options.click();
        await page.getByRole("menuitem", { name: "Copy link" }).waitFor();
        return page.getByRole("menuitemradio").evaluateAll((els) => els.map((el) => `${el.textContent}${el.ariaChecked === "true" ? " (now)" : ""}`));
      },
    });
  } finally {
    await context.close();
  }
}
const TIMEOUT = 20_000;

describe.skipIf(!hasChromium())("who can open a port preview (TON-511)", () => {
  for (const width of [1440, 390]) {
    test(`its owner opens it to anyone with the link and takes that back, ${width} px`, () => run({ width }, async ({ page, app, choices }) => {
      expect(await choices()).toEqual(["People in this thread (now)", "Anyone with the link"]);
      const menu = await page.getByRole("menu").boundingBox();
      expect(menu.x).toBeGreaterThanOrEqual(0);
      expect(menu.x + menu.width).toBeLessThanOrEqual(width);
      await page.getByRole("menuitemradio", { name: "Anyone with the link" }).click();
      await page.getByText("Anyone with the link can open this preview").waitFor();
      const frames = app.frames;
      expect(await choices()).toEqual(["People in this thread", "Anyone with the link (now)"]);
      await page.getByRole("menuitemradio", { name: "People in this thread" }).click();
      await page.getByText("Only people in this thread can open this preview").waitFor();
      expect(app.patches).toEqual([{ visibility: "link" }, { visibility: "workspace" }]);
      // Taken back, the page in the frame loads again: it was opened with the link alone.
      for (let i = 0; i < 40 && app.frames === frames; i += 1) await Bun.sleep(25);
      expect(app.frames).toBe(frames + 1);
    }), TIMEOUT);
  }

  test("a refusal says why, and the choice stays", () => run({ refuse: "Other threads work in this sandbox too" }, async ({ page, choices }) => {
    await choices();
    await page.getByRole("menuitemradio", { name: "Anyone with the link" }).click();
    await page.getByText("Other threads work in this sandbox too").waitFor();
    expect(await choices()).toEqual(["People in this thread (now)", "Anyone with the link"]);
  }), TIMEOUT);

  test("a preview only for its owner says so; a file has no such choice; a viewer has no menu", async () => {
    await run({ preview: { visibility: "private" } }, async ({ choices }) => {
      expect(await choices()).toEqual(["Only its owner (now)", "People in this thread", "Anyone with the link"]);
    });
    await run({ preview: { kind: "html", port: undefined, filePath: "a.html", visibility: "link" } }, async ({ choices }) => {
      expect(await choices()).toEqual([]);
    });
    await run({ owner: "other" }, async ({ page, options }) => {
      await page.getByRole("button", { name: "Copy preview link" }).waitFor();
      expect(await options.count()).toBe(0);
    });
  }, 40_000);
});
