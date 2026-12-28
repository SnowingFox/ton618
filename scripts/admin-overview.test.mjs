import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import path from "node:path";
import { chromium } from "playwright";
import { buildAppCss, hasChromium } from "./chat-motion-browser.mjs";
import { modelsData } from "./models-page-data.mjs";

const ROOT = path.resolve(import.meta.dir, "..");
const DAY_MS = 86_400_000;
const daysAgo = (n) => {
  const d = new Date(Date.now() - n * DAY_MS);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
};
const minutesAgo = (m) => new Date(Date.now() - m * 60_000).toISOString();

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
        name: "admin-fixture",
        setup(build) {
          build.onLoad({ filter: /\/packages\/views\/web-app\.tsx$/ }, async ({ path: p }) => {
            const src = await Bun.file(p).text();
            return {
              loader: "tsx",
              contents: `${src}\nimport { createRoot as __cr } from "react-dom/client";\n__cr(document.getElementById("root")!).render(<Ton618WebApp apiBaseUrl={location.origin} wsBaseUrl="wss://fixture.invalid" />);\n`,
            };
          });
        },
      },
    ],
  });
  if (!out.success) throw new AggregateError(out.logs);
  script = await out.outputs.find((f) => f.path.endsWith(".js")).text();
  css = await buildAppCss();
  browser = await chromium.launch();
}, 60_000);

afterAll(() => browser?.close());

function makeUsageOverview(scope = "all", range = "30d") {
  const isAll = scope === "all";
  return {
    range,
    scope,
    timeZone: "UTC",
    to: minutesAgo(0),
    totals: {
      activeUsers: isAll ? 6 : 3,
      totalUsers: isAll ? 18 : 5,
      activeWorkspaces: isAll ? 3 : 1,
      totalWorkspaces: isAll ? 7 : 1,
      turns: isAll ? 482 : 210,
      completedTurns: isAll ? 468 : 204,
      failedTurns: isAll ? 14 : 6,
      successRate: isAll ? 468 / 482 : 204 / 210,
      inputTokens: isAll ? 14_200_000 : 6_100_000,
      outputTokens: isAll ? 3_800_000 : 1_600_000,
      cacheReadTokens: isAll ? 92_000_000 : 41_000_000,
      cacheWriteTokens: isAll ? 4_200_000 : 1_800_000,
      totalTokens: isAll ? 114_200_000 : 50_500_000,
      modelSpendUsd: isAll ? 142.8 : 61.4,
      runningSandboxes: isAll ? 4 : 2,
      pausedSandboxes: isAll ? 3 : 1,
      liveMemoryMb: isAll ? 20_480 : 8_192,
      cloudMinutes: isAll ? 612 : 240,
      cloudCostUsd: isAll ? 14.2 : 5.4,
    },
    daily: Array.from({ length: 14 }, (_, i) => ({
      day: daysAgo(13 - i),
      turns: 12 + ((i * 7) % 35),
      failedTurns: i % 5 === 0 ? 1 : 0,
      tokens: (2 + (i % 6)) * 1_500_000,
      modelSpendUsd: 3.5 + (i % 5) * 2.1,
      cloudMinutes: 15 + (i % 4) * 18,
      intensity: (i % 4) + 1,
    })),
    people: [
      { userId: "u-1", name: "Alice Chen", workspaceName: isAll ? "Core Engineering" : undefined, turns: 164, failedTurns: 3, tokens: 42_000_000, modelSpendUsd: 54.2, cloudMinutes: 210, runningSandboxes: 2, pausedSandboxes: 1, lastActiveAt: minutesAgo(8) },
      { userId: "u-2", name: "Ben Rivera", workspaceName: isAll ? "Core Engineering" : undefined, turns: 118, failedTurns: 1, tokens: 29_500_000, modelSpendUsd: 38.6, cloudMinutes: 145, runningSandboxes: 1, pausedSandboxes: 0, lastActiveAt: minutesAgo(24) },
      ...(isAll
        ? [{ userId: "u-3", name: "Clara Park", workspaceName: "Design Systems", turns: 92, failedTurns: 0, tokens: 21_400_000, modelSpendUsd: 26.8, cloudMinutes: 132, runningSandboxes: 1, pausedSandboxes: 2, lastActiveAt: minutesAgo(65) }]
        : []),
    ],
    totalPeople: isAll ? 6 : 3,
    byModel: [
      { key: "claude-opus-5-6", label: "Claude Opus 5.6", turns: 240, sessions: 34, tokens: 64_000_000, spendUsd: 88.4 },
      { key: "gpt-6.3-astra", label: "GPT-6.3 Astra", turns: 152, sessions: 22, tokens: 32_000_000, spendUsd: 38.2 },
      { key: "gemini-4-neon", label: "Gemini 4 Neon", turns: 90, sessions: 14, tokens: 18_200_000, spendUsd: 16.2 },
    ],
    byHarness: [
      { key: "claude-code", label: "Claude Code", turns: 270, sessions: 38, tokens: 68_000_000, spendUsd: 92.1 },
      { key: "codex", label: "Codex", turns: 152, sessions: 22, tokens: 32_000_000, spendUsd: 38.2 },
      { key: "opencode", label: "OpenCode", turns: 60, sessions: 10, tokens: 14_200_000, spendUsd: 12.5 },
    ],
    errors: [
      { code: "rate_limited", count: 9, lastSeenAt: minutesAgo(42) },
      { code: "provider_timeout", count: 5, lastSeenAt: minutesAgo(130) },
    ],
  };
}

