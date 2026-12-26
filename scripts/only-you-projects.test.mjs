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

// The reasons as the server writes them (protocol.Project.Places).
const STAYS = "Notes runs only on its device until its Git address works. Check it again in the project's settings";
const REMOVED = "Notes ran only on its device, which was removed. Give it a Git address that works in the project's settings";
const gate = () => Promise.withResolvers();

/** Opens a page of the fixture and answers its requests. */
async function open(place, { projects, saved, orphan, device, slow = {}, cloud = true, machines = true } = {}) {
  const context = await browser.newContext({ serviceWorkers: "block" });
  const page = await context.newPage();
  page.setDefaultTimeout(6000);
  const sent = [], errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  // `runsOn` as the server says it (protocol.Project.Places).
  const runsOn = saved ? { anyDevice: true, cloud: true, machines: false, why: "Notes is only yours" } : { anyDevice: false, devices: orphan ? undefined : ["mac"], cloud: false, machines: false, why: orphan ? REMOVED : STAYS };
  const notes = { id: "p", name: "Notes", targetId: orphan ? "" : "mac", cwd: "/w/notes", onlyUserId: "u", runsOn, ...(saved ? { repoUrl: "https://github.com/acme/notes.git" } : {}) };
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
    "/api/integrations/github": { installations: ["primary", "secondary"].map((account) => ({ account, manageUrl: `https://provider.invalid/${account}` })) },
    "/api/projects/p/git-address": { address: "", detected: "https://github.com/primary/story.git", canEdit: true,
      check: { ok: false, status: "no_access", message: "notes: the ton618 GitHub App on secondary doesn't include secondary/notes", fix: "add_repo_access", address: "https://github.com/secondary/notes.git" } },
    "/api/captains": [{ id: "c", title: "Review", workspaceId: "ws", visibility: "private", harness: "claude-code", modelKey: "m", routeId: "r", targetId: "mac", botConfig: { crewTargetId: "linux", branchPrefix: "lee" } }],
    "/api/threads": { id: "thread", firstMessage: { stored: true } },
  };
  await context.routeWebSocket("**/*", (socket) => socket.close());
  await context.route("**/*", async (route) => {
    const request = route.request(), url = new URL(request.url()), path = url.pathname;
    if (url.hostname !== "fixture.invalid") return route.abort();
    if (path === `/${place}`) return route.fulfill({ contentType: "text/html", body: `<link rel="stylesheet" href="/app.css"><div id="root"></div><script type="module" src="/fixture.js"></script>` });
    if (path === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (path === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    const body = request.method() === "GET" ? undefined : request.postDataJSON();
    if (body) sent.push({ path, body });
    if (path.startsWith("/api/captains") && body) return route.fulfill({ json: { ...answers["/api/captains"][0], ...body } });
    if (path === "/api/projects/p") return projects?.list ? route.fulfill({ status: 404, json: { message: "project not found" } }) : route.fulfill({ json: notes });
    if (path === "/api/projects/scoped") return route.fulfill({ json: { ...notes, id: "new", onlyUserId: body.scope === "personal" ? "u" : undefined } });
    if (path === "/api/projects") {
      await projects?.promise;
      return route.fulfill({ json: projects?.list ?? [notes] });
    }
    await slow[path]?.promise;
    return route.fulfill({ json: answers[path] ?? [] });
  });
  await page.goto(`https://fixture.invalid/${place}${device ? `?device=${device}` : ""}`);
  if (!["footer", "settings", "captain-card"].includes(place)) await page.getByRole("button", { name: "Open it" }).click();
  const posted = (path) => sent.filter((s) => s.path === path).map((s) => s.body);
  return { context, page, posted, errors, close: () => context.close() };
}
const settle = (page) => page.waitForTimeout(350);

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
    // A project that only its person opens can't be picked while others are invited, and the list says why (TON-535).
    const projects = t.page.getByRole("combobox", { name: "Project", exact: true });
    await projects.click();
    const notes = t.page.getByRole("option", { name: "Notes" });
    await notes.getByText("Only you").waitFor();
    expect(await notes.getAttribute("aria-disabled")).toBe("true");
    await t.page.keyboard.press("Escape");
    await notes.waitFor({ state: "detached" });
    await t.page.getByRole("button", { name: "Remove Sam" }).click();
    await pickNotes(t.page);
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
    await pick(t.page, "Project", "Notes");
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

  test("a project whose device was removed starts no workstream, and says why", async () => {
    const t = await open("workstream", { orphan: true });
    await t.page.getByRole("textbox", { name: "Workstream name" }).fill("Review");
    await pickNotes(t.page);
    await t.page.locator('[data-slot="new-workstream-footer"]').getByText(`${REMOVED}.`).waitFor();
    expect(await t.page.getByRole("button", { name: "Create workstream" }).isDisabled()).toBe(true);
    await t.close();
  }, 30_000);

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
