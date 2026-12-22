import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";

// A project only one person sees (TON-369), in a real browser with fixture data only: what is not
// known yet is never shared and never "No project". Most cases are TH-2764's review of #363.
let browser, script, css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture("packages/views/projects/__tests__/only-you-projects.fixture.tsx"), buildAppCss()]);
  browser = await chromium.launch();
}, 60_000);
afterAll(() => browser?.close());

const DENIED = { onlyYou: true, detected: "https://github.com/acme/story.git", check: { ok: false, status: "no_access", message: "Connect GitHub to use acme/story: Settings → Account", fix: "connect_github" } };
const OPEN = { onlyYou: false, check: { ok: true, status: "ok", message: "" } };
const GITHUB = "https://provider.invalid/start";
const gate = () => Promise.withResolvers();

/** Opens a page of the fixture and answers its requests; `check` answers each folder check in turn. */
async function open(place, { projects, saved, cloud = true, machines = true, check = [DENIED], create, connect, blocked } = {}) {
  const context = await browser.newContext({ serviceWorkers: "block" });
  const page = await context.newPage();
  page.setDefaultTimeout(6000);
  const sent = [], checked = [], errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  const notes = { id: "p", name: "Notes", targetId: "mac", cwd: "/w/notes", onlyUserId: "u", ...(saved ? { repoUrl: "https://github.com/acme/notes.git" } : {}) };
  const answers = {
    "/api/auth/me": { userId: "u", kind: "user", role: "owner", activeWorkspaceId: "ws" },
    "/api/bootstrap": { workspace: { id: "ws", name: "Acme", allowPrivateThreads: true, defaultThreadVisibility: "workspace" }, user: { id: "u" } },
    "/api/workspaces/ws/members": [{ userId: "u", name: "Lee", role: "owner" }, { userId: "other", name: "Sam", role: "member" }],
    "/api/targets": [
      { id: "mac", kind: "local", status: "online", name: "Mac", defaultCwd: "/home/mac", isDefault: true },
      { id: "linux", kind: "local", status: "online", name: "Linux", defaultCwd: "/home/linux" },
      ...(place === "workstream" || place === "captain" ? [{ id: "vm", machineId: "old", name: "Old machine", kind: "ssh", status: "online" }, { id: "virtual", kind: "cloud", name: "Hosted", status: "online" }] : []),
    ],
    "/api/machines": [{ id: "old", targetId: "vm", name: "Old machine", state: "running" }],
    "/api/machines/config": { enabled: machines },
    "/api/cloud": { enabled: cloud },
    "/api/targets/mac/dirs": ["story", "notes"].map((name) => ({ path: `/home/mac/${name}`, name, isGitRepo: true, branch: "main" })),
    "/api/targets/mac/branches": { current: "main", defaultBranch: "main", branches: ["main"] },
    "/api/integrations/github": { installations: [] },
    "/api/threads": { id: "thread" },
  };
  await context.routeWebSocket("**/*", (socket) => socket.close());
  await context.route("**/*", async (route) => {
    const request = route.request(), url = new URL(request.url()), path = url.pathname;
    if (url.href === GITHUB) return route.fulfill({ contentType: "text/html", body: "GitHub" });
    if (url.hostname !== "fixture.invalid") return route.abort();
    if (path === `/${place}`) return route.fulfill({ contentType: "text/html", body: `<link rel="stylesheet" href="/app.css"><div id="root"></div><script type="module" src="/fixture.js"></script>` });
    if (path === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (path === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    const body = request.method() === "GET" ? undefined : request.postDataJSON();
    if (path === "/api/projects/check-folder") {
      checked.push(body.folders);
      const answer = check[Math.min(checked.length, check.length) - 1];
      const now = typeof answer === "function" ? await answer(body) : answer;
      return now ? route.fulfill({ json: now }) : route.fulfill({ status: 503, json: { message: "Unavailable" } });
    }
    if (path === "/api/integrations/github/connect") {
      await connect?.promise;
      return connect?.fails ? route.fulfill({ status: 500, json: { message: "No" } }) : route.fulfill({ json: { url: GITHUB } });
    }
    if (body) sent.push({ path, body });
    if (path === "/api/projects") {
      if (body) return route.fulfill(create?.(body) ?? { json: { ...notes, id: "new", onlyUserId: body.onlyYou ? "u" : undefined } });
      await projects?.promise;
      return route.fulfill({ json: projects?.list ?? [notes] });
    }
    return route.fulfill({ json: answers[path] ?? [] });
  });
  if (blocked) await page.addInitScript(() => { window.open = () => null; });
  await page.goto(`https://fixture.invalid/${place}`);
  if (place !== "footer") await page.getByRole("button", { name: "Open it" }).click();
  const posted = (path) => sent.filter((s) => s.path === path).map((s) => s.body);
  return { context, page, checked, posted, errors, close: () => context.close() };
}
const settle = (page) => page.waitForTimeout(350);

/** The dialog with these folders picked, on its last step. */
async function dialog(options, folders = ["story"]) {
  const t = await open("folder", options);
  const box = t.page.locator('[data-slot="new-project-dialog"]');
  await box.getByRole("option", { name: /Folder on a machine/ }).click();
  await box.getByRole("option", { name: /Mac/ }).click();
  for (const name of folders) await box.getByRole("checkbox", { name: `Select ${name}` }).click();
  await box.getByRole("textbox").press("Meta+Enter");
  const rows = box.locator('[data-slot="new-project-access"]');
  await rows.waitFor();
  return { ...t, box, rows, create: box.getByRole("button", { name: /^Create/ }).last() };
}

describe.skipIf(!hasChromium())("projects only you see", () => {
  for (const place of ["palette", "resume", "home"]) {
    test(`${place}: a project that is still loading is waited for, not dropped`, async () => {
      const projects = gate();
      const t = await open(place, { projects });
      const field = t.page.locator(place === "home" ? '[data-slot="composer-card"] textarea' : "textarea").first();
      await field.fill("Review my notes");
      await field.press("Enter");
      await settle(t.page);
      expect(t.posted("/api/threads")).toEqual([]);
      projects.resolve();
      await t.page.getByText("Notes", { exact: true }).first().waitFor();
      await field.press("Enter");
      await settle(t.page);
      expect(t.posted("/api/threads")).toMatchObject([{ projectId: "p", targetId: "mac", runOn: "target", initialMessage: "Review my notes" }]);
      if (place === "home") expect(t.posted("/api/threads")[0].visibility).toBe("private");
      expect(t.errors).toEqual([]);
      await t.close();
    }, 30_000);
  }

  test("a picked project that is gone keeps the draft and asks for another one", async () => {
    const t = await open("resume", { projects: { list: [] } });
    const field = t.page.locator("textarea").first();
    await field.fill("Review my notes");
    await t.page.getByText("Pick a project").waitFor();
    await field.press("Enter");
    await t.page.getByText("isn't available").waitFor();
    expect(t.posted("/api/threads")).toEqual([]);
    expect(await field.inputValue()).toBe("Review my notes");
    await t.close();
  }, 30_000);

  test("the thread's footer offers no move before the project is known, nor for one that stays", async () => {
    const projects = gate();
    const t = await open("footer", { projects });
    await t.page.locator('[data-slot="composer-target-footer"]').click();
    await settle(t.page);
    expect(await t.page.locator('[data-slot="footer-switch-runtime"]').count()).toBe(0);
    projects.resolve();
    await t.page.locator('[data-slot="known"]').getByText("Notes").waitFor();
    await settle(t.page);
    expect(await t.page.locator('[data-slot="footer-switch-runtime"], [data-slot="continue-in-cloud-action"]').count()).toBe(0);
    await t.close();
  }, 30_000);

  test("creating waits for the check and sends what it said", async () => {
    const wait = gate();
    const t = await dialog({ check: [async () => (await wait.promise, DENIED)] });
    expect(await t.create.isDisabled()).toBe(true);
    wait.resolve();
    await t.rows.getByText("Only you", { exact: true }).waitFor();
    await t.create.click();
    await settle(t.page);
    expect(t.posted("/api/projects")).toMatchObject([{ cwd: "~/story", targetId: "mac", onlyYou: true }]);
    expect(t.posted("/api/projects")[0].notChecked).toBeUndefined();
    await t.close();
  }, 30_000);

  test("a failed check says only you, and the server learns that it wasn't checked", async () => {
    const t = await dialog({ check: [null] });
    await t.rows.getByText("couldn't be checked").waitFor();
    expect(await t.rows.innerText()).toContain("Only you");
    await t.create.click();
    await settle(t.page);
    expect(t.posted("/api/projects")).toMatchObject([{ onlyYou: true, notChecked: true }]);
    await t.close();
  }, 30_000);

  test("another answer at creation is shown, and only a second click creates", async () => {
    const t = await dialog({
      check: [OPEN],
      create: (body) => (body.onlyYou ? undefined : { status: 409, json: { code: "project_access_changed", message: "This changed since you looked", folderCheck: DENIED } }),
    });
    await t.rows.getByText("Everyone at Acme").waitFor();
    await t.create.click();
    await t.rows.getByText("Only you", { exact: true }).waitFor();
    await t.box.getByText("This changed since you looked").waitFor();
    expect(t.posted("/api/projects").map((p) => p.onlyYou)).toEqual([false]);
    await t.create.click();
    await settle(t.page);
    expect(t.posted("/api/projects").map((p) => p.onlyYou)).toEqual([false, true]);
    await t.close();
  }, 30_000);

  test("one of several folders is the reason and can be left out", async () => {
    const both = { onlyYou: true, folder: "~/notes", check: { ok: false, status: "no_remote", message: "notes: The folder has no Git remote" } };
    const t = await dialog({ check: [({ folders }) => (folders.length > 1 ? both : OPEN)] }, ["story", "notes"]);
    await t.rows.getByText("notes: The folder has no Git remote.").waitFor();
    await t.rows.getByRole("button", { name: "Leave it out" }).click();
    await t.rows.getByText("Everyone at Acme").waitFor();
    expect(t.checked).toEqual([["~/story", "~/notes"], ["~/story"]]);
    await t.create.click();
    await settle(t.page);
    const [created] = t.posted("/api/projects");
    expect(created).toMatchObject({ cwd: "~/story", onlyYou: false });
    expect(created.folders).toBeUndefined();
    await t.close();
  }, 30_000);

  for (const cloud of [true, false]) {
    test(`"Runs on" follows the sandboxes, not the old cloud machines (${cloud})`, async () => {
      const t = await dialog({ check: [OPEN], cloud, machines: !cloud });
      await t.rows.getByText(cloud ? "Devices and the cloud" : "Devices", { exact: true }).waitFor();
      await t.close();
    }, 30_000);
  }

  for (const how of ["works", "fails", "dialog closed", "blocked"]) {
    test(`GitHub opens beside the dialog: ${how}`, async () => {
      const connect = { ...gate(), fails: how === "fails" };
      const t = await dialog({ connect, blocked: how === "blocked" });
      await t.rows.getByRole("button", { name: "Connect GitHub" }).click();
      await settle(t.page);
      const tab = t.context.pages()[1];
      if (how === "dialog closed") for (let i = 0; i < 4; i++) await t.page.keyboard.press("Escape");
      connect.resolve();
      if (how === "blocked") await t.page.getByRole("button", { name: "Open GitHub" }).waitFor();
      await settle(t.page);
      expect(t.page.url()).toBe("https://fixture.invalid/folder");
      if (how === "blocked") expect(await t.rows.isVisible()).toBe(true);
      else if (how === "fails") expect(tab.isClosed()).toBe(true);
      else expect(tab.url()).toBe(GITHUB);
      await t.close();
    }, 30_000);
  }

  const pickNotes = async (page) => {
    await page.getByRole("combobox", { name: "Project" }).click();
    await page.getByRole("option", { name: "Notes" }).click();
    await settle(page);
  };
  for (const [place, label] of [["workstream", "Machine"], ["captain", "Runtime"]]) {
    test(`a new ${place} runs only where the project may`, async () => {
      const t = await open(place);
      await pickNotes(t.page);
      const runtime = t.page.getByRole("combobox", { name: label, exact: true });
      expect(await runtime.innerText()).toContain("Mac");
      await runtime.click();
      expect(await t.page.getByRole("option", { name: "Mac", exact: true }).isEnabled()).toBe(true);
      for (const name of ["Linux", place === "captain" ? "Hosted" : /Cloud/]) expect(await t.page.getByRole("option", { name }).isDisabled()).toBe(true);
      await t.close();
    }, 30_000);
  }

  test("with an address a workstream may use the cloud, never a machine everybody sees or other people", async () => {
    const t = await open("workstream", { saved: true });
    await t.page.getByRole("textbox", { name: "Workstream name" }).fill("Review");
    await t.page.getByRole("textbox", { name: "Invite people" }).fill("Sam");
    await t.page.locator('[data-slot="workstream-people-search-results"]').getByText("Sam").click();
    await pickNotes(t.page);
    expect(await t.page.getByRole("button", { name: "Create workstream" }).isDisabled()).toBe(true);
    await t.page.getByText("Remove the others, or pick another project").waitFor();
    await t.page.getByRole("button", { name: "Remove Sam" }).click();
    expect(await t.page.getByRole("button", { name: "Create workstream" }).isEnabled()).toBe(true);
    expect(await t.page.getByRole("textbox", { name: "Invite people" }).isDisabled()).toBe(true);
    await t.page.getByRole("combobox", { name: "Machine", exact: true }).click();
    expect(await t.page.getByRole("option", { name: /Cloud/ }).isEnabled()).toBe(true);
    expect(await t.page.getByRole("option", { name: "Old machine" }).isDisabled()).toBe(true);
    await t.close();
  }, 30_000);
});
