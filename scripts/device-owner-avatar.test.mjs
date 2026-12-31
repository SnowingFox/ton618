import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { existsSync } from "node:fs";
import { chromium } from "playwright";
import { buildAppCss, buildFixture } from "./chat-motion-browser.mjs";

let browser, script, css;
beforeAll(async () => {
  if (!existsSync(chromium.executablePath())) return;
  [script, css] = await Promise.all([
    buildFixture("packages/views/machines/__tests__/device-offline-guidance.fixture.tsx"),
    buildAppCss(),
  ]);
  browser = await chromium.launch();
}, 180_000);
afterAll(() => browser?.close());

const now = Date.now();
const ago = (minutes) => new Date(now - minutes * 60_000).toISOString();
const svgAvatar = (bg, fg, label) =>
  `data:image/svg+xml;utf8,${encodeURIComponent(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><rect width="64" height="64" rx="32" fill="${bg}"/><text x="32" y="40" text-anchor="middle" font-family="sans-serif" font-size="24" fill="${fg}">${label}</text></svg>`)}`;

const DEVICES = [
  {
    nodeId: "device-studio",
    name: "Studio Mac",
    hostname: "studio-mac.local",
    kind: "device",
    os: "darwin",
    arch: "arm64",
    version: "v0.2.9",
    runsAs: "service",
    online: true,
    lastSeenAt: ago(0),
    createdAt: ago(6000),
    access: "personal",
    ownerUserId: "user-1",
    ownerName: "Alex Kim",
    ownerAvatarUrl: svgAvatar("#2d3a4b", "#e6eef8", "AK"),
    sharingVersion: 1,
  },
  {
    nodeId: "device-laptop",
    name: "MacBook Pro",
    hostname: "macbook-pro.local",
    kind: "device",
    os: "darwin",
    arch: "arm64",
    version: "v0.2.9",
    runsAs: "desktop",
    online: false,
    lastSeenAt: ago(135),
    createdAt: ago(5000),
    access: "personal",
    ownerUserId: "user-1",
    ownerName: "Alex Kim",
    ownerAvatarUrl: svgAvatar("#2d3a4b", "#e6eef8", "AK"),
    sharingVersion: 1,
  },
  {
    nodeId: "device-linux",
    name: "Build Server",
    hostname: "build-01.example.com",
    kind: "device",
    os: "linux",
    arch: "amd64",
    version: "v0.2.8",
    runsAs: "service",
    online: false,
    lastSeenAt: ago(2),
    createdAt: ago(4000),
    access: "shared",
    ownerUserId: "user-2",
    ownerName: "Noa Weiss",
    ownerAvatarUrl: svgAvatar("#3b2f4a", "#efe4fa", "NW"),
    sharingVersion: 2,
  },
  {
    nodeId: "device-pool",
    name: "CI Runner",
    hostname: "ci-runner.example.com",
    kind: "pool",
    os: "linux",
    arch: "amd64",
    version: "v0.2.9",
    runsAs: "service",
    online: true,
    lastSeenAt: ago(0),
    createdAt: ago(3000),
    access: "shared",
    sharingVersion: 1,
  },
];

describe.skipIf(!existsSync(chromium.executablePath()))("Device owner avatars (TON-599)", () => {
  for (const vp of [
    { name: "1440 dark", width: 1440, height: 900, dark: true },
    { name: "1440 light", width: 1440, height: 900, dark: false },
    { name: "390 dark", width: 390, height: 844, dark: true },
  ]) {
    test(`aligns owner avatars and scope columns across sections (${vp.name})`, async () => {
      const context = await browser.newContext({
        viewport: { width: vp.width, height: vp.height },
        colorScheme: vp.dark ? "dark" : "light",
        reducedMotion: "reduce",
      });
      const page = await context.newPage();
      page.setDefaultTimeout(6000);
      const errors = [];
      page.on("pageerror", (e) => errors.push(e.message));

      await page.route("**/*", async (route) => {
        const url = new URL(route.request().url());
        if (url.pathname === "/") {
          return route.fulfill({
            contentType: "text/html",
            body: `<!doctype html><html class="${vp.dark ? "dark" : ""}"><head><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="stylesheet" href="/app.css"></head><body class="bg-panel"><div id="root" class="flex h-dvh"></div><script type="module" src="/fixture.js"></script></body></html>`,
          });
        }
        if (url.pathname === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
        if (url.pathname === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
        if (url.pathname === "/api/devices") return route.fulfill({ json: DEVICES });
        if (url.pathname === "/api/cloud") return route.fulfill({ json: { enabled: false } });
        if (url.pathname === "/api/preferences") return route.fulfill({ json: { themeMode: vp.dark ? "dark" : "light" } });
        return route.fulfill({ json: [] });
      });

      try {
        await page.goto("https://fixture.invalid/");
        await page.getByText("Build Server", { exact: true }).waitFor();

        // Owner avatar renders on the 3 owned rows; unowned pool keeps an aligned empty slot.
        expect(await page.locator('[data-slot="list-line-owner"]').count()).toBe(4);
        expect(await page.locator('[data-slot="device-owner-avatar"]').count()).toBe(3);

        // Every owner slot x-coordinate aligns vertically across both sections.
        const ownerLefts = await page.locator('[data-slot="list-line-owner"]').evaluateAll((els) =>
          els.map((el) => Math.round(el.getBoundingClientRect().left)),
        );
        expect(new Set(ownerLefts).size).toBe(1);

        // No horizontal overflow at this viewport width.
        expect(await page.evaluate(() => document.body.scrollWidth)).toBeLessThanOrEqual(vp.width);

        // Hover tooltip on desktop shows owner name.
        if (vp.width >= 1440) {
          await page.locator('[aria-label="Owned by Noa Weiss"]').hover();
          await page.getByText("Owned by Noa Weiss", { exact: true }).waitFor({ timeout: 2000 });
        }

        // Clicking Build Server opens the drawer with the Owner row.
        await page.getByText("Build Server", { exact: true }).click();
        const drawer = page.getByRole("dialog", { name: "Device settings" });
        await drawer.waitFor();
        expect(await drawer.innerText()).toContain("Owner");
        expect(await drawer.innerText()).toContain("Noa Weiss");

        expect(errors).toEqual([]);
      } finally {
        await context.close();
      }
    }, 30_000);
  }
});
