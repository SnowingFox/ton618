import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";
import { modelsData } from "./models-page-data.mjs";
import { openPage } from "./projects-page-data.mjs";

let browser, script, css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([
    buildFixture("packages/views/settings/__tests__/models-session.fixture.tsx"),
    buildAppCss(),
  ]);
  browser = await chromium.launch();
}, 180_000);
afterAll(() => browser?.close());

function account(userId, role, workspace) {
  const data = modelsData(role);
  const me = data["/api/auth/me"];
  Object.assign(me, { userId, name: userId, activeWorkspaceId: workspace, signedIn: true, onboardedAt: "2026-12-01T00:00:00Z" });
  me.workspaces[0].id = workspace;
  data["/api/bootstrap"].user.id = userId;
  data["/api/auth/providers"] = { localMode: false };
  const personal = data["/api/providers"][0];
  Object.assign(personal, { id: userId, name: userId + " private" });
  for (const model of data["/api/models"]) {
    if (model.routeId === "mine") Object.assign(model, { routeId: personal.id, routeLabel: personal.name });
  }
  for (const quota of data["/api/quotas"]) quota.accountLabel = userId + "@example.test";
  return data;
}

// Hold one reply until the app has confirmed the new reader or closed the form.
async function sessionTest(run, delayedPath, reply) {
  const data = account("Ada", "admin", "ws");
  const delay = Promise.withResolvers();
  const nextRead = Promise.withResolvers();
  let holdQuotas = false;
  const t = await openPage(browser, {
    script, css, path: "/settings/models", data,
    onRequest: async ({ path }) => {
      if (path === delayedPath) {
        const json = reply ?? data["/api/quotas"];
        await delay.promise;
        return { json };
      }
      if (holdQuotas && path === "/api/quotas") await nextRead.promise;
    },
  });
  const { page } = t;
  const change = async (userId, workspace = "ws", role = "member") => {
    Object.assign(data, account(userId, role, workspace));
    await page.evaluate(() => window.dispatchEvent(new StorageEvent("storage", { key: "ton618.activeWorkspaceId" })));
    await page.getByLabel("Actions for " + userId + " private").waitFor({ state: "attached" });
    const ready = role === "member" ? page.getByText(/Only admins can change/) : page.getByLabel("Add workspace endpoint");
    await ready.waitFor({ state: "attached" });
  };
  const finish = async () => {
    // A refetch must not mask an obsolete quota write.
    holdQuotas = delayedPath === "/api/quotas/probe";
    const done = page.waitForResponse((r) => r.url().endsWith(delayedPath));
    delay.resolve();
    await (await done).finished();
    await page.evaluate(() => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))));
  };
  try {
    await page.getByLabel("Actions for Ada private").waitFor();
    await run({ ...t, change, finish });
    expect(t.errors).toEqual([]);
  } finally {
    delay.resolve();
    nextRead.resolve();
    await t.close();
  }
}

