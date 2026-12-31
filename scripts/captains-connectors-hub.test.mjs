import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { existsSync, mkdirSync } from "node:fs";
import path from "node:path";
import { chromium } from "playwright";
import { buildAppCss, buildFixture } from "./chat-motion-browser.mjs";

let browser, script, css;
beforeAll(async () => {
  if (!existsSync(chromium.executablePath())) return;
  [script, css] = await Promise.all([
    buildFixture("packages/views/connectors-hub/__tests__/captains-connectors-hub.fixture.tsx"),
    buildAppCss(),
  ]);
  browser = await chromium.launch();
}, 180_000);
afterAll(() => browser?.close());

const now = Date.now();
const ago = (minutes) => new Date(now - minutes * 60_000).toISOString();
const svgAvatar = (bg, fg, label) =>
  `data:image/svg+xml;utf8,${encodeURIComponent(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><rect width="64" height="64" rx="32" fill="${bg}"/><text x="32" y="40" text-anchor="middle" font-family="sans-serif" font-size="24" fill="${fg}">${label}</text></svg>`)}`;

const TARGETS = [
  {
    id: "tgt-studio",
    name: "Studio Mac",
    kind: "local",
    nodeId: "node-1",
    status: "online",
    isDefault: true,
    harnesses: [
      { harness: "claude-code", installed: true },
      { harness: "codex", installed: true },
    ],
    createdAt: ago(4000),
    updatedAt: ago(5),
  },
  {
    id: "tgt-linux",
    name: "Build Box",
    kind: "ssh",
    nodeId: "node-2",
    status: "online",
    harnesses: [{ harness: "claude-code", installed: true }],
    createdAt: ago(3000),
    updatedAt: ago(10),
  },
];

const MODELS = [
  {
    id: "m1",
    key: "claude-sonnet-5-6",
    name: "Claude Sonnet 5.6",
    provider: "anthropic",
    routeId: "official",
    routeKind: "official",
    routeLabel: "Official",
    harnesses: ["claude-code"],
    contextWindow: 200000,
    efforts: ["low", "medium", "high"],
    featured: true,
  },
  {
    id: "m2",
    key: "claude-opus-5-6",
    name: "Claude Opus 5.6",
    provider: "anthropic",
    routeId: "official",
    routeKind: "official",
    routeLabel: "Official",
    harnesses: ["claude-code"],
    contextWindow: 200000,
    efforts: ["medium", "high"],
    featured: true,
  },
];

const CAPTAINS = [
  {
    id: "cap-personal",
    code: "TH-10",
    workspaceId: "ws-1",
    targetId: "tgt-studio",
    targetName: "Studio Mac",
    cwd: "/Users/alex/dev",
    title: "Release Ops",
    captainDescription: "Monitors CI and cuts daily releases",
    captainAvatar: { kind: "pixel", value: "orbit", background: "#2563eb" },
    harness: "claude-code",
    modelKey: "claude-opus-5-6",
    routeId: "official",
    effort: "high",
    status: "running",
    isCaptain: true,
    captainKind: "",
    visibility: "private",
    createdByUserId: "user-1",
    ownerName: "Alex Kim",
    ownerAvatarUrl: svgAvatar("#2d3a4b", "#e6eef8", "AK"),
    pinned: true,
    crewCount: 4,
    openCrewCount: 2,
    needsYou: false,
    createdAt: ago(2000),
    updatedAt: ago(2),
    lastActivityAt: ago(1),
  },
  {
    id: "cap-workspace",
    code: "TH-11",
    workspaceId: "ws-1",
    targetId: "",
    runOn: "cloud",
    cwd: "/workspace",
    title: "QA Triage",
    captainDescription: "Triages flaky tests and regressions",
    captainAvatar: { kind: "pixel", value: "radar", background: "#059669" },
    harness: "claude-code",
    modelKey: "claude-sonnet-5-6",
    routeId: "official",
    effort: "high",
    status: "idle",
    isCaptain: true,
    captainKind: "",
    visibility: "workspace",
    createdByUserId: "user-2",
    ownerName: "Noa Weiss",
    ownerAvatarUrl: svgAvatar("#3b2f4a", "#efe4fa", "NW"),
    crewCount: 3,
    openCrewCount: 0,
    needsYou: false,
    createdAt: ago(1500),
    updatedAt: ago(25),
    lastActivityAt: ago(25),
  },
  {
    id: "ws-room",
    code: "TH-12",
    workspaceId: "ws-1",
    targetId: "",
    runOn: "cloud",
    cwd: "/workspace",
    title: "Launch Room",
    harness: "claude-code",
    modelKey: "claude-sonnet-5-6",
    status: "idle",
    isCaptain: true,
    captainKind: "workstream",
    visibility: "workspace",
    crewCount: 0,
    openCrewCount: 0,
    needsYou: false,
    createdAt: ago(1200),
    updatedAt: ago(40),
    lastActivityAt: ago(40),
  },
  {
    id: "agent-cloud",
    code: "TH-20",
    workspaceId: "ws-1",
    targetId: "",
    runOn: "cloud",
    cwd: "/workspace",
    title: "Feishu Support Agent",
    captainAvatar: { kind: "pixel", value: "spark", background: "#7c3aed" },
    harness: "claude-code",
    modelKey: "claude-sonnet-5-6",
    routeId: "official",
    effort: "high",
    status: "idle",
    isCaptain: true,
    captainKind: "connector",
    visibility: "workspace",
    crewCount: 0,
    openCrewCount: 0,
    needsYou: false,
    createdAt: ago(800),
    updatedAt: ago(10),
    lastActivityAt: ago(10),
  },
  {
    id: "agent-device",
    code: "TH-21",
    workspaceId: "ws-1",
    targetId: "tgt-studio",
    targetName: "Studio Mac",
    runOn: "target",
    cwd: "/Users/alex/dev",
    title: "Local Dev Desk",
    captainAvatar: { kind: "pixel", value: "bot", background: "#d97706" },
    harness: "claude-code",
    modelKey: "claude-opus-5-6",
    routeId: "official",
    effort: "high",
    status: "idle",
    isCaptain: true,
    captainKind: "connector",
    visibility: "private",
    crewCount: 0,
    openCrewCount: 0,
    needsYou: false,
    createdAt: ago(600),
    updatedAt: ago(15),
    lastActivityAt: ago(15),
  },
  {
    id: "agent-unbound",
    code: "TH-22",
    workspaceId: "ws-1",
    targetId: "",
    runOn: "cloud",
    cwd: "/workspace",
    title: "Standby Triage Agent",
    captainDescription: "Ready for an on-call bot",
    captainAvatar: { kind: "pixel", value: "shield", background: "#0284c7" },
    harness: "claude-code",
    modelKey: "claude-sonnet-5-6",
    routeId: "official",
    effort: "high",
    status: "idle",
    isCaptain: true,
    captainKind: "connector",
    visibility: "workspace",
    crewCount: 0,
    openCrewCount: 0,
    needsYou: false,
    createdAt: ago(300),
    updatedAt: ago(90),
    lastActivityAt: ago(90),
  },
];

const CONNECTORS = [
  {
    id: "conn-feishu-1",
    kind: "lark",
    scope: "bot",
    name: "Acme Support Bot",
    botId: "agent-cloud",
    botName: "Feishu Support Agent",
    enabled: true,
    status: "running",
    firstMessageAt: ago(120),
    canManage: true,
    conversationCount: 6,
    agentTitle: "Feishu Support Agent",
    agentRunOn: "cloud",
    agentModelKey: "claude-sonnet-5-6",
    agentHarness: "claude-code",
    lark: {
      appId: "cli_a8e9f0c1d234",
      appSecretSet: true,
      domain: "feishu",
      botName: "Acme Support Bot",
      createdVia: "qr",
      access: { mode: "members", people: [], groups: [], groupChats: true },
    },
    createdAt: ago(500),
    updatedAt: ago(12),
  },
  {
    id: "conn-lark-2",
    kind: "lark",
    scope: "bot",
    name: "Dev Desk Bot",
    botId: "agent-device",
    botName: "Local Dev Desk",
    enabled: true,
    status: "running",
    canManage: true,
    conversationCount: 2,
    agentTitle: "Local Dev Desk",
    agentRunOn: "target",
    agentTargetId: "tgt-studio",
    agentTargetName: "Studio Mac",
    agentModelKey: "claude-opus-5-6",
    agentHarness: "claude-code",
    lark: {
      appId: "cli_b7c6d5e4f321",
      appSecretSet: true,
      domain: "lark",
      botName: "Dev Desk Bot",
      createdVia: "manual",
      access: { mode: "allowlist", people: ["user-1"], groups: [], groupChats: false },
    },
    createdAt: ago(400),
    updatedAt: ago(30),
  },
];

const screenshotsDir = process.env.TON606_SCREENSHOTS_DIR;
if (screenshotsDir) mkdirSync(screenshotsDir, { recursive: true });

describe.skipIf(!existsSync(chromium.executablePath()))("Captains Scoped List & Connectors Hub (TON-606)", () => {
  for (const vp of [
    { id: "1440-light", width: 1440, height: 900, dark: false },
    { id: "1440-dark", width: 1440, height: 900, dark: true },
    { id: "390-dark", width: 390, height: 844, dark: true },
  ]) {
    test(`renders scoped Captains, Connectors hub, detail drawer, and Add connector modal (${vp.id})`, async () => {
      const context = await browser.newContext({
        viewport: { width: vp.width, height: vp.height },
        colorScheme: vp.dark ? "dark" : "light",
        reducedMotion: "reduce",
      });
      const page = await context.newPage();
      page.setDefaultTimeout(8000);
      const errors = [];
      page.on("pageerror", (e) => errors.push(e.message));

      await page.route("**/*", async (route) => {
        const url = new URL(route.request().url());
        if (url.pathname === "/") {
          return route.fulfill({
            contentType: "text/html",
            body: `<!doctype html><html class="${vp.dark ? "dark" : ""}"><head><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="stylesheet" href="/app.css"></head><body class="bg-panel"><div id="root" class="flex h-dvh"></div><script type="module" src="/fixture.js"></script></body></html>`,
          });
        }
        if (url.pathname === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
        if (url.pathname === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
        if (url.pathname === "/api/captains" || url.pathname === "/api/bots") {
          const kind = url.searchParams.get("kind");
          const data = kind === "connector" ? CAPTAINS.filter((c) => c.captainKind === "connector") : CAPTAINS;
          return route.fulfill({ json: data });
        }
        if (url.pathname === "/api/fleet/summary") {
          return route.fulfill({
            json: {
              totalThreads: 2,
              workingCount: 1,
              waitingCount: 0,
              needsAttentionCount: 0,
              idleCount: 1,
              activeTasks: [],
              threads: [],
              captains: CAPTAINS.filter((c) => c.captainKind === ""),
            },
          });
        }
        if (url.pathname === "/api/auth/me") {
        return route.fulfill({
          json: {
            userId: "user-1",
            name: "Alex Kim",
            kind: "user",
            role: "owner",
            signedIn: true,
            activeWorkspaceId: "ws-1",
            workspaces: [{ id: "ws-1", name: "Acme", role: "owner" }],
          },
        });
      }
      if (url.pathname === "/api/connectors") return route.fulfill({ json: CONNECTORS });
        if (url.pathname === "/api/targets") return route.fulfill({ json: TARGETS });
        if (url.pathname === "/api/models") return route.fulfill({ json: MODELS });
        if (url.pathname === "/api/projects") return route.fulfill({ json: [] });
        if (url.pathname === "/api/cloud") return route.fulfill({ json: { enabled: true, provider: { available: true } } });
        if (url.pathname === "/api/preferences") return route.fulfill({ json: { themeMode: vp.dark ? "dark" : "light" } });
        return route.fulfill({ json: [] });
      });

      try {
        await page.goto("https://fixture.invalid/");
        await page.getByText("Release Ops", { exact: true }).waitFor();

        // 1. All 4 top tabs exist in exact order.
        const tabLabels = await page.locator('[data-slot="view-tabs"] [role="tab"]').allInnerTexts();
        expect(tabLabels).toEqual(["Captains", "Connectors", "Outcomes", "Automations"]);

        // 2. Scoped Captains list shows regular captains under Your captains / Workspace captains,
        //    and NEVER leaks connector agents or workstreams.
        expect(await page.getByText("Your captains").isVisible()).toBe(true);
        expect(await page.getByText("Workspace captains").isVisible()).toBe(true);
        expect(await page.locator('[data-slot="captain-row"]').count()).toBe(2);
        expect(await page.getByText("Feishu Support Agent").count()).toBe(0);
        expect(await page.getByText("Launch Room").count()).toBe(0);
        expect(await page.evaluate(() => document.body.scrollWidth)).toBeLessThanOrEqual(vp.width);

        if (screenshotsDir) {
          await page.screenshot({ path: path.join(screenshotsDir, `captains-scoped-${vp.id}.png`) });
        }

        // 3. Switch to Connectors tab.
        await page.locator('[data-tab="connectors"]').click();
        await page.getByText("Acme Support Bot", { exact: true }).waitFor();
        await page.waitForTimeout(220);
        expect(await page.locator('[data-slot="connector-row"]').count()).toBe(2);
        expect(await page.locator('[data-slot="unbound-connector-agent-row"]').count()).toBe(1);
        expect(await page.evaluate(() => document.body.scrollWidth)).toBeLessThanOrEqual(vp.width);

        if (screenshotsDir) {
          await page.screenshot({ path: path.join(screenshotsDir, `connectors-tab-${vp.id}.png`) });
        }

        // 4. Open Connector Detail Drawer.
        await page.getByText("Acme Support Bot", { exact: true }).click();
        const drawer = page.getByRole("dialog", { name: "Acme Support Bot connector settings" });
        await drawer.waitFor();
        await page.waitForTimeout(220);
        const drawerText = await drawer.innerText();
        expect(drawerText).toContain("Agent");
        expect(drawerText).toContain("Feishu Support Agent");
        expect(drawerText).toContain("6 chats");
        expect(drawerText).toContain("Who can use it");
        // Close button must not receive initial focus on open (no blue focus ring).
        const closeFocused = await drawer.getByRole("button", { name: "Close", exact: true }).evaluate((el) => document.activeElement === el);
        expect(closeFocused).toBe(false);
        // Connection action strip stays cleanly on ONE single line on desktop.
        if (vp.width >= 1440) {
          const actionTops = await drawer
            .locator('[data-slot="connector-drawer-actions"] > *')
            .evaluateAll((els) => els.map((el) => Math.round(el.getBoundingClientRect().top)));
          expect(new Set(actionTops).size).toBe(1);
        }

        if (screenshotsDir) {
          const shotName =
            vp.id === "1440-light"
              ? "drawer-v2-light.png"
              : vp.id === "1440-dark"
                ? "drawer-v2-dark.png"
                : "drawer-v2-mobile.png";
          await page.screenshot({ path: path.join(screenshotsDir, shotName) });
        }

        await page.keyboard.press("Escape");
        await drawer.waitFor({ state: "hidden" });

        // 5. Open Add Connector dialog via header + icon.
        await page.locator('[data-slot="add-connector"]').click();
        const dialog = page.getByRole("dialog");
        await dialog.waitFor();
        await page.waitForFunction(() => {
          const el = document.querySelector('[data-slot="dialog-content"]');
          return el && getComputedStyle(el).opacity === "1";
        });
        expect(await dialog.innerText()).toContain("Add connector");
        expect(await dialog.innerText()).toContain("Runtime");
        expect(await dialog.innerText()).toContain("Cloud");
        expect(await dialog.innerText()).toContain("Continue with QR");

        if (screenshotsDir && vp.width >= 1440) {
          await page.screenshot({ path: path.join(screenshotsDir, `add-connector-modal-${vp.id}.png`) });
        }

        expect(errors).toEqual([]);
      } finally {
        await context.close();
      }
    }, 30_000);
  }

  test("AddConnectorDialog locks attempt agent on Retry, reconciles edits after Back, aborts on Escape, and blocks offline defaults (H1/H2/M2/M3)", async () => {
    const context = await browser.newContext({
      viewport: { width: 1440, height: 900 },
      colorScheme: "light",
      reducedMotion: "reduce",
    });
    const page = await context.newPage();
    page.setDefaultTimeout(8000);
    const errors = [];
    page.on("pageerror", (e) => errors.push(e.message));

    const agents = CAPTAINS.filter((c) => c.captainKind === "connector").map((c) => ({ ...c }));
    const qrPosts = [];
    const patches = [];
    let createdCount = 0;

    await page.route("**/*", async (route) => {
      const req = route.request();
      const url = new URL(req.url());
      if (url.pathname === "/") {
        return route.fulfill({
          contentType: "text/html",
          body: `<!doctype html><html><head><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="stylesheet" href="/app.css"></head><body class="bg-panel"><div id="root" class="flex h-dvh"></div><script type="module" src="/fixture.js"></script></body></html>`,
        });
      }
      if (url.pathname === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
      if (url.pathname === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
      if ((url.pathname === "/api/captains" || url.pathname === "/api/bots") && req.method() === "POST") {
        const input = req.postDataJSON();
        createdCount += 1;
        const card = {
          ...agents[0],
          id: `created-${createdCount}`,
          title: input.name,
          runOn: input.runOn,
          targetId: input.targetId || "",
          targetName: input.targetId === "tgt-studio" ? "Studio Mac" : "",
        };
        agents.push(card);
        return route.fulfill({ json: card });
      }
      if (url.pathname.startsWith("/api/captains/") && req.method() === "PATCH") {
        const id = url.pathname.split("/").pop();
        const patch = req.postDataJSON();
        patches.push({ id, patch });
        const idx = agents.findIndex((a) => a.id === id);
        if (idx >= 0) {
          agents[idx] = {
            ...agents[idx],
            ...(patch.name ? { title: patch.name } : {}),
            ...(patch.runOn ? { runOn: patch.runOn } : {}),
            ...(patch.targetId !== undefined ? { targetId: patch.targetId } : {}),
          };
          return route.fulfill({ json: agents[idx] });
        }
      }
      if (url.pathname === "/api/connectors/lark/register" && req.method() === "POST") {
        qrPosts.push(req.postDataJSON().botId);
        return route.fulfill({ status: 400, json: { code: "test", message: "QR unavailable in fixture" } });
      }
      if (url.pathname === "/api/captains" || url.pathname === "/api/bots") {
        const kind = url.searchParams.get("kind");
        return route.fulfill({ json: kind === "connector" ? agents : CAPTAINS.filter((c) => c.captainKind === "") });
      }
      if (url.pathname === "/api/auth/me") {
        return route.fulfill({
          json: {
            userId: "user-1",
            name: "Alex Kim",
            kind: "user",
            role: "owner",
            signedIn: true,
            activeWorkspaceId: "ws-1",
            workspaces: [{ id: "ws-1", name: "Acme", role: "owner" }],
          },
        });
      }
      if (url.pathname === "/api/connectors") return route.fulfill({ json: CONNECTORS });
      if (url.pathname === "/api/targets") return route.fulfill({ json: TARGETS });
      if (url.pathname === "/api/models") return route.fulfill({ json: MODELS });
      if (url.pathname === "/api/projects") return route.fulfill({ json: [] });
      if (url.pathname === "/api/cloud") return route.fulfill({ json: { enabled: true, provider: { available: true } } });
      return route.fulfill({ json: [] });
    });

    try {
      await page.goto("https://fixture.invalid/?path=/captains/connectors");
      await page.getByText("Acme Support Bot", { exact: true }).waitFor();
      await page.waitForLoadState("networkidle");
      await page.locator('[data-slot="add-connector"]').click();
      const dialog = page.getByRole("dialog");
      await dialog.waitFor();
      await dialog.getByLabel("Managed agent name").fill("Initial helper");
      await dialog.getByRole("button", { name: "Continue with QR", exact: true }).click();
      await dialog.getByRole("button", { name: "Try again", exact: true }).waitFor();

      // H2: Back -> rename & change Cloud to Studio Mac -> updates created-1 via PATCH before QR.
      await dialog.getByRole("button", { name: "Back", exact: true }).click();
      await dialog.getByLabel("Managed agent name").fill("Studio helper");
      await dialog.locator('[data-slot="add-connector-runtime"]').click();
      await page.locator('[data-slot="computer-place"]').filter({ hasText: "Studio Mac" }).click();
      await dialog.getByRole("button", { name: "Continue with QR", exact: true }).click();
      await dialog.getByRole("button", { name: "Try again", exact: true }).waitFor();
      expect(patches).toHaveLength(1);
      expect(patches[0]).toMatchObject({
        id: "created-1",
        patch: { name: "Studio helper", runOn: "target", targetId: "tgt-studio" },
      });

      // H1: Back -> Bind existing Standby Triage Agent -> QR fails -> Retry keeps Standby Triage Agent.
      await dialog.getByRole("button", { name: "Back", exact: true }).click();
      await dialog.getByText(/^Bind existing/).click();
      await dialog.getByRole("radio", { name: /Standby Triage Agent/ }).click();
      await dialog.getByRole("button", { name: "Continue with QR", exact: true }).click();
      await dialog.getByRole("button", { name: "Try again", exact: true }).waitFor();
      await dialog.getByRole("button", { name: "Try again", exact: true }).click();
      await page.waitForTimeout(200);
      expect(qrPosts).toEqual(["created-1", "created-1", "agent-unbound", "agent-unbound"]);
      expect(errors).toEqual([]);
    } finally {
      await context.close();
    }
  }, 30_000);
});
