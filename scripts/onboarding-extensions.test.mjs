// Another package adds an onboarding step and items to "Finish setting up", in the real app (TON-617). No live API.
import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { mkdirSync } from "node:fs";
import { chromium } from "playwright";
import { buildAppCss, hasChromium } from "./chat-motion-browser.mjs";
import { world } from "./captain-menu-page.mjs";

const shots = process.env.TON617_SCREENSHOTS_DIR;
if (shots) mkdirSync(shots, { recursive: true });

// What the other package would do. `window.acme` is the test's hold on it.
const MOUNT = `
import * as __React from "react";
import { createRoot as __root } from "react-dom/client";
import { useNavigate as __useNavigate, useLocation as __useLocation } from "react-router-dom";
import { onboardingSteps as __steps } from "./onboarding/onboarding-steps";
import { setupItems as __items } from "./setup/setup-items";
import { StepHeader as __Header } from "./onboarding/bare-route-chrome";
const start = window.acmeStart ?? {};
const listeners = new Set();
const acme = (window.acme = { now: { shown: true, ...start.now }, ran: [], set(next) { acme.now = { ...acme.now, ...next }; listeners.forEach((l) => l()); } });
const useNow = () => __React.useSyncExternalStore((l) => (listeners.add(l), () => listeners.delete(l)), () => acme.now);
const known = (value) => (value === "unknown" ? undefined : value);
function AcmeStep({ onNext }) {
  const nav = __useNavigate();
  const { search, pathname } = __useLocation();
  const back = new URLSearchParams(search).get("acme");
  const [heard, setHeard] = __React.useState("");
  __React.useEffect(() => { acme.onNext ??= onNext; }, [onNext]);
  __React.useEffect(() => {
    if (!back) return;
    setHeard(back);
    acme.set({ stepDone: true });
    const rest = new URLSearchParams(search); rest.delete("acme");
    nav(pathname + "?" + rest, { replace: true });
  }, [back]);
  return <div data-slot="acme-step" className="flex flex-col gap-4"><__Header title="Connect Acme" description="Sign in, so that agents can use Acme for you." /><input aria-label="Acme name" className="h-8 rounded-md border-[0.5px] border-border-2 px-2 text-caption" />{heard && <p>Acme is {heard}</p>}</div>;
}
if (start.step) __steps.add({ id: "acme", name: "Acme", order: start.step.order ?? 35, useShown: () => known(useNow().shown), useDone: () => useNow().stepDone, Step: AcmeStep });
for (const item of start.items ?? []) __items.add({ ...item, useState: () => known(useNow()[item.id]), useRun: () => () => acme.ran.push(item.id) });
__root(document.getElementById("root")).render(<Ton618WebApp apiBaseUrl={location.origin} wsBaseUrl="wss://fixture.invalid" />);
`;

let browser, script, css;
beforeAll(async () => {
  if (!hasChromium()) return;
  const app = await Bun.build({
    entrypoints: ["./packages/views/web-app.tsx"], target: "browser", format: "esm", define: { "process.env.NODE_ENV": '"production"' },
    plugins: [{ name: "acme", setup(build) {
      build.onLoad({ filter: /\/views\/web-app\.tsx$/ }, async ({ path }) => ({ loader: "tsx", contents: (await Bun.file(path).text()) + MOUNT }));
    } }],
  });
  if (!app.success) throw new AggregateError(app.logs);
  script = await app.outputs.find((x) => x.path.endsWith(".js")).text();
  css = await buildAppCss();
  browser = await chromium.launch();
}, 60_000);
afterAll(() => browser?.close());

