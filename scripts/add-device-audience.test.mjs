import { expect, test } from "bun:test";
import { existsSync } from "node:fs";
import { resolve } from "node:path";
import { chromium } from "playwright";
import { appStylesheet } from "./app-stylesheet.mjs";

// TON-340 review M1: on a short phone, Workspace -> Specific people with a full roster must keep
// every member reachable by touch scrolling, without searching, and the admin note on screen.
// Real app CSS, real dialog, mocked HTTP. A plain click could scroll a clipped container into
// view and hide the bug, so the test scrolls by touch and checks geometry before tapping.
const SOURCES = [
  "packages/views/machines/add-device-picker.tsx",
  "packages/views/machines/add-device-scope.tsx",
  "packages/views/machines/device-audience-controls.tsx",
  "packages/views/machines/device-member-picker.tsx",
  "packages/views/projects/new-project-palette.tsx",
  "packages/views/settings/responsive.tsx",
  "packages/ui/components/ui/dialog.tsx",
  "packages/ui/components/ui/popover.tsx",
  "packages/ui/components/ui/input.tsx",
  "packages/ui/components/ui/pill.tsx",
  "packages/ui/components/ui/pressable.tsx",
  "packages/ui/lib/layout-motion.tsx",
];

const MEMBERS = Array.from({ length: 12 }, (_, i) => ({
  userId: `u${i + 1}`,
  name: `Member ${String(i + 1).padStart(2, "0")}`,
  email: `member${i + 1}@example.org`,
  role: "member",
  joinedAt: "2026-12-01T00:00:00Z",
}));

/** Real touch scroll gestures inside `selector` until it stops moving (at most `max`). */
async function swipeToEnd(page, cdp, selector, max = 20) {
  for (let i = 0; i < max; i++) {
    const box = await page.locator(selector).boundingBox();
    const before = await page.locator(selector).evaluate((el) => el.scrollTop);
    await cdp.send("Input.synthesizeScrollGesture", {
      x: Math.round(box.x + box.width / 2),
      y: Math.round(box.y + box.height / 2),
      yDistance: -Math.max(40, Math.round(box.height * 0.8)),
      gestureSourceType: "touch",
      speed: 1200,
    });
    await page.waitForTimeout(80);
    if ((await page.locator(selector).evaluate((el) => el.scrollTop)) === before) return;
  }
}

test.skipIf(!existsSync(chromium.executablePath()))(
  "Specific people keeps the whole roster reachable on short touch screens (TON-340)",
  async () => {
    const entry = resolve(import.meta.dir, "../packages/views/machines/__tests__/add-device-audience.fixture.tsx");
    const build = await Bun.build({
      entrypoints: [entry],
      target: "browser",
      format: "esm",
      define: { "process.env.NODE_ENV": '"production"' },
    });
    if (!build.success) throw new AggregateError(build.logs);
    const script = await build.outputs.find((file) => file.path.endsWith(".js")).text();
    const css = await appStylesheet(SOURCES);

    const browser = await chromium.launch();
    try {
      for (const viewport of [
        { width: 375, height: 667 },
        { width: 375, height: 560 },
        { width: 390, height: 844 },
      ]) {
        const context = await browser.newContext({ viewport, hasTouch: true, isMobile: true });
        const page = await context.newPage();
        page.setDefaultTimeout(6000);
        const keys = [];
        await page.route("**/*", async (route) => {
          const url = new URL(route.request().url());
          if (url.pathname === "/") {
            return route.fulfill({
              contentType: "text/html",
              body:
                '<meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">' +
                '<div id="root"></div><script type="module" src="/fixture.js"></script>',
            });
          }
          if (url.pathname === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
          if (url.pathname === "/api/workspaces/team/members") return route.fulfill({ json: MEMBERS });
          if (url.pathname === "/api/auth/me") {
            return route.fulfill({
              json: { userId: "owner", kind: "user", role: "owner", activeWorkspaceId: "team", workspaceId: "team" },
            });
          }
          if (url.pathname === "/api/devices/setup-keys" && route.request().method() === "POST") {
            keys.push(route.request().postDataJSON());
            return route.fulfill({
              status: 201,
              json: { id: "sk1", key: "ton_dk_fixture", access: "selected", expiresAt: "2099-01-01T00:00:00Z", serverUrl: "https://ton.example" },
            });
          }
          return route.fulfill({ json: [] });
        });
        await page.goto("https://fixture.invalid/");
        await page.addStyleTag({ content: css });
        await page.locator('[data-slot="add-device-cli"]').waitFor();

        await page.getByRole("radio", { name: "Workspace" }).tap();
        await page.locator('[data-slot="add-device-audience-trigger"]').tap();
        await page.getByRole("radio", { name: /Specific people/ }).tap();
        await page.getByRole("button", { name: "Add Member 12" }).waitFor({ state: "attached" });

        const popup = page.locator('[data-slot="add-device-audience"]');
        const note = popup.getByText("Workspace owners and admins always have access.");
        const search = popup.getByRole("searchbox", { name: "Search workspace members" });
        const last = page.getByRole("button", { name: "Add Member 12" });
        const inViewport = async (locator) => {
          const box = await locator.boundingBox();
          return Boolean(box) && box.y >= 0 && box.y + box.height <= viewport.height;
        };

        const popupBox = await popup.boundingBox();
        expect(popupBox.y).toBeGreaterThanOrEqual(0);
        expect(popupBox.y + popupBox.height).toBeLessThanOrEqual(viewport.height);
        expect(await inViewport(search)).toBe(true);
        expect(await inViewport(note)).toBe(true);

        const cdp = await context.newCDPSession(page);
        await swipeToEnd(page, cdp, '[data-slot="device-member-list"]');
        // Measured before any tap: the last member must already be on screen and inside the
        // list's visible area, not merely scrollable into view by a programmatic click.
        expect(await inViewport(last)).toBe(true);
        const listBox = await page.locator('[data-slot="device-member-list"]').boundingBox();
        const lastBox = await last.boundingBox();
        expect(lastBox.y + lastBox.height).toBeLessThanOrEqual(listBox.y + listBox.height + 1);
        expect(await inViewport(note)).toBe(true);
        expect(await inViewport(search)).toBe(true);

        await page.touchscreen.tap(lastBox.x + lastBox.width / 2, lastBox.y + lastBox.height / 2);
        await page.getByRole("button", { name: "Remove Member 12" }).waitFor();

        await page.keyboard.press("Escape");
        await popup.waitFor({ state: "detached" });
        await page.locator('[data-slot="add-device-cli"]').tap();
        await page.locator('[data-slot="pair-command"]').filter({ hasText: "ton_dk_fixture" }).waitFor();
        expect(keys.at(-1)).toEqual({ access: "selected", memberUserIds: ["u12"] });
        await context.close();
      }
    } finally {
      await browser.close();
    }
  },
  180_000,
);
