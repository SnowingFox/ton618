import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";

// The copies of a sandbox's files in the drawer of Settings > Usage > Sandboxes (TON-362).

let browser;
let script;
let section;
let css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, section, css] = await Promise.all([buildFixture("packages/views/cloud/__tests__/sandbox-drawer.fixture.tsx"), buildFixture("packages/views/settings/__tests__/sandbox-history-page.fixture.tsx"), buildAppCss()]);
  browser = await chromium.launch();
}, 60_000);
afterAll(async () => {
  await browser?.close();
});

const THREADS = [{ id: "t1", code: "TH-12", title: "Build the settings page" }, { id: "t2", code: "TH-13", title: "Write the tests" }];
const COPY = { id: "sav_1", at: "2026-12-25T01:30:00Z", bytes: 48_300_000, complete: true, threads: THREADS };
const PARTLY = { id: "sav_2", at: "2026-12-25T03:10:00Z", bytes: 51_200_000, complete: false, notSaved: ["app/.env", "deploy/key.pem", "a.pem", "b.pem"], notSavedCount: 4, threads: THREADS };
const EMPTIED = { id: "sav_3", at: "2026-12-25T04:20:00Z", bytes: 53_100_000, complete: false, emptied: ["app/.env"], emptiedCount: 1, threads: [THREADS[0]] };

const PROVIDER = { id: "e2b", label: "E2B", available: true, pause: true, metrics: false, logs: false };

