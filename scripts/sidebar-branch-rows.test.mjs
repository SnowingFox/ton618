import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, hasChromium } from "./chat-motion-browser.mjs";
import { openPage } from "./projects-page-data.mjs";

// The branch rows of the sidebar name the branch and nothing about its pull request (TON-533, the owner). The real app with
// invented threads, no live API.
let script, css, browser;
beforeAll(async () => {
  if (!hasChromium()) return;
  const app = await Bun.build({
    entrypoints: ["./packages/views/web-app.tsx"], target: "browser", format: "esm", define: { "process.env.NODE_ENV": '"production"' },
    plugins: [{ name: "real app", setup(build) {
      build.onLoad({ filter: /\/views\/web-app\.tsx$/ }, async ({ path }) => ({ loader: "tsx", contents: `${await Bun.file(path).text()}\nimport { createRoot } from "react-dom/client"; createRoot(document.getElementById("root")).render(<Ton618WebApp apiBaseUrl={location.origin} wsBaseUrl="wss://fixture.invalid" />);` }));
    } }],
  });
  if (!app.success) throw new AggregateError(app.logs);
  script = await app.outputs.find((file) => file.path.endsWith(".js")).text();
  css = await buildAppCss();
  browser = await chromium.launch();
}, 180_000);
afterAll(() => browser?.close());

const SHOTS = process.env.SIDEBAR_SHOTS; // a folder for pictures
const now = new Date().toISOString();
const user = { userId: "a", name: "Al", kind: "user", role: "admin", onboardedAt: "2026-12-01", activeWorkspaceId: "ws", workspaces: [{ id: "ws", role: "admin", name: "Workshop", kind: "team" }] };
const project = { id: "p", name: "Notes", targetId: "mac", cwd: "/w/notes", repoUrl: "https://github.com/acme/notes.git", defaultBranch: "main", createdAt: now, updatedAt: now, sortOrder: 1, locations: [], folders: [], runsOn: { anyDevice: true, cloud: true, machines: false } };
const thread = (id, title, branch) => ({ id, code: `TH-${id}`, title, branch, projectId: "p", createdAt: now, updatedAt: now, lastActivityAt: now, workspaceId: "ws", targetId: "mac", modelKey: "m", routeId: "r", harness: "claude-code", cwd: "/w/notes", createdByUserId: "a", status: "idle", permissionMode: "default" });
const threads = [thread("1", "Larger type for long answers", "design/reading"), thread("2", "Import from a file", "feat/import")];
const pr = { number: 483, repo: "notes", url: "https://github.com/acme/notes/pull/483", title: "Larger type", state: "open", headBranch: "design/reading", checksState: "success" };

async function open({ width = 1440, dark = false } = {}) {
  const asked = [];
  const t = await openPage(browser, {
    script, css, width, dark, path: "/",
    data: {
      "/api/auth/whoami": user, "/api/auth/me": user, "/api/auth/providers": { localMode: false }, "/api/workspaces": user.workspaces,
      "/api/bootstrap": { user: { id: "a" }, workspace: user.workspaces[0] }, "/api/projects": [project], "/api/threads": threads,
      "/api/preferences": { themeMode: dark ? "dark" : "light", codeFontSize: 13, diffView: "unified", diffColors: "red-green", bgEffect: "none", enterToSend: true },
      "/api/cloud": { enabled: true, sizes: [], limits: {} }, "/api/fleet/summary": { threads: [], captains: [], totalThreads: 0, workingCount: 0 },
      "/api/targets": [{ id: "mac", nodeId: "n", kind: "local", status: "online", name: "Studio Mac", defaultCwd: "/w", isDefault: true }],
    },
    onRequest: async ({ path }) => {
      if (!/\/prs$/.test(path)) return undefined;
      asked.push(path);
      return { json: { pullRequests: [pr] } };
    },
  });
  if (width < 700) await t.page.getByRole("button", { name: "Open menu" }).first().click();
  return { ...t, asked, rows: t.page.locator('[data-slot="sidebar-branch-group"]:visible') };
}

describe.skipIf(!SHOTS || !hasChromium())("pictures", () => {
  for (const [width, dark] of [[1440, false], [1440, true], [390, false], [390, true]])
    test(`sidebar ${width} ${dark ? "dark" : "light"}`, async () => {
      const t = await open({ width, dark });
      await t.rows.first().waitFor();
      await t.page.waitForTimeout(900);
      await t.page.screenshot({ path: `${SHOTS}/sidebar-${width}-${dark ? "dark" : "light"}.png` });
      await t.close();
    }, 30_000);
});

describe.skipIf(!hasChromium())("the sidebar's branch rows", () => {
  test("show the branch and its threads, and nothing about a pull request", async () => {
    const t = await open();
    await t.rows.first().waitFor();
    await t.page.waitForTimeout(700); // longer than an answer about pull requests takes here
    expect(await t.rows.count()).toBe(2);
    const row = t.page.locator('[data-branch="design/reading"]');
    expect((await row.innerText()).split("\n").filter(Boolean).slice(0, 2)).toEqual(["design/reading", "Larger type for long answers"]);
    expect(await t.rows.locator('[data-slot="pr-badge"], a[href*="/pull/"]').count()).toBe(0);
    expect(await t.rows.getByText("#483").count()).toBe(0);
    expect(t.asked).toEqual([]); // nobody needs them for the sidebar any more
    expect(t.errors).toEqual([]);
    await t.close();
  }, 30_000);
});
