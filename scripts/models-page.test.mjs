import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";
import { openPage } from "./projects-page-data.mjs";
import { modelsData } from "./models-page-data.mjs";

let browser, script, css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture("packages/views/settings/__tests__/models.fixture.tsx"), buildAppCss()]);
  browser = await chromium.launch();
}, 60_000);
afterAll(() => browser?.close());

const open = (options = {}) => openPage(browser, {
  script, css, path: "/settings/models", data: modelsData(), ...options,
});

describe.skipIf(!hasChromium())("Models in Settings", () => {
  test("only admins manage shared rows, including an existing shared Magpie", async () => {
    const t = await open({ width: 390, dark: true, data: modelsData("member") });
    const shared = t.page.getByRole("region", { name: "Workspace models" });
    const mine = t.page.getByRole("region", { name: "Your models" });
    await shared.getByText("Magpie", { exact: true }).waitFor();
    expect(await shared.innerText()).toContain("Only admins can change");
    expect(await shared.getByRole("switch").count()).toBe(0);
    expect(await shared.getByRole("button", { name: /^Actions|^Add/ }).count()).toBe(0);
    await shared.getByLabel("Show details for Magpie").click();
    expect(await shared.innerText()).toContain("gpt-6.3-astra");
    await mine.getByLabel("Actions for OpenRouter").waitFor();
    await mine.getByText("Personal Desktop Magpie Relay").click();
    await mine.getByText("Relay base URL").waitFor();
    expect(await t.page.evaluate(() => document.body.scrollWidth)).toBe(390);
    expect(t.errors).toEqual([]);
    await t.close();
  }, 30_000);

  test("each add action fixes the scope, including back, search and submit", async () => {
    const t = await open({
      onRequest: ({ path, method, body }) => {
        if (path === "/api/providers/probe") return { json: { ok: true, models: ["test-model"], latencyMs: 10 } };
        if (method === "POST" && path === "/api/providers") return { json: { ...body, id: "new" } };
      },
    });
    await t.page.getByLabel("Actions for Magpie").waitFor();
    for (const scope of ["workspace", "personal"]) {
      await t.page.getByRole("button", { name: "Add " + scope }).click();
      const dialog = t.page.getByRole("dialog");
      await dialog.getByText("Custom endpoint", { exact: true }).waitFor();
      const labels = await dialog.innerText();
      for (const provider of ["Subscriptions & Local", "Codex", "Claude", "Magpie"]) {
        expect(labels.includes(provider)).toBe(scope === "personal");
      }
      await dialog.getByText("Custom endpoint", { exact: true }).click();
      await dialog.getByLabel("Back to providers").click();
      await dialog.getByPlaceholder("Search providers…").fill("magpie");
      expect(await dialog.getByText("Magpie", { exact: true }).count()).toBe(scope === "personal" ? 1 : 0);
      await dialog.getByPlaceholder("Search providers…").fill("custom");
      await dialog.getByText("Custom endpoint", { exact: true }).click();
      await dialog.getByText("More options", { exact: true }).click();
      expect(await dialog.getByRole("radiogroup", { name: "Connection scope" }).count()).toBe(0);
      await dialog.getByLabel("Base URL", { exact: true }).fill("https://api.example.test/v1");
      await dialog.getByRole("button", { name: "Connect", exact: true }).click();
      await dialog.waitFor({ state: "detached" });
      expect(t.sent.filter((s) => s.path === "/api/providers").at(-1)?.body).toMatchObject({
        scope, routeKind: "byok", models: ["test-model"],
      });
    }
    expect(t.errors).toEqual([]);
    await t.close();
  }, 30_000);

  test("empty groups keep their own add action", async () => {
    const t = await open({ width: 390, data: { ...modelsData(), "/api/quotas": [], "/api/providers": [], "/api/models": [] } });
    await t.page.getByText("No workspace models yet").waitFor();
    await t.page.getByRole("button", { name: "Connect a model" }).waitFor();
    await t.page.getByLabel("Add personal connection").waitFor();
    await t.page.getByLabel("Add workspace endpoint").waitFor();
    expect(t.errors).toEqual([]);
    await t.close();
  }, 20_000);
});
