import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";

// Once the server refuses a captain's Drive, nothing of it comes back on screen: no name, no text, no open
// document, until it allows it again.

let browser;
let script;
let css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture("packages/views/drive/__tests__/drive-refusal.fixture.tsx"), buildAppCss()]);
  browser = await chromium.launch();
}, 60_000);
afterAll(async () => {
  await browser?.close();
});

const file = (name, mimeType) => ({ id: name, name, path: name, kind: "file", mimeType, sizeBytes: 60, version: 1, updatedAt: "2026-12-23T10:00:00Z" });
const FILES = [file("plan.md", "text/markdown"), file("offer.pdf", "application/pdf")];

async function open() {
  const page = await browser.newPage({ viewport: { width: 700, height: 700 } });
  page.setDefaultTimeout(5000);
  const server = { refused: false };
  await page.route("**/*", (route) => {
    const { pathname: path, searchParams } = new URL(route.request().url());
    if (path === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (path === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (!path.startsWith("/api/")) return route.fulfill({ contentType: "text/html", body: '<!doctype html><link rel="stylesheet" href="/app.css"><div id="root"></div><script type="module" src="/fixture.js"></script>' });
    if (!path.startsWith("/api/drive/")) return route.fulfill({ json: {} });
    if (server.refused) return route.fulfill({ status: 404, json: { code: "not_found", message: "captain not found" } });
    if (path.endsWith("/entries")) return route.fulfill({ json: { entries: FILES.filter((f) => f.name.includes(searchParams.get("q") ?? "")) } });
    if (path.endsWith("/stat")) return route.fulfill({ json: { entry: FILES.find((f) => f.path === searchParams.get("path")), versions: [] } });
    return route.fulfill({ contentType: "text/plain", body: "The secret plan" });
  });
  await page.goto("https://fixture.invalid/");
  await page.getByTitle("plan.md", { exact: true }).waitFor();
  return { page, server };
}
const text = (page) => page.locator("body").innerText();

describe.skipIf(!hasChromium())("a captain's Drive that is no longer yours", () => {
  test("a refused search: clearing it brings back no name and no text", async () => {
    const { page, server } = await open();
    try {
      await page.getByTitle("plan.md", { exact: true }).click();
      await page.getByText("The secret plan").waitFor();
      await page.getByRole("button", { name: "Back to Drive" }).click();
      await page.getByRole("button", { name: "Search Drive" }).click();
      server.refused = true;
      await page.getByRole("textbox").first().fill("offer");
      await page.getByText("captain not found").first().waitFor();
      await page.getByRole("button", { name: "Clear search" }).click();
      await page.waitForTimeout(250);
      expect(await text(page)).not.toMatch(/plan\.md|offer\.pdf|secret/);
      server.refused = false;
      await page.evaluate(() => window.readAgain());
      await page.getByTitle("plan.md", { exact: true }).waitFor();
    } finally {
      await page.close();
    }
  }, 20_000);

  for (const name of ["plan.md", "offer.pdf"]) {
    test(`an open ${name} closes`, async () => {
      const { page, server } = await open();
      try {
        await page.getByTitle(name, { exact: true }).click();
        await page.locator('[data-slot="drive-preview-pane"]').waitFor();
        await (name === "plan.md" ? page.getByText("The secret plan") : page.locator("iframe")).waitFor();
        server.refused = true;
        await page.evaluate(() => window.readAgain());
        await page.locator('[data-slot="drive-preview-pane"]').waitFor({ state: "detached" });
        await page.waitForTimeout(250);
        expect(await page.locator("iframe").count()).toBe(0);
        expect(await text(page)).not.toMatch(/plan\.md|offer\.pdf|secret/);
      } finally {
        await page.close();
      }
    }, 20_000);
  }
});
