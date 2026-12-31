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
}, 180_000);
afterAll(async () => {
  await browser?.close();
});

const SANDBOX = { id: "sbx_1", requestId: "req_1", kind: "thread", state: "running", display: "running", used: true, useCount: 3, savesFirst: true, wasShared: true,
  thread: { id: "t1", code: "TH-12", title: "Build the settings page" }, threadId: "t1", sharedWith: [{ id: "t2", code: "TH-13", title: "Review the settings page" }] };
const refusal = (code, message, details) => ({ status: 409, json: { code, error: message, message, details } });
const UNSAVED = refusal("shared_sandbox_unsaved", "Nothing was deleted: work of TH-13 is only there", { sandbox: "sbx_1", threads: [{ id: "t2", code: "TH-13", title: "Review the settings page" }], hidden: 1 });

/** `whileDeleting` runs before the first refusal arrives; then the page may show no dialog. */
async function open({ width = 800, dark = false, saves = [], held, whileDeleting } = {}) {
  const page = await browser.newPage({ viewport: { width, height: 520 } });
  page.setDefaultTimeout(5000);
  const asked = [];
  let ended = false;
  const now = { sandbox: SANDBOX };
  const late = Promise.withResolvers();
  const waitsForLate = Boolean(whileDeleting);
  await page.route("**/*", async (route) => {
    const { pathname: path, searchParams } = new URL(route.request().url());
    const method = route.request().method();
    if (path === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (path === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (!path.startsWith("/api/")) {
      return route.fulfill({ contentType: "text/html", body: `<!doctype html><html class="${dark ? "dark" : ""}"><link rel="stylesheet" href="/app.css"><body class="bg-panel"><div id="root"></div><script type="module" src="/fixture.js"></script></body></html>` });
    }
    if (method !== "GET") asked.push(`${method} ${path}${searchParams.get("save") === "1" ? " saves first" : ""}`);
    if (method === "DELETE" && whileDeleting) {
      const run = whileDeleting;
      whileDeleting = undefined;
      await run(page);
      late.resolve();
    }
    if (method === "DELETE" && searchParams.get("save") === "1") {
      await held;
      return route.fulfill(saves.shift() ?? { status: 204 });
    }
    if (method === "DELETE") return route.fulfill(ended ? { status: 204 } : UNSAVED);
    if (path.endsWith("/kill")) {
      ended = true;
      return route.fulfill({ json: { ...SANDBOX, state: "killed", display: "ended" } });
    }
    if (path === "/api/cloud") return route.fulfill({ json: { enabled: true, sizes: [], provider: { id: "agent37", label: "Agent37", available: true }, limits: {} } });
    if (path === "/api/cloud/sandboxes/sbx_1" && now.reading) await now.reading;
    if (path === "/api/cloud/sandboxes/sbx_1" && now.refused) return route.fulfill({ status: 404, json: { code: "not_found", error: "sandbox not found" } });
    if (path === "/api/cloud/sandboxes/sbx_1") return route.fulfill({ json: { sandbox: now.sandbox, events: [], canManage: true } });
    return route.fulfill({ json: {} });
  });
  await page.goto("https://fixture.invalid/");
  await page.getByRole("button", { name: "Delete the thread" }).click();
  if (waitsForLate) {
    await late.promise;
    await page.waitForTimeout(400);
  } else {
    await page.getByText("Save the shared sandbox first").waitFor();
  }
  return { page, asked, now };
}

describe.skipIf(!hasChromium())("a deletion that would close a shared sandbox", () => {
  test("counts the work, saves it and deletes then", async () => {
    const { page, asked } = await open({ saves: [{ ...UNSAVED, json: { ...UNSAVED.json, error: "Nothing was deleted: not everything in it is saved: draft.md", message: "Nothing was deleted: not everything in it is saved: draft.md" } }] });
    try {
      await page.getByText("Work of 2 threads is only in a sandbox").waitFor();
      await page.getByRole("button", { name: "Save now, then delete the thread" }).click();
      await page.getByRole("alert").getByText("not everything in it is saved: draft.md").waitFor();
      expect(await page.getByText("It is deleted").count()).toBe(0);
      await page.getByRole("button", { name: "Save now, then delete the thread" }).click();
      await page.getByText("It is deleted").waitFor();
      expect(asked).toEqual(["DELETE /api/threads/t1", "DELETE /api/threads/t1 saves first", "DELETE /api/threads/t1 saves first"]);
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

  test("closes with a word when the person can't see the sandbox any more", async () => {
    const { page, asked, now } = await open();
    try {
      now.refused = true;
      await page.getByRole("button", { name: "End the sandbox" }).click();
      await page.getByText("sandbox not found").first().waitFor();
      await page.getByText("Save the shared sandbox first").waitFor({ state: "detached" });
      expect(asked).toEqual(["DELETE /api/threads/t1"]);
    } finally {
      await page.close();
    }
  }, 20_000);

  // Found by TH-2764 in the review of #442: nobody reads the title of a thread that they can't open any more.
  const TITLE = "Review the settings page";
  const signInAsAnother = async (page) => {
    await page.evaluate(() => window.signOut());
    await page.getByText("Signed out").waitFor();
    await page.evaluate(() => window.signIn("eve"));
  };
  for (const [change, run] of [
    ["another person signs in", signInAsAnother],
    ["the workspace changes", (page) => page.evaluate(() => window.switchWorkspace())],
  ]) {
    test(`does not show a refusal that comes after ${change}`, async () => {
      const { page, asked } = await open({ whileDeleting: run });
      try {
        expect(await page.getByText("Save the shared sandbox first").count()).toBe(0);
        expect(asked).toEqual(["DELETE /api/threads/t1"]);
      } finally {
        await page.close();
      }
    }, 20_000);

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
        expect(asked).toEqual(["DELETE /api/threads/t1", "DELETE /api/threads/t1 saves first"]);
      } finally {
        answer();
        await page.close();
      }
    }, 20_000);
  }

  test("counts a thread that the person loses before the refusal comes", async () => {
    const { page, now } = await open({ whileDeleting: (p) => p.evaluate(() => window.loseThread("t2")) });
    try {
      await page.getByText("Work of 2 threads is only in a sandbox").waitFor();
      expect(await page.locator("body").innerText()).not.toContain(TITLE);
      now.sandbox = { ...SANDBOX, sharedWith: [], sharedHidden: 1 };
      await page.getByRole("button", { name: "End the sandbox" }).click();
      await page.getByText("It also holds work of 1 other thread.").waitFor();
      expect(await page.locator("body").innerText()).not.toContain(TITLE);
    } finally {
      await page.close();
    }
  }, 20_000);

  test("goes with a thread that the person loses", async () => {
    const { page } = await open();
    try {
      await page.getByRole("button", { name: "End the sandbox" }).click();
      await page.getByText(`It also holds work of "${TITLE}".`).waitFor();
      await page.evaluate(() => window.loseThread("t2"));
      await page.getByText("Save the shared sandbox first").waitFor({ state: "detached" });
      expect(await page.locator("body").innerText()).not.toContain(TITLE);
    } finally {
      await page.close();
    }
  }, 20_000);

  // The answer of an action was made for whoever asked, when they asked.
  for (const [change, run] of [["another person signs in", signInAsAnother], ["the person loses the thread", (page) => page.evaluate(() => window.loseThread("t2"))]]) {
    test(`a late save puts no title into the details after ${change}`, async () => {
      const save = Promise.withResolvers(), read = Promise.withResolvers();
      const { page, asked, now } = await open({ held: save.promise });
      try {
        await page.getByRole("button", { name: "Save now, then delete the thread" }).click();
        await page.getByRole("button", { name: "Saving…" }).waitFor();
        now.sandbox = { ...SANDBOX, state: "paused", display: "paused", sharedWith: [], sharedHidden: 1 };
        await run(page);
        await page.getByText("Save the shared sandbox first").waitFor({ state: "detached" });
        await page.waitForFunction(() => window.showDetails); // the page of the other person is there
        await page.evaluate(() => window.showDetails());
        const row = page.locator('[data-slot="cloud-sandbox-detail"] [data-slot="shared-sandbox-threads"]');
        await row.getByText("1 more you can't open").waitFor();
        const before = await row.innerText();
        now.reading = read.promise; // so that a wrong name stays for the test to see
        save.resolve();
        await page.waitForTimeout(500);
        expect(await row.innerText()).toBe(before);
        read.resolve();
        await page.waitForTimeout(300);
        expect(await row.innerText()).toBe(before);
        expect(asked).toEqual(["DELETE /api/threads/t1", "DELETE /api/threads/t1 saves first"]);
      } finally {
        save.resolve();
        read.resolve();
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
