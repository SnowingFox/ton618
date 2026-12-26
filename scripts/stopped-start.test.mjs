import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";

// A cloud start that waits for its code (TON-372), in a real browser: what the person can do, and what is sent when they do it.
let browser, script, css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture("packages/views/thread/__tests__/stopped-start.fixture.tsx"), buildAppCss()]);
  browser = await chromium.launch();
}, 60_000);
afterAll(() => browser?.close());

const SHOTS = process.env.STOPPED_START_SHOTS; // a folder for pictures
const ONLY_THERE = { phase: "error", repo: "notes", error: "notes has no Git address, and its code is only on Studio Mac", fix: "set_git_address", without: "code" };
const MERGE = { phase: "error", repo: "acme/web", error: "The local work on Studio Mac can't come along: a merge, rebase or similar isn't finished there", fix: "retry", without: "local_work" };

async function open(status, { width = 1280, dark = false, refuse, repoUrl, stored } = {}) {
  const context = await browser.newContext({ serviceWorkers: "block", viewport: { width, height: 240 }, colorScheme: dark ? "dark" : "light" });
  const page = await context.newPage();
  page.setDefaultTimeout(6000);
  const sent = [];
  let mode = "git_overlay";
  await context.routeWebSocket("**/*", (socket) => socket.close());
  await context.route("**/*", async (route) => {
    const request = route.request(), url = new URL(request.url()), path = url.pathname;
    if (url.hostname !== "fixture.invalid") return route.abort();
    if (path === "/") return route.fulfill({ contentType: "text/html", body: `<!doctype html><html class="${dark ? "dark" : ""}"><link rel="stylesheet" href="/app.css"><body class="bg-panel"><div id="root"></div><script type="module" src="/fixture.js"></script></body></html>` });
    if (path === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (path === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (request.method() === "POST") {
      sent.push({ path, body: request.postDataJSON() });
      mode = stored ?? mode;
      return refuse ? route.fulfill({ status: 409, json: { code: "nothing_to_retry", message: refuse } }) : route.fulfill({ status: 202, json: { id: "turn" } });
    }
    if (path === "/api/threads/t/cloud-changes") return route.fulfill({ json: { threadId: "t", hasChanges: false, downloadable: false, mode } });
    if (path === "/api/projects") return route.fulfill({ json: [{ id: "p", name: "notes", targetId: "mac", cwd: "/w/notes", repoUrl, runsOn: { anyDevice: true, cloud: true, machines: false } }] });
    return route.fulfill({ json: path === "/api/auth/me" ? { userId: "u", kind: "user", role: "owner" } : [] });
  });
  await page.goto(`https://fixture.invalid/?status=${encodeURIComponent(JSON.stringify(status))}`);
  await page.locator('[data-slot="setup-environment"]').waitFor();
  return { page, sent, close: () => context.close() };
}

describe.skipIf(!hasChromium())("a cloud start that waits for its code", () => {
  test("says what is missing, and starts without it only when the person says so", async () => {
    const t = await open(ONLY_THERE);
    const text = await t.page.locator('[data-slot="setup-environment"]').innerText();
    expect(text).toContain("Notes has no Git address, and its code is only on Studio Mac.");
    expect(await t.page.getByRole("button", { name: "Set Git address" }).count()).toBe(1);
    expect(t.sent).toEqual([]);
    await t.page.getByRole("button", { name: "Start without code" }).click();
    await t.page.waitForTimeout(200);
    expect(t.sent).toEqual([{ path: "/api/threads/t/checkout/retry", body: { without: "code" } }]);
    await t.close();
  }, 30_000);

  test("Retry sends no choice, and the other button names what stays behind", async () => {
    const t = await open(MERGE);
    await t.page.getByRole("button", { name: "Retry" }).click();
    await t.page.waitForTimeout(200);
    expect(t.sent).toEqual([{ path: "/api/threads/t/checkout/retry", body: null }]);
    await t.page.getByRole("button", { name: "Start without local work" }).click();
    await t.page.waitForTimeout(200);
    expect(t.sent[1].body).toEqual({ without: "local_work" });
    await t.close();
  }, 30_000);

  test("once the project has a Git address, the fix is to try again", async () => {
    const t = await open(ONLY_THERE, { repoUrl: "https://github.com/acme/notes.git" });
    await t.page.getByRole("button", { name: "Retry" }).click();
    await t.page.waitForTimeout(200);
    expect(t.sent).toEqual([{ path: "/api/threads/t/checkout/retry", body: null }]);
    expect(await t.page.getByRole("button", { name: "Set Git address" }).count()).toBe(0);
    await t.close();
  }, 30_000);

  test("without an offer there is only the fix, and a refusal is said", async () => {
    const plain = await open({ ...MERGE, without: undefined });
    expect(await plain.page.locator('[data-slot="setup-fix-action"], [data-slot="notice-action"]').count()).toBe(1);
    await plain.close();
    const t = await open(ONLY_THERE, { refuse: "the thread doesn't wait for this any more" });
    await t.page.getByRole("button", { name: "Start without code" }).click();
    await t.page.getByText("the thread doesn't wait for this any more").waitFor();
    await t.close();
  }, 30_000);

  // The server stores the choice, and then the turn doesn't start: the answer from before must not offer a move that is refused.
  test("a start that fails asks again whether the thread can move to a device", async () => {
    const t = await open(ONLY_THERE, { refuse: "the turn could not start", stored: "empty" });
    await t.page.locator('[data-leaving="allowed"]').waitFor({ state: "attached" });
    await t.page.getByRole("button", { name: "Start without code" }).click();
    await t.page.locator('[data-leaving="stays"]').waitFor({ state: "attached" });
    await t.page.getByText("the turn could not start").waitFor();
    await t.close();
  }, 30_000);
});

// Pictures for a person: STOPPED_START_SHOTS=<folder> bun test scripts/stopped-start.test.mjs -t pictures
describe.skipIf(!SHOTS || !hasChromium())("pictures", () => {
  for (const [name, status] of [["only-there", ONLY_THERE], ["merge", MERGE]])
    for (const [width, dark] of [[1440, false], [1440, true], [390, false], [390, true]])
      test(`${name} ${width} ${dark ? "dark" : "light"}`, async () => {
        const t = await open(status, { width, dark });
        await t.page.screenshot({ path: `${SHOTS}/stopped-${name}-${width}-${dark ? "dark" : "light"}.png` });
        await t.close();
      }, 30_000);
});
