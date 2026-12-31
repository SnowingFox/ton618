import { expect, test } from "bun:test";
import { existsSync } from "node:fs";
import { resolve } from "node:path";
import { chromium } from "playwright";

// Run without a backend. Verifies restrained Capy offline guidance on the Devices list and drawer (TON-595).
test.skipIf(!existsSync(chromium.executablePath()))(
  "offline device rows and drawer show restrained reconnect guidance (1440 dark/light & 390)",
  async () => {
    const entry = resolve(import.meta.dir, "../packages/views/machines/__tests__/device-offline-guidance.fixture.tsx");
    const build = await Bun.build({
      entrypoints: [entry],
      target: "browser",
      format: "esm",
      define: { "process.env.NODE_ENV": '"production"' },
    });
    if (!build.success) throw new AggregateError(build.logs);
    const script = await build.outputs.find((file) => file.path.endsWith(".js")).text();

    const now = Date.now();
    const ago = (minutes) => new Date(now - minutes * 60_000).toISOString();
    const devices = [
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
        access: "personal",
        ownerUserId: "user-1",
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
        access: "personal",
        ownerUserId: "user-1",
        sharingVersion: 1,
      },
      {
        nodeId: "device-linux",
        name: "Build Server",
        hostname: "build-01.internal",
        kind: "device",
        os: "linux",
        arch: "amd64",
        version: "v0.2.8",
        runsAs: "service",
        online: false,
        lastSeenAt: ago(2),
        access: "shared",
        ownerUserId: "user-1",
        sharingVersion: 2,
      },
    ];

    const browser = await chromium.launch();
    try {
      for (const vp of [
        { width: 1440, height: 900, theme: "dark" },
        { width: 1440, height: 900, theme: "light" },
        { width: 390, height: 844, theme: "dark" },
      ]) {
        const context = await browser.newContext({ viewport: { width: vp.width, height: vp.height }, colorScheme: vp.theme });
        const page = await context.newPage();
        page.setDefaultTimeout(5000);
        const errors = [];
        page.on("pageerror", (err) => errors.push(err.message));
        await page.addInitScript(() => {
          window.__copied = "";
          Object.defineProperty(navigator, "clipboard", {
            configurable: true,
            value: {
              writeText: async (text) => {
                window.__copied = text;
              },
            },
          });
        });

        await page.route("**/*", async (route) => {
          const url = new URL(route.request().url());
          if (url.pathname === "/") {
            return route.fulfill({
              contentType: "text/html",
              body: `<html class="${vp.theme === "dark" ? "dark" : ""}"><body><div id="root"></div><script type="module" src="/fixture.js"></script></body></html>`,
            });
          }
          if (url.pathname === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
          if (url.pathname === "/api/devices") return route.fulfill({ json: devices });
          if (url.pathname === "/api/cloud/config") return route.fulfill({ json: { enabled: false } });
          if (url.pathname === "/api/auth/me") {
            return route.fulfill({
              json: { userId: "user-1", kind: "user", role: "owner", signedIn: true, activeWorkspaceId: "ws-1", workspaces: [{ id: "ws-1", name: "Acme", role: "owner" }] },
            });
          }
          return route.fulfill({ json: [] });
        });

        await page.goto("https://fixture.invalid/");
        await page.getByText("MacBook Pro").waitFor();

        // Online device has no reconnect popover trigger; both offline devices do.
        expect(await page.getByRole("button", { name: "How to reconnect Studio Mac" }).count()).toBe(0);
        expect(await page.getByRole("button", { name: "How to reconnect MacBook Pro" }).count()).toBe(1);
        expect(await page.getByRole("button", { name: "How to reconnect Build Server" }).count()).toBe(1);

        // Clicking offline desktop row's popover opens guidance without opening the drawer.
        await page.getByRole("button", { name: "How to reconnect MacBook Pro" }).click();
        const popover = page.locator('[data-slot="device-offline-popover"]');
        await popover.waitFor();
        expect(await popover.textContent()).toContain("Open TON 618 on MacBook Pro to reconnect.");
        expect(await page.getByRole("dialog", { name: "Device settings" }).count()).toBe(0);
        await page.keyboard.press("Escape");

        // Clicking offline CLI row's popover exposes copyable `ton618-daemon start`.
        await page.getByRole("button", { name: "How to reconnect Build Server" }).click();
        await popover.waitFor();
        expect(await popover.textContent()).toContain("ton618-daemon start");
        await popover.getByRole("button", { name: "Copy ton618-daemon start" }).click();
        await popover.getByText("Copied").waitFor();
        expect(await page.evaluate(() => window.__copied)).toBe("ton618-daemon start");
        await page.keyboard.press("Escape");

        // Clicking the offline CLI row opens the Device settings drawer with flat guidance + copyable command.
        await page.locator('[data-slot="device-row"]', { hasText: "Build Server" }).click();
        const drawer = page.getByRole("dialog", { name: "Device settings" });
        await drawer.waitFor();
        const guidance = drawer.locator('[data-slot="device-offline-guidance"]');
        await guidance.waitFor();
        expect(await guidance.textContent()).toContain("ton618-daemon start");
        expect(await guidance.textContent()).toContain("ton618-daemon status");
        expect(errors).toEqual([]);

        await context.close();
      }
    } finally {
      await browser.close();
    }
  },
  180_000,
);
