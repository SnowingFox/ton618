// Invented numbers for Settings > Usage in a real browser (TON-536), on the app's own routes.
import { readFileSync } from "node:fs";

const FONTS = new URL("../packages/ui/assets/fonts/", import.meta.url);
const DAY = 86_400_000;
const at = (min) => new Date(Date.now() - min * 60_000).toISOString();
const local = (d) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
const daysAgo = (n) => local(new Date(Date.now() - n * DAY));
// How busy each of 30 days was, the last one is today.
const BUSY = [4, 6, 5, 8, 3, 2, 9, 12, 11, 10, 15, 4, 3, 17, 20, 18, 15, 23, 8, 6, 24, 27, 25, 22, 32, 11, 9, 30, 35, 26];
const RAN = [0, 1, 2, 0, 0, 3, 5, 4, 0, 1, 2, 0, 0, 5, 8, 7, 2, 10, 0, 1, 11, 10, 8, 4, 13, 3, 0, 11, 16, 12];
const share = (total, parts) => parts.map((p) => Math.round(total * p));

const MODELS = [
  ["claude-opus-5-6", "Claude Opus 5.6", 612e6, 231.1, 702, 61], ["gpt-6.3-astra", "GPT-6.3 Astra", 318e6, 96.4, 351, 40],
  ["deepseek-v4.1-flash", "DeepSeek V4.1 Flash", 240e6, 51.7, 214, 22], ["glm-5.2", "GLM 5.2", 70e6, 33.4, 51, 9],
];
const TITLES = ["Fix the checkout test", "Nightly import", "Landing page", "Upgrade to Node 24", "Search is slow", "Emails in dark mode"];
const PROJECT_OF = ["api", "api", "web", "web", "api", "web"];
const thread = (i) => ({ threadId: `th-${i}`, threadCode: `TH-${i}`, threadTitle: TITLES[i], projectId: PROJECT_OF[i] });
const harness = (key, label, tokens, turns, sessions, costUsd) => ({ key, label, tokens, inputTokens: 0, outputTokens: 0, cacheTokens: 0, turns, sessions, costUsd });

