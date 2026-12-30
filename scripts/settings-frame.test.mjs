// Settings in the real shell and a real browser (TON-622): one list in place of the sidebar, pages that don't jump, and fields
// that save themselves.
import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";
import { answers, openPage } from "./projects-page-data.mjs";

let browser, script, css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture("packages/views/settings/__tests__/settings-frame.fixture.tsx"), buildAppCss()]);
  browser = await chromium.launch();
}, 60_000);
afterAll(() => browser?.close());

const ACME = { id: "ws", name: "Acme", slug: "acme", role: "owner", allowPrivateThreads: true, defaultThreadVisibility: "workspace" };
const SIDE = { ...ACME, id: "side", name: "Side projects", slug: "side" };
const NOW = "2026-12-29T00:00:00Z";
const PLAN = { id: "lite", name: "Lite", monthlyPriceMicros: 20e6, includedMachineMinutes: 12000, includedModelMicros: 10e6, memoryCapGb: 16, maxSize: "large", maxVcpu: 4, maxMemoryGb: 16, driveGb: 10, snapshotGb: 5, apiRpm: 60, sortOrder: 1 };
const BILLING = {
  "/api/billing/plans": [PLAN],
  "/api/billing/account": { workspaceId: "ws", planId: "lite", plan: PLAN, periodStart: NOW, periodEnd: NOW, machineMinutesUsed: 100, machineMinutesIncluded: 12000, modelMicrosUsed: 0, modelMicrosIncluded: 10e6, balanceMicros: 5e6, checkout: "unavailable", awakeMemoryGb: 0, billingEnforced: true, defaultPlan: "", officialRoutes: true, outOfCredits: false, updatedAt: NOW },
  "/api/billing/limits": { enforced: true, planId: "lite", memoryMb: { used: 0, limit: 16384 }, largestSize: { vcpu: 4, memoryGb: 16 }, driveBytes: { used: 0, limit: 10 * 2 ** 30 }, snapshotBytes: { used: 0, limit: 5 * 2 ** 30 }, waiting: 0, automationMinutes: 5 },
  "/api/billing/caps": { enforced: true, canEdit: true, month: NOW, resetsAt: NOW, organization: { capMicros: 200e6, spentMicros: 0 }, memberDefaultMicros: null, members: [] },
  "/api/usage": { range: "30d", totals: { totalTokens: 0, inputTokens: 0, outputTokens: 0, cacheReadTokens: 0, cacheWriteTokens: 0, reasoningTokens: 0, totalCostUsd: 0, turnCount: 0, threadCount: 0 }, byHarness: [], byModel: [], daily: [], turns: [] },
  "/api/usage/summary": {
    from: NOW, to: NOW, bucket: "day", source: "all", timeZone: "UTC", planId: "lite", planName: "Lite", period: { start: NOW, end: NOW, daysLeft: 2 }, allowances: [], buckets: [], splits: { model: [], member: [], private: [] },
    totals: { billedMicros: 0, modelBilledMicros: 0, machineBilledMicros: 0, estApiMicros: 0, tokens: 0, promptTokens: 0, cacheReadTokens: 0, cacheReadShare: 0, unpricedTokens: 0, unpricedModels: [] },
  },
};
const PAGES = ["general", "appearance", "profile", "shortcuts", "models", "harnesses", "instructions", "mcp", "account/integrations", "api", "devices", "git",
  "organization", "members", "integrations", "billing", "usage", "diagnostics", "updates"];

