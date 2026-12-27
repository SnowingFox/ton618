// Shared setup for the TON-220 pasted chip browser tests: the fixture page with mocked HTTP. The
// clipboard is the headless browser's own, never the computer's.
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";

export const LOG = Array.from({ length: 48 }, (_, i) => `    at frame${i + 1} (worker.ts:${i + 1})`).join("\n");
export const LINE = `{"items":"${"x".repeat(18_000)}"}`;

export async function launchPasteBrowser() {
  if (!hasChromium()) return null;
  const [script, css] = await Promise.all([
    buildFixture("packages/views/composer/__tests__/clipboard-paste.fixture.tsx"),
    buildAppCss(),
  ]);
  const browser = await chromium.launch();
  return { open: (options) => open(browser, script, css, options), close: () => browser.close() };
}

export const until = async (check) => {
  for (let i = 0; i < 130; i += 1) {
    if (await check()) return;
    await Bun.sleep(30);
  }
  throw new Error("timed out");
};

/** Which request a call is: the last path segment, or `withdraw` for a queued message's DELETE. */
function kindOf(method, pathname) {
  if (method === "DELETE" && pathname.includes("/steers/")) return "withdraw";
  return method === "POST" ? pathname.split("/").at(-1) : undefined;
}

async function open(browser, script, css, { width = 1440, height = 900 } = {}) {
  const context = await browser.newContext({
    viewport: { width, height },
    permissions: ["clipboard-read", "clipboard-write"],
  });
  /** Request bodies by kind (`withdraw`: the steer ids), and every URL and console line. */
  const posts = { turns: [], steer: [], edit: [], threads: [], "side-threads": [], withdraw: [] };
  const seen = [];
  /** Answers waiting for the next request of a kind. */
  const planned = {};

  const reply = (kind, body, n) => {
    const now = new Date().toISOString();
    const thread = { id: `th-new-${n}`, harness: "claude-code", modelKey: "m", routeId: "r", effort: "high" };
    if (kind === "steer") return { status: 202, json: { steerId: `st-${n}`, turnId: "turn-live", status: "queued" } };
    if (kind === "withdraw") return { status: 200, json: {} };
    if (kind === "threads") return { status: 201, json: { ...thread, firstMessage: { stored: true } } };
    if (kind === "side-threads") return { status: 201, json: thread };
    return {
      status: 201,
      json: {
        id: `turn-${n}`, threadId: "th-1", userMessage: body?.message, attachments: body?.attachments, harness: "claude-code",
        modelKey: "m", routeId: "r", status: "completed", startedAt: now,
      },
    };
  };

  await context.route("**/*", async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    seen.push(req.url());
    if (url.pathname === "/") {
      return route.fulfill({
        contentType: "text/html",
        body: `<!doctype html><html><head><meta name="viewport" content="width=device-width, initial-scale=1"><link rel="stylesheet" href="/app.css"></head><body><div id="root"></div><script type="module" src="/fixture.js"></script></body></html>`,
      });
    }
    if (url.pathname === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (url.pathname === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    const kind = kindOf(req.method(), url.pathname);
    if (kind && posts[kind]) {
      const body = kind === "withdraw" ? url.pathname.split("/").at(-1) : req.postDataJSON();
      posts[kind].push(body);
      const n = posts[kind].length;
      const plan = planned[kind]?.shift();
      await plan?.released;
      if (plan?.status) {
        const { status, code = "failed" } = plan;
        return route.fulfill({ status, json: { code, error: code, message: code } });
      }
      return route.fulfill(reply(kind, body, n));
    }
    if (url.pathname.endsWith("/skills")) {
      return route.fulfill({ json: [{ name: "paper", description: "", scope: "user", source: "claude", path: "/s/paper" }] });
    }
    return route.fulfill({ json: url.pathname.endsWith("s") ? [] : {} });
  });
  /** The next request of `kind` fails with `status`, or succeeds without one. */
  const answer = (kind, status, code) => {
    (planned[kind] ??= []).push({ status, code });
  };
  /** Like `answer`, but the reply waits until the returned function is called. */
  const hold = (kind, status, code) => {
    const { promise, resolve } = Promise.withResolvers();
    (planned[kind] ??= []).push({ status, code, released: promise });
    return resolve;
  };
  /** A tab of this browser: tabs share storage, requests and planned answers. */
  const tab = async () => {
    const page = await context.newPage();
    page.setDefaultTimeout(5000);
    page.on("console", (m) => seen.push(m.text()));
    await page.goto("https://fixture.invalid/");
    const box = page.locator('[data-slot="composer-card"] textarea');
    await box.waitFor();
    return {
      context, page, posts, seen, box, answer, hold, tab,
      chips: page.locator('[data-slot="composer-card"] [data-slot="pasted-card"]'),
      paste: async (target, text) => {
        await page.evaluate((t) => navigator.clipboard.writeText(t), text);
        await target.focus();
        await page.keyboard.press("ControlOrMeta+V");
      },
      send: async () => {
        await box.focus();
        await page.keyboard.press("Enter");
      },
      reload: async () => {
        await page.reload();
        await box.waitFor();
      },
      show: (view) => page.evaluate((v) => window.pasteFixture.show(v), view),
    };
  };
  return tab();
}
