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
// The reasons as the server writes them (protocol.Project.Places).
const STAYS = "Notes runs only on its device until its Git address works. Check it again in the project's settings";
const REMOVED = "Notes ran only on its device, which was removed. Give it a Git address that works in the project's settings";
const gate = () => Promise.withResolvers();

/** Opens a page of the fixture and answers its requests; `check` answers each folder check in turn. */
async function open(place, { projects, saved, orphan, device, slow = {}, cloud = true, machines = true, check = [DENIED], create, connect, blocked, repos } = {}) {
  const context = await browser.newContext({ serviceWorkers: "block" });
  const page = await context.newPage();
  page.setDefaultTimeout(6000);
  const sent = [], checked = [], errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  // `runsOn` as the server says it (protocol.Project.Places).
  const runsOn = saved ? { anyDevice: true, cloud: true, machines: false, why: "Notes is only yours" } : { anyDevice: false, devices: orphan ? undefined : ["mac"], cloud: false, machines: false, why: orphan ? REMOVED : STAYS };
  const notes = { id: "p", name: "Notes", targetId: orphan ? "" : "mac", cwd: "/w/notes", onlyUserId: "u", runsOn, ...(saved ? { repoUrl: "https://github.com/acme/notes.git" } : {}) };
  const answers = {
    "/api/auth/me": { userId: "u", kind: "user", role: "owner", activeWorkspaceId: "ws" },
    "/api/bootstrap": { workspace: { id: "ws", name: "Acme", allowPrivateThreads: true, defaultThreadVisibility: "workspace" }, user: { id: "u" } },
    "/api/workspaces/ws/members": [{ userId: "u", name: "Lee", role: "owner" }, { userId: "other", name: "Sam", role: "member" }],
    "/api/targets": [
      { id: "mac", nodeId: "n-mac", kind: "local", status: "online", name: "Mac", defaultCwd: "/home/mac", isDefault: true },
      { id: "linux", nodeId: "n-linux", kind: "local", status: "online", name: "Linux", defaultCwd: "/home/linux" },
      ...(place === "workstream" || place === "captain" ? [{ id: "vm", machineId: "old", name: "Old machine", kind: "ssh", status: "online" }, { id: "virtual", kind: "cloud", name: "Hosted", status: "online" }] : []),
    ],
    "/api/devices": ["Mac", "Linux"].map((name) => ({ nodeId: `n-${name.toLowerCase()}`, name, kind: "device", access: "personal", ownerUserId: "u", online: true })),
    "/api/machines": [{ id: "old", targetId: "vm", name: "Old machine", state: "running" }],
    "/api/machines/config": { enabled: machines },
    "/api/cloud": { enabled: cloud },
    "/api/targets/mac/dirs": ["story", "notes"].map((name) => ({ path: `/home/mac/${name}`, name, isGitRepo: true, branch: "main" })),
    "/api/targets/mac/branches": { current: "main", defaultBranch: "main", branches: ["main"] },
    "/api/integrations/github/repos": [{ owner: "acme", name: "story", fullName: "acme/story", cloneUrl: "https://github.com/acme/story.git", defaultBranch: "main" }],
    "/api/integrations/github": { ...(repos ? { appConfigured: true, account: { login: "acme", connected: true } } : {}), installations: ["primary", "secondary"].map((account) => ({ account, manageUrl: `https://provider.invalid/${account}` })) },
    "/api/projects/p/git-address": { address: "", detected: "https://github.com/primary/story.git", canEdit: true,
      check: { ok: false, status: "no_access", message: "notes: the ton618 GitHub App on secondary doesn't include secondary/notes", fix: "add_repo_access", address: "https://github.com/secondary/notes.git" } },
    "/api/captains": [{ id: "c", title: "Review", workspaceId: "ws", visibility: "private", harness: "claude-code", modelKey: "m", routeId: "r", targetId: "mac", botConfig: { crewTargetId: "linux", branchPrefix: "lee" } }],
    "/api/threads": { id: "thread", firstMessage: { stored: true } },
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
    if (path.startsWith("/api/captains") && body) return route.fulfill({ json: { ...answers["/api/captains"][0], ...body } });
    if (path === "/api/projects/p") return projects?.list ? route.fulfill({ status: 404, json: { message: "project not found" } }) : route.fulfill({ json: notes });
    if (path === "/api/projects/scoped") return route.fulfill((await create?.(body)) ?? { json: { ...notes, id: "new", onlyUserId: body.scope === "personal" ? "u" : undefined } });
    if (path === "/api/projects") {
      await projects?.promise;
      return route.fulfill({ json: projects?.list ?? [notes] });
    }
    await slow[path]?.promise;
    return route.fulfill({ json: answers[path] ?? [] });
  });
  if (blocked) await page.addInitScript(() => { window.open = () => null; });
  await page.goto(`https://fixture.invalid/${place}${device ? `?device=${device}` : ""}`);
  if (!["footer", "settings", "captain-card"].includes(place)) await page.getByRole("button", { name: "Open it" }).click();
  const posted = (path) => sent.filter((s) => s.path === path).map((s) => s.body);
  return { context, page, checked, posted, errors, close: () => context.close() };
}
const settle = (page) => page.waitForTimeout(350);

