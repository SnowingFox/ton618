import { expect, test } from "bun:test";
import { existsSync } from "node:fs";
import { resolve } from "node:path";
import { chromium } from "playwright";

// Run without a backend. All browser requests, including the entry page, use fixture data.
test.skipIf(!existsSync(chromium.executablePath()))(
  "device sharing conflicts and mounted pairing resets",
  async () => {
    const entry = resolve(import.meta.dir, "../packages/views/machines/__tests__/device-sharing.fixture.tsx");
    const build = await Bun.build({
      entrypoints: [entry],
      target: "browser",
      format: "esm",
      define: { "process.env.NODE_ENV": '"production"' },
    });
    if (!build.success) throw new AggregateError(build.logs);
    const script = await build.outputs.find((file) => file.path.endsWith(".js")).text();
    const browser = await chromium.launch();
    try {
      const page = await browser.newPage();
      page.setDefaultTimeout(4000);
      const members = ["Sam", "Jo"].map((name) => ({
        name,
        userId: name,
        email: name + "@example.org",
        role: "member",
      }));
      const device = {
        nodeId: "studio",
        name: "Studio",
        hostname: "studio",
        kind: "device",
        os: "darwin",
        arch: "arm64",
        access: "selected",
        ownerUserId: "owner",
        memberUserIds: ["Sam"],
        sharingVersion: 1,
      };
      let devices = [];
      let request;
      await page.route("**/*", async (route) => {
        const url = new URL(route.request().url());
        if (url.pathname === "/") {
          return route.fulfill({
            contentType: "text/html",
            body: '<div id="root"></div><script type="module" src="/fixture.js"></script>',
          });
        }
        if (url.pathname === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
        if (url.pathname === "/api/devices") return route.fulfill({ json: devices });
        if (url.pathname === "/api/devices/studio" && route.request().method() === "PATCH") {
          request = route.request().postDataJSON();
          devices = [{ ...device, sharingVersion: 2, memberUserIds: [] }];
          return route.fulfill({ status: 409, json: { code: "sharing_conflict", message: "Reload access" } });
        }
        if (url.pathname.endsWith("/members")) return route.fulfill({ json: members });
        if (url.pathname === "/api/auth/me") {
          return route.fulfill({
            json: { userId: "owner", kind: "user", role: "owner", activeWorkspaceId: "next" },
          });
        }
        return route.fulfill({ json: [] });
      });
      const button = (name) => page.getByRole("button", { name, exact: true });
      const card = (name) => page.locator("output").filter({ hasText: name }).waitFor();
      const baseline = page.waitForResponse("**/api/devices");
      await page.goto("https://fixture.invalid/");
      // The isolated bundle omits Tailwind. Preserve the popup stacking context.
      await page.addStyleTag({ content: ".fixed{position:fixed}.z-40{z-index:40}" });
      await baseline;
      await card("Waiting");
      devices = [device];
      await button("Refresh").click();
      await card("Studio");
      await button("Configure").click();
      await button("Remove Sam").waitFor();
      for (const key of ["Tab", "Shift+Tab"]) {
        for (let i = 0; i < 14; i++) {
          await page.keyboard.press(key);
          await page.waitForFunction(
            () => !!document.activeElement?.closest('[role="dialog"][aria-label="Device settings"]'),
          );
        }
      }
      await button("Add Jo").click();
      await button("Save changes").click();
      await page.getByText(/Sharing changed elsewhere/).waitFor();
      await button("Add Sam").waitFor();
      await button("Add Jo").waitFor();
      expect(request.sharingVersion).toBe(1);
      expect(await button("Save changes").count()).toBe(0);
      // A newer live roster must also discard a draft before it can be sent.
      await button("Add Jo").click();
      await button("Save changes").waitFor();
      devices = [{ ...device, sharingVersion: 3, memberUserIds: [] }];
      await page.evaluate(() => window.dispatchEvent(new Event("devices.changed")));
      await button("Add Jo").waitFor();
      await page.getByText(/Sharing changed elsewhere/).waitFor();
      expect(await button("Save changes").count()).toBe(0);
      await page.keyboard.press("Escape");
      await page.waitForFunction(() => document.activeElement?.textContent === "Configure");
      devices = [];
      await button("Refresh").click();
      await card("Waiting");
      devices = [device];
      await button("Refresh").click();
      await card("Studio");
      devices = [];
      await button("Switch workspace").click();
      await card("Waiting");
      expect(await button("Configure").count()).toBe(0);
    } finally {
      await browser.close();
    }
  },
  180_000,
);
