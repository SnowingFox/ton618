// Whoever archives a thread with waiting messages hears how many were not delivered (TON-645). The real app, invented data.
import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, hasChromium } from "./chat-motion-browser.mjs";
import { buildApp, CREW, crew, openApp, world } from "./captain-menu-page.mjs";

let script, css, browser;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildApp(), buildAppCss()]);
  browser = await chromium.launch();
}, 180_000);
afterAll(() => browser?.close());

const plain = { ...crew("t8", undefined, "idle"), title: "Old invoices", crewOfCaptain: false, pinned: true };
const fromPage = async (p) => {
  await p.getByRole("button", { name: "Thread actions" }).click();
  await p.getByRole("menuitem", { name: /^Archive/ }).click();
};
const PLACES = {
  "a thread, from its page": ["/threads/t8", "Thread archived", fromPage],
  "a thread, from its row": ["/threads/t8", "Archived", async (p) => {
    await p.locator('[data-flip-key="thread:t8"]').click({ button: "right" });
    await p.getByRole("menuitem", { name: /^Archive/ }).click();
  }],
  "a captain, from its page": ["/captains/shop", "Captain archived", fromPage],
  "a captain, in Setup": ["/captains/shop", "Captain archived", async (p) => {
    await p.getByRole("button", { name: "New tab" }).click();
    await p.getByText("Setup", { exact: true }).first().click();
    await p.locator('[data-slot="setup-lifecycle-card"]').getByRole("button", { name: "Archive", exact: true }).click();
  }],
};

describe.skipIf(!hasChromium())("archiving", () => {
  for (const [what, [path, says, archive]] of Object.entries(PLACES)) {
    test(`${what}: says how many messages were not delivered, and nothing when none waited`, async () => {
      for (const [waiting, text] of [[2, "2 waiting messages were not delivered"], [1, "1 waiting message was not delivered"], [0, null]]) {
        const app = await openApp(browser, { script, css, path, server: world({ threads: [...CREW, plain] }), waiting });
        try {
          await app.page.locator("main").getByText(/^Hello /).first().waitFor();
          await archive(app.page);
          await app.page.getByText(says, { exact: true }).waitFor();
          if (text) await app.page.getByText(text, { exact: true }).waitFor();
          expect(await app.page.getByText(/not delivered/).count()).toBe(text ? 1 : 0);
          expect(app.errors).toEqual([]);
        } finally {
          await app.close();
        }
      }
    }, 40_000);
  }
});