/** The dialog with these folders picked, on its last step; `start` is the scope clicked on the first. */
async function dialog(options, folders = ["story"]) {
  const t = await open("folder", options);
  const box = t.page.locator('[data-slot="new-project-dialog"]');
  if (options.start) await box.getByRole("radio", { name: options.start }).click();
  await box.getByRole("option", { name: /Folder on a machine/ }).click();
  await box.getByRole("option", { name: /Mac/ }).click();
  for (const name of folders) await box.getByRole("checkbox", { name: `Select ${name}` }).click();
  await box.getByRole("textbox").press("Meta+Enter");
  const rows = box.locator('[data-slot="new-project-access"]');
  await rows.waitFor();
  return { ...t, box, rows, scope: (name) => box.getByRole("radio", { name }), create: box.getByRole("button", { name: /^Create/ }).last() };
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
    await t.rows.getByText("Only this device", { exact: true }).waitFor();
    await t.create.click();
    await settle(t.page);
    expect(t.posted("/api/projects/scoped")).toMatchObject([{ cwd: "~/story", targetId: "mac", scope: "personal" }]);
    expect(t.posted("/api/projects/scoped")[0].notChecked).toBeUndefined();
    await t.close();
  }, 30_000);

  test("a failed check says only you, and the server learns that it wasn't checked", async () => {
    const t = await dialog({ check: [null] });
    await t.rows.getByText("couldn't be checked").waitFor();
    expect(await t.rows.innerText()).toContain("Only this device");
    expect(await t.scope("Workspace").isDisabled()).toBe(true);
    await t.create.click();
    await settle(t.page);
    expect(t.posted("/api/projects/scoped")).toMatchObject([{ scope: "personal", notChecked: true }]);
    await t.close();
  }, 30_000);

  // A folder on a computer is its person's alone (TON-534). Whoever chose Workspace before that reads it.
  test("Workspace chosen first: a folder is personal all the same, and the dialog says why", async () => {
    const t = await dialog({ start: "Workspace", check: [DENIED, OPEN] });
    const personal = async () => {
      expect([await t.scope("Personal").getAttribute("aria-checked"), await t.scope("Workspace").isDisabled()]).toEqual(["true", true]);
      await t.rows.getByText("A folder on your computer is only for you.").waitFor();
    };
    await t.rows.getByText("Only this device", { exact: true }).waitFor();
    await personal();
    await t.rows.getByRole("button", { name: "Check again" }).click();
    await t.rows.getByText("Devices and the cloud").waitFor();
    await personal();
    await t.create.click();
    await settle(t.page);
    expect(t.posted("/api/projects/scoped").map((p) => p.scope)).toEqual(["personal"]);
    expect(t.errors).toEqual([]);
    await t.close();
  }, 30_000);

  for (const scope of ["Personal", "Workspace"]) {
    test(`the choice can't be changed while a ${scope} project is being created`, async () => {
      const wait = gate(), other = scope === "Personal" ? "Workspace" : "Personal";
      const t = await open("folder", { repos: true, create: async () => (await wait.promise, { status: 502, json: { message: "Try again" } }) });
      const box = t.page.locator('[data-slot="new-project-dialog"]');
      const choice = (name) => box.getByRole("radio", { name });
      await box.getByRole("option", { name: /GitHub repository/ }).click();
      await box.getByRole("option", { name: /acme\/story/ }).click();
      if (scope === "Workspace") await choice("Workspace").click();
      await box.getByRole("button", { name: /^Create/ }).last().click();
      await t.page.waitForFunction((name) => [...document.querySelectorAll('[role="radio"]')].some((r) => r.textContent === name && r.hasAttribute("disabled")), other);
      await choice(other).click({ force: true });
      await choice(scope).press("ArrowRight");
      expect(await choice(scope).getAttribute("aria-checked")).toBe("true");
      wait.resolve();
      await box.getByText("Try again").waitFor();
      expect(await choice(scope).getAttribute("aria-checked")).toBe("true");
      expect(await choice(other).isEnabled()).toBe(true);
      expect(t.posted("/api/projects/scoped").map((p) => p.scope)).toEqual([scope.toLowerCase()]);
      await t.close();
    }, 30_000);
  }

  test("an older server creates nothing, and the dialog says to update it", async () => {
    const t = await dialog({ check: [OPEN], create: () => ({ status: 405, body: "" }) });
    await t.rows.getByText("Devices and the cloud").waitFor();
    await t.create.click();
    await t.box.getByText("This server is older and can't make personal projects yet. Update it first.").waitFor();
    expect([t.posted("/api/projects/scoped").length, t.posted("/api/projects").length]).toEqual([1, 0]);
    await t.close();
  }, 30_000);

  test("one of several folders is the reason and can be left out", async () => {
    const both = { onlyYou: true, folder: "~/notes", check: { ok: false, status: "no_remote", message: "notes: The folder has no Git remote" } };
    const t = await dialog({ check: [({ folders }) => (folders.length > 1 ? both : OPEN)] }, ["story", "notes"]);
    await t.rows.getByText("notes: The folder has no Git remote.").waitFor();
    await t.rows.getByRole("button", { name: "Leave it out" }).click();
    await t.rows.getByText("Devices and the cloud").waitFor();
    expect(t.checked).toEqual([["~/story", "~/notes"], ["~/story"]]);
    await t.create.click();
    await settle(t.page);
    const [created] = t.posted("/api/projects/scoped");
    expect(created).toMatchObject({ cwd: "~/story", scope: "personal" });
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
  test("a new captain runs only where the project may", async () => {
    const t = await open("captain");
    await pickNotes(t.page);
    const runtime = t.page.getByRole("combobox", { name: "Runtime", exact: true });
    expect(await runtime.innerText()).toContain("Mac");
    await runtime.click();
    expect(await t.page.getByRole("option", { name: "Mac", exact: true }).isEnabled()).toBe(true);
    for (const name of ["Linux", "Hosted"]) expect(await t.page.getByRole("option", { name }).isDisabled()).toBe(true);
    await t.close();
  }, 30_000);

  // A folder on one computer (TON-533): its computer and a lock, no choice and no sentence.
  test("a new workstream of a folder project shows its computer and a lock, and nothing to choose", async () => {
    const t = await open("workstream");
    await t.page.getByRole("textbox", { name: "Workstream name" }).fill("Review");
    await pickNotes(t.page);
    const machine = t.page.locator('[data-slot="workstream-machine"]');
    expect(await machine.innerText()).toBe("Mac");
    expect(await machine.evaluate((el) => el.tagName)).toBe("SPAN");
    expect(await t.page.locator('[data-slot="only-you"]').count()).toBe(1);
    expect(await t.page.getByRole("textbox", { name: "Invite people" }).count()).toBe(0);
    expect(await t.page.locator('[data-slot="new-workstream-form"]').innerText()).not.toContain(STAYS);
    await t.page.getByRole("button", { name: "Create workstream" }).click();
    await settle(t.page);
    expect(t.posted("/api/workstreams")).toMatchObject([{ projectId: "p", targetId: "mac" }]);
    await t.close();
  }, 30_000);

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
    expect(await t.page.getByRole("textbox", { name: "Invite people" }).count()).toBe(0);
    await t.page.locator('[data-slot="workstream-machine"]').click();
    expect(await t.page.getByRole("menuitem", { name: /Cloud/ }).isEnabled()).toBe(true);
    expect(await t.page.getByRole("menuitem", { name: /Linux/ }).isEnabled()).toBe(true);
    expect(await t.page.getByRole("menuitem", { name: "Old machine" }).count()).toBe(0);
    await t.close();
  }, 30_000);

  const pick = async (page, label, option) => {
    await page.getByRole("combobox", { name: label, exact: true }).click();
    await page.getByRole("option", { name: option, exact: true }).click();
    await settle(page);
  };

  test("the footer offers no move while the thread's project can't be found", async () => {
    const t = await open("footer", { projects: { list: [] } });
    await t.page.locator('[data-slot="composer-target-footer"]').click();
    await t.page.getByText("Its project isn't available.").waitFor();
    expect(await t.page.locator('[data-slot="footer-switch-runtime"]').count()).toBe(0);
    await t.close();
  }, 30_000);

  test("a captain's crew computer that doesn't fit the new project has to be changed before saving", async () => {
    const t = await open("edit-captain");
    await t.page.waitForFunction(() => document.querySelector('[aria-label="Captain name"]')?.value === "Review");
    const save = t.page.getByRole("button", { name: "Save", exact: true });
    await pickNotes(t.page);
    // The crew section opens by itself, with the stored choice still shown.
    await t.page.locator('[data-slot="crew-environment-section"]').getByText(`${STAYS}.`).waitFor();
    const crew = t.page.getByRole("combobox", { name: "Crew runtime", exact: true });
    expect(await crew.innerText()).toContain("Linux");
    expect(await crew.getAttribute("aria-invalid")).toBe("true");
    expect(await save.isDisabled()).toBe(true);
    await pick(t.page, "Crew runtime", "Same as captain");
    await save.click();
    await settle(t.page);
    const [patch] = t.posted("/api/captains/c");
    expect(patch.projectId).toBe("p");
    expect(patch.botConfig).toMatchObject({ branchPrefix: "lee" }); // the other settings stay
    expect(patch.botConfig.crewTargetId).toBeUndefined();
    expect(t.errors).toEqual([]);
    await t.close();
  }, 30_000);

  test("a remembered device that doesn't fit is shown, not sent and not swapped", async () => {
    const t = await open("remembered-captain", { device: "linux" });
    await t.page.getByRole("textbox", { name: "Captain name" }).fill("New captain");
    await t.page.getByText(`${STAYS}.`).waitFor();
    const create = t.page.getByRole("button", { name: "Create Captain" });
    expect(await t.page.getByRole("combobox", { name: "Runtime", exact: true }).innerText()).toContain("Linux");
    expect(await create.isDisabled()).toBe(true);
    await pick(t.page, "Runtime", "Mac");
    await create.click();
    await settle(t.page);
    expect(t.posted("/api/captains")).toMatchObject([{ projectId: "p", targetId: "mac" }]);
    await t.close();
  }, 30_000);

  for (const device of [null, "__cloud_auto__"]) {
    test(`a captain nobody chose a device for starts on the project's (${device ?? "nothing"} remembered)`, async () => {
      const t = await open("remembered-captain", { device });
      await t.page.getByRole("textbox", { name: "Captain name" }).fill("New captain");
      await t.page.getByRole("button", { name: "Create Captain" }).click();
      await settle(t.page);
      expect(t.posted("/api/captains")).toMatchObject([{ projectId: "p", targetId: "mac" }]);
      await t.close();
    }, 30_000);
  }

  for (const place of ["resume", "home"]) {
    for (const device of ["linux", "__cloud_auto__"]) {
      test(`${place}: a folder project takes its own computer, not the remembered ${device === "linux" ? "device" : "cloud"}`, async () => {
        const t = await open(place, { device });
        const composer = composerAt(t, place);
        await composer.where.getByText("Mac").waitFor();
        expect(await composer.where.evaluate((el) => el.tagName)).toBe("SPAN"); // nothing to choose
        expect(await t.page.locator('[data-slot="only-you"]').count()).toBe(1);
        expect(await t.page.locator("body").innerText()).not.toContain(STAYS);
        await composer.field.fill("Review my notes");
        expect(await composer.send()).toMatchObject([{ projectId: "p", targetId: "mac", runOn: "target" }]);
        await t.close();
      }, 30_000);
    }
  }

  test("the repair opens the GitHub account of the folder it is shown at", async () => {
    const t = await open("settings");
    await t.page.getByRole("button", { name: "Add repository access" }).click();
    await t.page.waitForFunction(() => document.body.dataset.opened);
    expect(await t.page.evaluate(() => document.body.dataset.opened)).toBe("https://provider.invalid/secondary");
    await t.close();
  }, 30_000);

  test("a project whose device was removed is disabled in the workstream picker with an info tooltip explaining why", async () => {
    const t = await open("workstream", { orphan: true });
    await t.page.getByRole("textbox", { name: "Workstream name" }).fill("Review");
    await t.page.getByRole("combobox", { name: "Project" }).click();
    const row = t.page.locator('[data-slot="project-picker-row"]').filter({ hasText: "Notes" });
    await row.waitFor();
    const option = row.getByRole("option");
    expect(await option.getAttribute("aria-disabled")).toBe("true");
    expect(await row.getByText("Personal").isVisible()).toBe(true);
    // Clicking the disabled option does not select it.
    await option.click({ force: true });
    expect(await t.page.getByRole("combobox", { name: "Project" }).innerText()).toContain("No project");
    // Clicking the sibling info button explains why it cannot be selected (works on touch too).
    await row.locator('[data-slot="project-unavailable-info"]').click();
    await t.page.locator('[data-slot="project-unavailable-tooltip"]').getByText(`${REMOVED}.`).waitFor();
    await t.close();
  }, 30_000);

  test("New Captain never auto-selects an unusable project and explains why via info tooltip instead of a red form warning (TON-594)", async () => {
    const t = await open("remembered-captain", { orphan: true });
    // Remembered broken project falls back to No project with no red PlaceProblem banner.
    const trigger = t.page.getByRole("combobox", { name: "Project" });
    await trigger.getByText("No project").waitFor();
    expect(await t.page.locator('[data-slot="place-problem"]').count()).toBe(0);
    // Opening the Project picker shows Notes disabled with Personal badge and info tooltip.
    await trigger.click();
    const row = t.page.locator('[data-slot="project-picker-row"]').filter({ hasText: "Notes" });
    await row.waitFor();
    expect(await row.getByRole("option").getAttribute("aria-disabled")).toBe("true");
    expect(await row.getByText("Personal").isVisible()).toBe(true);
    await row.locator('[data-slot="project-unavailable-info"]').hover();
    await t.page.locator('[data-slot="project-unavailable-tooltip"]').getByText(`${REMOVED}.`).waitFor();
    await t.close();
  }, 30_000);

  test("ProjectPicker keeps Workspace scope for legacy shared folders, supports short-list keyboard pick, retains selection after search reopen, and shows scope on 390px (TON-594)", async () => {
    const sharedFolder = { id: "shared", name: "SharedNotes", targetId: "mac", cwd: "/w/shared", localFolder: true, runsOn: { anyDevice: false, devices: ["mac"], cloud: false, machines: false } };
    const extra = Array.from({ length: 6 }, (_, i) => ({ id: `p-${i}`, name: i === 5 ? "Foxtrot" : `Alpha-${i}`, targetId: "mac", cwd: `/w/a-${i}`, repoUrl: `https://github.com/acme/a-${i}.git`, runsOn: { anyDevice: true, cloud: true, machines: true } }));
    const broken = { id: "lost", name: "Lost", targetId: "", cwd: "/w/lost", onlyUserId: "u", localFolder: true, runsOn: { anyDevice: false, cloud: false, machines: false, why: REMOVED } };

    // 1. Legacy shared folder (localFolder without onlyUserId) reads Workspace on Home.
    const h = await open("home", { projects: { list: [sharedFolder] } });
    const hTrigger = h.page.locator('[data-slot="project-select"]');
    await hTrigger.click();
    const sRow = h.page.locator('[data-slot="project-picker-row"]').filter({ hasText: "SharedNotes" });
    await sRow.getByText("Workspace").waitFor();
    expect(await sRow.innerText()).not.toContain("Personal");
    await sRow.getByRole("option").click();
    expect(await hTrigger.innerText()).toContain("Workspace");
    await h.close();

    // 2. Short-list keyboard nav skips disabled row and picks next enabled row on Captain; scope badge stays visible at 390px.
    const c = await open("captain", { projects: { list: [broken, sharedFolder] } });
    await c.page.setViewportSize({ width: 390, height: 844 });
    const cTrigger = c.page.getByRole("combobox", { name: "Project" });
    await cTrigger.click();
    await c.page.locator('[data-slot="project-picker-row"]').first().waitFor();
    await c.page.keyboard.press("ArrowDown");
    await c.page.keyboard.press("Enter");
    expect(await cTrigger.innerText()).toContain("SharedNotes");
    expect(await cTrigger.locator('[data-slot="project-scope-badge"]').isVisible()).toBe(true);
    await c.close();

    // 3. Reopening after search keeps the selected project highlighted on Enter.
    const s = await open("captain", { projects: { list: extra } });
    const sTrigger = s.page.getByRole("combobox", { name: "Project" });
    await sTrigger.click();
    await s.page.getByRole("textbox", { name: "Search projects" }).fill("Fox");
    await s.page.keyboard.press("Enter");
    expect(await sTrigger.innerText()).toContain("Foxtrot");
    await sTrigger.click();
    await s.page.getByRole("textbox", { name: "Search projects" }).waitFor();
    await s.page.keyboard.press("Enter");
    expect(await sTrigger.innerText()).toContain("Foxtrot");
    await s.close();
  }, 45_000);

  test("the captain settings card marks a crew computer that doesn't fit, and saves the changed one", async () => {
    const t = await open("captain-card");
    await t.page.getByText(`${STAYS}.`).waitFor();
    const branch = t.page.getByPlaceholder("ton618");
    await branch.fill("lee2");
    const save = t.page.getByRole("button", { name: "Save defaults" });
    expect(await save.isDisabled()).toBe(true);
    await t.page.getByRole("combobox").nth(1).click();
    expect(await t.page.getByRole("option", { name: "Linux", exact: true }).isDisabled()).toBe(true);
    await t.page.getByRole("option", { name: "Same as bot" }).click();
    await save.click();
    await settle(t.page);
    const [patch] = t.posted("/api/captains/c");
    expect(patch.botConfig.crewTargetId).toBeUndefined();
    expect(patch.botConfig.branchPrefix).toBe("lee2");
    await t.close();
  }, 30_000);

  test("the captain settings card saves nothing while its project can't be found", async () => {
    const t = await open("captain-card", { projects: { list: [] } });
    await t.page.getByText("Its project isn't available.").first().waitFor();
    await t.page.getByPlaceholder("ton618").fill("lee2");
    expect(await t.page.getByRole("button", { name: "Save defaults" }).isDisabled()).toBe(true);
    await t.page.getByRole("combobox").first().click();
    expect(await t.page.getByRole("option", { name: "Linux", exact: true }).isDisabled()).toBe(true);
    expect(t.posted("/api/captains/c")).toEqual([]);
    await t.close();
  }, 30_000);

  // Enter before the server said everything (TH-2764): nothing is guessed, and nothing is sent.
  const composerAt = (t, place) => ({
    field: t.page.locator(place === "home" ? '[data-slot="composer-card"] textarea' : "textarea").first(),
    where: t.page.locator(place === "home" ? '[data-slot="target-select"]' : '[data-slot="palette-machine"]'),
    send: async function () {
      await this.field.press("Enter");
      await settle(t.page);
      return t.posted("/api/threads");
    },
  });
  for (const place of ["resume", "home"]) {
    test(`${place}: a folder project whose computer was removed sends nothing and keeps the text`, async () => {
      const t = await open(place, { orphan: true, device: "linux" });
      const composer = composerAt(t, place);
      await composer.field.fill("Review my notes");
      await composer.where.getByText("No computer").waitFor();
      expect(await composer.send()).toEqual([]);
      expect(await composer.field.inputValue()).toBe("Review my notes");
      if (place === "home") await t.page.getByRole("alert").getByText(`${REMOVED}.`).waitFor(); // also on a phone, where nothing has a tooltip
      await t.close();
    }, 30_000);

    test(`${place}: a remembered device isn't taken for the cloud while the devices load`, async () => {
      const slow = { "/api/targets": gate() };
      const t = await open(place, { saved: true, device: "mac", slow });
      const composer = composerAt(t, place);
      await composer.field.fill("Review my notes");
      await t.page.getByText("Notes", { exact: true }).first().waitFor();
      expect(await composer.send()).toEqual([]);
      expect(await composer.where.innerText()).not.toContain("Cloud");
      slow["/api/targets"].resolve();
      await composer.where.getByText("Mac").waitFor();
      expect(await composer.send()).toMatchObject([{ projectId: "p", targetId: "mac", runOn: "target", initialMessage: "Review my notes" }]);
      await t.close();
    }, 30_000);
  }

  test("a new captain or workstream waits for the devices", async () => {
    const slow = { "/api/targets": gate() };
    const captain = await open("remembered-captain", { device: "linux", slow });
    await captain.page.getByRole("textbox", { name: "Captain name" }).fill("New captain");
    await settle(captain.page);
    expect(await captain.page.getByRole("button", { name: "Create Captain" }).isDisabled()).toBe(true);
    const stream = await open("workstream", { slow });
    await stream.page.getByRole("textbox", { name: "Workstream name" }).fill("Review");
    await pickNotes(stream.page);
    const create = stream.page.getByRole("button", { name: "Create workstream" });
    expect(await create.isDisabled()).toBe(true);
    expect(await stream.page.locator('[data-slot="place-problem"]').count()).toBe(0);
    const dialog = stream.page.locator('[data-slot="new-workstream-form"]');
    expect(await dialog.innerText()).not.toContain("Cloud"); // neither the row nor the preview guesses
    slow["/api/targets"].resolve();
    await captain.page.getByText(`${STAYS}.`).waitFor();
    expect(captain.posted("/api/captains")).toEqual([]);
    await stream.page.locator('[data-slot="workstream-machine"]').getByText("Mac").waitFor();
    expect(await create.isEnabled()).toBe(true);
    await captain.close();
    await stream.close();
  }, 30_000);
});