const sumBusy = BUSY.reduce((a, b) => a + b, 0);
const daily = BUSY.map((b, i) => ({ day: daysAgo(29 - i), totalTokens: Math.round((1.24e9 * b) / sumBusy), inputTokens: 0, outputTokens: 0, cacheTokens: 0, costUsd: (412.6 * b) / sumBusy, turns: Math.round((1318 * b) / sumBusy), intensity: Math.ceil((b / 35) * 4) }));
export const TURNS = Array.from({ length: 46 }, (_, i) => {
  const [model] = MODELS[i % 4];
  return { turnId: `t${i}`, threadId: `th-${i % 6}`, threadTitle: TITLES[i % 6], harness: i % 4 === 1 ? "codex" : "claude-code", model, inputTokens: 12_400 + i * 90, outputTokens: 3_100 + i * 40, cacheReadTokens: 820_000 - i * 9_000, cacheWriteTokens: 41_000, reasoningTokens: 900, totalTokens: 877_400 - i * 8_870, costUsd: 0.92 - i * 0.012, durationMs: 64_000 + i * 7_000, createdAt: at(18 + i * 47) };
});
export const USAGE = {
  range: "30d",
  totals: { totalTokens: 1.24e9, inputTokens: 71e6, outputTokens: 34e6, cacheReadTokens: 1.06e9, cacheWriteTokens: 66e6, reasoningTokens: 9e6, totalCostUsd: 412.6, turnCount: 1318, threadCount: 118 },
  byHarness: [harness("claude-code", "Claude Code", 852e6, 916, 74, 282.8), harness("codex", "Codex", 318e6, 351, 40, 96.4), harness("opencode", "OpenCode", 70e6, 51, 4, 33.4)],
  byModel: MODELS.map(([key, label, tokens, costUsd, turns, sessions]) => harness(key, label, tokens, turns, sessions, costUsd)),
  byMember: [harness("u-me", "Lee Park", 868e6, 923, 74, 288.82), harness("noa", "Noa Weiss", 372e6, 395, 44, 123.78)],
  daily, turns: TURNS,
};
const metrics = (billedMicros, estApiMicros, tokens) => ({ billedMicros, estApiMicros, tokens });
const buckets = BUSY.map((b, i) => ({ start: new Date(Date.now() - (29 - i) * DAY).toISOString(), ...metrics(Math.round((33.4e6 * b) / sumBusy), Math.round((379.2e6 * b) / sumBusy), Math.round((1.24e9 * b) / sumBusy)) }));
const series = (key, label, part) => ({ key, label, totals: metrics(33.4e6 * part, 379.2e6 * part, 1.24e9 * part), billed: buckets.map((b) => b.billedMicros * part), estApi: buckets.map((b) => b.estApiMicros * part), tokens: buckets.map((b) => b.tokens * part) });
export const SUMMARY = {
  from: at(43_200), to: at(0), bucket: "day", source: "all", timeZone: "UTC", planId: "pro", planName: "Pro", period: { start: at(21_600), end: at(-21_600), daysLeft: 15 },
  allowances: [
    { key: "credits", unit: "micros", label: "Workspace credits", remaining: 87.4e6, total: 120e6, fractionLeft: 0.73, resetsAt: "2097-01-11T00:00:00Z", runsOutFirst: true, includedRemaining: 67.4e6, balanceMicros: 20e6 },
    { key: "machine_minutes", unit: "minutes", label: "Machine minutes", remaining: 8220, total: 12_000, fractionLeft: 0.685, resetsAt: "2097-01-11T00:00:00Z", runsOutFirst: false },
  ],
  totals: { ...metrics(33.4e6, 379.2e6, 1.24e9), modelBilledMicros: 29.1e6, machineBilledMicros: 4.3e6, promptTokens: 1.197e9, cacheReadTokens: 1.06e9, cacheReadShare: 0.88, unpricedTokens: 0, unpricedModels: [] },
  buckets,
  splits: { model: MODELS.map(([key, label], i) => series(key, label, [0.49, 0.26, 0.19, 0.06][i])), member: [series("u-me", "Lee Park", 0.7), series("noa", "Noa Weiss", 0.3)], private: [series("project", "Project work", 0.8), series("private", "Private work", 0.2)] },
  cloud: { seconds: 201_600, sandboxes: 41, micros: 0, secondsSeries: [], microsSeries: [], includedSeconds: 0, includedRemaining: 0 },
  cloudPeriod: { from: at(21_600), to: at(-21_600), seconds: 113_400, unitSeconds: 226_800, freeUnitSeconds: 0, planUnitSeconds: 226_800, paidUnitSeconds: 0, threads: [{ ...thread(2), seconds: 61_200, unitSeconds: 122_400 }, { ...thread(0), seconds: 37_800, unitSeconds: 75_600 }, { seconds: 14_400, unitSeconds: 28_800 }] },
};
const box = (i, patch = {}) => ({ id: `sbx_${i}`, ...thread(i), memoryMb: 4096, state: "running", working: i === 0, since: at(12), used: true, useCount: 3, failure: 0, savesFirst: true, ...patch });
export const MEMORY = { usedMb: 8192, allowedMb: 204_800, running: 2, allowedRunning: 16, sandboxes: [box(0), box(1), box(2, { state: "paused", working: false, keepUntil: "2096-12-30T10:00:00Z" })] };
const sumRan = RAN.reduce((a, b) => a + b, 0);
const SECONDS = [2520, 1080, 4320, 2100, 1500, 900];
export const SANDBOX_USAGE = {
  from: at(43_200), to: at(0), seconds: 113_400, unitSeconds: 226_800, planUnitSeconds: 190_000, freeUnitSeconds: 36_800, paidUnitSeconds: 0, started: 38, peakMemoryMb: 24_576, micros: 4_310_000,
  days: RAN.map((r, i) => ({ date: daysAgo(29 - i), seconds: Math.round((113_400 * r) / sumRan), sandboxes: Math.ceil(r / 3) })),
  threads: [...SECONDS.map((seconds, i) => ({ ...thread(i), seconds, unitSeconds: seconds * 2, sandboxes: 1 + (i % 3), micros: seconds * 40, lastSandboxId: `sbx_${i}` })).sort((a, b) => b.seconds - a.seconds), { seconds: 101_000, unitSeconds: 202_000, sandboxes: 22, micros: 3_800_000 }],
  sizes: [{ vcpu: 2, memoryMb: 4096, seconds: 98_000, sandboxes: 31 }, { vcpu: 8, memoryMb: 16_384, seconds: 15_400, sandboxes: 7 }],
  memory: Array.from({ length: 100 }, (_, i) => ({ at: at((100 - i) * 432), usedMb: [0, 4096, 8192, 4096, 24_576, 0, 0, 8192][Math.floor(i / 4) % 8] })),
};
export const PROVIDER = { id: "agent37", label: "Agent37", available: true, pause: true, metrics: false, logs: false };
export const CONFIG = { enabled: true, provider: PROVIDER, sizes: [{ id: "small", label: "Small", vcpu: 2, memoryMb: 4096, diskMb: 20_480 }, { id: "large", label: "Large", vcpu: 8, memoryMb: 16_384, diskMb: 20_480 }], defaultSize: "small", limits: {}, running: 2, services: [], canSetDefaultSize: true, crewPerSandbox: 3, maxCrewPerSandbox: 5 };
export const sandbox = (i, patch = {}) => ({ id: `sbx_${i}`, kind: "thread", threadId: `th-${i % 6}`, thread: { id: `th-${i % 6}`, code: `TH-${i % 6}`, title: TITLES[i % 6] }, provider: "agent37", requestId: `req_${i}`, size: i % 5 ? "small" : "large", vcpu: i % 5 ? 2 : 8, memoryMb: i % 5 ? 4096 : 16_384, state: "killed", display: "ended", requestedAt: at(90 + i * 500), startedAt: at(89 + i * 500), lastRunningAt: at(60 + i * 500), endedAt: at(40 + i * 500), endReason: "user", runSeconds: (12 + i * 3) * 60, ...patch });
const QUOTAS = [
  { id: "q1", provider: "claude", harness: "claude-code", authState: "subscription", planType: "max", updatedAt: at(3), windows: [{ id: "5h", label: "5h", leftPercent: 72, usedPercent: 28, resetsAt: at(-120) }, { id: "7d", label: "7d", leftPercent: 54, usedPercent: 46, resetsAt: at(-5000) }] },
];
const plan = { id: "pro", name: "Pro", monthlyPriceMicros: 100e6, includedMachineMinutes: 12_000, includedModelMicros: 100e6, memoryCapGb: 200, maxSize: "", apiRpm: 30, sortOrder: 2 };