describe.skipIf(!hasChromium())("Model connections across sessions", () => {
  for (const [name, next] of [["Ada private", "Bo"], ["OpenAI", "Ada"]]) {
    test("the editor closes on loss of access to " + name, () => sessionTest(async ({ page, change }) => {
      await page.getByLabel("Actions for " + name).click();
      await page.getByRole("menuitem", { name: "Edit", exact: true }).click();
      await page.locator("#conn-name").waitFor();
      await change(next);
      await page.getByRole("dialog").waitFor({ state: "detached" });
      await change("Ada", "ws", "admin");
      expect(await page.getByRole("dialog").count()).toBe(0);
    }), 20_000);
  }

  for (const scenario of ["person", "workspace", "both", "switch back", "reopen", "demotion"]) {
    test("a late endpoint check cannot submit after " + scenario, () => sessionTest(async ({ page, change, finish, sent }) => {
      const add = page.getByLabel(scenario === "demotion" ? "Add workspace endpoint" : "Add personal connection");
      await add.click();
      const dialog = page.getByRole("dialog");
      await dialog.getByText("Custom endpoint", { exact: true }).click();
      await dialog.getByLabel("Base URL", { exact: true }).fill("https://ada.example.test/v1");
      const checking = page.waitForRequest((r) => r.url().endsWith("/providers/probe"));
      await dialog.getByRole("button", { name: "Connect", exact: true }).click();
      await checking;
      if (scenario === "reopen") {
        await page.keyboard.press("Escape");
        await dialog.waitFor({ state: "detached" });
        await add.click();
        await dialog.getByText("Custom endpoint", { exact: true }).waitFor();
      } else {
        const next = scenario === "workspace" || scenario === "demotion" ? "Ada" : "Bo";
        await change(next, scenario === "workspace" || scenario === "both" ? "other" : "ws");
        if (scenario === "switch back") await change("Ada", "ws", "admin");
        await dialog.waitFor({ state: "detached" });
      }
      await finish();
      expect(sent.filter((r) => r.path === "/api/providers")).toEqual([]);
    }, "/api/providers/probe", { ok: true, models: ["ada-model"], latencyMs: 10 }), 20_000);
  }

  test("a late refresh cannot replace the next reader's account labels", () => sessionTest(async ({ page, change, finish }) => {
    const checking = page.waitForRequest((r) => r.url().endsWith("/quotas/probe"));
    await page.getByRole("button", { name: "Refresh", exact: true }).first().click();
    await checking;
    await change("Bo");
    await page.getByText("Bo@example.test", { exact: true }).first().waitFor();
    await finish();
    expect(await page.locator("body").innerText()).not.toContain("Ada@example.test");
    expect(await page.locator("body").innerText()).toContain("Bo@example.test");
  }, "/api/quotas/probe"), 20_000);

  test("an existing endpoint notice leaves with its reader", () => sessionTest(async ({ page, change, finish }) => {
    const refreshing = page.waitForRequest((r) => r.url().endsWith("/Ada/refresh"));
    await page.getByLabel("Actions for Ada private").click();
    await page.getByRole("menuitem", { name: "Refresh models" }).click();
    await refreshing;
    await finish();
    const notice = page.getByText(/Refreshed Ada private/);
    await notice.waitFor();
    await change("Bo");
    await notice.waitFor({ state: "hidden", timeout: 1200 });
  }, "/api/providers/Ada/refresh", { ok: true, modelCount: 2 }), 20_000);

  test("a late toast does not identify the previous reader's endpoint", () => sessionTest(async ({ page, change, finish }) => {
    const refreshing = page.waitForRequest((r) => r.url().endsWith("/Ada/refresh"));
    await page.getByLabel("Actions for Ada private").click();
    await page.getByRole("menuitem", { name: "Refresh models" }).click();
    await refreshing;
    await change("Bo");
    await finish();
    expect(await page.locator("body").innerText()).not.toContain("Ada private");
  }, "/api/providers/Ada/refresh", { ok: true, modelCount: 2 }), 20_000);
});

test.skipIf(!hasChromium())("Usage clears the previous model breakdown while the new account loads", async () => {
  const data = account("Ada", "admin", "ws");
  const nextRead = Promise.withResolvers();
  const t = await openPage(browser, {
    script, css, path: "/settings/usage", data,
    onRequest: async ({ path }) => {
      if (path === "/api/usage/summary") return { body: "null", contentType: "application/json" };
      if (path !== "/api/usage") return;
      const name = data["/api/auth/me"].userId;
      if (name === "Bo") await nextRead.promise;
      return { json: {
        totals: { totalTokens: 10, inputTokens: 10, outputTokens: 0, cacheReadTokens: 0, cacheWriteTokens: 0,
          reasoningTokens: 0, totalCostUsd: 0, turnCount: 1, threadCount: 1 },
        byModel: [{ key: name + "-model", label: name + " model", tokens: 10, turns: 1, sessions: 1, costUsd: 0 }],
        byHarness: [], turns: [], daily: [],
      } };
    },
  });
  try {
    await t.page.getByText("Ada model", { exact: true }).waitFor();
    Object.assign(data, account("Bo", "member", "ws"));
    await t.page.evaluate(() => window.dispatchEvent(new StorageEvent("storage", { key: "ton618.activeWorkspaceId" })));
    await t.page.getByText(/Bo@example.test/).first().waitFor();
    expect(await t.page.locator("body").innerText()).not.toContain("Ada model");
    nextRead.resolve();
    await t.page.getByText("Bo model", { exact: true }).waitFor();
    expect(t.errors).toEqual([]);
  } finally {
    nextRead.resolve();
    await t.close();
  }
}, 20_000);

