import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import path from "node:path";
import { chromium } from "playwright";
import { buildAppCss, hasChromium } from "./chat-motion-browser.mjs";
import { modelsData } from "./models-page-data.mjs";

const ROOT = path.resolve(import.meta.dir, "..");

let browser, script, css;

beforeAll(async () => {
  if (!hasChromium()) return;
  const out = await Bun.build({
    entrypoints: [path.join(ROOT, "packages/views/web-app.tsx")],
    target: "browser",
    format: "esm",
    define: { "process.env.NODE_ENV": '"production"' },
    plugins: [
      {
        name: "onboarding-fixture",
        setup(build) {
          build.onLoad({ filter: /\/packages\/views\/web-app\.tsx$/ }, async ({ path: p }) => {
            const src = await Bun.file(p).text();
            const mount = `
import { createRoot as __createRoot } from "react-dom/client";
import { onboardingModelPanels as __panels } from "./onboarding/onboarding-model-panels";
import { StepHeader as __StepHeader } from "./onboarding/bare-route-chrome";
import { ONBOARDING_GROUP_CLASS as __GROUP } from "./onboarding/onboarding-model";
if (new URLSearchParams(location.search).get("customModels") === "1") {
  __panels.add({
    id: "custom-fixture-models",
    replaces: "subscriptions",
    Panel: () => (
      <>
        <__StepHeader title="Connect custom models" description="Registered via onboardingModelPanels." />
        <div className={__GROUP}><div className="px-4 py-3 text-label">Custom Model Provider</div></div>
      </>
    ),
  });
}
__createRoot(document.getElementById("root")!).render(
  <Ton618WebApp apiBaseUrl={location.origin} wsBaseUrl="wss://fixture.invalid" />
);
`;
            return { loader: "tsx", contents: src + mount };
          });
        },
      },
    ],
  });
  if (!out.success) throw new AggregateError(out.logs);
  script = await out.outputs.find((f) => f.path.endsWith(".js")).text();
  css = await buildAppCss();
  browser = await chromium.launch();
}, 180_000);

afterAll(() => browser?.close());

