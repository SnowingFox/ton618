// Mounts the Shell or Desktop tab of a Cloud thread in a real browser, with a server that the test plays (TON-431, TON-583).
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import path from "node:path";
import { chromium } from "playwright";
import { buildAppCss, buildFixture } from "./chat-motion-browser.mjs";

export async function openBrowser() {
  let [script, css] = await Promise.all([buildFixture("packages/views/workspace-panel/__tests__/cloud-shell-tab.fixture.tsx"), buildAppCss()]);
  // The tab loads xterm's own stylesheet with a dynamic import, which the fixture build leaves out.
  css += readFileSync(createRequire(path.resolve(import.meta.dir, "../packages/views/package.json")).resolve("@xterm/xterm/css/xterm.css"), "utf8");
  // The desktop server of a test is on this computer, and the page is not.
  const browser = await chromium.launch({ args: ["--disable-features=LocalNetworkAccessChecks"] });
  return { browser, script, css };
}

/**
 * answers: what each connection gets, one after the other: frames, or a function that gets the connection and what it sends.
 * wake: what the wake request gets. state: what the thread's sandbox is when the page asks.
 */
export async function openTab({ browser, script, css }, { answers = [], wake, width = 720, height = 520, reader = false, query, desktop, clock = false }) {
  const context = await browser.newContext({ viewport: { width, height } });
  const page = await context.newPage();
  if (clock) await page.clock.install({ time: new Date("2026-12-27T12:00:00Z") });
  page.setDefaultTimeout(4000);
  page.on("close", () => void context.close().catch(() => undefined));
  const seen = { sockets: 0, urls: [], typed: [], frames: [], wakes: [], posts: [], state: "paused", down: false };
  if (desktop) await page.addInitScript((url) => { window.desktopServer = url; }, `ws://127.0.0.1:${desktop.port}`);
  // Only the page's own socket: noVNC gets it as it is.
  if (!desktop) await context.routeWebSocket(/.*/, (ws) => {
    seen.urls.push(new URL(ws.url()).searchParams);
    const answer = answers[seen.sockets++] ?? [];
    const say = (frame) => ws.send(frame instanceof Buffer ? frame : JSON.stringify(frame));
    ws.onMessage((data) => {
      if (typeof data === "string") seen.frames.push(JSON.parse(data));
      else seen.typed.push(data.toString());
    });
    if (typeof answer === "function") answer({ say, close: (code = 1011) => ws.close({ code }) });
    else for (const frame of answer) say(frame);
  });
  await context.route("https://fixture.invalid/**", (route) => {
    const { pathname } = new URL(route.request().url());
    if (pathname === "/") return route.fulfill({ contentType: "text/html", body: `<!doctype html><link rel="stylesheet" href="/app.css"><body class="bg-panel"><div id="root"></div><script type="module" src="/fixture.js"></script></body>` });
    if (pathname === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (pathname === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (seen.down) return route.abort();
    if (route.request().method() === "POST") seen.posts.push(pathname);
    if (pathname.endsWith("/sandbox/wake")) {
      seen.wakes.push(route.request().postDataJSON());
      return route.fulfill(wake);
    }
    if (pathname.endsWith("/desktop/start")) return route.fulfill({ json: { ready: true, width: 64, height: 64, viewOnly: false } });
    if (pathname.endsWith("/sandbox")) return route.fulfill({ json: { id: "sbx_1", state: seen.state } });
    return route.fulfill({ json: {} });
  });
  await page.goto(`https://fixture.invalid/${query ?? (reader ? "?reader" : "")}`);
  return { page, seen };
}

/** A desktop as far as noVNC needs one: the greeting of RFB 3.8 without a password, and a screen of 64 x 64. */
export function desktopServer() {
  const screen = [0, 64, 0, 64, 32, 24, 0, 1, 0, 255, 0, 255, 0, 255, 16, 8, 0, 0, 0, 0, 0, 0, 0, 4, ...Buffer.from("test")];
  const server = Bun.serve({
    port: 0,
    hostname: "127.0.0.1",
    fetch(request, self) {
      server.urls.push(new URL(request.url).searchParams);
      return self.upgrade(request, { data: { answers: [[1, 1], [0, 0, 0, 0], screen] }, headers: { "Sec-WebSocket-Protocol": "binary" } }) ? undefined : new Response("", { status: 400 });
    },
    websocket: {
      open(ws) {
        server.opened = (server.opened ?? 0) + 1;
        server.say = (frame) => ws.send(JSON.stringify(frame));
        ws.sendBinary(Buffer.from("RFB 003.008\n"));
      },
      message(ws, data) {
        if (typeof data === "string") return void server.frames.push(JSON.parse(data));
        const next = ws.data.answers.shift();
        if (next) ws.sendBinary(Buffer.from(next));
      },
    },
  });
  server.urls = [];
  server.frames = [];
  return server;
}
