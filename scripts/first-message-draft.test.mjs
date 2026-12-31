import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";

// The first message of a new thread leaves the box only when the server says that it has it (TON-543). That the thread is
// there says nothing about it. Home and New thread in a real browser, with invented answers.
let browser, script, css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture("packages/views/projects/__tests__/only-you-projects.fixture.tsx"), buildAppCss()]);
  browser = await chromium.launch();
}, 180_000);
afterAll(() => browser?.close());

const TEXT = "Please check that the December totals include the refunds.";
const answers = {
  "/api/auth/me": { userId: "u", kind: "user", role: "owner", activeWorkspaceId: "ws" },
  "/api/bootstrap": { workspace: { id: "ws", name: "Acme" }, user: { id: "u" } },
  "/api/projects": [{ id: "p", name: "Notes", targetId: "mac", cwd: "/w/p", repoUrl: "https://github.com/acme/p.git", defaultBranch: "main", runsOn: { anyDevice: true, cloud: true, machines: false } }],
  "/api/targets": [{ id: "mac", nodeId: "n", kind: "local", status: "online", name: "Studio Mac", defaultCwd: "/w", isDefault: true }],
  "/api/machines/config": { enabled: false },
  "/api/cloud": { enabled: false },
};

async function open(place, reply) {
  const context = await browser.newContext({ serviceWorkers: "block", viewport: { width: 1280, height: 800 } });
  const page = await context.newPage();
  page.setDefaultTimeout(6000);
  let sent = 0;
  await context.routeWebSocket("**/*", (socket) => socket.close());
  await context.route("**/*", async (route) => {
    const request = route.request(), url = new URL(request.url()), path = url.pathname;
    if (url.hostname !== "fixture.invalid") return route.abort();
    if (path === `/${place}`) return route.fulfill({ contentType: "text/html", body: `<link rel="stylesheet" href="/app.css"><div id="root"></div><script type="module" src="/fixture.js"></script>` });
    if (path === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (path === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (path === "/api/threads" && request.method() === "POST") {
      sent += 1;
      return route.fulfill(reply);
    }
    return route.fulfill({ json: answers[path] ?? [] });
  });
  const field = page.locator(place === "home" ? '[data-slot="composer-card"] textarea' : "textarea").first();
  const show = async () => {
    await page.goto(`https://fixture.invalid/${place}`);
    await page.getByRole("button", { name: "Open it" }).click();
    await page.getByText("Studio Mac").first().waitFor();
  };
  await show();
  return { page, field, show, sent: () => sent, close: () => context.close() };
}

describe.skipIf(!hasChromium())("the first message of a new thread", () => {
  for (const place of ["home", "resume"])
    for (const [what, reply, goes] of [
      ["started", { status: 201, json: { id: "t", lastTurnId: "turn", firstMessage: { stored: true } } }, true],
      ["waits for its computer", { status: 201, json: { id: "t", firstMessage: { stored: true, waits: "its computer is offline" } } }, true],
      ["started, on a server that doesn't say more", { status: 201, json: { id: "t", lastTurnId: "turn" } }, true],
      ["only the thread is there", { status: 201, json: { id: "t", status: "idle" } }, false],
      ["not stored", { status: 201, json: { id: "t", lastTurnId: "turn", firstMessage: { stored: false } } }, false],
      ["refused", { status: 500, json: { code: "start_turn_failed", message: "No room" } }, false],
    ])
      test(`${place === "home" ? "Home" : "New thread"}: ${what}: it ${goes ? "leaves the box" : "stays, also after a reload"}`, async () => {
        const t = await open(place, reply);
        await t.field.fill(TEXT);
        await t.field.press("Enter");
        for (let i = 0; i < 40 && t.sent() === 0; i++) await t.page.waitForTimeout(50);
        expect(t.sent()).toBe(1);
        await t.page.waitForTimeout(400);
        await t.show();
        expect(await t.field.inputValue()).toBe(goes ? "" : TEXT);
        expect(t.sent()).toBe(1);
        await t.close();
      }, 30_000);
});
