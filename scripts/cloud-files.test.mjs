import { expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";

// Open the real captain route. Cloud targets deliberately never appear in /targets.
test.skipIf(!hasChromium())(
  "a Cloud captain can browse, filter and insert @files from its own checkout",
  async () => {
    const [script, css] = await Promise.all([
      buildFixture("packages/views/workspace-panel/__tests__/thread-tabs.fixture.tsx"),
      buildAppCss(),
    ]);
    const browser = await chromium.launch();
    try {
      const page = await browser.newPage();
      page.setDefaultTimeout(5000);
      const at = new Date().toISOString();
      const thread = {
        id: "atlas",
        title: "Atlas",
        code: "TH-1",
        isCaptain: true,
        workspaceId: "ws",
        runOn: "cloud",
        targetId: "cloud",
        cwd: "/workspace",
        worktreePath: "/workspace/atlas",
        harness: "claude-code",
        modelKey: "m",
        routeId: "r",
        status: "idle",
        createdAt: at,
        updatedAt: at,
        lastActivityAt: at,
      };
      const queries = [];
      const file = {
        id: "guide",
        name: "release-checklist-with-a-long-file-name.md",
        kind: "file",
        mimeType: "text/markdown",
        path: "release/documentation-for-review/notes/release-checklist-with-a-long-file-name.md",
        sizeBytes: 300,
        version: 1,
      };
      let denied = false;
      await page.routeWebSocket(/.*/, () => {});
      await page.route("**/*", (route) => {
        const { pathname: path, searchParams } = new URL(route.request().url());
        if (path === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
        if (path === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
        if (!path.startsWith("/api/"))
          return route.fulfill({
            contentType: "text/html",
            body: '<!doctype html><link rel="stylesheet" href="/app.css"><div id="root"></div><script type="module" src="/fixture.js"></script>',
          });
        if (path === "/api/auth/me")
          return route.fulfill({ json: { userId: "me", role: "owner", kind: "user" } });
        if (path.endsWith("/git")) return route.fulfill({ json: { files: [], diffs: [], isRepo: true } });
        if (path === "/api/threads/atlas")
          return route.fulfill({ json: { thread, turns: [], blocks: [], latestSeq: 0 } });
        if (path === "/api/threads" || path === "/api/captains") return route.fulfill({ json: [thread] });
        if (path === "/api/fleet/summary")
          return route.fulfill({ json: { captains: [thread], threads: [] } });
        if (path === "/api/drive/atlas/entries") {
          if (denied)
            return route.fulfill({ status: 403, json: { code: "forbidden", message: "Access changed" } });
          return route.fulfill({ json: { entries: [file] } });
        }
        if (path === "/api/drive/atlas/stat") return route.fulfill({ json: { entry: file, versions: [] } });
        if (path.startsWith("/api/drive/atlas/files/"))
          return route.fulfill({
            contentType: "text/markdown",
            body: "# Release\n\n## Notes\n\n```txt\n# Not a heading\n```\n\n## Notes",
          });
        if (path === "/api/targets/cloud/files") {
          queries.push(Object.fromEntries(searchParams));
          const q = searchParams.get("q") ?? "";
          if (q === "sleep")
            return route.fulfill({ status: 409, json: { code: "sandbox_not_running", message: "Stopped" } });
          const files = ["README.md", "src/index.ts"];
          if (searchParams.get("limit") === "5000") {
            for (let i = 1; i <= 180; i++) files.push(`src/file-${i}.ts`);
          }
          return route.fulfill({
            json: files
              .filter((f) => f.includes(q))
              .map((path) => ({ path, name: path.split("/").at(-1), isDir: false })),
          });
        }
        return path.endsWith("s")
          ? route.fulfill({ json: [] })
          : route.fulfill({ status: 404, json: { code: "not_found", message: "Not found" } });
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
      await box.fill("");
      await page.locator('[data-slot="workspace-panel-add"]').click();
      await page.locator('[data-tab="new"] [aria-selected=true]').waitFor();
      await page.locator('[data-slot="panel-home"] [data-page="files"]').click();
      const panel = page.locator('[data-slot="workspace-files-tab"]');
      const repo = panel.getByRole("tree", { name: "Files", exact: true });
      const root = repo.getByRole("treeitem", { name: "src", exact: true });
      await root.focus();
      await page.keyboard.press("ArrowRight");
      // All of them are there, but only the rows in view are drawn (TON-623).
      expect(await repo.evaluate((tree) => tree.offsetHeight / 28)).toBeGreaterThan(180);
      expect(await repo.getByRole("treeitem").count()).toBeLessThan(90);
      expect(await repo.locator('[tabindex="0"]').count()).toBe(1);
      await page.keyboard.press("Tab");
      expect(await repo.evaluate((tree) => tree.contains(document.activeElement))).toBe(false);
      const search = panel.getByRole("textbox", { name: "Search files" });
      await search.fill("release");
      await panel.getByRole("treeitem", { name: file.name }).click();
      const pane = page.locator('[data-slot="drive-preview-pane"]');
      await pane.getByRole("heading", { name: "Release" }).waitFor();
      await pane.evaluate((el) => {
        el.style.width = "300px";
      });
      expect(await pane.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
      const leaf = pane.locator('[aria-current="page"]');
      expect(await leaf.evaluate((el) => el.clientWidth > 40 && el.scrollWidth <= el.clientWidth)).toBe(true);
      await pane.getByRole("button", { name: "Document outline" }).click();
      await page.getByRole("menuitem", { name: "Release" }).waitFor();
      expect(await page.getByRole("menuitem", { name: "Notes" }).count()).toBe(2);
      expect(await page.getByRole("menuitem", { name: "Not a heading" }).count()).toBe(0);
      await page.keyboard.press("Escape");
      // Drive access is lost while the file is open: its next read closes it, and leaves no name behind.
      denied = true;
      await page.locator('[data-tab="files"] [role=tab]').click();
      await page.locator('[data-tab^="drive:"]').waitFor({ state: "detached" });
      expect(await pane.count()).toBe(0);
      expect(await page.locator("body").innerText()).not.toContain("release-checklist");
      await root.waitFor();
    } finally {
      await browser.close();
    }
  },
  180_000,
);