async function openApp(urlPath, { whoami, respond, width = 1440, dark = false } = {}) {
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
  const data = modelsData(whoami.role ?? "member");
  data["/api/auth/whoami"] = whoami;
  data["/api/auth/me"] = {
    ...data["/api/auth/me"],
    userId: whoami.userId ?? "u-1",
    name: "Alice Chen",
    role: whoami.role ?? "member",
    signedIn: true,
    onboardedAt: "2026-12-01T00:00:00Z",
    activeWorkspaceId: whoami.workspaceId,
    workspaces: [{ id: whoami.workspaceId, name: "Core Engineering", role: whoami.role ?? "member", kind: whoami.workspaceKind ?? "personal" }],
  };
  data["/api/auth/providers"] = { localMode: false, github: true, google: false };
  data["/api/machines/config"] = { enabled: false };
  data["/api/preferences"] = { themeMode: dark ? "dark" : "light" };

  await context.routeWebSocket("**/*", (s) => s.close());
  await context.route("**/*", async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    if (url.hostname !== "fixture.invalid") return route.abort();
    if (url.pathname === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (url.pathname === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (!url.pathname.startsWith("/api/")) {
      return route.fulfill({
        contentType: "text/html",
        body: `<!doctype html><html class="${dark ? "dark" : ""}"><head><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="stylesheet" href="/app.css"></head><body class="bg-panel"><div id="root"></div><script type="module" src="/fixture.js"></script></body></html>`,
      });
    }
    asked.push(url.pathname + url.search);
    if (respond) {
      const custom = await respond(url, data, req);
      if (custom) return route.fulfill(custom);
    }
    if (url.pathname === "/api/admin/usage-overview") {
      const scope = url.searchParams.get("scope") || "workspace";
      const range = url.searchParams.get("range") || "30d";
      return route.fulfill({ json: makeUsageOverview(scope, range) });
    }
    if (url.pathname in data) return route.fulfill({ json: data[url.pathname] });
    return route.fulfill({ json: [] });
  });
  await page.goto(`https://fixture.invalid${urlPath}`);
  return { page, data, errors, asked, close: () => context.close() };
}

describe.skipIf(!hasChromium())("Admin visibility & real Usage Overview (TON-601)", () => {
  test("1-person personal non-operator user does not see Admin in account menu and is gated on /admin", async () => {
    const soloWho = { kind: "user", userId: "u-solo", workspaceId: "ws-solo", role: "owner", operator: false, workspaceKind: "personal", workspaceMemberCount: 1 };
    const t = await openApp("/new", { whoami: soloWho });
    try {
      await t.page.locator('[data-slot="sidebar-account-footer"] button').first().click();
      await t.page.locator('[data-slot="sidebar-account-menu"]').waitFor();
      const menuText = await t.page.locator('[data-slot="sidebar-account-menu"]').innerText();
      expect(menuText).toContain("Settings");
      expect(menuText).toContain("Usage");
      expect(menuText).not.toContain("Admin");
      expect(t.errors).toEqual([]);
    } finally {
      await t.close();
    }

    const gated = await openApp("/admin/overview", { whoami: soloWho });
    try {
      await gated.page.getByText("Admin access required").waitFor();
      expect(gated.asked.filter((p) => p.startsWith("/api/admin/usage-overview"))).toEqual([]);
      expect(gated.errors).toEqual([]);
    } finally {
      await gated.close();
    }
  }, 30_000);

  test("team workspace admin sees workspace Admin pages only, no operator pages, no All workspaces toggle", async () => {
    const wsAdmin = { kind: "user", userId: "u-admin", workspaceId: "ws-team", role: "admin", operator: false, workspaceKind: "team", workspaceMemberCount: 5 };
    const t = await openApp("/admin/overview", { whoami: wsAdmin });
    try {
      await t.page.getByText("Usage by person").waitFor();
      await t.page.getByText("Alice Chen").waitFor();
      const aside = await t.page.locator("aside").innerText();
      expect(aside).toContain("Overview");
      expect(aside).toContain("Executions");
      expect(aside).toContain("Billing");
      expect(aside).toContain("Permissions");
      expect(aside).not.toContain("Cloud providers");
      expect(aside).not.toContain("Updates");
      expect(aside).not.toContain("Machines");
      expect(aside).not.toContain("Infrastructure");
      expect(await t.page.getByRole("tab", { name: "All workspaces" }).count()).toBe(0);
      const body = await t.page.locator("body").innerText();
      expect(body).not.toContain("Awake machines");
      expect(body).not.toContain("Prebuild hit rate");
      expect(body).not.toContain("Checkpoints");
      expect(t.asked.some((p) => p.includes("/api/admin/usage-overview") && p.includes("scope=workspace"))).toBe(true);
      expect(t.errors).toEqual([]);
    } finally {
      await t.close();
    }

    const blockedCloud = await openApp("/admin/cloud", { whoami: wsAdmin });
    try {
      await blockedCloud.page.getByText("Operator access required").waitFor();
      expect(blockedCloud.errors).toEqual([]);
    } finally {
      await blockedCloud.close();
    }
  }, 30_000);

  for (const width of [1440, 390]) {
    test(`server operator sees All workspaces | This workspace, real per-person usage and operator pages (${width}px)`, async () => {
      const opWho = { kind: "user", userId: "u-op", workspaceId: "ws-team", role: "owner", operator: true, workspaceKind: "personal", workspaceMemberCount: 1 };
      const t = await openApp("/admin/overview", { whoami: opWho, width });
      try {
        await t.page.getByText("Usage by person").waitFor();
        await t.page.getByText("Clara Park").waitFor();
        await t.page.getByText("Core Engineering").first().waitFor();
        await t.page.getByText("Claude Opus 5.6").waitFor();
        await t.page.getByText("rate_limited").waitFor();
        if (width === 1440) {
          const aside = await t.page.locator("aside").innerText();
          expect(aside).toContain("Cloud providers");
          expect(aside).toContain("Updates");
          expect(aside).not.toContain("Machines");
        }
        await t.page.getByRole("tab", { name: "This workspace" }).click();
        await t.page.waitForFunction(() => !document.body.innerText.includes("Clara Park"));
        await t.page.getByRole("tab", { name: "7d" }).click();
        await t.page.waitForTimeout(200);
        expect(t.asked.some((p) => p.includes("range=7d") && p.includes("scope=workspace"))).toBe(true);
        expect(await t.page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
        expect(t.errors).toEqual([]);
      } finally {
        await t.close();
      }
    }, 30_000);
  }

  test("demotion, 403 refusal, 503 unavailable state, and /admin index gate work cleanly", async () => {
    const wsAdmin = { kind: "user", userId: "u-1", workspaceId: "ws-1", role: "admin", operator: false, workspaceKind: "team", workspaceMemberCount: 5 };
    const wsMember = { ...wsAdmin, role: "member" };

    // 1. Direct /admin visit by member shows no admin nav links on both 1440 and 390.
    for (const width of [1440, 390]) {
      const gated = await openApp("/admin", { whoami: wsMember, width });
      try {
        await gated.page.getByText("Admin access required").waitFor();
        expect(await gated.page.locator('a[href*="/admin/"]').count()).toBe(0);
        expect(gated.asked.filter((p) => p.startsWith("/api/admin/usage-overview"))).toEqual([]);
      } finally {
        await gated.close();
      }
    }

    // 2. Role demotion via auth/me recheck clears cached & in-flight people immediately.
    const wait7d = Promise.withResolvers();
    let denied = false;
    const t = await openApp("/admin/overview", {
      whoami: wsAdmin,
      respond: async (url) => {
        if (url.pathname !== "/api/admin/usage-overview") return;
        if (denied) return { status: 403, json: { code: "forbidden", message: "admin access required" } };
        if (url.searchParams.get("range") === "7d") {
          const j = makeUsageOverview("workspace", "7d");
          j.people[1].name = "Delayed Name";
          await wait7d.promise;
          return { json: j };
        }
      },
    });
    try {
      await t.page.getByText("Ben Rivera").waitFor();
      await t.page.getByRole("tab", { name: "7d", exact: true }).click();
      await t.page.waitForTimeout(100);
      denied = true;
      t.data["/api/auth/whoami"] = wsMember;
      Object.assign(t.data["/api/auth/me"], {
        role: "member",
        workspaces: [{ id: "ws-1", name: "Core Engineering", role: "member", kind: "team" }],
      });
      const meReply = t.page.waitForResponse((r) => r.url().includes("/api/auth/me"));
      await t.page.evaluate(() => window.dispatchEvent(new StorageEvent("storage", { key: "ton618.activeWorkspaceId" })));
      await (await meReply).finished();
      wait7d.resolve();
      await t.page.getByText("Admin access required").waitFor();
      const body = await t.page.locator("body").innerText();
      expect(body).not.toContain("Ben Rivera");
      expect(body).not.toContain("Delayed Name");
    } finally {
      wait7d.resolve();
      await t.close();
    }

    // 3. 503 error shows distinct unavailable state with Try again (never "No failed turns").
    const failed = await openApp("/admin/overview", {
      whoami: wsAdmin,
      respond: (url) =>
        url.pathname === "/api/admin/usage-overview"
          ? { status: 503, json: { code: "server_error", message: "report unavailable" } }
          : undefined,
    });
    try {
      await failed.page.getByText("Usage overview unavailable").waitFor();
      const body = await failed.page.locator("body").innerText();
      expect(body).toContain("report unavailable");
      expect(body).not.toContain("No failed turns in this range.");
      expect(await failed.page.getByRole("button", { name: "Try again" }).count()).toBe(1);
    } finally {
      await failed.close();
    }

    // 4. Cross-page 403 on Executions retires cached Overview immediately on return.
    let runsDenied = false;
    const cross = await openApp("/admin/overview", {
      whoami: wsAdmin,
      respond: (url) => {
        if (runsDenied && (url.pathname === "/api/admin/runs" || url.pathname === "/api/admin/usage-overview")) {
          return { status: 403, json: { code: "forbidden", message: "admin access required" } };
        }
      },
    });
    try {
      await cross.page.getByText("Ben Rivera").waitFor();
      runsDenied = true;
      cross.data["/api/auth/whoami"] = wsMember;
      const refused = cross.page.waitForResponse((r) => new URL(r.url()).pathname === "/api/admin/runs" && r.status() === 403);
      await cross.page.locator('aside a[href="/admin/runs"]').click();
      await (await refused).finished();
      await cross.page.getByText("Admin access required").waitFor();
      await cross.page.goBack();
      await cross.page.getByText("Admin access required").waitFor();
      expect((await cross.page.locator("body").innerText()).includes("Ben Rivera")).toBe(false);
    } finally {
      await cross.close();
    }
  }, 30_000);
});
