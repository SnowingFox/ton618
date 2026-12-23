import { expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";

// Open the real captain route. Cloud targets deliberately never appear in /targets.
test.skipIf(!hasChromium())("a Cloud captain can browse, filter and insert @files from its own checkout", async () => {
  const [script, css] = await Promise.all([
    buildFixture("packages/views/workspace-panel/__tests__/thread-tabs.fixture.tsx"), buildAppCss(),
  ]);
  const browser = await chromium.launch();
  try {
    const page = await browser.newPage();
    page.setDefaultTimeout(5000);
    const at = new Date().toISOString();
    const thread = {
      id: "atlas", title: "Atlas", code: "TH-1", isCaptain: true, workspaceId: "ws", runOn: "cloud",
      targetId: "cloud", cwd: "/workspace", worktreePath: "/workspace/atlas", harness: "claude-code",
      modelKey: "m", routeId: "r", status: "idle", createdAt: at, updatedAt: at, lastActivityAt: at,
    };
    const queries = [];
    await page.routeWebSocket(/.*/, () => {});
    await page.route("**/*", (route) => {
      const { pathname: path, searchParams } = new URL(route.request().url());
      if (path === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
      if (path === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
      if (!path.startsWith("/api/")) return route.fulfill({ contentType: "text/html", body:
        '<!doctype html><link rel="stylesheet" href="/app.css"><div id="root"></div><script type="module" src="/fixture.js"></script>' });
      if (path === "/api/auth/me") return route.fulfill({ json: { userId: "me", role: "owner", kind: "user" } });
      if (path.endsWith("/git")) return route.fulfill({ json: { files: [], diffs: [], isRepo: true } });
      if (path === "/api/threads/atlas") return route.fulfill({ json: { thread, turns: [], blocks: [], latestSeq: 0 } });
      if (path === "/api/threads" || path === "/api/captains") return route.fulfill({ json: [thread] });
      if (path === "/api/fleet/summary") return route.fulfill({ json: { captains: [thread], threads: [] } });
      if (path === "/api/targets/cloud/files") {
        queries.push(Object.fromEntries(searchParams));
        const q = searchParams.get("q") ?? "";
        if (q === "sleep") return route.fulfill({ status: 409, json: { code: "sandbox_not_running", message: "Stopped" } });
        return route.fulfill({ json: ["README.md", "src/index.ts"].filter((f) => f.includes(q)).map((path) => ({ path, name: path.split("/").at(-1), isDir: false })) });
      }
      return path.endsWith("s") ? route.fulfill({ json: [] }) : route.fulfill({ status: 404, json: { code: "not_found", message: "Not found" } });
    });
    await page.goto("https://fixture.invalid/captains/atlas");
    const box = page.locator('[data-slot="composer-card"] textarea');
    const menu = page.locator('[data-slot="composer-mention-menu"]');
    await page.getByText("No messages in this thread yet.", { exact: false }).waitFor();
    await box.click();
    await page.keyboard.type("@");
    await menu.getByText("Files", { exact: true }).click();
    await menu.getByText("README.md").waitFor();
    expect(queries.at(-1)).toEqual({ threadId: "atlas", cwd: "/workspace/atlas", limit: "40" });
    await page.keyboard.type("index");
    await menu.getByText("index.ts").waitFor();
    expect(queries.at(-1)?.q).toBe("index");
    await menu.getByText("index.ts").click();
    expect(await box.inputValue()).toContain("index.ts");
    await box.fill("@file:none");
    await menu.getByText("No files found.").waitFor();
    await box.fill("@file:sleep");
    await menu.getByText(/Workspace asleep/).waitFor();
    expect(await menu.innerText()).not.toContain("No files found");
  } finally {
    await browser.close();
  }
}, 35_000);
