// Shared setup for the TON-335 chat motion browser tests: builds the transcript fixture with
// Bun, compiles the web app's real Tailwind stylesheet (no Vite, no server), and mounts the page
// with fixture-only HTTP.
import { existsSync, readFileSync } from "node:fs";
import { createRequire } from "node:module";
import path from "node:path";
import { chromium } from "playwright";

const ROOT = path.resolve(import.meta.dir, "..");

export function hasChromium() {
  try {
    return existsSync(chromium.executablePath());
  } catch {
    return false;
  }
}

/**
 * `profiling` builds with React's profiling renderer: the normal production one never calls
 * `<Profiler onRender>`, so a render counter there stays at zero whatever happens.
 */
export async function buildFixture(fixture = "packages/views/thread/__tests__/chat-motion.fixture.tsx", { profiling = false } = {}) {
  const entry = path.join(ROOT, fixture);
  const out = await Bun.build({
    entrypoints: [entry],
    target: "browser",
    format: "esm",
    define: { "process.env.NODE_ENV": '"production"' },
    plugins: profiling ? [{
      name: "react-profiling",
      setup(build) {
        build.onResolve({ filter: /^react-dom\/client$/ }, ({ importer }) => ({ path: Bun.resolveSync("react-dom/profiling", path.dirname(importer)) }));
      },
    }] : [],
  });
  if (!out.success) throw new AggregateError(out.logs);
  return out.outputs.find((file) => file.path.endsWith(".js")).text();
}

/** The app stylesheet, compiled the way the web build does it (Tailwind scans the same sources). */
export async function buildAppCss() {
  const req = createRequire(path.join(ROOT, "apps/web/package.json"));
  const twVite = req.resolve("@tailwindcss/vite");
  const twReq = createRequire(twVite);
  const { compile } = await import(twReq.resolve("@tailwindcss/node"));
  const { Scanner } = await import(twReq.resolve("@tailwindcss/oxide"));
  const base = path.join(ROOT, "apps/web/src");
  const compiler = await compile(readFileSync(path.join(base, "styles.css"), "utf8"), { base, onDependency: () => {} });
  const scanner = new Scanner({ sources: compiler.sources.map((s) => ({ base: s.base, pattern: s.pattern, negated: s.negated })) });
  return compiler.build(scanner.scan());
}

export async function mountChat(browser, { script, css, width = 1440, height = 900, reducedMotion = "no-preference", onSend, onSteer, onHistory }) {
  // One context per mount, so a second tab shares this origin's IndexedDB and mocked routes.
  const context = await browser.newContext({ viewport: { width, height }, reducedMotion });
  const page = await context.newPage();
  page.setDefaultTimeout(4000);
  // Closing the page closes its context (and any second tab); a context already gone is fine.
  page.on("close", () => void context.close().catch(() => undefined));
  await context.route("**/*", async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname === "/") {
      return route.fulfill({
        contentType: "text/html",
        body: `<!doctype html><html><head><link rel="stylesheet" href="/app.css"></head><body class="bg-panel"><div id="root"></div><script type="module" src="/fixture.js"></script></body></html>`,
      });
    }
    if (url.pathname === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (url.pathname === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (url.pathname === "/api/auth/me") return route.fulfill({ json: { userId: "u-me", kind: "user", role: "owner", name: "Me" } });
    if (onSend && route.request().method() === "POST" && /\/api\/threads\/[^/]+\/turns$/.test(url.pathname)) return onSend(route);
    if (onSteer && route.request().method() === "POST" && /\/api\/threads\/[^/]+\/steer$/.test(url.pathname)) return onSteer(route);
    if (onHistory && url.pathname.endsWith("/history")) return onHistory(route, url.searchParams);
    return route.fulfill({ json: url.pathname.endsWith("s") ? [] : {} });
  });
  await page.goto("https://fixture.invalid/");
  await page.waitForFunction(() => Boolean(window.fixture));
  return page;
}

export const NOW = Date.parse("2026-12-21T10:00:00Z");
export const iso = (msAgo) => new Date(Date.now() - msAgo).toISOString();

export function turn(id, msg, patch = {}) {
  return {
    id,
    threadId: "cap-1",
    userMessage: msg,
    senderUserId: "u-me",
    harness: "claude-code",
    modelKey: "claude-opus-5-5",
    routeId: "r1",
    status: "completed",
    startedAt: iso(600_000),
    completedAt: iso(590_000),
    ...patch,
  };
}

export const text = (turnId, seqNo, content, patch = {}) => ({
  id: `tx-${turnId}-${seqNo}`, turnId, seq: seqNo, kind: "text", content, createdAt: iso(1000), updatedAt: iso(1000), ...patch,
});

export const shell = (turnId, seqNo, command, status = "completed") => ({
  id: `sh-${turnId}-${seqNo}`, callId: `c-${turnId}-${seqNo}`, turnId, seq: seqNo, kind: "tool_call",
  toolName: "Bash", category: "shell", toolKind: "shell", input: { command }, output: "ok", status,
  startedAt: iso(2000), createdAt: iso(2000), updatedAt: iso(2000), completedAt: status === "completed" ? iso(1500) : undefined,
});