async function open(copies, { width = 900, dark = false } = {}) {
  const page = await browser.newPage({ viewport: { width, height: 900 } });
  page.setDefaultTimeout(5000);
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.routeWebSocket(/.*/, () => undefined);
  const sandbox = {
    id: "sbx_1", kind: "thread", threadId: "t1", thread: THREADS[0], state: "paused", display: "paused", requestedAt: "2026-12-25T00:00:00Z", startedAt: "2026-12-25T00:00:05Z",
    pausedAt: "2026-12-25T01:20:00Z", runSeconds: 4800, costMicros: 120_000, runs: 1, used: true, keepUntil: "2099-01-01T00:00:00Z", provider: "e2b", size: "small", copiedAt: copies[0]?.at,
  };
  await page.route("**/*", (route) => {
    const { pathname: path } = new URL(route.request().url());
    if (path === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (path === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (!path.startsWith("/api/")) {
      return route.fulfill({ contentType: "text/html", body: `<!doctype html><html class="${dark ? "dark" : ""}"><link rel="stylesheet" href="/app.css"><body class="bg-panel"><div id="root"></div><script type="module" src="/fixture.js"></script></body></html>` });
    }
    if (path === "/api/cloud/sandboxes/sbx_1") {
      const events = [{ id: 1, sandboxId: "sbx_1", type: "disk_copied", at: COPY.at, actorKind: "system", data: { bytes: COPY.bytes, complete: true, threads: 2 } }];
      return route.fulfill({ json: { sandbox, events, provider: PROVIDER, canManage: true, copies: copies.length > 0 ? copies : undefined } });
    }
    if (path === "/api/auth/me") return route.fulfill({ json: { userId: "ada", kind: "user", role: "admin", workspaceId: "ws", activeWorkspaceId: "ws" } });
    if (path === "/api/cloud") return route.fulfill({ json: { enabled: true, provider: PROVIDER, sizes: [], limits: {} } });
    return route.fulfill({ json: path.endsWith("s") ? [] : {} });
  });
  await page.goto("https://fixture.invalid/");
  await page.getByText("Files copied").waitFor();
  await page.waitForTimeout(300); // what comes after the first answers
  expect(errors).toEqual([]);
  return page;
}

/** The history of the sandboxes, with this answer of the server about Cloud. */
async function openSection(config, { width = 900, dark = false } = {}) {
  const page = await browser.newPage({ viewport: { width, height: 700 } });
  page.setDefaultTimeout(5000);
  await page.routeWebSocket(/.*/, () => undefined);
  await page.route("**/*", (route) => {
    const { pathname: path } = new URL(route.request().url());
    if (path === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (path === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: section });
    if (!path.startsWith("/api/")) {
      return route.fulfill({ contentType: "text/html", body: `<!doctype html><html class="${dark ? "dark" : ""}"><link rel="stylesheet" href="/app.css"><body class="bg-panel"><div id="root"></div><script type="module" src="/fixture.js"></script></body></html>` });
    }
    if (path === "/api/cloud") return route.fulfill({ json: { enabled: true, provider: PROVIDER, sizes: [], limits: {}, ...config } });
    if (path === "/api/cloud/memory") return route.fulfill({ json: { usedMb: 0, allowedMb: 16384, sandboxes: [] } });
    return route.fulfill({ status: 404, json: { error: { code: "not_found", message: "not here" } } });
  });
  await page.goto("https://fixture.invalid/");
  await page.getByRole("heading", { name: "History" }).waitFor();
  await page.waitForTimeout(300);
  return page;
}

describe.skipIf(!hasChromium())("copies of a sandbox's files", () => {
  test("one without the secret files in its commits says that it isn't complete", async () => {
    const page = await open([EMPTIED, COPY]);
    try {
      const rows = page.locator('[data-slot="cloud-disk-copies"] li');
      expect(await rows.nth(0).innerText()).toContain("not complete");
      expect(await rows.nth(0).innerText()).toContain("Every commit is in it, but not the content of app/.env");
      expect(await rows.nth(1).innerText()).not.toContain("complete");
    } finally {
      await page.close();
    }
  }, 20_000);

  test("people read about the copies only where the server keeps some", async () => {
    for (const copies of [true, false, undefined]) {
      const page = await openSection({ copies });
      try {
        const about = page.getByRole("button", { name: "Copies of your files" }), notice = page.locator('[data-slot="cloud-copies-notice"]');
        expect(await about.count()).toBe(copies ? 1 : 0);
        if (copies) await about.click();
        if (copies) expect(await notice.innerText()).toContain("keeps a copy of the files");
      } finally {
        await page.close();
      }
    }
  }, 20_000);

  test("each has its time, what it lacks and a link to a ZIP file", async () => {
    const page = await open([PARTLY, COPY]);
    try {
      const rows = page.locator('[data-slot="cloud-disk-copies"] li');
      expect(await rows.count()).toBe(2);
      const partly = await rows.nth(0).innerText();
      expect(partly).toContain("Not in it: app/.env, deploy/key.pem, a.pem and 1 more");
      expect(partly).toContain("Work of TH-12, TH-13");
      expect(await rows.nth(1).innerText()).not.toContain("Not in it");
      expect(await page.getByRole("link", { name: "Download" }).or(page.getByRole("button", { name: "Download" })).nth(1).getAttribute("href")).toBe("https://fixture.invalid/api/cloud/sandboxes/sbx_1/copies/sav_1/download");
    } finally {
      await page.close();
    }
  }, 20_000);

  test("without a copy there is no such section", async () => {
    const page = await open([]);
    try {
      expect(await page.locator('[data-slot="cloud-disk-copies"]').count()).toBe(0);
    } finally {
      await page.close();
    }
  }, 20_000);

  test("nothing sticks out at phone width", async () => {
    const page = await open([PARTLY], { width: 375 });
    try {
      const box = await page.locator('[data-slot="cloud-disk-copies"]').boundingBox();
      expect(box.x).toBeGreaterThanOrEqual(0);
      expect(box.x + box.width).toBeLessThanOrEqual(375);
      expect(await page.locator('[data-slot="cloud-disk-copies"] li').evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
    } finally {
      await page.close();
    }
  }, 20_000);

  if (process.env.SHOTS) {
    for (const [name, options] of [["light", {}], ["dark", { dark: true }], ["phone", { width: 375 }]]) {
      test(`shot: ${name}`, async () => {
        const page = await open([EMPTIED, PARTLY, COPY], options);
        await page.waitForTimeout(400);
        await page.screenshot({ path: `${process.env.SHOTS}/${name}.png` });
        await page.close();
        const settings = await openSection({ copies: true }, options);
        await settings.screenshot({ path: `${process.env.SHOTS}/settings-${name}.png` });
        await settings.close();
      }, 20_000);
    }
  }
});