async function openOnboarding(urlPath, { width = 1440, dark = false } = {}) {
  const context = await browser.newContext({
    serviceWorkers: "block",
    viewport: { width, height: 900 },
    reducedMotion: "reduce",
  });
  const page = await context.newPage();
  page.setDefaultTimeout(6000);
  const errors = [];
  const asked = [];
  page.on("pageerror", (e) => errors.push(e.message));
  const data = modelsData("owner");
  data["/api/auth/me"] = {
    ...data["/api/auth/me"],
    userId: "u-new",
    name: "Alex Rivera",
    email: "alex@example.test",
    signedIn: true,
    onboardedAt: null,
    activeWorkspaceId: "ws-1",
    workspaces: [{ id: "ws-1", name: "Acme", role: "owner", kind: "team" }],
  };
  data["/api/auth/providers"] = { localMode: false, github: true, google: false };
  data["/api/billing/plans"] = [];
  data["/api/billing/account"] = {
    workspaceId: "ws-1",
    planId: "free",
    plan: { id: "free", name: "Free", monthlyPriceMicros: 0, includedMachineMinutes: 0, includedModelMicros: 0, memoryCapGb: 0, maxSize: "", apiRpm: 30, sortOrder: 0 },
    billingEnforced: false,
    officialRoutes: true,
  };
  data["/api/integrations/github"] = { appConfigured: true, account: null, installations: [], canManage: true };
  data["/api/model-connections/computer"] = [];
  data["/api/devices"] = [];
  data["/api/setup/state"] = { magpieFound: false };
  data["/api/desktop/download"] = { pageUrl: "https://example.com/desktop" };

  await context.routeWebSocket("**/*", (socket) => socket.close());
  await context.route("**/*", async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    if (url.hostname !== "fixture.invalid") return route.abort();
    if (url.pathname === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (url.pathname === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (!url.pathname.startsWith("/api/")) {
      return route.fulfill({
        contentType: "text/html",
        body: `<!doctype html><html class="${dark ? "dark" : ""}"><head><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="stylesheet" href="/app.css"></head><body class="bg-bg"><div id="root"></div><script type="module" src="/fixture.js"></script></body></html>`,
      });
    }
    asked.push(`${req.method()} ${url.pathname}`);
    if (url.pathname === "/api/auth/onboarding/complete") data["/api/auth/me"].onboardedAt = "2026-12-30T10:00:00Z";
    if (url.pathname in data) return route.fulfill({ json: data[url.pathname] });
    return route.fulfill({ json: [] });
  });
  await page.goto(`https://fixture.invalid${urlPath}`);
  return { page, errors, asked, close: () => context.close() };
}

describe.skipIf(!hasChromium())("Onboarding 6-step wizard & Models extension point", () => {
  for (const width of [1440, 390]) {
    test(`walks all 6 steps cleanly without Skills & MCP (${width}px)`, async () => {
      const t = await openOnboarding("/onboarding?step=1", { width });
      try {
        const { page } = t;
        await page.getByText("Step 1 of 6").waitFor();
        await page.getByRole("button", { name: "Continue" }).click();

        await page.getByText("Step 2 of 6").waitFor();
        await page.getByRole("button", { name: "Continue" }).click();

        await page.getByText("Step 3 of 6").waitFor();
        await page.getByRole("button", { name: "Skip for now" }).click();

        await page.getByText("Step 4 of 6").waitFor();
        await page.getByText("Bring a model subscription").waitFor();
        await page.getByRole("button", { name: "Continue" }).click();

        // Step 5 goes straight to Essentials (no Skills & MCP step).
        await page.getByText("Step 5 of 6").waitFor();
        expect(await page.locator("body").innerText()).not.toContain("Skills & MCP");
        await page.getByRole("button", { name: "Back" }).click();
        await page.getByText("Step 4 of 6").waitFor();
        await page.getByRole("button", { name: "Continue" }).click();
        await page.getByText("Step 5 of 6").waitFor();

        await page.getByRole("button", { name: "Continue" }).click();
        await page.getByText("Step 6 of 6").waitFor();
        expect(await page.locator('[aria-label="Go to step 7"]').count()).toBe(0);
        expect(t.asked.filter((r) => r.includes("discover-local"))).toEqual([]);
        expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
        expect(t.errors).toEqual([]);
      } finally {
        await t.close();
      }
    }, 30_000);
  }

  // The website's Contact us leads to the form in Billing, also for somebody who is new (TON-629).
  for (const [from, to] of [["/settings/billing", "/settings/billing"], ["/issues", "/new"]]) {
    test(`who came for ${from} ends at ${to}`, async () => {
      const t = await openOnboarding(from);
      try {
        const { page } = t;
        await page.getByText("Step 1 of 6").waitFor();
        await page.goto("https://fixture.invalid/onboarding?step=6"); // a reload on the way loses nothing
        await page.getByText("Step 6 of 6").waitFor();
        await page.getByRole("button", { name: /^Skip for now/ }).click();
        await page.waitForURL((url) => url.pathname === to);
        expect(t.asked).toContain("POST /api/auth/onboarding/complete");
        expect(await page.evaluate(() => sessionStorage.getItem("ton618.afterOnboarding"))).toBeNull();
      } finally {
        await t.close();
      }
    }, 30_000);
  }

  test("?step= deep links land on the right step and out-of-range falls back to step 1", async () => {
    const t5 = await openOnboarding("/onboarding?step=5");
    try {
      await t5.page.getByText("Step 5 of 6").waitFor();
      expect(await t5.page.locator("body").innerText()).not.toContain("Import your local Skills");
      expect(t5.errors).toEqual([]);
    } finally {
      await t5.close();
    }
    const t7 = await openOnboarding("/onboarding?step=7");
    try {
      await t7.page.getByText("Step 1 of 6").waitFor();
      expect(t7.errors).toEqual([]);
    } finally {
      await t7.close();
    }
  }, 30_000);

  test("registered custom Models panel replaces default subscriptions while keeping BYOK", async () => {
    const t = await openOnboarding("/onboarding?step=4&customModels=1");
    try {
      await t.page.getByText("Step 4 of 6").waitFor();
      await t.page.getByText("Connect custom models").waitFor();
      await t.page.getByText("Custom Model Provider").waitFor();
      await t.page.getByText("Add an API key (BYOK)").waitFor();
      expect(await t.page.locator("body").innerText()).not.toContain("Bring a model subscription");
      expect(t.errors).toEqual([]);
    } finally {
      await t.close();
    }
  }, 30_000);
});
