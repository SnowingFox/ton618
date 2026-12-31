import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { hasChromium } from "./chat-motion-browser.mjs";
import { desktopServer, openBrowser, openTab } from "./cloud-screen-browser.mjs";

// TON-431: the terminal of a Cloud sandbox wakes nothing by itself, its Wake button says that a person asked, and what the
// server refuses reads like a sentence and not like a failure. SHOTS=<folder> also saves pictures.

let built;
beforeAll(async () => {
  if (hasChromium()) built = await openBrowser();
}, 180_000);
afterAll(async () => {
  await built?.browser.close();
});
const open = (options) => openTab(built, options);

async function shots(page, name) {
  if (!process.env.SHOTS) return;
  await page.waitForTimeout(250);
  for (const [look, width] of [["light", 720], ["dark", 720], ["phone", 390]]) {
    await page.setViewportSize({ width, height: 520 });
    await page.evaluate((dark) => document.documentElement.classList.toggle("dark", dark), look === "dark");
    await page.waitForTimeout(200);
    await page.screenshot({ path: `${process.env.SHOTS}/${name}-${look}.png` });
  }
}

const asleep = [{ type: "error", code: "sandbox_sleeping", message: "Machine is sleeping" }];
const ready = [{ type: "ready", pid: 7, cwd: "/workspace", message: "The earlier shell has ended. This is a new one in the same folder." }, Buffer.from("node@cloud:/workspace$ ")];
const none = "This sandbox is from before the terminal existed and can't get one. A new sandbox has it.";

describe.skipIf(!hasChromium())("the terminal of a Cloud sandbox (TON-431)", () => {
  test("a page that is loaded wakes nothing, and a click on Wake does", async () => {
    const { page, seen } = await open({ answers: [asleep, ready], wake: { json: { id: "sbx_1", state: "running" } } });
    try {
      await page.getByText("The sandbox is asleep.").waitFor();
      await page.waitForTimeout(300);
      expect({ sockets: seen.sockets, wakes: seen.wakes }).toEqual({ sockets: 1, wakes: [] });
      await shots(page, "asleep");
      await page.getByRole("button", { name: "Wake" }).click();
      await page.locator('[data-slot="shell-tab"][data-phase="connected"]').waitFor();
      expect({ sockets: seen.sockets, wakes: seen.wakes }).toEqual({ sockets: 2, wakes: [{ source: "manual" }] });
      await page.getByText("The earlier shell has ended.").waitFor();
      await shots(page, "new-shell");
    } finally {
      await page.close();
    }
  });

  test("somebody who may only read gets no Wake button", async () => {
    const { page, seen } = await open({ answers: [asleep], reader: true });
    try {
      await page.getByText("The sandbox is asleep.").waitFor();
      expect(await page.getByRole("button", { name: "Wake" }).count()).toBe(0);
      expect(seen.wakes).toEqual([]);
    } finally {
      await page.close();
    }
  });

  test("somebody who lost the right to edit reads why, and the open Desktop tab asks the server for nothing (TON-458)", async () => {
    const refusal = "Only people who can edit this thread can use its terminal.";
    const shell = await open({ answers: [[{ type: "error", code: "read_only", message: refusal }]] });
    try {
      await shell.page.getByText(refusal).waitFor();
      expect(await shell.page.locator('[data-slot="shell-overlay"] button').count()).toBe(0);
      expect(await shell.page.locator('[data-slot="shell-tab"]').innerText()).not.toContain("read_only");
      await shots(shell.page, "read_only");
    } finally {
      await shell.page.close();
    }
    const desktop = await open({ answers: [], query: "?desktop-reader" });
    try {
      await desktop.page.getByText("Only people who can edit this thread can use its desktop.").waitFor();
      await desktop.page.waitForTimeout(300);
      expect({ sockets: desktop.seen.sockets, posts: desktop.seen.posts }).toEqual({ sockets: 0, posts: [] });
      expect(await desktop.page.locator('[data-slot="desktop-error"] button').count()).toBe(0);
      await shots(desktop.page, "desktop-reader");
    } finally {
      await desktop.page.close();
    }
  }, 15_000);

  test("somebody who gets the right to edit back can use the open desktop again", async () => {
    const desktop = desktopServer();
    const { page } = await open({ answers: [], query: "?desktop", desktop });
    const badge = page.locator('[data-slot="desktop-status-badge"]');
    try {
      await badge.getByText("Live", { exact: true }).waitFor();
      await page.evaluate(() => window.setCanEdit(false));
      await page.getByText("Only people who can edit this thread can use its desktop.").waitFor();
      await page.evaluate(() => window.setCanEdit(true));
      await badge.waitFor();
      await badge.getByText("Live", { exact: true }).waitFor();
      expect(desktop.opened).toBe(2);
    } finally {
      await page.close();
      desktop.stop(true);
    }
  }, 15_000);

  for (const [code, message] of [["no_terminal", none], ["old_agent", "This sandbox was started before the terminal existed. It is there after the sandbox starts again."]]) {
    test(`${code} is one sentence, with nothing to press`, async () => {
      const { page, seen } = await open({ answers: [[{ type: "error", code, message }]] });
      try {
        await page.getByText(message).waitFor();
        expect(await page.locator('[data-slot="shell-overlay"] button').count()).toBe(0);
        expect(await page.locator('[data-slot="shell-tab"]').innerText()).not.toContain(code);
        expect({ sockets: seen.sockets, wakes: seen.wakes }).toEqual({ sockets: 1, wakes: [] });
        await shots(page, code);
      } finally {
        await page.close();
      }
    });
  }

  test("a wake that is refused for good says why", async () => {
    const { page } = await open({ answers: [asleep], wake: { status: 409, json: { code: "no_terminal", error: none, message: none } } });
    try {
      await page.getByRole("button", { name: "Wake" }).click();
      await page.getByText(none).waitFor();
      expect(await page.locator('[data-slot="shell-overlay"] button').count()).toBe(0);
    } finally {
      await page.close();
    }
  });
});
