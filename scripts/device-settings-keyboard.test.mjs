import { expect, test } from "bun:test";
import { existsSync } from "node:fs";
import { resolve } from "node:path";
import { chromium } from "playwright";

// TH-2784 lows on the Device settings drawer, in a real browser with fixture data only:
// the audience radio group has one tab stop and follows arrow keys, Enter during IME
// composition never saves the name, and a live revision closes a pending Share confirmation.
test.skipIf(!existsSync(chromium.executablePath()))(
  "device settings keyboard, IME and stale share confirmation",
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
      const base = {
        nodeId: "studio",
        name: "Studio",
        hostname: "studio",
        kind: "device",
        os: "darwin",
        arch: "arm64",
        ownerUserId: "owner",
        online: true,
      };
      let devices = [{ ...base, access: "shared", sharingVersion: 1 }];
      const patches = [];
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
          patches.push(route.request().postDataJSON());
          return route.fulfill({ json: devices[0] });
        }
        if (url.pathname.endsWith("/members")) return route.fulfill({ json: [] });
        if (url.pathname === "/api/auth/me") {
          return route.fulfill({ json: { userId: "owner", kind: "user", role: "owner", activeWorkspaceId: "team" } });
        }
        return route.fulfill({ json: [] });
      });
      const button = (name) => page.getByRole("button", { name, exact: true });
      const radio = (name) => page.getByRole("radio", { name: new RegExp(`^${name}`) });
      await page.goto("https://fixture.invalid/");
      await page.addStyleTag({ content: ".fixed{position:fixed}.z-40{z-index:40}" });
      await button("Configure").click();

      // One tab stop: only the checked audience option is focusable by Tab.
      const everyone = radio("Everyone in workspace");
      const specific = radio("Specific people");
      expect(await everyone.getAttribute("tabindex")).toBe("0");
      expect(await specific.getAttribute("tabindex")).toBe("-1");
      await everyone.focus();
      await page.keyboard.press("ArrowDown");
      expect(await specific.getAttribute("aria-checked")).toBe("true");
      expect(await page.evaluate(() => document.activeElement?.textContent ?? "")).toContain("Specific people");
      await page.keyboard.press("ArrowUp");
      expect(await everyone.getAttribute("aria-checked")).toBe("true");
      await page.keyboard.press("ArrowLeft");
      expect(await specific.getAttribute("aria-checked")).toBe("true");
      await page.keyboard.press("ArrowRight");
      expect(await everyone.getAttribute("aria-checked")).toBe("true");
      // Back on the saved audience, nothing is pending.
      expect(await button("Save changes").count()).toBe(0);

      // Enter while an IME is composing confirms the composition and must not save.
      const field = page.getByRole("textbox", { name: "Device name" });
      await field.fill("工作室");
      await field.evaluate((el) => {
        el.dispatchEvent(new CompositionEvent("compositionstart", { bubbles: true }));
        el.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", keyCode: 229, bubbles: true, isComposing: true }));
        el.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", keyCode: 13, bubbles: true, isComposing: true }));
      });
      await page.waitForTimeout(150);
      expect(patches).toHaveLength(0);
      // A plain Enter after composition ends does save the rename.
      await field.evaluate((el) => el.dispatchEvent(new CompositionEvent("compositionend", { bubbles: true })));
      await field.press("Enter");
      for (let i = 0; i < 40 && patches.length === 0; i++) await page.waitForTimeout(50);
      expect(patches).toEqual([{ name: "工作室" }]);
      await page.keyboard.press("Escape");

      // A personal device: picking Workspace and saving asks to confirm sharing.
      devices = [{ ...base, access: "personal", sharingVersion: 4 }];
      await button("Refresh").click();
      await button("Configure").click();
      await page.getByRole("radio", { name: "Workspace", exact: true }).click();
      await button("Save changes").click();
      await button("Share device").waitFor();
      // Someone else changes sharing: the open confirmation closes with the stale draft.
      devices = [{ ...base, access: "personal", sharingVersion: 5 }];
      await page.evaluate(() => window.dispatchEvent(new Event("devices.changed")));
      await button("Share device").waitFor({ state: "detached" });
      await page.getByText(/Sharing changed elsewhere/).waitFor();
      // Picking Workspace again shows Save, never the old confirmation.
      await page.getByRole("radio", { name: "Workspace", exact: true }).click();
      await button("Save changes").waitFor();
      expect(await button("Share device").count()).toBe(0);
      expect(patches).toHaveLength(1);
    } finally {
      await browser.close();
    }
  },
  180_000,
);
