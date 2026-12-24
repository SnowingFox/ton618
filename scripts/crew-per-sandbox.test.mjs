import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";

// Settings > Usage > Sandboxes: how many crew may work in one sandbox (TON-430).

let browser;
let script;
let css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture("packages/views/settings/__tests__/crew-per-sandbox.fixture.tsx"), buildAppCss()]);
  browser = await chromium.launch();
}, 60_000);
afterAll(async () => {
  await browser?.close();
});

const CONFIG = {
  enabled: true, defaultSize: "small", deploymentDefaultSize: "small", canSetDefaultSize: true, crewPerSandbox: 3, maxCrewPerSandbox: 5, running: 1, ratePerHourMicros: 0,
  sizes: [{ id: "small", label: "Small", vcpu: 2, memoryMb: 4096, diskMb: 20480 }],
  limits: { maxRunning: 0, idleAction: "pause", idleAfterSeconds: 600, pausedRetentionSeconds: 604800, maxRunSeconds: 86400, snapshotExpireAfterSeconds: 604800 },
};
const MEMORY = { usedMb: 4096, allowedMb: 16384, sandboxes: [{ id: "sbx_1", threadId: "t1", threadCode: "TH-12", threadTitle: "Build the settings page", memoryMb: 4096, state: "running", working: true, since: "2026-12-24T02:00:00Z" }] };

async function open(config, { width = 800, dark = false } = {}) {
  const page = await browser.newPage({ viewport: { width, height: 520 } });
  page.setDefaultTimeout(5000);
  const saved = [];
  await page.route("**/*", (route) => {
    const { pathname: path } = new URL(route.request().url());
    if (path === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (path === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (!path.startsWith("/api/")) {
      return route.fulfill({ contentType: "text/html", body: `<!doctype html><html class="${dark ? "dark" : ""}"><link rel="stylesheet" href="/app.css"><body class="bg-panel"><div id="root"></div><script type="module" src="/fixture.js"></script></body></html>` });
    }
    if (path === "/api/cloud/crew-per-sandbox") {
      const { crew } = route.request().postDataJSON();
      saved.push(crew);
      return route.fulfill({ json: { ...config, crewPerSandbox: crew, crewPerSandboxSet: true } });
    }
    if (path === "/api/cloud") return route.fulfill({ json: config });
    if (path === "/api/cloud/memory") return route.fulfill({ json: MEMORY });
    return route.fulfill({ json: path === "/api/workspaces" ? [] : {} });
  });
  await page.goto("https://fixture.invalid/");
  await page.getByText("Build the settings page").waitFor();
  return { page, saved };
}

describe.skipIf(!hasChromium())("crew per sandbox", () => {
  test("an admin sees the limit and changes it", async () => {
    const { page, saved } = await open(CONFIG);
    try {
      const picker = page.getByRole("button", { name: "Crew per sandbox: Up to 3" });
      await picker.click();
      expect(await page.getByRole("menuitemradio").allInnerTexts()).toEqual(["1, never share", "Up to 2", "Up to 3", "Up to 4", "Up to 5"]);
      await page.getByRole("menuitemradio", { name: "1, never share" }).click();
      await page.getByRole("button", { name: "Crew per sandbox: 1, never share" }).waitFor();
      expect(saved).toEqual([1]);
    } finally {
      await page.close();
    }
  }, 20_000);

  for (const [who, config] of [["a member", { ...CONFIG, canSetDefaultSize: false }], ["an older server", { ...CONFIG, crewPerSandbox: undefined, maxCrewPerSandbox: undefined }]]) {
    test(`${who} has no such setting`, async () => {
      const { page } = await open(config);
      try {
        expect(await page.getByText("Crew per sandbox").count()).toBe(0);
      } finally {
        await page.close();
      }
    }, 20_000);
  }

  if (process.env.SHOTS) {
    test("pictures", async () => {
      for (const [name, options] of [["light", {}], ["dark", { dark: true }], ["phone", { width: 390 }]]) {
        const { page } = await open(CONFIG, options);
        await page.screenshot({ path: `${process.env.SHOTS}/crew-${name}.png` });
        await page.getByRole("button", { name: /Crew per sandbox/ }).click();
        await page.waitForTimeout(300);
        await page.screenshot({ path: `${process.env.SHOTS}/crew-${name}-open.png` });
        await page.close();
      }
    }, 40_000);
  }
});
