import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";

// The tabs, Files, Drive and the page behind + of the right panel (TON-623), on the real captain
// route in a real browser. HTTP is answered here; sockets stay silent.

let browser;
let script;
let css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture("packages/views/workspace-panel/__tests__/thread-tabs.fixture.tsx"), buildAppCss()]);
  browser = await chromium.launch();
}, 180_000);
afterAll(() => browser?.close());

const at = "2026-12-29T10:00:00Z";
const thread = (id, n, title, patch = {}) => ({
  id, code: `TH-${n}`, title, workspaceId: "ws", targetId: "mac", cwd: "/repo/shop", harness: "claude-code", modelKey: "m", routeId: "r",
  effort: "high", status: "idle", permissionMode: "default", createdByUserId: "u-me", createdAt: at, updatedAt: at, lastActivityAt: at, ...patch,
});
const FILES = ["README.md", "docs/setup.md", "src/cart.ts", "src/index.ts", "src/pay/index.ts", "src/pay/total.ts"];
const drive = (path, kind = "file", patch = {}) => ({
  id: path, path, parentPath: path.split("/").slice(0, -1).join("/"), name: path.split("/").at(-1), kind, sizeBytes: 900, version: 1, createdAt: at, updatedAt: at, mimeType: "text/markdown", ...patch,
});

