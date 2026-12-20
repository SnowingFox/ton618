import fs from "node:fs";
import path from "node:path";
import { chromium } from "playwright";

const baseUrl = process.env.VISUAL_BASE_URL ?? "http://127.0.0.1:5180";
const output = process.env.VISUAL_OUTPUT ?? "renders/button-reuse/after";
const mockCookie = process.env.VISUAL_MOCK_COOKIE;
const routeSpec = process.env.VISUAL_ROUTES;
const routes = routeSpec
  ? routeSpec.split(",").map((entry) => {
      const [name, route] = entry.split("=", 2);
      return [name || route, route || name];
    })
  : [
      ["settings-general", "/settings/general"],
      ["settings-account", "/settings/account"],
      ["settings-workspace", "/settings/workspace"],
      ["settings-appearance", "/settings/appearance"],
      ["settings-shortcuts", "/settings/shortcuts"],
      ["settings-models", "/settings/models"],
      ["settings-harnesses", "/settings/harnesses"],
      ["settings-mcp", "/settings/mcp"],
      ["settings-integrations", "/settings/integrations"],
      ["settings-machines", "/settings/machines"],
      ["settings-git", "/settings/git"],
      ["settings-api-keys", "/settings/api-keys"],
      ["settings-usage", "/settings/usage"],
      ["settings-billing", "/settings/billing"],
      ["settings-diagnostics", "/settings/diagnostics"],
      ["settings-updates", "/settings/updates"],
    ];

fs.mkdirSync(output, { recursive: true });
const browser = await chromium.launch({ headless: true });
for (const viewport of [
  { name: "desktop", width: 1440, height: 1000 },
  { name: "mobile", width: 390, height: 844 },
]) {
  const context = await browser.newContext({
    viewport: { width: viewport.width, height: viewport.height },
    colorScheme: "light",
    deviceScaleFactor: 1,
  });
  if (mockCookie) {
    await context.addCookies([
      { name: "ton618_mock_session", value: mockCookie, domain: "127.0.0.1", path: "/" },
    ]);
  }
  const page = await context.newPage();
  await page.goto(`${baseUrl}/`, { waitUntil: "domcontentloaded" });
  await page.waitForTimeout(1000);
  for (const [name, route] of routes) {
    await page.evaluate((next) => window.history.pushState({}, "", next), route);
    await page.waitForTimeout(1000);
    await page.screenshot({ path: path.join(output, `${name}-${viewport.name}.png`), fullPage: true });
    console.log(`${name}-${viewport.name}`);
  }
  await context.close();
}
await browser.close();