/** Opens the app as somebody who added `acme`; `api` overrides answers, a number is a status. */
async function open(path, acme = {}, { api = {}, width = 1440, onboarded = true, dark = false } = {}) {
  const base = world().data;
  const me = { ...base["/api/auth/me"], ...(onboarded ? {} : { onboardedAt: null }) };
  const data = {
    ...base, "/api/auth/me": me, "/api/auth/whoami": me,
    "/api/billing/plans": [], "/api/billing/account": { workspaceId: "ws", planId: "free", plan: { id: "free", name: "Free" }, billingEnforced: false, officialRoutes: true },
    "/api/integrations/github": { appConfigured: true, account: null, installations: [], canManage: true },
    "/api/devices": [], "/api/quotas": [], "/api/models": [], "/api/gateway/status": { magpieReachable: false },
    "/api/preferences": { dismissedCards: [], themeMode: dark ? "dark" : "light" }, "/api/desktop/download": { pageUrl: "https://example.com/desktop" }, ...api,
  };
  const context = await browser.newContext({ viewport: { width, height: 900 }, serviceWorkers: "block", reducedMotion: "reduce" });
  await context.addInitScript((start) => { window.acmeStart = start; }, acme);
  const page = await context.newPage();
  page.setDefaultTimeout(6000);
  const errors = [], sent = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await context.routeWebSocket("**/*", (socket) => socket.close());
  await context.route("**/*", async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    if (url.hostname !== "fixture.invalid") return route.abort();
    if (url.pathname === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (url.pathname === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (!url.pathname.startsWith("/api/")) return route.fulfill({ contentType: "text/html", body: `<!doctype html><html class="${dark ? "dark" : ""}"><head><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="stylesheet" href="/app.css"></head><body class="bg-bg"><div id="root"></div><script type="module" src="/fixture.js"></script></body></html>` });
    if (req.method() !== "GET") sent.push({ path: url.pathname, body: req.postDataJSON?.() });
    if (req.method() === "PATCH" && url.pathname === "/api/preferences") Object.assign(data["/api/preferences"], req.postDataJSON());
    const answer = data[url.pathname] ?? [];
    return typeof answer === "number" ? route.fulfill({ status: answer, json: { code: "nope", message: "No" } }) : route.fulfill({ json: answer });
  });
  await page.goto(`https://fixture.invalid${path}`);
  return {
    page, errors, sent, data,
    set: (next) => page.evaluate((n) => window.acme.set(n), next),
    at: (n, total, name) => page.getByText(new RegExp(`^Step ${n} of ${total}·${name}$`)).waitFor(),
    button: (name) => page.getByRole("button", { name, exact: true }),
    close: () => context.close(),
  };
}
const run = async (t, body) => {
  try {
    await body(t);
    expect(t.errors).toEqual([]);
  } finally {
    await t.close();
  }
};
const step = { step: { order: 35 } };
const wizard = { onboarded: false };

describe.skipIf(!hasChromium())("an added onboarding step", () => {
  for (const width of [1440, 390]) {
    test(`walks through all seven, forward and back (${width}px)`, async () => {
      await run(await open("/onboarding", step, { ...wizard, width }), async (t) => {
        await t.at(1, 7, "Workspace");
        await t.button("Continue").click();
        await t.at(2, 7, "Profile");
        await t.button("Continue").click();
        await t.at(3, 7, "Device");
        await t.button("Skip for now").click();
        await t.at(4, 7, "Acme");
        expect(await t.page.locator('[aria-label^="Go to step"]').count()).toBe(7);
        expect(await t.button("Continue").count()).toBe(0);
        if (shots) await t.page.screenshot({ path: `${shots}/step-${width}.png` });
        expect(await t.page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
        await t.set({ stepDone: true });
        await t.button("Continue").click();
        await t.at(5, 7, "Models");
        await t.button("Back").click();
        await t.at(4, 7, "Acme");
        await t.page.getByRole("button", { name: "Go to step 7" }).click();
        await t.at(7, 7, "Plan");
        await t.button("Back").click();
        await t.at(6, 7, "GitHub & essentials");
      });
    }, 30_000);
  }

  test("numbers keep their step, ids work for all, and anything else starts at the first", async () => {
    const cases = [["3", 3, "Device"], ["4", 5, "Models"], ["5", 6, "GitHub & essentials"], ["6", 7, "Plan"], ["models", 5, "Models"], ["acme", 4, "Acme"], ["7", 1, "Workspace"], ["nope", 1, "Workspace"]];
    await Promise.all(cases.map(async ([param, n, name]) => run(await open(`/onboarding?step=${param}`, step, wizard), (t) => t.at(n, 7, name))));
  }, 30_000);

  test("while it isn't known, it isn't counted, and the answer moves nobody", async () => {
    await run(await open("/onboarding?step=4", { ...step, now: { shown: "unknown" } }, wizard), async (t) => {
      await t.at(4, 6, "Models");
      await t.set({ shown: true });
      await t.at(5, 7, "Models");
      await t.button("Back").click();
      await t.at(4, 7, "Acme");
      await t.set({ shown: false }); // on the step already: it stays until the person leaves
      await t.page.waitForTimeout(150);
      await t.at(4, 7, "Acme");
      await t.button("Skip for now").click();
      await t.at(4, 6, "Models");
      await t.button("Back").click();
      await t.at(3, 6, "Device");
    });
  }, 30_000);

  test("a link to it waits for the answer instead of showing the first step", async () => {
    for (const [shown, n, total, name] of [[true, 4, 7, "Acme"], [false, 4, 6, "Models"]]) {
      await run(await open("/onboarding?step=acme", { ...step, now: { shown: "unknown" } }, wizard), async (t) => {
        await t.page.locator('[data-slot="onboarding-model-panel-skeleton"]').waitFor();
        expect(await t.page.getByText(/^Step \d/).count()).toBe(0);
        await t.set({ shown });
        await t.at(n, total, name);
      });
    }
  }, 30_000);

  test("back from a sign-in elsewhere: same step, its own parameter, and the draft", async () => {
    await run(await open("/onboarding?step=2", step, wizard), async (t) => {
      await t.at(2, 7, "Profile");
      const name = t.page.locator("main input").first();
      await name.fill("Robin Vale");
      await t.page.goto("https://fixture.invalid/elsewhere-signin");
      await t.page.goto("https://fixture.invalid/onboarding?step=acme&acme=connected");
      await t.at(4, 7, "Acme");
      await t.page.getByText("Acme is connected").waitFor();
      await t.page.waitForFunction(() => location.search === "?step=acme");
      await t.at(4, 7, "Acme");
      await t.button("Continue").waitFor();
      await t.page.getByRole("button", { name: "Go to step 2" }).click();
      expect(await name.inputValue()).toBe("Robin Vale");
    });
  }, 30_000);

  test("Enter in its field doesn't leave it, and an onNext it kept does nothing once it was left", async () => {
    await run(await open("/onboarding?step=acme", step, wizard), async (t) => {
      await t.at(4, 7, "Acme");
      await t.page.getByLabel("Acme name").press("Enter");
      await t.page.waitForTimeout(150);
      await t.at(4, 7, "Acme");
      await t.page.evaluate(() => { window.acme.onNext(); window.acme.onNext(); });
      await t.at(5, 7, "Models");
      await t.page.evaluate(() => window.acme.onNext());
      await t.page.waitForTimeout(150);
      await t.at(5, 7, "Models");
    });
  }, 30_000);

  test("as the last step it finishes onboarding, once", async () => {
    await run(await open("/onboarding?step=6", { step: { order: 70 }, now: { stepDone: true } }, wizard), async (t) => {
      await t.at(6, 7, "Plan");
      await t.button("Skip for now, stay on Free").click();
      await t.at(7, 7, "Acme");
      expect(t.sent.filter((r) => r.path.includes("onboarding"))).toEqual([]);
      await t.button("Finish setup").dblclick();
      await t.page.waitForFunction(() => location.pathname !== "/onboarding");
      expect(t.sent.filter((r) => r.path.includes("onboarding"))).toHaveLength(1);
    });
  }, 30_000);
});

const need = { id: "acme", label: "Connect Acme", action: "Connect Acme", required: true };
const open1 = { offered: true, done: false };
const required = { items: [need], now: { acme: open1 } };
const closedCards = { "/api/preferences": { dismissedCards: ["finish-setup"] } };
const usedShared = { "/api/integrations/github": { appConfigured: true, workspaceUsedApp: true, needsUserAuth: true, installations: [] } };
const cardOf = (t) => t.page.locator('[data-slot="setup-checklist"]:visible'); // a phone keeps the hidden desktop sidebar
const stepsOf = (t) => cardOf(t).locator("li").evaluateAll((els) => els.map((el) => el.dataset.step));
const closeOf = (t) => t.page.getByLabel("Close Finish setting up");
const magpieOf = (t) => t.page.locator('[data-slot="magpie-card"]');
const settle = (t) => t.page.waitForTimeout(500);
async function menuCount(t) {
  await t.page.locator('[data-slot="sidebar-account-trigger"]').click();
  const text = await t.page.locator('[data-slot="sidebar-account-menu"]').innerText();
  return text.match(/Finish setting up\s+(\d+ of \d+)/)?.[1];
}

describe.skipIf(!hasChromium())("an added item on Finish setting up", () => {
  test("required: first, its action runs, no close button, counted in the menu; once done, as before", async () => {
    await run(await open("/new", required), async (t) => {
      await cardOf(t).waitFor();
      expect(await stepsOf(t)).toEqual(["acme", "github", "device", "subscription", "thread"]);
      expect(await closeOf(t).count()).toBe(0);
      expect(await magpieOf(t).count()).toBe(0);
      if (shots) await t.page.screenshot({ path: `${shots}/card-required.png` });
      await cardOf(t).getByRole("button", { name: "Connect Acme" }).click();
      expect(await t.page.evaluate(() => window.acme.ran)).toEqual(["acme"]);
      await t.set({ acme: { offered: true, done: true } });
      await closeOf(t).waitFor();
      await cardOf(t).getByText("2 of 5").waitFor();
      expect(await menuCount(t)).toBe("2 of 5");
      await t.page.keyboard.press("Escape");
      await closeOf(t).click();
      await cardOf(t).waitFor({ state: "detached" });
      await magpieOf(t).waitFor();
    });
  }, 30_000);

  test("after an earlier dismissal: only the required one, ahead of the Magpie card; the rest stay closed", async () => {
    await run(await open("/new", { items: [need, { id: "extra", label: "Extra", action: "Extra" }], now: { acme: open1, extra: open1 } }, { api: closedCards }), async (t) => {
      await cardOf(t).waitFor();
      await settle(t);
      expect(await stepsOf(t)).toEqual(["acme"]);
      expect(await closeOf(t).count()).toBe(0);
      expect(await magpieOf(t).count()).toBe(0);
      if (shots) await t.page.screenshot({ path: `${shots}/card-required-closed.png` });
      expect(await menuCount(t)).toBe("1 of 6");
      await t.page.keyboard.press("Escape");
      await t.set({ acme: { offered: true, done: true } });
      await cardOf(t).waitFor({ state: "detached" });
      await magpieOf(t).waitFor();
      expect(t.sent.filter((r) => r.path === "/api/preferences")).toEqual([]);
    });
  }, 30_000);

  test("next to Connect your GitHub, which stays and can still be closed", async () => {
    await run(await open("/new", required, { api: usedShared }), async (t) => {
      const github = t.page.locator('[data-slot="connect-own-github"]');
      await cardOf(t).waitFor();
      await github.waitFor();
      expect(await stepsOf(t)).toEqual(["acme"]);
      if (shots) await t.page.screenshot({ path: `${shots}/card-required-github.png` });
      await t.set({ acme: { offered: true, done: true } });
      await cardOf(t).waitFor({ state: "detached" });
      expect(await github.count()).toBe(1);
    });
  }, 30_000);

  test("unknown: not shown before the first answer, then the last one counts; its own words for a state", async () => {
    await run(await open("/new", { items: [need], now: { acme: "unknown" } }), async (t) => {
      await cardOf(t).waitFor();
      expect(await stepsOf(t)).toEqual(["github", "device", "subscription", "thread"]);
      expect(await closeOf(t).count()).toBe(1);
      await t.set({ acme: { ...open1, label: "Reconnect Acme", action: "Reconnect" } });
      await cardOf(t).getByRole("button", { name: "Reconnect" }).waitFor();
      expect(await cardOf(t).locator('[data-step="acme"]').innerText()).toBe("Reconnect Acme");
      await t.set({ acme: "unknown" });
      await settle(t);
      expect((await stepsOf(t))[0]).toBe("acme");
      expect(await closeOf(t).count()).toBe(0);
      await t.set({ acme: { offered: false, done: false } });
      await closeOf(t).waitFor();
      expect(await stepsOf(t)).toEqual(["github", "device", "subscription", "thread"]);
    });
  }, 30_000);

  test("a failed request of another step doesn't hide it", async () => {
    await run(await open("/new", required, { api: { "/api/devices": 403 } }), async (t) => {
      await cardOf(t).waitFor();
      expect(await stepsOf(t)).toEqual(["acme"]);
      expect(await menuCount(t)).toBe("0 of 1");
    });
  }, 30_000);

  test("on a phone, in the sidebar", async () => {
    await run(await open("/new", required, { width: 390, dark: true }), async (t) => {
      await t.page.getByRole("button", { name: /sidebar|navigation|menu/i }).first().click();
      await cardOf(t).waitFor();
      expect((await stepsOf(t))[0]).toBe("acme");
      await settle(t);
      const box = await cardOf(t).boundingBox();
      expect(box.x >= 0 && box.x + box.width <= 390).toBe(true);
      if (shots) await t.page.screenshot({ path: `${shots}/card-required-390.png` });
    });
  }, 30_000);
});