async function open({ touch = false, width = 1440, height = 900, path = "/captains/cap", files = FILES, canEdit = true, storage, home = null } = {}) {
  const context = await browser.newContext({ viewport: { width, height }, reducedMotion: "reduce", hasTouch: touch, isMobile: touch });
  if (storage) await context.addInitScript((s) => { for (const [k, v] of Object.entries(s)) if (localStorage.getItem(k) === null) localStorage.setItem(k, v); }, storage);
  await context.grantPermissions(["clipboard-read", "clipboard-write"]).catch(() => {});
  const app = { context, requests: [], sent: [], errors: [], refused: false, home, homeRefused: false, saved: {}, hold: null, drive: [drive("reports", "folder"), drive("reports/latency.md", "file", { version: 2 }), drive("reports/old", "folder"), drive("notes.md")] };
  const all = {
    beta: thread("beta", 8, "Beta", { isCaptain: true }),
    cap: thread("cap", 4, "Atlas", { isCaptain: true, ...(canEdit ? {} : { createdByUserId: "someone", captainKind: "workstream" }) }),
    "th-a": thread("th-a", 1, "Checkout release"),
    "th-b": thread("th-b", 2, "Fix uploads"),
  };
  await context.routeWebSocket(/.*/, () => {});
  await context.route("**/*", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const [p, q] = [url.pathname, url.searchParams];
    const json = (body, status = 200) => route.fulfill({ status, json: body });
    if (p === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (p === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (!p.startsWith("/api/")) return route.fulfill({ contentType: "text/html", body: `<!doctype html><meta name="viewport" content="width=device-width"><link rel="stylesheet" href="/app.css"><body class="bg-panel"><div id="root"></div><script type="module" src="/fixture.js"></script></body>` });
    app.requests.push(p + url.search);
    if (p === "/api/auth/me") return json({ userId: "u-me", kind: "user", role: canEdit ? "owner" : "member", name: "Me" });
    if (p === "/api/threads") return json(Object.values(all));
    const id = /^\/api\/threads\/([^/]+)$/.exec(p)?.[1];
    if (id && all[id]) return json({ thread: all[id], latestSeq: 3, totalTurns: 1,
      turns: [{ id: `t-${id}`, threadId: id, userMessage: `Question to ${all[id].title}`, senderUserId: "u-me", harness: "claude-code", modelKey: "m", routeId: "r", status: "completed", startedAt: at, completedAt: at }],
      blocks: [{ id: `b-${id}`, turnId: `t-${id}`, seq: 2, kind: "text", content: "Look at [the total](src/pay/total.ts) first.", createdAt: at, updatedAt: at }] });
    if (p === "/api/targets") return json([{ id: "mac", name: "Studio", kind: "local", status: "online", workspaceId: "ws", defaultCwd: "/repo" }]);
    if (p.endsWith("/git")) return json({ isRepo: true, branch: "main", files: [{ path: "src/cart.ts", status: "modified", additions: 1, deletions: 1 }], diffs: [{ path: "src/cart.ts", status: "modified", additions: 1, deletions: 1, patch: "@@ -1 +1 @@\n-const old = 1;\n+const fresh = 2;\n" }] });
    if (p === "/api/targets/mac/files") return json(files.map((path) => ({ path, name: path.split("/").at(-1), isDir: false })));
    if (p === "/api/targets/mac/file") return json({ path: q.get("path"), content: `text of ${q.get("path")}`, size: 20, binary: false });
    const homeOf = /^\/api\/bots\/([^/]+)\/files?$/.exec(p)?.[1];
    if (homeOf && app.home) {
      if (app.homeRefused) return json({ code: "forbidden", message: "Access denied" }, 403);
      const { path: name, ...rest } = app.home;
      if (p.endsWith("/files")) return json({ files: [{ path: name, name, editable: true }] });
      if (request.method() === "PUT") { const { content } = request.postDataJSON(); app.sent.push(["save", homeOf, content]); await app.hold; app.saved[homeOf] = content; }
      const content = app.saved[homeOf] ?? rest.content ?? `Text of ${homeOf}`;
      return json({ botId: homeOf, path: name, editable: true, truncated: false, size: content.length, ...rest, content });
    }
    if (p === "/api/bots/cap/files") return json({ files: [{ path: "SOUL.md", name: "SOUL.md" }] });
    if (p.startsWith("/api/drive/cap/")) {
      if (app.refused) return json({ code: "not_found", message: "captain not found" }, 404);
      const body = request.postDataJSON?.bind(request);
      if (request.method() === "DELETE") { const gone = decodeURIComponent(p.split("/files/")[1]); app.sent.push(["delete", gone]); app.drive = app.drive.filter((e) => e.path !== gone && !e.path.startsWith(`${gone}/`)); return json({ deleted: 1 }); }
      if (p.endsWith("/move")) { const { from, to } = body(); app.sent.push(["move", from, to]); await app.hold; app.drive = app.drive.map((e) => (e.path === from || e.path.startsWith(`${from}/`) ? { ...drive(to + e.path.slice(from.length), e.kind), version: e.version } : e)); return json(app.drive.find((e) => e.path === to)); }
      if (p.endsWith("/folders")) { const { path: folder } = body(); app.sent.push(["folder", folder]); app.drive.push(drive(folder, "folder")); return json(drive(folder, "folder")); }
      if (p.endsWith("/restore")) { app.sent.push(["restore", body().version]); return json(drive(body().path, "file", { version: 3 })); }
      if (p.endsWith("/upload")) { const text = request.postData() ?? ""; app.sent.push(["upload", /name="path"\r\n\r\n([^\r]*)/.exec(text)?.[1]]); return json({ entry: drive("reports/up.txt") }); }
      if (p.endsWith("/summary")) return json({ captainId: "cap", fileCount: 2, folderCount: 2, usedBytes: 1000, workspaceUsedBytes: 1000, quotaBytes: 1e9, maxFileBytes: 1e8, recent: [] });
      if (p.endsWith("/entries")) return json({ entries: app.drive.filter((e) => (q.get("recursive") ? e.path.includes(q.get("q") ?? "") : e.parentPath === (q.get("path") ?? ""))), usedBytes: 1000, quotaBytes: 1e9 });
      if (p.endsWith("/stat")) { const entry = app.drive.find((e) => e.path === q.get("path")); return entry ? json({ entry, versions: Array.from({ length: entry.version }, (_, i) => ({ id: `v${i}`, version: entry.version - i, sha256: "a".repeat(64), sizeBytes: 9, mimeType: "text/markdown", authorName: "Me", createdAt: at })) }) : json({ code: "drive_entry_not_found", message: "no such file" }, 404); }
      if (p.includes("/files/")) return route.fulfill({ contentType: "text/markdown", body: `# About ${decodeURIComponent(p.split("/files/")[1])}` });
    }
    if (p === "/api/fleet/summary") return json({ threads: [], captains: [all.cap], totalThreads: 0, workingCount: 0 });
    return p.endsWith("s") ? json([]) : json({ code: "not_found", message: "not found" }, 404);
  });
  const page = await context.newPage();
  page.setDefaultTimeout(5000);
  page.on("pageerror", (e) => app.errors.push(e.message));
  const strip = page.locator('[data-slot="workspace-panel-strip"]');
  Object.assign(app, {
    page, strip,
    tab: (id) => strip.locator(`[data-tab="${id}"]`),
    tabs: () => strip.locator("[data-tab]").evaluateAll((els) => els.map((el) => el.dataset.tab)),
    active: () => strip.locator('[data-tab]:has([aria-selected="true"])').getAttribute("data-tab"),
    row: (file) => page.locator(`[data-slot="file-tree-row"][data-path="${file}"]`),
    select: (id) => strip.locator(`[data-tab="${id}"] [role=tab]`).click(),
    header: page.locator('[data-slot="document-header"]'),
    menu: (name) => page.getByRole("menuitem", { name, exact: true }).click(),
    files: async (first = "README.md") => {
      await page.locator('[data-slot="workspace-panel-add"]').click();
      await page.locator('[data-slot="panel-home-tools"] [data-page="files"]').click();
      await page.locator(`[data-slot="file-tree-row"][data-path="${first}"]`).waitFor();
    },
  });
  await page.goto(`https://fixture.invalid${path}`);
  await page.getByText("Question to").first().waitFor();
  return app;
}
const run = (options, body) => async () => {
  const app = await open(options);
  try {
    await body(app);
    expect(app.errors).toEqual([]);
  } finally {
    await app.context.close();
  }
};
const TIME = 25_000;
const START = ["overview", "flows", "outcomes", "issues", "drive", "memory"];

describe.skipIf(!hasChromium())("the tabs of the right panel", () => {
  test("a file opens in one tab that the next file replaces, until a double click keeps it", run({}, async ({ files, row, tab, tabs, active, page }) => {
    await files();
    expect(await tabs()).toEqual([...START, "files"]);
    await row("README.md").click();
    expect([await tabs(), await active()]).toEqual([[...START, "files", "file:README.md"], "file:README.md"]);
    expect(await tab("file:README.md").evaluate((el) => getComputedStyle(el).fontStyle)).toBe("italic");
    await tab("files").getByRole("tab").click();
    await row("src/index.ts").click();
    expect(await tabs()).toEqual([...START, "files", "file:src/index.ts"]);
    await tab("files").getByRole("tab").click();
    await row("README.md").dblclick();
    await page.waitForTimeout(100);
    expect(await tab("file:README.md").evaluate((el) => getComputedStyle(el).fontStyle)).toBe("normal");
    await tab("files").getByRole("tab").click();
    await row("src/cart.ts").click();
    // The kept one stays, and an open file is focused instead of opened again.
    expect(await tabs()).toEqual([...START, "files", "file:src/cart.ts", "file:README.md"]);
    await tab("files").getByRole("tab").click();
    await row("README.md").click();
    expect([(await tabs()).length, await active()]).toEqual([START.length + 3, "file:README.md"]);
  }), TIME);

  test("a file named in the chat opens beside the conversation", run({ path: "/threads/th-a" }, async ({ page, tabs, header }) => {
    await page.getByText("the total", { exact: true }).first().click();
    await header.waitFor();
    expect(await tabs()).toContain("file:src/pay/total.ts");
    expect(await page.getByText("Question to Checkout release").isVisible()).toBe(true);
    expect(await page.getByText("text of src/pay/total.ts").isVisible()).toBe(true);
  }), TIME);

  test("choosing a tab or pointing at it changes no width, and the × lies over the name", run({}, async ({ page, tab, select }) => {
    const widths = () => page.locator('[data-slot="workspace-panel-strip"] [data-tab]').evaluateAll((els) => els.map((el) => el.getBoundingClientRect().width));
    const rest = await widths();
    await select("drive");
    expect(await widths()).toEqual(rest);
    await tab("memory").hover();
    expect(await widths()).toEqual(rest);
    expect(Math.max(...rest)).toBeLessThan(120);
    const close = tab("memory").getByRole("button", { name: "Close Memory tab" });
    await page.waitForTimeout(150);
    expect(await close.evaluate((el) => getComputedStyle(el).opacity)).toBe("1");
  }), TIME);

  test("closing goes to the neighbour: by ×, middle click and key; the last one comes back to its place", run({}, async ({ page, tab, tabs, active, select, strip, menu }) => {
    await select("issues");
    await tab("issues").hover();
    await tab("issues").getByRole("button", { name: "Close Issues tab" }).click();
    expect([await tabs(), await active()]).toEqual([["overview", "flows", "outcomes", "drive", "memory"], "outcomes"]);
    await tab("flows").click({ button: "middle" });
    expect([await tabs(), await active()]).toEqual([["overview", "outcomes", "drive", "memory"], "outcomes"]);
    await tab("outcomes").getByRole("tab").focus();
    await page.keyboard.press("Delete");
    expect(await active()).toBe("overview");
    expect(await strip.locator(":focus").evaluate((el) => el.closest("[data-tab]").dataset.tab)).toBe("overview");
    await page.keyboard.press("Delete"); // Overview stays
    expect(await tabs()).toEqual(["overview", "drive", "memory"]);
    await tab("drive").click({ button: "right" });
    await menu("Reopen closed tab");
    expect([await tabs(), await active()]).toEqual([["overview", "outcomes", "drive", "memory"], "outcomes"]);
    await tab("drive").click({ button: "right" });
    await menu("Close others");
    expect([await tabs(), await active()]).toEqual([["overview", "drive"], "drive"]);
  }), TIME);

  test("tabs move by drag and by Alt with an arrow, never before Overview, and stay so after a reload", run({ width: 1700 }, async ({ page, tab, tabs, files, row }) => {
    await files();
    await row("src/cart.ts").click();
    await page.locator('[data-slot="workspace-panel-expand"]').click();
    const box = async (id) => tab(id).boundingBox();
    const [from, to] = [await box("memory"), await box("flows")];
    await page.mouse.move(from.x + 20, from.y + 10);
    await page.mouse.down();
    await page.mouse.move(to.x + 8, to.y + 10, { steps: 12 });
    await page.mouse.up();
    await page.waitForTimeout(300);
    expect((await tabs()).slice(0, 3)).toEqual(["overview", "memory", "flows"]);
    await tab("memory").getByRole("tab").focus();
    await page.keyboard.press("Alt+ArrowLeft");
    expect((await tabs())[0]).toBe("overview");
    await page.keyboard.press("Alt+ArrowRight");
    expect((await tabs()).slice(0, 3)).toEqual(["overview", "flows", "memory"]);
    const before = await tabs();
    await page.reload();
    await tab("file:src/cart.ts").waitFor();
    expect(await tabs()).toEqual(before);
    expect(await tab("file:src/cart.ts").getAttribute("data-preview")).toBe("true");
  }), TIME);

  test("more tabs than fit scroll, and the chosen one is seen whole", run({}, async ({ page, tab, files, row, select, strip }) => {
    await files();
    for (const file of ["src/cart.ts", "src/index.ts", "README.md"]) { await row(file).dblclick(); await page.waitForTimeout(60); await select("files"); }
    const whole = (id) => tab(id).evaluate((el) => { const [a, b] = [el.getBoundingClientRect(), el.parentElement.getBoundingClientRect()]; return a.left >= b.left - 1 && a.right <= b.right + 1; });
    for (const id of ["overview", "file:README.md", "issues", "file:src/cart.ts"]) {
      await tab(id).evaluate((el) => el.querySelector("[role=tab]").click());
      await page.waitForTimeout(80);
      expect(await whole(id)).toBe(true);
    }
    expect(await strip.evaluate((el) => el.scrollWidth > el.clientWidth)).toBe(true);
    // The + and the panel's own buttons keep their place.
    expect(await page.locator('[data-slot="workspace-panel-add"]').isVisible()).toBe(true);
  }), TIME);

  test("two files of the same name show their folders", run({}, async ({ page, tab, files, row, select }) => {
    await files();
    await row("src/index.ts").dblclick();
    await page.waitForTimeout(60);
    await select("files");
    await row("src/pay").click();
    await row("src/pay/index.ts").click();
    expect(await tab("file:src/pay/index.ts").innerText()).toMatch(/index\s*\.ts\s*pay/);
    expect(await tab("file:src/index.ts").innerText()).toMatch(/index\s*\.ts\s*src/);
  }), TIME);
});

describe.skipIf(!hasChromium())("Files", () => {
  test("⌘P searches from anywhere, best names first, and shows where each file is", run({}, async ({ page, active, tabs }) => {
    await page.locator('[data-slot="composer-card"] textarea').click();
    await page.keyboard.press("ControlOrMeta+p");
    const search = page.getByRole("textbox", { name: "Search files" });
    await search.waitFor();
    expect(await search.evaluate((el) => el === document.activeElement)).toBe(true);
    await search.fill("index");
    const found = page.getByRole("tree", { name: "Files" }).getByRole("treeitem");
    await page.waitForFunction(() => document.querySelectorAll('[role=tree][aria-label="Files"] [role=treeitem]').length === 2);
    expect(await found.evaluateAll((els) => els.map((el) => el.dataset.path))).toEqual(["src/index.ts", "src/pay/index.ts"]);
    expect(await found.nth(1).innerText()).toContain("src/pay");
    await search.press("Escape");
    expect(await search.inputValue()).toBe("");
    expect([await active(), (await tabs()).filter((t) => t === "files").length]).toEqual(["files", 1]);
  }), TIME);

  test("changed files are marked, their folders are open, and the filter shows only them", run({}, async ({ page, files, row, tab, menu }) => {
    await files();
    expect(await row("src/cart.ts").innerText()).toMatch(/cart\s*\.ts\s*M/);
    await row("src").click();
    expect(await row("src").getByTitle("Changes inside").count()).toBe(1);
    await page.getByRole("button", { name: "Changed files only" }).click();
    await row("src/cart.ts").waitFor();
    expect(await row("README.md").count()).toBe(0);
    await row("src/cart.ts").click({ button: "right" });
    await menu("Show changes");
    await tab("diff:src/cart.ts").waitFor();
    await page.getByText("fresh").waitFor();
  }), TIME);

  test("the keyboard walks the tree with one Tab stop", run({}, async ({ page, files, row, active }) => {
    await files();
    const here = () => page.evaluate(() => document.activeElement?.dataset.path);
    await row("docs").focus();
    await page.keyboard.press("ArrowRight");
    await page.keyboard.press("ArrowRight");
    expect(await here()).toBe("docs/setup.md");
    await page.keyboard.press("ArrowLeft");
    expect(await here()).toBe("docs");
    await page.keyboard.press("ArrowLeft");
    expect(await row("docs/setup.md").count()).toBe(0);
    await page.keyboard.press("End");
    expect(await here()).toBe("README.md");
    expect(await page.getByRole("tree", { name: "Files" }).locator('[tabindex="0"]').count()).toBe(1);
    await page.keyboard.press("Enter");
    expect(await active()).toBe("file:README.md");
  }), TIME);

  test("a wide panel shows the tree beside the file, a narrow one only the file", run({ width: 1700 }, async ({ page, files, row, active, header }) => {
    await files();
    await row("src/cart.ts").click();
    await header.waitFor();
    const beside = page.locator('[data-slot="document-tree"]');
    expect(await beside.count()).toBe(0);
    await page.locator('[data-slot="workspace-panel-expand"]').click();
    await beside.waitFor();
    expect(await row("src/cart.ts").getAttribute("aria-selected")).toBe("true");
    await row("README.md").click();
    expect(await active()).toBe("file:README.md");
    // The tree stays as it is while the file changes.
    expect(await row("README.md").getAttribute("aria-selected")).toBe("true");
    await page.getByRole("button", { name: "Hide files" }).click();
    expect(await beside.count()).toBe(0);
  }), TIME);

  test("5,000 files: few rows are drawn, and the last one is reached at once", run({ files: Array.from({ length: 5000 }, (_, i) => `file-${String(i).padStart(4, "0")}.ts`).concat("README.md") }, async ({ page, files, row }) => {
    await files("file-0000.ts");
    const drawn = () => page.locator('[data-slot="file-tree-row"]').count();
    expect(await drawn()).toBeLessThan(90);
    const took = await page.locator('[data-slot="files-scroll"]').evaluate(async (box) => {
      const start = performance.now();
      let worst = 0;
      for (let i = 1; i <= 40; i++) {
        const t = performance.now();
        box.scrollTop = (box.scrollHeight * i) / 40;
        await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
        worst = Math.max(worst, performance.now() - t);
      }
      return { all: performance.now() - start, worst };
    });
    expect(took.worst).toBeLessThan(150);
    await row("README.md").waitFor();
    expect(await drawn()).toBeLessThan(90);
    await page.getByRole("textbox", { name: "Search files" }).fill("4321");
    await row("file-4321.ts").waitFor();
  }), TIME);
});

describe.skipIf(!hasChromium())("Drive", () => {
  test("folders open in place, a file opens in its tab, and its folder leads back", run({}, async ({ page, select, row, active, header }) => {
    await select("drive");
    await row("reports").click();
    await row("reports/latency.md").click();
    expect(await active()).toBe("drive:reports/latency.md");
    await page.getByRole("heading", { name: "About reports/latency.md" }).waitFor();
    await header.getByRole("button", { name: "reports" }).click();
    expect(await active()).toBe("drive");
    expect(await row("reports/latency.md").getAttribute("aria-selected")).toBe("true");
  }), TIME);

  test("rename in place, move in a tree, new folder, and the open file goes along", run({}, async ({ page, select, row, tab, tabs, menu, sent }) => {
    await select("drive");
    await row("notes.md").dblclick();
    await tab("drive:notes.md").waitFor();
    await select("drive");
    await row("notes.md").click({ button: "right" });
    await menu("Rename");
    const name = page.getByRole("textbox", { name: "New name of notes.md" });
    await name.waitFor();
    expect(await name.evaluate((el) => el === document.activeElement && el.value.slice(el.selectionStart, el.selectionEnd))).toBe("notes");
    await page.keyboard.type("plan");
    await page.keyboard.press("Enter");
    await row("plan.md").waitFor();
    expect(await tabs()).toContain("drive:plan.md");
    await row("plan.md").click({ button: "right" });
    await menu("Move to…");
    const dialog = page.getByRole("dialog");
    await dialog.locator('[data-path="reports"]').click();
    await dialog.getByRole("button", { name: "Move" }).click();
    await tab("drive:reports/plan.md").waitFor();
    await row("reports").click({ button: "right" });
    await menu("New folder");
    await page.getByRole("textbox", { name: "Name of the new folder" }).fill("2027");
    await page.keyboard.press("Enter");
    await row("reports/2027").waitFor();
    expect(sent).toEqual([["move", "notes.md", "plan.md"], ["move", "plan.md", "reports/plan.md"], ["folder", "reports/2027"]]);
  }), TIME);

  test("delete asks first and closes the tab; versions can be restored", run({}, async ({ page, select, row, tabs, menu, sent }) => {
    await select("drive");
    await row("reports").click();
    await row("reports/latency.md").click({ button: "right" });
    await menu("Versions");
    await page.getByRole("dialog").getByRole("button", { name: "Restore" }).click();
    await page.getByText("Restored v1 as v3").waitFor();
    await page.keyboard.press("Escape");
    await row("notes.md").dblclick();
    await select("drive");
    await row("notes.md").click({ button: "right" });
    await menu("Delete");
    expect(sent).toEqual([["restore", 1]]);
    await page.getByRole("dialog").getByRole("button", { name: "Delete" }).click();
    await row("notes.md").waitFor({ state: "detached" });
    expect(sent.at(-1)).toEqual(["delete", "notes.md"]);
    expect(await tabs()).toEqual(START);
  }), TIME);

  test("a drop uploads into the folder below it, and a row can be dragged into a folder", run({}, async ({ page, select, row, sent }) => {
    await select("drive");
    const data = await page.evaluateHandle(() => { const d = new DataTransfer(); d.items.add(new File(["hello"], "up.txt", { type: "text/plain" })); return d; });
    await row("reports").dispatchEvent("dragover", { dataTransfer: data });
    await row("reports").dispatchEvent("drop", { dataTransfer: data });
    await page.getByText("Uploaded up.txt").waitFor();
    await row("notes.md").dragTo(row("reports"));
    await row("notes.md").waitFor({ state: "detached" });
    expect(sent).toEqual([["upload", "reports/up.txt"], ["move", "notes.md", "reports/notes.md"]]);
  }), TIME);

  test("who may only read finds no action that changes something", run({ canEdit: false, path: "/workstreams/cap" }, async ({ page, select, row }) => {
    await select("drive");
    await row("notes.md").click({ button: "right" });
    await page.getByRole("menuitem", { name: "Download" }).waitFor();
    expect(await page.getByRole("menuitem", { name: /Rename|Move|Delete/ }).count()).toBe(0);
    await page.keyboard.press("Escape");
    expect(await page.getByRole("button", { name: /New folder|Upload files/ }).count()).toBe(0);
  }), TIME);

  test("a refused Drive takes its tabs along, also with Files beside them", run({}, async (app) => {
    const { page, select, row, tabs } = app;
    await select("drive");
    await row("notes.md").dblclick();
    await page.getByRole("heading", { name: "About notes.md" }).waitFor();
    app.refused = true;
    await select("drive"); // reads its folder again
    await page.getByText("Couldn't load Drive").waitFor();
    expect(await tabs()).toEqual(START);
    expect(await page.locator("body").innerText()).not.toContain("notes.md");
  }), TIME);
});

describe.skipIf(!hasChromium())("an answer that comes late, and rows out of view", () => {
  test("an open file follows its rename, also when Drive was left before the answer", run({}, async (app) => {
    const { page, select, row, tab, tabs, menu } = app;
    const answer = Promise.withResolvers();
    app.hold = answer.promise;
    await select("drive");
    await row("notes.md").dblclick();
    await tab("drive:notes.md").waitFor();
    await select("drive");
    await row("notes.md").click({ button: "right" });
    await menu("Rename");
    await page.getByRole("textbox", { name: "New name of notes.md" }).fill("plan.md");
    await page.keyboard.press("Enter");
    await select("overview");
    answer.resolve();
    await tab("drive:plan.md").waitFor();
    expect(await tabs()).not.toContain("drive:notes.md");
  }), TIME);

  test("what a search found keeps its folder when it is renamed; a found folder opens in its place", run({}, async ({ page, select, row, menu, sent }) => {
    await select("drive");
    const search = page.getByRole("textbox", { name: "Search drive" });
    await search.fill("latency");
    await row("reports/latency.md").click({ button: "right" });
    await menu("Rename");
    await page.getByRole("textbox", { name: "New name of latency.md" }).fill("p95.md");
    await page.keyboard.press("Enter");
    await expect.poll(() => sent).toEqual([["move", "reports/latency.md", "reports/p95.md"]]);
    await search.fill("reports");
    await row("notes.md").waitFor({ state: "detached" });
    await row("reports").click();
    await row("reports/p95.md").waitFor();
    expect([await search.inputValue(), await row("notes.md").count()]).toEqual(["", 1]);
  }), TIME);

  test("a new folder can be named from the end of a long list and from a search", run({}, async (app) => {
    const { page, select, row, menu, sent } = app;
    app.drive.push(...Array.from({ length: 250 }, (_, i) => drive(`z-${String(i).padStart(3, "0")}.md`)));
    await select("drive");
    await row("reports").focus();
    await page.keyboard.press("End");
    await row("z-249.md").waitFor();
    await page.getByRole("button", { name: "New folder", exact: true }).click();
    const name = page.getByRole("textbox", { name: "Name of the new folder" });
    await name.waitFor();
    expect(await name.evaluate((el) => el === document.activeElement && el.getBoundingClientRect().top > 0)).toBe(true);
    await page.keyboard.press("Escape");
    await page.getByRole("textbox", { name: "Search drive" }).fill("reports");
    await row("notes.md").waitFor({ state: "detached" });
    await row("reports").click({ button: "right" });
    await menu("New folder");
    await name.fill("2027");
    await page.keyboard.press("Enter");
    await expect.poll(() => sent).toEqual([["folder", "reports/2027"]]);
  }), TIME);
});

describe.skipIf(!hasChromium())("a file of the captain's home", () => {
  const edit = async (app) => {
    const { home } = app;
    await app.files();
    await app.row(home.path).click();
    await app.header.waitFor();
    return { button: app.header.getByRole("button", { name: "Edit", exact: true }), area: app.page.getByRole("textbox", { name: home.path, exact: true }), save: app.header.getByRole("button", { name: "Save", exact: true }) };
  };

  test("what is typed during a save stays, and is saved next", run({ home: { path: "SOUL.md" } }, async (app) => {
    const { button, area, save } = await edit(app);
    const answer = Promise.withResolvers();
    app.hold = answer.promise;
    await button.click();
    await area.fill("one");
    await save.click();
    await expect.poll(() => app.sent.length).toBe(1);
    await area.fill("one two");
    answer.resolve();
    await expect.poll(() => save.isEnabled()).toBe(true);
    expect(await area.inputValue()).toBe("one two");
    await area.press("Control+s");
    await button.waitFor();
    expect(app.sent).toEqual([["save", "cap", "one"], ["save", "cap", "one two"]]);
  }), TIME);

  test("a file that came cut off is only for reading", run({ home: { path: "log.txt", content: "a line\n".repeat(50), size: 270_000, truncated: true } }, async (app) => {
    const { button } = await edit(app);
    await app.page.getByText("Only the start of this large file is shown.").waitFor();
    expect(await button.count()).toBe(0);
  }), TIME);

  test("two captains with the same file keep their own text", run({ home: { path: "SOUL.md" } }, async (app) => {
    const { page, files, row } = app;
    const { button, area } = await edit(app);
    await button.waitFor();
    await page.evaluate(() => { history.pushState(null, "", "/captains/beta"); dispatchEvent(new PopStateEvent("popstate")); });
    await page.getByText("Question to Beta").first().waitFor();
    await files();
    await row("SOUL.md").click();
    await button.click();
    await area.fill("only for Beta");
    await page.goBack();
    await page.getByText("Question to Atlas").first().waitFor();
    await button.click();
    expect(await area.inputValue()).toBe("Text of cap");
  }), TIME);

  test("a refused home leaves no name behind", run({ home: { path: "client-agenda.md" } }, async (app) => {
    const { page, select, tabs } = app;
    const { button } = await edit(app);
    await button.waitFor();
    await select("files");
    app.homeRefused = true;
    await page.getByRole("button", { name: "Refresh Captain Home" }).click({ force: true });
    await expect.poll(async () => (await tabs()).filter((t) => t.startsWith("home:"))).toEqual([]);
    await page.locator('[data-slot="workspace-panel-add"]').click();
    await page.locator('[data-slot="panel-home"]').waitFor();
    expect(await page.locator("body").innerText()).not.toContain("client-agenda.md");
  }), TIME);
});

describe.skipIf(!hasChromium())("the page behind +", () => {
  test("tools in one row, then what was opened lately, then More; what is picked takes its place", run({}, async ({ page, files, row, active, tabs }) => {
    await files();
    await row("src/cart.ts").click();
    await page.locator('[data-slot="workspace-panel-add"]').click();
    const home = page.locator('[data-slot="panel-home"]');
    expect(await home.locator('[data-slot="panel-home-tools"] [data-page]').evaluateAll((els) => els.map((el) => el.dataset.page))).toEqual(["browser", "shell", "files", "thread"]);
    expect(await home.locator('[data-slot="panel-home-tools"] [aria-disabled]').evaluateAll((els) => els.map((el) => el.dataset.page))).toEqual(["browser", "shell"]);
    expect(await home.locator('[data-slot="panel-section-header"]').allInnerTexts()).toEqual(["Recent", "More"]);
    const recent = home.locator('[data-slot="panel-home-recent"]');
    await recent.getByText("Fix uploads").waitFor();
    expect(await recent.innerText()).toMatch(/cart\.ts[\s\S]*Checkout release|cart\.ts[\s\S]*Fix uploads/);
    await recent.getByText("cart.ts").click();
    expect([await active(), (await tabs()).includes("new")]).toEqual(["file:src/cart.ts", false]);
  }), TIME);
});

describe.skipIf(!hasChromium())("on a phone", () => {
  test("rows are large enough for a finger, and nothing is wider than the screen", run({ width: 390, height: 844, path: "/threads/th-a" }, async ({ page, row, header }) => {
    await page.locator('[data-slot="workspace-panel-toggle"]').click();
    await page.locator('[data-slot="workspace-panel-add"]').click();
    await page.locator('[data-slot="panel-home-tools"] [data-page="files"]').click();
    await row("README.md").waitFor();
    expect(await row("README.md").evaluate((el) => el.offsetHeight)).toBeGreaterThanOrEqual(36);
    await row("README.md").click();
    await header.waitFor();
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  }), TIME);

  test("a finger that rests on a row opens its menu", run({ width: 390, height: 844, touch: true }, async ({ context, page, row, tab, sent }) => {
    await page.locator('[data-slot="workspace-panel-toggle"]').tap();
    await tab("drive").getByRole("tab").tap();
    await row("notes.md").waitFor();
    const { x, y } = await row("notes.md").boundingBox();
    const cdp = await context.newCDPSession(page);
    await cdp.send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [{ x: x + 60, y: y + 18 }] });
    await page.getByRole("menuitem", { name: "Rename" }).waitFor();
    await cdp.send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });
    await page.getByRole("menuitem", { name: "Rename" }).tap();
    await page.getByRole("textbox", { name: "New name of notes.md" }).fill("plan.md");
    await page.keyboard.press("Enter");
    await row("plan.md").waitFor();
    expect(sent).toEqual([["move", "notes.md", "plan.md"]]);
  }), TIME);
});
