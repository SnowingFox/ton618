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
}, 180_000);
afterAll(async () => {
  await browser?.close();
});

const CONFIG = {
  enabled: true, defaultSize: "small", deploymentDefaultSize: "small", canSetDefaultSize: true, crewPerSandbox: 3, maxCrewPerSandbox: 5, running: 1, ratePerHourMicros: 0,
  sizes: [{ id: "small", label: "Small", vcpu: 2, memoryMb: 4096, diskMb: 20480 }, { id: "large", label: "Large", vcpu: 8, memoryMb: 16384, diskMb: 20480 }],
  limits: { maxRunning: 0, idleAction: "pause", idleAfterSeconds: 600, pausedRetentionSeconds: 604800, maxRunSeconds: 86400, snapshotExpireAfterSeconds: 604800 },
};
const MEMORY = { usedMb: 4096, allowedMb: 16384, sandboxes: [{ id: "sbx_1", threadId: "t1", threadCode: "TH-12", threadTitle: "Build the settings page", memoryMb: 4096, state: "running", working: true, since: "2026-12-24T02:00:00Z" }] };

/** `hold`: the first answer of this kind ("GET", "size" or "crew") after `held()` waits for `release()`. */
async function open(config, { width = 800, dark = false, hold } = {}) {
  const page = await browser.newPage({ viewport: { width, height: 520 } });
  page.setDefaultTimeout(5000);
  const saved = [];
  const state = { now: config, waits: false, holding: false };
  let release;
  const released = new Promise((resolve) => (release = resolve));
  const setting = async (route, kind) => {
    const json = { ...state.now };
    if (state.holding && !state.waits && kind === hold) {
      state.waits = true;
      await released;
    }
    return route.fulfill({ json }).catch(() => undefined);
  };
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
      state.now = { ...state.now, crewPerSandbox: crew, crewPerSandboxSet: true };
      return setting(route, "crew");
    }
    if (path === "/api/cloud/default-size") {
      const { size } = route.request().postDataJSON();
      state.now = { ...state.now, defaultSize: size, workspaceDefaultSize: size };
      return setting(route, "size");
    }
    if (path === "/api/cloud") return setting(route, "GET");
    if (path === "/api/cloud/memory") return route.fulfill({ json: MEMORY });
    return route.fulfill({ json: path === "/api/workspaces" ? [] : {} });
  });
  await page.goto("https://fixture.invalid/");
  await page.getByText("Build the settings page").waitFor();
  const size = page.locator('[data-slot="cloud-size-picker"]'), crew = page.locator('[data-slot="crew-per-sandbox-picker"]');
  return {
    page, saved, state, release, size, crew,
    choose: async (picker, name) => {
      await picker.click();
      await page.getByRole("menuitemradio", { name }).click();
    },
    waits: async () => {
      for (let i = 0; !state.waits && i < 200; i++) await page.waitForTimeout(20);
      expect(state.waits).toBe(true);
    },
  };
}

describe.skipIf(!hasChromium())("crew per sandbox", () => {
  test("an admin sees the limit and changes it", async () => {
    const { page, saved } = await open(CONFIG);
    try {
      const picker = page.getByRole("button", { name: "Crew per sandbox: Up to 3" });
      await picker.click();
      await page.getByRole("menuitemradio").nth(4).waitFor();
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

  // Found by TH-2764 in the review of #442.
  for (const hold of ["GET", "size", "crew"]) {
    test(`an answer (${hold}) from before the last save takes nothing back`, async () => {
      const { page, state, release, size, crew, choose, waits } = await open(CONFIG, { hold });
      try {
        await crew.waitFor();
        await size.waitFor();
        state.holding = true;
        if (hold === "GET") await page.evaluate(() => window.readAgain());
        if (hold === "size") await choose(size, /Large/);
        if (hold === "crew") await choose(crew, "1, never share");
        await waits();
        await (hold === "crew" ? choose(size, /Large/) : choose(crew, "1, never share"));
        await page.waitForTimeout(200);
        release();
        await page.waitForTimeout(500);
        expect([await size.innerText(), await crew.innerText()]).toEqual([hold === "GET" ? "Small" : "Large", "1, never share"]);
      } finally {
        release();
        await page.close();
      }
    }, 20_000);
  }

  for (const hold of ["size", "crew"]) {
    test(`a late answer (${hold}) of another workspace changes nothing`, async () => {
      const { page, state, release, size, crew, choose, waits } = await open(CONFIG, { hold });
      try {
        await crew.waitFor();
        await size.waitFor();
        state.holding = true;
        await (hold === "size" ? choose(size, /Large/) : choose(crew, "1, never share"));
        await waits();
        state.now = { ...CONFIG, canSetDefaultSize: false, crewPerSandbox: 2 };
        await page.evaluate(() => window.switchWorkspace());
        await crew.waitFor({ state: "detached" });
        release();
        await page.waitForTimeout(500);
        expect([await size.count(), await crew.count()]).toEqual([0, 0]);
        expect(await page.locator("body").innerText()).not.toContain("Large");
      } finally {
        release();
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