/** The answers of a server without limits (TON-630). */
const UNLIMITED = (billing, used = {}) => ({
  "/api/bootstrap": { workspace: ACME, user: { id: "u" }, billing },
  "/api/billing/account": { ...BILLING["/api/billing/account"], billingEnforced: false, defaultPlan: "lite", machineMinutesUsed: 21350, machineMinutesIncluded: 0, modelMicrosUsed: 4.2e6, modelMicrosIncluded: 0 },
  "/api/billing/limits": { enforced: false, planId: "lite", memoryMb: { used: 0, limit: 0 }, largestSize: { vcpu: 0, memoryGb: 0 }, driveBytes: { used: 3 * 2 ** 30, limit: 0 }, snapshotBytes: { used: 0, limit: 0 }, waiting: 0, automationMinutes: 5, nothing: billing === "none", ...used },
  "/api/billing/caps": { ...BILLING["/api/billing/caps"], enforced: false, canEdit: false },
});

async function open(path, { workspaces = [ACME, SIDE], more = {}, slow, fails, ...options } = {}) {
  const data = {
    ...answers({ role: "owner" }),
    ...BILLING,
    "/api/auth/me": { userId: "u", name: "Lee Park", email: "lee@example.com", kind: "user", role: "owner", signedIn: true, activeWorkspaceId: "ws", workspaces, identities: ["email"] },
    "/api/workspaces": workspaces,
    ...more,
  };
  const saved = [];
  const t = await openPage(browser, {
    script, css, path, data, ...options,
    onRequest: async ({ path: to, method, body }) => {
      if (to === slow) await new Promise((done) => setTimeout(done, 700));
      if (to === fails) return { status: 500, json: { code: "internal_error", error: "Down" } };
      if (method === "GET") return undefined;
      saved.push({ to, method, body });
      if (to === "/api/workspaces/ws/logo") return { json: { ...ACME, logoUrl: "" } };
      if (to === "/api/workspaces/ws") return method === "DELETE" ? { status: 204 } : { json: { ...ACME, ...body } };
      if (to === "/api/auth/me") return body.name === "refused" ? { status: 500, json: { code: "internal_error", error: "The name wasn't saved" } } : { json: { id: "u", name: body.name } };
      return undefined;
    },
  });
  await t.page.getByRole("navigation", { name: "Settings" }).or(t.page.locator("[data-slot=settings-page]")).first().waitFor();
  return { ...t, saved, data };
}
const box = (locator) => locator.evaluate((e) => { const { x, y, width, height } = e.getBoundingClientRect(); return { x, y, width, height }; });
const list = (t) => t.page.getByRole("navigation", { name: "Settings" });

describe.skipIf(!hasChromium())("the frame of Settings", () => {
  test("the list stands where the sidebar was, and nothing in it moves from page to page", async () => {
    const t = await open("/settings/general");
    expect(await t.page.locator("[data-slot=main-sidebar]").count()).toBe(0);
    const at = await box(list(t));
    const title = await box(t.page.getByRole("heading", { level: 1 }));
    const search = await box(list(t).getByRole("searchbox"));
    expect(at.x).toBe(0);
    for (const page of PAGES) {
      await list(t).locator(`a[href="/settings/${page}"]`).click();
      await t.page.locator(`a[href="/settings/${page}"][aria-current=page]`).waitFor();
      const heading = await box(t.page.getByRole("heading", { level: 1 }));
      expect([page, await box(list(t)), await box(list(t).getByRole("searchbox")), heading.y]).toEqual([page, at, search, title.y]);
      expect([page, await t.page.getByRole("heading", { level: 1 }).count(), await list(t).locator("[aria-current=page]").count()]).toEqual([page, 1, 1]);
    }
    for (const row of await list(t).locator("a[href^='/settings/']").all()) expect((await box(row)).height).toBe(28);
    expect(t.errors).toEqual([]);
    await t.close();
  }, 60_000);

  test("the arrow leads back to the page from before, with its query", async () => {
    const t = await open("/settings/general");
    await t.page.evaluate(() => { window.history.pushState({}, "", "/threads/t1?tab=files"); window.dispatchEvent(new PopStateEvent("popstate")); });
    await t.page.getByText("The page from before").waitFor();
    await t.page.keyboard.press("Meta+,");
    await list(t).getByRole("link", { name: "Members" }).click();
    await list(t).getByRole("link", { name: "Leave Settings" }).click();
    await t.page.getByText("The page from before").waitFor();
    expect(new URL(t.page.url()).pathname + new URL(t.page.url()).search).toBe("/threads/t1?tab=files");
    await t.close();
  }, 30_000);

  test("on a phone the list is a page, and every page leads back to it", async () => {
    const t = await open("/settings", { width: 390, height: 844 });
    expect(await t.page.locator("[data-slot=settings-page]").count()).toBe(0);
    for (const page of PAGES) {
      await list(t).locator(`a[href="/settings/${page}"]`).click();
      await t.page.getByRole("heading", { level: 1 }).waitFor();
      expect([page, await list(t).count(), await t.page.evaluate(() => document.documentElement.scrollWidth)]).toEqual([page, 0, 390]);
      await t.page.getByRole("link", { name: "Settings", exact: true }).click();
      await list(t).waitFor();
    }
    expect(t.errors).toEqual([]);
    await t.close();
  }, 60_000);

  test("search with / and Enter", async () => {
    const t = await open("/settings/general");
    await t.page.keyboard.press("/");
    await t.page.keyboard.type("private work");
    await t.page.keyboard.press("Enter");
    await t.page.getByRole("heading", { level: 1, name: "Organization" }).waitFor();
    expect(await list(t).getByRole("searchbox").inputValue()).toBe("");
    await t.close();
  }, 30_000);
});