/** What the server answers on GET. */
export const ANSWERS = {
  "/api/auth/me": { userId: "u-me", kind: "user", role: "owner", name: "Lee Park", workspaceId: "ws", activeWorkspaceId: "ws" },
  "/api/workspaces": [{ id: "ws", name: "Acme" }],
  "/api/projects": [{ id: "api", name: "orders-api" }, { id: "web", name: "web" }],
  "/api/usage": USAGE, "/api/usage/summary": SUMMARY, "/api/usage/sandboxes": SANDBOX_USAGE,
  "/api/cloud": CONFIG, "/api/cloud/memory": MEMORY,
  "/api/cloud/sandboxes": { sandboxes: [sandbox(0, { state: "running", display: "running", busy: true, endedAt: undefined, endReason: undefined }), sandbox(2, { state: "paused", display: "paused", pausedAt: at(300), endedAt: undefined, endReason: undefined }), ...[6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17].map((i) => sandbox(i))] },
  "/api/quotas": QUOTAS,
  "/api/models": MODELS.map(([key, name]) => ({ id: key, key, name, routeKind: "subscription", routeId: "r", maker: "a", provider: "a", harnesses: ["claude-code"], providerModelId: key, efforts: [] })),
  "/api/billing/account": { workspaceId: "ws", planId: "pro", plan, periodStart: at(21_600), periodEnd: at(-21_600), balanceMicros: 20e6, modelMicrosIncluded: 100e6, modelMicrosUsed: 32.6e6, billingEnforced: true, outOfCredits: false, outOfCreditsPolicy: "block", officialRoutes: true, checkout: "stripe" },
  "/api/preferences": { themeMode: "light" },
};

/** Opens an address of the app on these answers. Setting one to null makes it a 404, a function gets the route. */
export async function openUsage(browser, { script, css }, address, { answers = {}, width = 1440, height = 900, dark = false, scale = 1, touch = width < 640, timezoneId } = {}) {
  const context = await browser.newContext({ serviceWorkers: "block", viewport: { width, height }, deviceScaleFactor: scale, hasTouch: touch, reducedMotion: "reduce", timezoneId });
  const data = { ...ANSWERS, ...(dark && { "/api/preferences": { themeMode: "dark" } }), ...answers };
  const asked = [], posts = [], errors = [];
  await context.routeWebSocket(/.*/, () => undefined);
  await context.route("**/*", async (route) => {
    const request = route.request(), url = new URL(request.url()), p = url.pathname;
    if (url.hostname !== "fixture.invalid") return route.abort();
    if (p === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (p === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (p.endsWith(".woff2")) return route.fulfill({ contentType: "font/woff2", body: readFileSync(new URL(p.split("/").at(-1), FONTS)) });
    if (!p.startsWith("/api/")) return route.fulfill({ contentType: "text/html", body: `<!doctype html><html class="${dark ? "dark" : ""}"><head><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="stylesheet" href="/app.css"></head><body class="bg-panel"><div id="root"></div><script type="module" src="/fixture.js"></script></body></html>` });
    if (request.method() !== "GET") {
      posts.push([p, request.postDataJSON()]);
      return route.fulfill({ json: {} });
    }
    asked.push(p + url.search);
    if (typeof data[p] === "function") return data[p](route, url);
    if (data[p]) return route.fulfill({ json: data[p] });
    return p.endsWith("s") && data[p] !== null ? route.fulfill({ json: [] }) : route.fulfill({ status: 404, json: { code: "not_found", error: "not found" } });
  });
  const page = await context.newPage();
  page.setDefaultTimeout(6000);
  page.on("pageerror", (e) => errors.push(e.message));
  await page.goto(`https://fixture.invalid${address}`);
  return { page, data, asked, posts, errors, where: () => { const u = new URL(page.url()); return u.pathname + u.search + u.hash; }, close: () => context.close() };
}
