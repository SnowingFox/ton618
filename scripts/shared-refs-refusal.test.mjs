import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";

// A message shows a quote and a Drive file of a source. The notice that this person lost the source never came:
// the first read of it that is refused has to close both cards.

let browser;
let script;
let css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture("packages/views/thread/__tests__/shared-refs-refusal.fixture.tsx"), buildAppCss()]);
  browser = await chromium.launch();
}, 180_000);
afterAll(async () => {
  await browser?.close();
});

async function open() {
  const page = await browser.newPage({ viewport: { width: 700, height: 500 } });
  page.setDefaultTimeout(5000);
  const server = { refused: 0, cardReads: 0 };
  await page.route("**/*", (route) => {
    const { pathname: path } = new URL(route.request().url());
    if (path === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (path === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (!path.startsWith("/api/")) return route.fulfill({ contentType: "text/html", body: '<!doctype html><link rel="stylesheet" href="/app.css"><div id="root"></div><script type="module" src="/fixture.js"></script>' });
    if (path === "/api/auth/me") return route.fulfill({ json: { userId: "me", kind: "user" } });
    const card = path === "/api/threads/cap/chat" || path.startsWith("/api/drive/cap/by-id/");
    if (card) server.cardReads += 1;
    if (server.refused && /^\/api\/(threads|drive)\/cap/.test(path)) {
      return route.fulfill({ status: server.refused, json: { code: "not_found", message: path.startsWith("/api/drive") ? "captain not found" : "thread not found" } });
    }
    if (path === "/api/threads/cap/chat") return route.fulfill({ json: { threadId: "cap", threadCode: "TH-5", isCaptain: true, messages: [{ ref: "t-1", turnId: "t-1", turnIndex: 1, from: "person", text: "The secret plan" }] } });
    if (card) return route.fulfill({ json: { captainId: "cap", entryId: "drv-1", path: "private/offer.md", name: "offer.md", version: 1, mimeType: "text/markdown", sizeBytes: 9, url: "/x" } });
    return route.fulfill({ json: path === "/api/threads" || path === "/api/issues" ? [] : {} });
  });
  await page.goto("https://fixture.invalid/");
  await page.getByText("The secret plan").waitFor();
  await page.getByText("private/offer.md").waitFor();
  return { page, server };
}

describe.skipIf(!hasChromium())("cards of a source that is no longer yours", () => {
  test("a person in the message is a chip, and the prose behind the Chinese comma stays prose", async () => {
    const { page } = await open();
    try {
      const chip = page.locator('[data-slot="mention-chip"][data-mention-kind="person"]');
      expect(await chip.innerText()).toContain("Ada Lovelace");
      expect(await page.locator("body").innerText()).toContain("，看一下");
    } finally {
      await page.close();
    }
  }, 20_000);

  for (const [status, button, notice] of [[404, "open thread", "source unavailable"], [403, "open thread", "source unavailable"], [404, "open drive", "drive unavailable"], [403, "open drive", "drive unavailable"]]) {
    test(`${status} on "${button}" closes what it shows elsewhere`, async () => {
      const { page, server } = await open();
      try {
        server.refused = status;
        const before = server.cardReads;
        await page.getByRole("button", { name: button }).click();
        await page.getByText(notice).waitFor();
        await page.waitForTimeout(250);
        expect(await page.locator("body").innerText()).not.toMatch(/secret|offer|TH-5/);
        expect(await page.locator('[data-slot="shared-ref-closed"]').count()).toBe(2);
        expect(server.cardReads).toBe(before);
      } finally {
        await page.close();
      }
    }, 20_000);
  }
});