describe.skipIf(!hasChromium())("a server without limits", () => {
  const LIMITS = /\bof [\d$]|Plans|Balance|Included|Enterprise|Contact us|Monthly limits|Resets|What's left/;
  for (const width of [1440, 390]) {
    test(`Billing says only what was used (${width}px)`, async () => {
      const t = await open("/settings/billing", { more: UNLIMITED("use"), width, slow: "/api/bootstrap" });
      await t.page.getByText("21,350").waitFor();
      const text = await t.page.locator("[data-slot=settings-page]").innerText();
      expect(text).toContain("3 GB");
      expect(text).not.toMatch(LIMITS);
      expect(await t.page.getByRole("meter").count()).toBe(0);
      expect(await t.page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
      // No plans for a moment either, while the server is slow: on the first visit, and on the next one.
      const seen = [];
      await t.page.exposeFunction("seen", (words) => seen.push(words));
      await t.page.addInitScript(() => new MutationObserver(() => window.seen(document.body?.innerText ?? "")).observe(document, { childList: true, subtree: true }));
      for (const visit of ["first", "next"]) {
        if (visit === "first") await t.page.evaluate(() => localStorage.clear());
        await t.page.reload();
        await t.page.getByText("21,350").waitFor();
      }
      expect(seen.length).toBeGreaterThan(0);
      expect(seen.filter((words) => LIMITS.test(words))).toEqual([]);
      expect(t.errors).toEqual([]);
      await t.close();
    }, 30_000);
  }

  test("a server from before the field keeps its page", async () => {
    const more = UNLIMITED("use");
    delete more["/api/bootstrap"].billing;
    const t = await open("/settings/billing", { more });
    await t.page.getByRole("heading", { name: "Plans" }).waitFor();
    await t.page.waitForTimeout(400);
    expect(await t.page.getByRole("heading", { name: "Plans" }).count()).toBe(1);
    // Also when the browser remembers another server.
    for (const other of ["use", "none"]) {
      await t.page.evaluate((mode) => localStorage.setItem("ton618.billingMode", mode), other);
      await t.page.reload();
      await t.page.getByRole("heading", { name: "Plans" }).waitFor();
      await list(t).locator('a[href="/settings/billing"][aria-current=page]').waitFor();
    }
    await t.close();
  }, 30_000);

  test("Billing comes also while the start answer keeps failing", async () => {
    const t = await open("/settings/billing", { fails: "/api/bootstrap" });
    await t.page.getByRole("heading", { name: "Plans" }).waitFor();
    await t.page.waitForTimeout(1500);
    expect(await t.page.getByRole("heading", { name: "Plans" }).count()).toBe(1);
    await t.close();
  }, 30_000);

  test("Usage names nothing that is left, also on a first visit to a slow server", async () => {
    const summary = { ...BILLING["/api/usage/summary"], allowances: [{ key: "credits", unit: "micros", label: "Workspace credits", remaining: 9e6, total: 10e6, fractionLeft: 0.9, resetsAt: NOW, runsOutFirst: false }] };
    const t = await open("/settings/usage", { more: { ...UNLIMITED("use"), "/api/usage/summary": summary }, slow: "/api/bootstrap" });
    const seen = [];
    await t.page.exposeFunction("seen", (words) => seen.push(words));
    await t.page.addInitScript(() => new MutationObserver(() => window.seen(document.body?.innerText ?? "")).observe(document, { childList: true, subtree: true }));
    await t.page.evaluate(() => localStorage.clear());
    await t.page.reload();
    await t.page.getByText("Spend and tokens").waitFor();
    await t.page.getByText("What's left").waitFor({ state: "detached" });
    expect(seen.length).toBeGreaterThan(0);
    expect(seen.filter((words) => /Workspace credits|\$9 left|of \$10/.test(words))).toEqual([]);
    expect(t.errors).toEqual([]);
    await t.close();
  }, 30_000);

  test("Usage says that Cloud is off instead of nothing", async () => {
    const t = await open("/settings/usage#sandboxes", { more: { ...UNLIMITED("use"), "/api/cloud": { enabled: false, sizes: [], limits: {} } } });
    await t.page.getByText("Cloud is off on this server.").waitFor();
    expect(t.errors).toEqual([]);
    await t.close();
  }, 30_000);

  test("without any use there is no Billing, and its address leads to Usage", async () => {
    const t = await open("/settings/billing", { more: UNLIMITED("none", { driveBytes: { used: 0, limit: 0 } }) });
    await t.page.waitForURL("**/settings/usage");
    await list(t).locator('a[href="/settings/usage"][aria-current=page]').waitFor();
    expect(await list(t).locator('a[href="/settings/billing"]').count()).toBe(0);
    expect(t.errors).toEqual([]);
    await t.close();
  }, 30_000);

  test("the last answer of another organization doesn't lead away from Billing", async () => {
    const t = await open("/settings/billing", { more: UNLIMITED("use") });
    await t.page.getByText("21,350").waitFor();
    await t.page.evaluate(() => localStorage.setItem("ton618.billingMode", "none"));
    await t.page.reload();
    await t.page.getByText("21,350").waitFor();
    expect(new URL(t.page.url()).pathname).toBe("/settings/billing");
    await t.close();
  }, 30_000);
});

describe.skipIf(!hasChromium())("fields that save themselves", () => {
  test("Enter saves, Escape brings the stored name back, an empty or unchanged name is not sent", async () => {
    const t = await open("/settings/organization");
    const name = t.page.getByLabel("Name of the organization");
    await name.fill("Other");
    await name.press("Escape");
    expect(await name.inputValue()).toBe("Acme");
    await name.fill("  ");
    await name.blur();
    await name.fill("Acme ");
    await name.blur();
    expect(await name.inputValue()).toBe("Acme");
    expect(t.saved).toEqual([]);
    await name.fill("  Acme Core ");
    await name.press("Enter");
    const prefix = t.page.getByLabel("Issue prefix");
    await prefix.fill("acme");
    await prefix.blur();
    await t.page.waitForTimeout(200);
    expect(t.saved.map(({ method, body }) => [method, body])).toEqual([["PATCH", { name: "Acme Core" }], ["PATCH", { issuePrefix: "ACME" }]]);
    await t.close();
  }, 30_000);

  test("a limit that reads differently in other languages is not saved, and says so", async () => {
    const t = await open("/settings/billing");
    const limit = t.page.getByLabel("Limit of the organization");
    for (const unclear of ["12,50", "7,5", "1.000"]) {
      await limit.fill(unclear);
      await limit.blur();
      await t.page.getByText("Enter an amount in dollars, such as 50.").first().waitFor();
      expect(await limit.inputValue()).toBe(unclear); // still there to correct
    }
    expect(t.saved).toEqual([]);
    await limit.fill("1,250.50");
    await limit.press("Enter");
    await t.page.waitForTimeout(300);
    expect(t.saved.map(({ to, body }) => [to, body])).toEqual([["/api/billing/caps", { organizationMicros: 1_250_500_000 }]]);
    await t.close();
  }, 30_000);

  test("what somebody typed and couldn't save is gone for the next person", async () => {
    const t = await open("/settings/profile");
    const name = t.page.getByLabel("Your name");
    await name.fill("refused");
    await name.blur();
    await t.page.getByText("The name wasn't saved").first().waitFor();
    expect(await name.inputValue()).toBe("refused");
    // Somebody else signed in from another tab: the next answer names them.
    t.data["/api/auth/me"] = { ...t.data["/api/auth/me"], userId: "noa", name: "Noa Weiss", email: "noa@example.com" };
    const dot = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==";
    await t.page.getByLabel("Choose a picture").setInputFiles({ name: "me.png", mimeType: "image/png", buffer: Buffer.from(dot, "base64") }); // asks again who is signed in
    await t.page.waitForFunction(() => document.querySelector('input[aria-label="Your name"]')?.value === "Noa Weiss");
    await name.focus();
    await name.blur();
    expect(t.saved.filter(({ to }) => to === "/api/auth/me").map(({ body }) => body)).toEqual([{ name: "refused" }]);
    await t.close();
  }, 30_000);

  test("a picture is made small and square before it is sent", async () => {
    const t = await open("/settings/organization");
    const wide = await t.page.evaluate(() => {
      const canvas = document.createElement("canvas");
      canvas.width = 900;
      canvas.height = 500;
      canvas.getContext("2d").fillRect(0, 0, 900, 500);
      return canvas.toDataURL("image/png").split(",")[1];
    });
    await t.page.getByLabel("Choose a logo").setInputFiles({ name: "logo.png", mimeType: "image/png", buffer: Buffer.from(wide, "base64") });
    await t.page.waitForTimeout(400);
    expect(t.saved.map(({ to, method }) => [method, to])).toEqual([["POST", "/api/workspaces/ws/logo"]]);
    const png = Buffer.from(t.saved[0].body.data, "base64");
    expect([png.toString("latin1", 1, 4), png.readUInt32BE(16), png.readUInt32BE(20)]).toEqual(["PNG", 256, 256]);
    await t.close();
  }, 30_000);

  test("Delete asks for the name, and stays off for the only organization", async () => {
    const t = await open("/settings/organization");
    await t.page.getByRole("button", { name: "Delete", exact: true }).click();
    const dialog = t.page.getByRole("dialog");
    const confirm = dialog.getByRole("button", { name: "Delete organization" });
    await dialog.getByRole("textbox").fill("acme");
    expect(await confirm.isDisabled()).toBe(true);
    await dialog.getByRole("textbox").fill("Acme");
    await confirm.click();
    await t.page.waitForTimeout(300);
    expect(t.saved.map(({ to, method, body }) => [method, to, body])).toEqual([["DELETE", "/api/workspaces/ws", { name: "Acme" }]]);
    await t.close();
    const only = await open("/settings/organization", { workspaces: [ACME] });
    expect(await only.page.getByRole("button", { name: "Delete", exact: true }).isDisabled()).toBe(true);
    await only.close();
  }, 30_000);
});