describe.skipIf(!hasChromium())("Subscriptions on a computer", () => {
  const endpoint = "/api/model-connections/computer";
  const computer = () => ({
    id: "mac", name: "Office Mac", online: true, local: false, embedded: true,
    background: false, connected: {},
  });

  for (const [scope, user, workspace] of [["account", "Bo", "ws"], ["workspace", "Ada", "other"]]) {
    test("onboarding forgets a pending Grok code when switching " + scope, async () => {
      const data = account("Ada", "admin", "ws");
      data[endpoint] = [computer()];
      const t = await openPage(browser, {
        script, css, path: "/onboarding", width: 390, data,
        onRequest: ({ path, method }) => {
          if (method === "POST" && path === endpoint) return { json: { sessionId: "pending", status: "pending" } };
          if (path === endpoint + "/pending") return { json: {
            sessionId: "pending", status: "pending", url: "https://fixture.invalid/device", code: "FAKE-ONLY",
          } };
        },
      });
      try {
        const { page } = t;
        const signIn = page.getByRole("button", { name: "Sign in with Grok" });
        await signIn.click();
        await page.getByRole("button", { name: "Continue with OpenCode" }).click();
        await page.getByText("FAKE-ONLY").waitFor();
        Object.assign(data, account(user, "member", workspace), { [endpoint]: [] });
        await page.evaluate(() => window.dispatchEvent(new StorageEvent("storage", { key: "ton618.activeWorkspaceId" })));
        await page.getByRole("dialog").waitFor({ state: "detached" });
        await signIn.click();
        await page.getByText(/Connect your own computer/).waitFor();
        expect(await page.getByText("FAKE-ONLY").count()).toBe(0);
        expect(await page.getByText("Waiting for sign-in").count()).toBe(0);
        expect(t.errors).toEqual([]);
      } finally {
        await t.close();
      }
    }, 20_000);
  }

  test("a manual revocation warning outlives the Manage row but leaves with the reader", async () => {
    const data = account("Ada", "admin", "ws");
    const device = computer();
    device.connected.chatgpt = true;
    data[endpoint] = [device];
    const message = "Signed out locally. OpenAI revocation wasn’t confirmed. Disconnect TON 618 in ChatGPT Settings.";
    const t = await openPage(browser, {
      script, css, path: "/settings/models", data,
      onRequest: ({ path, body }) => {
        if (path === endpoint && body?.action === "disconnect") {
          device.connected = {};
          return { status: 409, json: { error: message, message, code: "computer_connection" } };
        }
      },
    });
    try {
      const { page } = t;
      const manage = page.getByRole("button", { name: /ChatGPT.*Office Mac.*Manage/ });
      await manage.click();
      await page.getByRole("dialog").getByRole("button", { name: "Disconnect", exact: true }).click();
      await manage.waitFor({ state: "detached" });
      const notice = page.getByText(message);
      await notice.waitFor();
      Object.assign(data, account("Bo", "member", "ws"));
      await page.evaluate(() => window.dispatchEvent(new StorageEvent("storage", { key: "ton618.activeWorkspaceId" })));
      await page.getByLabel("Actions for Bo private").waitFor();
      await notice.waitFor({ state: "hidden", timeout: 1200 });
      expect(t.errors).toEqual([]);
    } finally {
      await t.close();
    }
  }, 20_000);

  test("Refresh reads new device connections and Manage rechecks consent without writing it", async () => {
    const data = account("Ada", "admin", "ws");
    const device = computer();
    device.connected.chatgpt = true;
    data[endpoint] = [device];
    const t = await openPage(browser, { script, css, path: "/settings/models", data });
    try {
      const { page } = t;
      const manage = page.getByRole("button", { name: /ChatGPT.*Office Mac.*Manage/ });
      await manage.waitFor();
      device.connected.grok = true;
      await page.getByRole("button", { name: "Refresh", exact: true }).first().click();
      await page.getByRole("button", { name: /Grok.*Office Mac.*Manage/ }).waitFor();
      device.background = true;
      await manage.click();
      await page.getByRole("dialog").getByRole("switch", { checked: true }).waitFor();
      expect(t.sent.filter((r) => r.path === endpoint)).toEqual([]);
      expect(t.errors).toEqual([]);
    } finally {
      await t.close();
    }
  }, 20_000);
});

test.skipIf(!hasChromium())("what somebody has chosen or typed on Usage goes with them", async () => {
  const data = account("Ada", "admin", "ws");
  const cost = () => (data["/api/auth/me"].userId === "Bo" ? 22 : 77);
  const t = await openPage(browser, { script, css, path: "/settings/usage", data, onRequest: async ({ path }) => (path === "/api/usage" ? { json: { totals: { totalTokens: 10, inputTokens: 10, outputTokens: 0, cacheReadTokens: 0, cacheWriteTokens: 0, reasoningTokens: 0, totalCostUsd: cost(), turnCount: 1, threadCount: 1 }, byModel: [], byHarness: [], turns: [], daily: [] } } : path === "/api/usage/summary" ? { body: "null", contentType: "application/json" } : undefined) });
  try {
    const field = t.page.getByPlaceholder("200"), range = (name) => t.page.getByRole("tab", { name, exact: true });
    await t.page.getByText("$77.00", { exact: true }).first().waitFor();
    await range("7d").click();
    await t.page.getByRole("button", { name: "Set budget" }).click();
    await field.fill("379.35");
    Object.assign(data, account("Bo", "member", "ws"));
    await t.page.evaluate(() => window.dispatchEvent(new StorageEvent("storage", { key: "ton618.activeWorkspaceId" })));
    await t.page.getByText("$22.00", { exact: true }).first().waitFor();
    expect([await field.count(), await range("30d").getAttribute("aria-selected")]).toEqual([0, "true"]);
    expect(await t.page.locator("body").innerText()).not.toMatch(/379\.35|\$77/);
    expect(t.errors).toEqual([]);
  } finally {
    await t.close();
  }
}, 20_000);
