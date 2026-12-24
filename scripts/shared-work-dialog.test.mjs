import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";

// A deletion that would close a shared sandbox with unsaved work is refused, and the page offers to save it (TON-430).

let browser;
let script;
let css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture("packages/views/cloud/__tests__/shared-work-dialog.fixture.tsx"), buildAppCss()]);
  browser = await chromium.launch();
}, 60_000);
afterAll(async () => {
  await browser?.close();
});

const SANDBOX = { id: "sbx_1", requestId: "req_1", kind: "thread", state: "running", display: "running", used: true, useCount: 3, savesFirst: true, wasShared: true,
  thread: { id: "t1", code: "TH-12", title: "Build the settings page" }, threadId: "t1", sharedWith: [{ id: "t2", code: "TH-13", title: "Review the settings page" }] };
const refusal = (code, message, details) => ({ status: 409, json: { code, error: message, message, details } });
const UNSAVED = refusal("shared_sandbox_unsaved", "Nothing was deleted: work of TH-13 is only there", { sandbox: "sbx_1", threads: [{ id: "t2", code: "TH-13", title: "Review the settings page" }], hidden: 1 });

async function open({ width = 800, dark = false, saves = [], held } = {}) {
  const page = await browser.newPage({ viewport: { width, height: 520 } });
  page.setDefaultTimeout(5000);
  const asked = [];
  let saved = false;
  const now = { sandbox: SANDBOX };
  await page.route("**/*", async (route) => {
    const { pathname: path } = new URL(route.request().url());
    const method = route.request().method();
    if (path === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (path === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (!path.startsWith("/api/")) {
      return route.fulfill({ contentType: "text/html", body: `<!doctype html><html class="${dark ? "dark" : ""}"><link rel="stylesheet" href="/app.css"><body class="bg-panel"><div id="root"></div><script type="module" src="/fixture.js"></script></body></html>` });
    }
    if (method !== "GET") asked.push(`${method} ${path}`);
    if (method === "DELETE") return saved ? route.fulfill({ status: 204 }) : route.fulfill(UNSAVED);
    if (path.endsWith("/save")) {
      await held;
      const answer = saves.shift();
      if (answer) return route.fulfill(answer);
      saved = true;
      return route.fulfill({ json: { ...SANDBOX, state: "paused", display: "paused" } });
    }
    if (path.endsWith("/kill")) {
      saved = true;
      return route.fulfill({ json: { ...SANDBOX, state: "killed", display: "ended" } });
    }
    if (path === "/api/cloud/sandboxes/sbx_1") return route.fulfill({ json: { sandbox: now.sandbox, events: [], canManage: true } });
    return route.fulfill({ json: {} });
  });
  await page.goto("https://fixture.invalid/");
  await page.getByRole("button", { name: "Delete the thread" }).click();
  await page.getByText("Save the shared sandbox first").waitFor();
  return { page, asked, now };
}

describe.skipIf(!hasChromium())("a deletion that would close a shared sandbox", () => {
  test("names the work, saves it and deletes then", async () => {
    const { page, asked } = await open({ saves: [refusal("cloud_action_failed", "Not everything in it is saved: draft.md")] });
    try {
      await page.getByText('Work of "Review the settings page" and 1 more thread is only in a sandbox').waitFor();
      await page.getByRole("button", { name: "Save now, then delete the thread" }).click();
      await page.getByRole("alert").getByText("Not everything in it is saved: draft.md").waitFor();
      expect(await page.getByText("It is deleted").count()).toBe(0);
      await page.getByRole("button", { name: "Save now, then delete the thread" }).click();
      await page.getByText("It is deleted").waitFor();
      expect(asked).toEqual(["DELETE /api/threads/t1", "POST /api/cloud/sandboxes/sbx_1/save", "POST /api/cloud/sandboxes/sbx_1/save", "DELETE /api/threads/t1"]);
      await page.getByText("Save the shared sandbox first").waitFor({ state: "hidden" });
    } finally {
      await page.close();
    }
  }, 20_000);

  test("asks once more before it ends the sandbox", async () => {
    const { page, asked } = await open();
    try {
      await page.getByRole("button", { name: "End the sandbox" }).click();
      const confirm = page.getByRole("button", { name: "Confirm: end" });
      await confirm.waitFor();
      await page.getByText('It also holds work of "Review the settings page".').waitFor();
      expect(asked).toEqual(["DELETE /api/threads/t1"]);
      await confirm.click();
      await page.getByText("It is deleted").waitFor();
      expect(asked).toEqual(["DELETE /api/threads/t1", "POST /api/cloud/sandboxes/sbx_1/kill", "DELETE /api/threads/t1"]);
    } finally {
      await page.close();
    }
  }, 20_000);

  // Found by TH-2764 in the review of #442: the refusal names threads, so it goes with whoever may read them.
  const TITLE = "Review the settings page";
  for (const [change, run] of [
    ["another person signs in", async (page) => {
      await page.evaluate(() => window.signOut());
      await page.getByText("Signed out").waitFor();
      await page.evaluate(() => window.signIn("eve"));
    }],
    ["the workspace changes", (page) => page.evaluate(() => window.switchWorkspace())],
    ["the person loses the thread", (page) => page.evaluate(() => window.loseThread("t2"))],
  ]) {
    test(`is gone when ${change}, and a late answer deletes nothing`, async () => {
      let answer;
      const { page, asked } = await open({ held: new Promise((resolve) => (answer = resolve)) });
      try {
        await page.getByRole("button", { name: "Save now, then delete the thread" }).click();
        await page.getByRole("button", { name: "Saving…" }).waitFor();
        await run(page);
        await page.getByText("Save the shared sandbox first").waitFor({ state: "detached" });
        await page.getByRole("button", { name: "Delete the thread" }).waitFor();
        answer();
        await page.waitForTimeout(400);
        expect(await page.locator("body").innerText()).not.toContain(TITLE);
        expect(asked).toEqual(["DELETE /api/threads/t1", "POST /api/cloud/sandboxes/sbx_1/save"]);
      } finally {
        answer();
        await page.close();
      }
    }, 20_000);
  }

  if (process.env.SHOTS) {
    test("pictures", async () => {
      for (const [name, options] of [["light", {}], ["dark", { dark: true }], ["phone", { width: 390 }]]) {
        const { page } = await open(options);
        await page.waitForTimeout(300);
        await page.screenshot({ path: `${process.env.SHOTS}/shared-work-${name}.png` });
        await page.close();
      }
    }, 40_000);
  }
});
