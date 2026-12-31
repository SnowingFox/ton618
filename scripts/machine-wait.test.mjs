import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium, iso, turn } from "./chat-motion-browser.mjs";

// TON-621: a turn that waits for a machine is one line that counts down, with Cancel. Without credits the line says so, and a
// message that waits says when it goes on. Real transcript, real CSS, real Chromium. SHOTS=<folder> also saves pictures.

const LINE = '[data-slot="notice"][data-code="cloud_place_wait"]';
let browser;
let script;
let css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture("packages/views/thread/__tests__/machine-wait.fixture.tsx"), buildAppCss()]);
  browser = await chromium.launch();
}, 180_000);
afterAll(async () => {
  await browser?.close();
});

async function open({ running = true } = {}) {
  const context = await browser.newContext({ viewport: { width: 1440, height: 420 } });
  const page = await context.newPage();
  const cancels = [];
  await context.route("**/*", (route) => {
    const { pathname } = new URL(route.request().url());
    if (pathname === "/") return route.fulfill({ contentType: "text/html", body: '<!doctype html><link rel="stylesheet" href="/app.css"><body class="bg-panel"><div id="root"></div><script type="module" src="/fixture.js"></script>' });
    if (pathname === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (pathname === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (pathname.endsWith("/cancel")) cancels.push(pathname);
    return route.fulfill({ json: pathname.endsWith("s") ? [] : {} });
  });
  await page.goto("https://fixture.invalid/");
  await page.waitForFunction(() => Boolean(window.machineWait));
  const t = turn("t1", "Update the readme for the new release", { threadId: "th-1", ...(running ? { status: "running", completedAt: undefined, startedAt: iso(5000) } : {}) });
  await page.evaluate(([turns, live]) => window.machineWait.open(turns, live), [[t], running ? "t1" : undefined]);
  return { page, cancels, close: () => context.close() };
}

const show = (page, state) => page.evaluate((s) => window.machineWait.show(s), state);
const place = (patch) => ({ place: { scope: "workspace", unit: "memory", usedMb: 8192, limitMb: 8192, needMb: 4096, ...patch } });
const pause = { code: "out_of_credits", message: "Paused, no credits", raisedBy: [{ userId: "a", name: "Ada" }] };

async function shots(page, name) {
  if (!process.env.SHOTS) return;
  for (const [look, width] of [["light", 1440], ["dark", 1440], ["phone", 390]]) {
    await page.setViewportSize({ width, height: 420 });
    await page.evaluate((dark) => document.documentElement.classList.toggle("dark", dark), look === "dark");
    await page.waitForTimeout(300);
    await page.screenshot({ path: `${process.env.SHOTS}/${name}-${look}.png` });
  }
}

describe.skipIf(!hasChromium())("a turn that waits for a machine (TON-621)", () => {
  test("one line counts who is ahead, keeps its height, and Cancel ends the turn", async () => {
    const { page, cancels, close } = await open();
    try {
      await show(page, place({ ahead: 2 }));
      const line = page.locator(LINE);
      await line.waitFor();
      await page.waitForTimeout(400);
      expect(await line.innerText()).toMatch(/^Waiting for a machine\s*·\s*2\s*ahead of you\s*Cancel$/);
      expect(await line.count()).toBe(1);
      const height = (await line.boundingBox()).height;
      await shots(page, "waits");
      await page.setViewportSize({ width: 1440, height: 420 });
      await show(page, place({ ahead: 0 }));
      await page.waitForFunction((sel) => !document.querySelector(sel).textContent.includes("ahead"), LINE);
      expect((await line.boundingBox()).height).toBe(height);
      await page.getByRole("button", { name: "Cancel" }).click();
      await page.waitForTimeout(200);
      expect(cancels).toEqual(["/api/threads/th-1/cancel"]);
      await show(page, {}); // it has a machine
      await line.waitFor({ state: "detached" });
    } finally {
      await close();
    }
  });

  test("without credits the line says so", async () => {
    const { page, close } = await open();
    try {
      await show(page, place({ scope: "credits", unit: "count", pause }));
      await page.locator(LINE).waitFor();
      expect(await page.locator(LINE).innerText()).toMatch(/^Paused, no credits\s*Cancel$/);
      await shots(page, "no-credits");
    } finally {
      await close();
    }
  });

  test("a message that waits for credits says when it goes on, and who can help", async () => {
    const { page, close } = await open({ running: false });
    try {
      await show(page, { queue: [{ id: "q1", threadId: "th-1", senderUserId: "u-me", message: "Now the changelog too", createdAt: iso(1000), paused: pause }] });
      const line = page.locator('[data-slot="work-pause-notice"]');
      await line.waitFor();
      expect(await line.innerText()).toBe("Paused, no credits. It goes on by itself after a top-up. Ada can add credits.");
      await shots(page, "message");
    } finally {
      await close();
    }
  });
});
