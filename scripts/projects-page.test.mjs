import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";
import { answers, openPage, PROJECTS } from "./projects-page-data.mjs";

// The Projects page in a real browser with invented data (TON-408).
let browser, script, css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture("packages/views/projects/__tests__/projects-page.fixture.tsx"), buildAppCss()]);
  browser = await chromium.launch();
}, 180_000);
afterAll(() => browser?.close());

const open = (options = {}) => openPage(browser, { script, css, ...options });
const names = (page, title) => page.locator(`section[aria-label="${title}"] [data-slot$="project-row"] .text-label`).allInnerTexts();

/** Another person signs in, or the workspace changes, in a second tab. */
async function changeReader(page, data, who) {
  const [userId, workspace] = who === "person" ? ["noa", "ws"] : ["u", "ws-2"];
  data["/api/auth/me"] = { userId, name: "Next", kind: "user", role: "member", activeWorkspaceId: workspace, workspaces: [{ id: workspace }] };
  const tab = await page.context().newPage();
  await tab.goto("https://fixture.invalid/other-tab");
  await tab.evaluate(() => localStorage.setItem("ton618.activeWorkspaceId", "changed"));
  await page.waitForFunction((r) => window.reader === r, `${userId} ${workspace}`);
  await tab.close();
}

const GITHUB = { appConfigured: true, account: { login: "leepark", connected: true }, installations: [{ id: 1, account: "leepark", accountType: "User" }] };

describe.skipIf(!hasChromium())("a folder whose computer was removed (TON-577)", () => {
  const why = "Reading notes has no folder on a computer any more, so nothing can run in it";
  const gone = { ...PROJECTS[0], targetId: "", cwd: "", locations: [], localFolder: true, runsOn: { anyDevice: false, cloud: false, machines: false, why }, folders: [{ id: "pf", name: "Reading notes", primary: true, paths: [] }] };
  const start = (notes, path, more = {}) => open({
    path, ...more,
    data: { ...answers({ projects: [notes, ...PROJECTS.slice(1)] }), "/api/projects/notes": notes, "/api/projects/notes/locations": notes,
      "/api/targets/mac/dirs": [{ path: "/Users/lee/notes", name: "notes", isGitRepo: true, branch: "main" }, { path: "/Users/lee/photos", name: "photos", isGitRepo: false }] },
  });
  const ways = {
    "its page": ["/projects/notes", (page) => page.locator('[data-slot="project-folders"]')],
    "its drawer": ["/projects", async (page) => {
      await page.locator('[data-slot="project-row"]', { hasText: "Reading notes" }).click();
      return page.getByRole("dialog", { name: "Project" });
    }],
    "its menu": ["/projects", async (page) => {
      await page.getByRole("button", { name: "Actions for Reading notes" }).click();
      return page.getByRole("menu");
    }],
  };

  for (const [name, [path, place]] of Object.entries(ways)) {
    test(`${name}: only an own computer that is online, only a Git repository, and one request`, async () => {
      for (const more of [{}, { repoUrl: "https://git.example.org/lee/notes.git" }]) { // an address elsewhere is no reason to clone
        const t = await start({ ...gone, needsComputer: true, ...more }, path);
        await (await place(t.page)).getByText("Add a machine").click();
        const box = t.page.locator('[data-slot="new-project-dialog"]');
        await box.getByRole("option", { name: /MacBook Pro/ }).waitFor();
        expect(await box.getByRole("option", { name: /Studio server|Cloud/ }).count()).toBe(0); // the workspace's
        expect(await box.getByRole("option", { name: /Mac mini/ }).getAttribute("aria-disabled")).toBe("true");
        await box.getByRole("option", { name: /MacBook Pro/ }).click();
        const field = box.getByRole("textbox", { name: "Folder on MacBook Pro" });
        const sent = () => t.sent.filter((s) => s.path.endsWith("/locations"));
        await box.getByRole("option", { name: /photos.*Not a git repository/ }).click();
        await t.page.waitForTimeout(300);
        await field.press("Meta+Enter");
        await box.getByText("Select a Git repository folder").first().waitFor();
        expect(sent()).toEqual([]);
        await field.fill("~/");
        await box.getByRole("option", { name: /^notes/ }).click();
        await box.getByRole("button", { name: "Select notes" }).click();
        await box.waitFor({ state: "detached" });
        expect(sent().map((s) => [s.path, s.body.targetId, s.body.path.replace("/Users/lee", "~"), Boolean(s.body.clone)])).toEqual([["/api/projects/notes/locations", "mac", "~/notes", false]]);
        await t.page.getByText("Reading notes is on MacBook Pro").waitFor();
        expect(t.errors).toEqual([]);
        await t.close();
      }
    }, 40_000);

    test(`${name}: nothing to choose while its computer is there, or when the server doesn't offer it`, async () => {
      for (const notes of [PROJECTS[0], gone]) {
        const t = await start({ ...notes, folders: gone.folders }, path);
        const at = await place(t.page);
        await at.waitFor();
        await t.page.waitForTimeout(300);
        const add = at.getByText("Add a machine");
        if (name === "its menu") expect(await t.page.getByRole("menuitem", { name: "Add a machine" }).getAttribute("aria-disabled")).toBe("true");
        else expect(await add.count()).toBe(0);
        await t.close();
      }
    }, 30_000);
  }

  const go = (page, to) => page.evaluate((to) => window.goTo(to), to);
  for (const width of [390, 1440]) {
    test(`Back to another project ends the dialog, so no folder goes to the wrong one (${width})`, async () => {
      const web = { ...PROJECTS[2], folders: [{ id: "a", name: "storefront", primary: true, paths: [{ targetId: "studio", path: "/home/studio/storefront" }] }] };
      const notes = { ...gone, needsComputer: true };
      const t = await open({ path: "/projects/web", width, data: { ...answers({ projects: [notes, web] }), "/api/projects/web": web, "/api/projects/notes": notes,
        "/api/targets/studio/dirs": [{ path: "/home/studio/tokens", name: "tokens", isGitRepo: true }] } });
      const card = t.page.locator('[data-slot="project-folders"]'), box = t.page.locator('[data-slot="new-project-dialog"]');
      await card.getByText("storefront", { exact: true }).waitFor();
      await go(t.page, "/projects/notes");
      await card.getByRole("button", { name: "Add a machine" }).click();
      await box.getByRole("option", { name: /MacBook Pro/ }).click();
      await box.getByRole("option", { name: /^notes/ }).click();
      await box.getByRole("button", { name: "Select notes" }).waitFor();
      await go(t.page, -1);
      await box.waitFor({ state: "detached" });
      // The same for "Add folder", forward again.
      await card.getByRole("button", { name: "Add folder" }).click();
      await box.getByRole("option", { name: /^tokens/ }).waitFor();
      await go(t.page, 1);
      await box.waitFor({ state: "detached" });
      await card.getByRole("button", { name: "Add a machine" }).click(); // the page is usable
      await box.getByRole("option", { name: /MacBook Pro/ }).waitFor();
      expect([t.sent.filter((s) => s.path.startsWith("/api/projects/")), t.errors]).toEqual([[], []]);
      await t.close();
    }, 30_000);
  }

  test("the move itself: the dialog closes, it is said once, and the page shows the new computer and can be used", async () => {
    const data = { ...answers({ projects: [{ ...gone, needsComputer: true }] }), "/api/projects/notes": { ...gone, needsComputer: true } };
    const moved = { ...PROJECTS[0], localFolder: true, folders: [{ ...gone.folders[0], paths: [{ targetId: "mac", path: "/Users/lee/notes" }] }] };
    const t = await open({ path: "/projects/notes", data, onRequest: ({ method, path }) => {
      if (method !== "POST" || !path.endsWith("/locations")) return undefined;
      Object.assign(data, { "/api/projects/notes": moved, "/api/projects": [moved] });
      return { json: moved };
    } });
    const card = t.page.locator('[data-slot="project-folders"]'), box = t.page.locator('[data-slot="new-project-dialog"]');
    await card.getByRole("button", { name: "Add a machine" }).click();
    await box.getByRole("option", { name: /MacBook Pro/ }).click();
    await box.getByRole("option", { name: /^notes/ }).click();
    await box.getByRole("button", { name: "Select notes" }).click();
    await box.waitFor({ state: "detached" });
    await t.page.getByText("Reading notes is on MacBook Pro").waitFor();
    await card.getByText("~/notes").waitFor();
    expect(await card.getByText("Add a machine").count()).toBe(0);
    await t.page.getByRole("tab", { name: "Files" }).click();
    await t.page.waitForFunction(() => window.address === "/projects/notes?tab=files");
    expect([t.sent.filter((s) => s.path.endsWith("/locations")).length, await t.page.getByText("Reading notes is on MacBook Pro").count(), t.errors]).toEqual([1, 1, []]);
    await t.close();
  }, 30_000);

  test("an open dialog stays through other changes, and ends when the project has a computer again", async () => {
    for (const step of ["machine", "folder"]) {
      const data = { ...answers({ projects: [{ ...gone, needsComputer: true }] }), "/api/projects/notes": { ...gone, needsComputer: true } };
      const t = await open({ path: "/projects/notes", data });
      const box = t.page.locator('[data-slot="new-project-dialog"]');
      const change = async (notes) => {
        Object.assign(data, { "/api/projects/notes": notes, "/api/projects": [notes] });
        await t.page.evaluate(() => window.refetchProjects());
      };
      await t.page.getByRole("button", { name: "Add a machine" }).click();
      if (step === "folder") await box.getByRole("option", { name: /MacBook Pro/ }).click();
      const there = step === "folder" ? box.getByRole("option", { name: /^notes/ }) : box.getByRole("option", { name: /MacBook Pro/ });
      await there.waitFor();
      await change({ ...gone, needsComputer: true, name: "Renamed notes" });
      await t.page.getByRole("heading", { name: "Renamed notes", includeHidden: true }).first().waitFor({ state: "attached" });
      expect(await there.count()).toBe(1);
      await change({ ...PROJECTS[0], localFolder: true, folders: gone.folders });
      await box.waitFor({ state: "detached" });
      expect([t.sent.filter((s) => s.path.endsWith("/locations")), t.errors]).toEqual([[], []]);
      await t.close();
    }
  }, 30_000);

  test("its page on a phone, light and dark: the action stays on its line and is easy to hit", async () => {
    for (const dark of [false, true]) {
      const t = await start({ ...gone, needsComputer: true }, "/projects/notes", { width: 390, height: 844, dark });
      await t.page.getByRole("button", { name: "Add a machine" }).tap();
      await t.page.locator('[data-slot="new-project-dialog"]').getByRole("option", { name: /MacBook Pro/ }).waitFor();
      expect(await t.page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
      await t.close();
    }
  }, 30_000);
});

describe.skipIf(!hasChromium())("the Projects page", () => {
  test("a member sees their own and the workspace's, and asks for nobody else's", async () => {
    const asked = [];
    const t = await open({ onRequest: ({ path }) => void asked.push(path) });
    await t.page.getByText("Orders API").waitFor();
    expect(await names(t.page, "Your projects")).toEqual(["Reading notes", "Portfolio site"]);
    expect(await names(t.page, "Workspace projects")).toEqual(["Storefront", "Orders API", "Handbook"]);
    expect(await t.page.getByText("Weekend game").count()).toBe(0);
    expect(await t.page.getByRole("button", { name: "Members" }).count()).toBe(0);
    expect(asked).not.toContain("/api/projects/members");
    await t.page.getByRole("button", { name: "Workspace", exact: true }).click();
    expect(await t.page.locator('section[aria-label="Your projects"]').count()).toBe(0);
    await t.page.keyboard.press("/");
    await t.page.getByRole("textbox", { name: "Search projects" }).fill("handb");
    expect(await names(t.page, "Workspace projects")).toEqual(["Handbook"]);
    expect(t.errors).toEqual([]);
    await t.close();
  }, 30_000);

  test("an admin sees that members have projects, with nothing to open or change", async () => {
    const t = await open({ data: answers({ role: "admin" }) });
    await t.page.getByText("Weekend game").waitFor();
    expect(await names(t.page, "Members' projects")).toEqual(["Weekend game", "Checkout spike"]);
    const section = t.page.locator(`section[aria-label="Members' projects"]`);
    expect(await section.getByRole("button", { name: /^Actions for/ }).count()).toBe(0);
    await section.getByText("Weekend game").click();
    const drawer = t.page.getByRole("dialog", { name: "Project" });
    await drawer.getByText("Only Noa Weiss can open it").waitFor();
    expect(await drawer.getByRole("button", { name: /Open project|New thread|Pin|Share|Add a machine/ }).count()).toBe(0);
    await t.close();
  }, 30_000);

  test("somebody who isn't an admin any more loses that section with the next answer, and it isn't asked for again and again", async () => {
    let role = "admin", asked = 0;
    const t = await open({
      onRequest: ({ path }) => {
        if (path === "/api/auth/me") return { json: answers({ role })[path] };
        if (path !== "/api/projects/members") return undefined;
        asked++;
        return role === "admin" ? undefined : { status: 403, json: { code: "admin_only", message: "Only admins" } };
      },
      data: answers({ role: "admin" }),
    });
    await t.page.getByText("Weekend game").waitFor();
    role = "member";
    // What a change of any project makes the app do.
    await t.page.locator('[data-slot="project-row"]', { hasText: "Storefront" }).click();
    await t.page.keyboard.press("Escape");
    await t.page.evaluate(() => window.refetchProjects());
    await t.page.getByText("Weekend game").waitFor({ state: "detached" });
    const before = asked;
    await t.page.waitForTimeout(600);
    expect(asked).toBe(before);
    expect(before).toBeLessThanOrEqual(3);
    expect(await names(t.page, "Workspace projects")).toHaveLength(3);
    await t.close();
  }, 30_000);

  test("sharing asks first, says that it is one-way, and nothing about threads, which stay private", async () => {
    const t = await open();
    await t.page.locator('[data-slot="project-row"]', { hasText: "Reading notes" }).click();
    const share = t.page.getByRole("button", { name: "Share with the workspace" });
    expect(await share.isDisabled()).toBe(true); // its folder has no address yet
    await t.page.keyboard.press("Escape");
    await t.page.locator('[data-slot="project-row"]', { hasText: "Portfolio site" }).click();
    await share.click();
    const ask = t.page.getByRole("dialog", { name: "Share Portfolio site?" });
    const text = await ask.innerText();
    expect(text).toContain("Everyone in the workspace will see the project");
    expect(text).toContain("you can't make it personal again");
    expect(text).not.toMatch(/thread/i);
    expect(t.sent.filter((s) => s.method === "PATCH")).toEqual([]);
    await ask.getByRole("button", { name: "Share with the workspace" }).click();
    await t.page.waitForTimeout(300);
    expect(t.sent.filter((s) => s.method === "PATCH")).toEqual([{ method: "PATCH", path: "/api/projects/site", body: { shared: true } }]);
    await t.close();
  }, 30_000);

  for (const scope of ["personal", "workspace"]) {
    test(`${scope} chosen in Step 1: repo binds no runtime; Workspace disables Folder on a machine and Empty project with info icon`, async () => {
      const t = await open({ data: { ...answers(), "/api/integrations/github": GITHUB } });
      const box = t.page.locator('[data-slot="new-project-dialog"]');
      const label = scope === "personal" ? "Personal" : "Workspace";
      const start = async () => {
        await t.page.getByRole("button", { name: "New project" }).click();
        await box.getByText("Who is this project for?").waitFor();
        expect(await box.getByRole("radio").count()).toBe(0); // no scope toggle in footer
        await box.getByRole("option", { name: new RegExp(`^${label}`) }).click();
        await box.getByText("Where does this project live?").waitFor();
        expect(await box.locator('[data-slot="new-project-scope-badge"]').innerText()).toBe(label);
      };
      await start();
      if (scope === "personal") {
        await box.getByRole("option", { name: /Folder on a machine/ }).click();
        await box.getByRole("option", { name: /MacBook/ }).click();
        await box.getByRole("checkbox", { name: "Select storefront" }).click();
        await box.getByRole("textbox").press("Meta+Enter");
        await box.getByText("Devices and the cloud").waitFor();
        await box.getByRole("button", { name: "Create storefront" }).last().click();
        await box.waitFor({ state: "detached" });
        await start();
        await box.getByRole("option", { name: /Empty project/ }).click();
        expect(await box.getByRole("option", { name: /Cloud/ }).count()).toBe(0);
        await box.getByRole("option", { name: /MacBook/ }).click();
        await box.getByRole("textbox", { name: "Project name" }).fill("sketch");
        await box.getByRole("button", { name: "Create sketch" }).last().click();
        await box.waitFor({ state: "detached" });
        await start();
      } else {
        for (const name of [/Folder on a machine/, /Empty project/]) {
          const row = box.getByRole("option", { name });
          expect(await row.getAttribute("aria-disabled")).toBe("true");
          await row.click({ force: true });
          await t.page.waitForTimeout(100);
          expect(await box.getByText("Where does this project live?").count()).toBe(1);
        }
        const info = box.locator('[data-slot="source-disabled-info"]').first();
        await info.hover();
        await t.page.getByText("Personal only — folder projects run only on your own device").waitFor();
        // Esc returns to Step 1 and re-choosing Workspace keeps it cleanly
        await t.page.keyboard.press("Escape");
        await box.getByText("Who is this project for?").waitFor();
        await box.getByRole("option", { name: /^Workspace/ }).click();
      }
      await box.getByRole("option", { name: /GitHub repository/ }).click();
      await box.getByRole("textbox", { name: "Search repositories" }).fill("https://github.com/acme/web");
      await box.getByRole("option", { name: /acme\/web/ }).click();
      await box.getByRole("textbox", { name: "Project name" }).waitFor();
      expect(await box.getByText("Location", { exact: true }).count()).toBe(0);
      expect(await box.getByRole("button", { name: /Choose a machine/ }).count()).toBe(0);
      expect(await box.getByRole("button", { name: /^Branch/ }).count()).toBe(1);
      await box.getByRole("button", { name: "Create web" }).last().click();
      await box.waitFor({ state: "detached" });
      const made = t.sent.filter((s) => s.path === "/api/projects/scoped").map((s) => [s.body.name, s.body.scope, s.body.targetId]);
      expect(made).toEqual(scope === "personal" ? [["storefront", "personal", "mac"], ["sketch", "personal", "mac"], ["web", "personal", ""]] : [["web", "workspace", ""]]);
      expect(t.errors).toEqual([]);
      await t.close();
    }, 30_000);
  }

  // Before a personal project is made the person reads that admins learn its name (Step 1), at 1440 and 390.
  for (const width of [1440, 390]) {
    test(`Step 1 scope choice fits with keyboard and touch, ${width} wide`, async () => {
      const t = await open({ width });
      const box = t.page.locator('[data-slot="new-project-dialog"]');
      await t.page.getByRole("button", { name: "New project" }).click();
      await box.getByText("Only you can see and open it. Admins see its name.").waitFor();
      expect(await t.page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
      // ArrowDown + Enter selects Workspace and moves to Step 2
      await t.page.keyboard.press("ArrowDown");
      await t.page.keyboard.press("Enter");
      await box.getByText("Where does this project live?").waitFor();
      expect(await box.locator('[data-slot="new-project-scope-badge"]').innerText()).toBe("Workspace");
      expect(await t.page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
      if (width < 640) {
        const infos = box.locator('[data-slot="source-disabled-info"]');
        const tip = t.page.locator('[data-slot="tooltip-content"][data-open]', { hasText: "Personal only — folder projects run only on your own device" });
        for (let i = 0; i < 2; i++) {
          await infos.nth(i).tap();
          await tip.waitFor();
          await t.page.waitForTimeout(400); // stays open through reading, never flashes closed
          expect(await tip.isVisible()).toBe(true);
        }
        await infos.nth(1).tap();
        await tip.waitFor({ state: "detached" });
      }
      await t.close();
    }, 30_000);
  }

  test("a late or changed workspace policy never silently widens Personal to Workspace (TON-593 H1)", async () => {
    const data = { ...answers(), "/api/integrations/github": GITHUB };
    const t = await open({ data });
    const box = t.page.locator('[data-slot="new-project-dialog"]');
    await t.page.getByRole("button", { name: "New project" }).click();
    await box.getByRole("option", { name: /^Personal/ }).click();
    await box.getByRole("option", { name: /GitHub repository/ }).click();
    await box.getByRole("textbox", { name: "Search repositories" }).fill("https://github.com/acme/secret");
    await box.getByRole("option", { name: /acme\/secret/ }).click();
    const name = box.getByRole("textbox", { name: "Project name" });
    await name.fill("Private draft");
    // Workspace disables private threads while Create sheet is open
    data["/api/bootstrap"].workspace.allowPrivateThreads = false;
    const ready = t.page.waitForResponse((r) => r.url().endsWith("/api/bootstrap"));
    await t.page.evaluate(() => window.refetchProjects());
    await ready;
    await box.locator('[data-slot="scope-invalid-notice"]').waitFor();
    expect(await box.locator('[data-slot="new-project-scope-badge"]').innerText()).toBe("Personal");
    await name.press("Enter");
    await t.page.waitForTimeout(250);
    expect(t.sent.filter((s) => s.path === "/api/projects/scoped")).toEqual([]);
    expect(await name.inputValue()).toBe("Private draft");
    // Explicit choice lets it proceed as Workspace
    await box.getByRole("button", { name: "Switch to Workspace" }).click();
    expect(await box.locator('[data-slot="new-project-scope-badge"]').innerText()).toBe("Workspace");
    await box.getByRole("button", { name: "Create Private draft" }).last().click();
    await box.waitFor({ state: "detached" });
    expect(t.sent.filter((s) => s.path === "/api/projects/scoped").map((s) => [s.body.name, s.body.scope])).toEqual([["Private draft", "workspace"]]);
    expect(t.errors).toEqual([]);
    await t.close();
  }, 30_000);

  test("Step 1 policy edges: Enter on disabled info button stays on Step 1, no code provider disables Workspace, Branch keeps pill", async () => {
    // 1. allowPrivateThreads: false -> Enter on Personal info button never selects Workspace
    const restricted = answers();
    restricted["/api/bootstrap"].workspace.allowPrivateThreads = false;
    const t1 = await open({ data: restricted });
    const box1 = t1.page.locator('[data-slot="new-project-dialog"]');
    await t1.page.getByRole("button", { name: "New project" }).click();
    const info = box1.locator('[data-slot="scope-disabled-info"]');
    await info.waitFor();
    await box1.getByRole("listbox").focus();
    await t1.page.keyboard.press("Tab");
    await t1.page.keyboard.press("Enter");
    await t1.page.waitForTimeout(150);
    expect(await box1.getByText("Who is this project for?").count()).toBe(1);
    await t1.close();

    // 2. codeProvider: null -> Workspace is disabled in Step 1
    const noHost = answers();
    noHost["/api/bootstrap"].codeProvider = null;
    const t2 = await open({ data: noHost });
    const box2 = t2.page.locator('[data-slot="new-project-dialog"]');
    await t2.page.getByRole("button", { name: "New project" }).click();
    expect(await box2.getByRole("option", { name: /^Workspace/ }).getAttribute("aria-disabled")).toBe("true");
    await t2.close();

    // 3. Branch step keeps the scope pill
    const t3 = await open({ data: { ...answers(), "/api/integrations/github": GITHUB } });
    const box3 = t3.page.locator('[data-slot="new-project-dialog"]');
    await t3.page.getByRole("button", { name: "New project" }).click();
    await box3.getByRole("option", { name: /^Workspace/ }).click();
    await box3.getByRole("option", { name: /GitHub repository/ }).click();
    await box3.getByRole("textbox", { name: "Search repositories" }).fill("https://github.com/acme/web");
    await box3.getByRole("option", { name: /acme\/web/ }).click();
    await box3.getByRole("button", { name: /^Branch/ }).click();
    await box3.getByRole("textbox", { name: "Default branch" }).waitFor();
    expect(await box3.locator('[data-slot="new-project-scope-badge"]').innerText()).toBe("Workspace");
    await t3.close();
  }, 40_000);

  test("a project that is deleted, or not theirs to see any more, leaves its own page", async () => {
    let gone = false;
    const docs = answers()["/api/projects"].find((p) => p.id === "docs");
    const t = await open({ path: "/projects/docs", onRequest: ({ path }) => (path !== "/api/projects/docs" ? undefined : gone ? { status: 404, json: { code: "not_found", message: "project not found" } } : { json: docs }) });
    await t.page.getByRole("heading", { name: "Handbook" }).waitFor();
    gone = true;
    await t.page.evaluate(() => window.refetchProjects());
    await t.page.getByText("Project not found").first().waitFor();
    expect(await t.page.getByRole("heading", { name: "Handbook" }).count()).toBe(0);
    await t.close();
  }, 30_000);

  test("a deleted workspace project leaves the list and its drawer", async () => {
    const data = answers();
    const t = await open({ data });
    await t.page.locator('[data-slot="project-row"]', { hasText: "Handbook" }).click();
    await t.page.getByRole("button", { name: "Open project" }).waitFor();
    data["/api/projects"] = data["/api/projects"].filter((p) => p.id !== "docs");
    await t.page.evaluate(() => window.refetchProjects());
    await t.page.getByRole("button", { name: "Open project" }).waitFor({ state: "detached" });
    expect(await names(t.page, "Workspace projects")).toEqual(["Storefront", "Orders API"]);
    await t.close();
  }, 30_000);

  describe("the notices on a project's own page", () => {
    const site = () => ({ ...answers()["/api/projects"].find((p) => p.id === "site"), name: "Personal Maple", folders: [{ id: "a", name: "maple", primary: true, paths: [] }, { id: "b", name: "maple-notes", primary: false, paths: [] }] });
    const own = async (tab, answer) => {
      const sent = Promise.withResolvers(), end = Promise.withResolvers();
      const data = answers();
      const t = await open({
        data,
        path: `/projects/site?tab=${tab}`,
        onRequest: async ({ method, path }) => {
          if (path === "/api/projects/site" && method === "GET") return { json: site() };
          if (path === "/api/projects/site/git-address") return { json: { canEdit: true, check: { ok: true, status: "ok", message: "" } } };
          if (method === "GET" || !path.startsWith("/api/projects/site")) return undefined;
          sent.resolve();
          await end.promise;
          return answer ?? { json: site() };
        },
      });
      await t.page.getByRole("heading", { name: "Personal Maple" }).waitFor();
      return { ...t, sent: sent.promise, end: end.resolve, change: (who) => changeReader(t.page, data, who) };
    };
    const act = {
      settings: { do: (page) => page.getByRole("button", { name: "Save changes" }).click(), good: "Project settings saved", bad: "Personal Maple is busy" },
      overview: { do: async (page) => { await page.getByRole("button", { name: "More for maple-notes" }).click(); await page.getByRole("menuitem", { name: /Remove/ }).click(); }, good: "Removed maple-notes from Personal Maple", bad: "Personal Maple is busy" },
    };
    const busy = { status: 409, json: { code: "x", message: "Personal Maple is busy" } };
    for (const [tab, { do: run, good, bad }] of Object.entries(act)) {
      for (const [answer, note] of [[undefined, good], [busy, bad]]) {
        test(`${tab}: "${note}" goes when somebody else signs in, and isn't said after that`, async () => {
          for (const late of [false, true]) {
            const t = await own(tab, answer);
            await run(t.page);
            await t.sent;
            if (late) await t.change("person");
            t.end();
            if (!late) {
              await t.page.getByText(note).first().waitFor();
              await t.change("workspace");
            }
            await t.page.waitForTimeout(500);
            expect([late, await t.page.getByText(note).count()]).toEqual([late, 0]);
            expect(t.errors).toEqual([]);
            await t.close();
          }
        }, 30_000);
      }
    }
  });

  describe("a project that takes long to create", () => {
    const slow = async (answer, { path: page, onRequest } = {}) => {
      const sent = Promise.withResolvers(), end = Promise.withResolvers();
      const data = { ...answers(), "/api/integrations/github": GITHUB };
      let listStops = false; // no new list from the server any more: what stands there was put there by the page
      const t = await open({
        data,
        path: page,
        onRequest: async ({ path }) => {
          const own = onRequest?.({ path });
          if (own) return own;
          if (path === "/api/projects" && listStops) return new Promise(() => undefined);
          if (path !== "/api/projects/scoped") return undefined;
          sent.resolve();
          await end.promise;
          return answer;
        },
      });
      const box = t.page.locator('[data-slot="new-project-dialog"]');
      const start = async () => {
        await t.page.getByRole("button", { name: "New project" }).click();
        await box.getByRole("option", { name: /^Personal/ }).click();
      };
      const name = box.getByRole("textbox", { name: "Project name" });
      /** On to the Create sheet with this repository. */
      const repository = async (address) => {
        await box.getByRole("option", { name: /GitHub repository/ }).click();
        await box.getByRole("textbox", { name: "Search repositories" }).fill(address);
        await box.getByRole("option", { name: /^Use / }).click();
        await name.waitFor();
      };
      const posts = () => t.sent.filter((s) => s.path === "/api/projects/scoped").length;
      const change = (who) => changeReader(t.page, data, who);
      const createFirst = async () => {
        await start();
        await repository("https://github.com/a/first");
        await box.getByRole("button", { name: /^Create first/ }).last().click();
        await sent.promise;
      };
      return { ...t, data, box, start, name, repository, posts, change, createFirst, stopList: () => (listStops = true), sent: sent.promise, end: end.resolve };
    };
    const addMachine = async (t, step) => {
      await t.page.waitForFunction(() => window.reader === "u ws");
      await t.page.getByRole("button", { name: "Actions for Portfolio site" }).click();
      await t.page.getByRole("menuitem", { name: "Add a machine" }).click();
      const machine = t.box.getByRole("option", { name: /Studio server/ });
      await machine.waitFor();
      if (step === "the machines") return;
      await machine.click();
      await t.box.getByRole("textbox", { name: "Clone into" }).fill("/custom/folder");
    };
    const refused = { status: 500, json: { code: "x", message: "The disk is full" } };

    for (const [way, answer, note] of [["Back", undefined, "Created first"], ["closed", undefined, "Created first"], ["Back", refused, "first wasn't created"], ["closed", refused, "first wasn't created"]]) {
      test(`${way} meanwhile: "${note}" is said, and the next draft stays`, async () => {
        const t = await slow(answer);
        await t.start();
        await t.repository("https://github.com/a/first");
        await t.box.getByRole("button", { name: /^Create first/ }).last().click();
        await t.sent;
        if (way === "Back") for (let i = 0; i < 2; i++) await t.page.keyboard.press("Escape");
        else {
          await t.page.mouse.click(5, 5);
          await t.box.waitFor({ state: "detached" });
          await t.start();
        }
        await t.repository("https://github.com/b/next");
        await t.name.fill("my next one");
        t.end();
        await t.page.getByText(note).first().waitFor();
        await t.page.waitForTimeout(300);
        expect(await t.name.inputValue()).toBe("my next one");
        expect(await t.box.getByText("The disk is full").count()).toBe(0);
        expect(await t.page.getByRole("dialog", { name: "Project", exact: true }).count()).toBe(0);
        expect(t.posts()).toBe(1);
        expect(t.errors).toEqual([]);
        await t.close();
      }, 30_000);
    }

    for (const who of ["person", "workspace"]) {
      for (const [how, answer] of [["good", undefined], ["bad", refused]]) {
        test(`another ${who} hears nothing of a ${how} ending, and doesn't get the project into the list`, async () => {
          const t = await slow(answer);
          await t.page.getByText("Orders API").waitFor();
          await t.createFirst();
          await t.page.mouse.click(5, 5);
          await t.box.waitFor({ state: "detached" });
          await t.change(who);
          await t.page.getByText("Orders API").waitFor();
          await t.page.waitForTimeout(200);
          t.stopList();
          const answered = t.page.waitForResponse((r) => r.url().endsWith("/api/projects/scoped"));
          t.end();
          await (await answered).finished();
          await t.page.waitForTimeout(400);
          expect(await t.page.locator("body").innerText()).not.toMatch(/first|The disk is full/);
          expect(t.errors).toEqual([]);
          await t.close();
        }, 30_000);

        test(`a note about a ${how} ending goes when another ${who} comes`, async () => {
          const t = await slow(answer);
          await t.createFirst();
          await t.page.mouse.click(5, 5);
          await t.box.waitFor({ state: "detached" });
          t.end();
          const note = t.page.getByText(answer ? "first wasn't created" : "Created first");
          await note.waitFor();
          await t.change(who);
          await t.page.waitForTimeout(500); // much less than a note stays by itself
          expect(await note.count()).toBe(0);
          await t.close();
        }, 30_000);
      }
    }

    test("another person doesn't see the draft in an open dialog", async () => {
      const t = await slow();
      await t.start();
      await t.repository("https://github.com/private/draft");
      await t.change("person");
      await t.box.waitFor({ state: "detached" });
      await t.start();
      await t.box.getByRole("option", { name: /GitHub repository/ }).click();
      expect(await t.box.getByRole("textbox", { name: "Search repositories" }).inputValue()).toBe("");
      expect(await t.box.innerText()).not.toMatch(/draft/);
      expect(t.errors).toEqual([]);
      await t.close();
    }, 30_000);

    for (const who of ["person", "workspace"]) {
      for (const step of ["the machines", "the folder"]) {
        test(`another ${who} doesn't see to which project a machine was added, at ${step}`, async () => {
          const t = await slow();
          await addMachine(t, step);
          t.data["/api/projects"] = t.data["/api/projects"].filter((p) => !p.onlyUserId);
          await t.change(who);
          await t.box.waitFor({ state: "detached" });
          await t.page.getByText("Orders API").waitFor();
          await t.page.waitForTimeout(300);
          expect(await t.page.getByRole("dialog").count()).toBe(0);
          expect(await t.page.locator("body").innerText()).not.toMatch(/Portfolio site|leepark/);
          expect(t.errors).toEqual([]);
          await t.close();
        }, 30_000);
      }

      test(`another ${who} starts without the search and the open project`, async () => {
        const t = await slow();
        await t.page.getByText("Orders API").waitFor();
        await t.page.keyboard.press("/");
        await t.page.getByRole("textbox", { name: "Search projects" }).fill("handb");
        await t.page.locator('[data-slot="project-row"]', { hasText: "Handbook" }).click();
        await t.page.getByRole("button", { name: "Open project" }).waitFor();
        await t.change(who);
        await t.page.getByText("Orders API").waitFor();
        expect(await t.page.getByRole("textbox", { name: "Search projects" }).count()).toBe(0);
        expect(await t.page.getByRole("button", { name: "Open project" }).count()).toBe(0);
        expect(t.errors).toEqual([]);
        await t.close();
      }, 30_000);

      test(`another ${who} doesn't get an open dialog of a project's own page`, async () => {
        const site = answers()["/api/projects"].find((p) => p.id === "site");
        let gone = false;
        const t = await slow(undefined, { path: "/projects/site?tab=overview", onRequest: ({ path }) => (path !== "/api/projects/site" ? undefined : gone ? { status: 404, json: { code: "not_found", message: "project not found" } } : { json: site }) });
        await t.page.getByRole("button", { name: "Add folder" }).click();
        await t.box.waitFor();
        gone = true;
        await t.change(who);
        await t.box.waitFor({ state: "detached" });
        await t.page.getByText("Project not found").first().waitFor();
        expect(await t.page.locator("body").innerText()).not.toMatch(/Portfolio site|leepark/);
        expect(t.errors).toEqual([]);
        await t.close();
      }, 30_000);
    }

    test("a new list for the same person leaves the dialog and the folder that was typed", async () => {
      const t = await slow();
      await addMachine(t, "the folder");
      await t.page.evaluate(() => window.refetchProjects());
      await t.page.waitForTimeout(400);
      expect(await t.box.getByRole("textbox", { name: "Clone into" }).inputValue()).toBe("/custom/folder");
      await t.close();
    }, 30_000);

    test("what was sent can't be edited on its step", async () => {
      const t = await slow();
      await t.createFirst();
      expect(await t.name.isEditable()).toBe(false);
      t.end();
      await t.box.waitFor({ state: "detached" });
      await t.close();
    }, 30_000);

    test("a failure is said on its step, and it can be tried again", async () => {
      const t = await slow(refused);
      await t.start();
      await t.repository("https://github.com/a/first");
      const create = t.box.getByRole("button", { name: /^Create first/ }).last();
      await create.click();
      await t.sent;
      t.end();
      await t.box.getByText("The disk is full").waitFor();
      await create.click();
      await t.page.waitForTimeout(200);
      expect(t.posts()).toBe(2);
      await t.close();
    }, 30_000);

    test("its settings stand still, so it can't be created twice", async () => {
      const t = await slow();
      await t.start();
      await t.box.getByRole("option", { name: /Folder on a machine/ }).click();
      await t.box.getByRole("option", { name: /MacBook/ }).click();
      await t.box.getByRole("checkbox", { name: "Select storefront" }).click();
      await t.box.getByRole("textbox").press("Meta+Enter");
      await t.box.getByText("Devices and the cloud").waitFor();
      await t.box.getByRole("button", { name: "Create storefront" }).last().click();
      await t.sent;
      for (const row of [/^Location/, /^Branch/]) await t.box.getByRole("button", { name: row }).click();
      const name = t.box.getByRole("textbox", { name: "Project name" });
      for (const key of ["ArrowDown", "Enter", "ArrowDown", "Enter", "Meta+Enter"]) await name.press(key);
      expect(await name.count()).toBe(1);
      expect(t.posts()).toBe(1);
      t.end();
      await t.box.waitFor({ state: "detached" });
      expect(t.errors).toEqual([]);
      await t.close();
    }, 30_000);
  });

  // A private repository goes to nobody it wasn't meant for, and binds no runtime at creation (TON-570, TON-593).
  describe("where a repository goes, and which one", () => {
    const repo = (owner, name, day) => ({ owner, name, fullName: `${owner}/${name}`, cloneUrl: `https://github.com/${owner}/${name}.git`, private: true, updatedAt: new Date(Date.UTC(2026, 10, day)).toISOString() });
    const at = async ({ cloud = false, own = false, repos = [repo("acme", "web", 1)], onRequest } = {}) => {
      const data = { ...answers(), "/api/cloud": { enabled: cloud }, "/api/integrations/github": GITHUB, "/api/integrations/github/repos": repos };
      data["/api/bootstrap"] = { ...data["/api/bootstrap"], authMode: "jwt" };
      if (!own) data["/api/targets"] = data["/api/targets"].filter((t) => t.id === "studio");
      const t = await open({ data, onRequest });
      const box = t.page.locator('[data-slot="new-project-dialog"]');
      await t.page.getByRole("button", { name: "New project" }).click();
      await box.getByRole("option", { name: /^Personal/ }).click();
      await box.getByRole("option", { name: /GitHub repository/ }).click();
      await box.getByRole("option", { name: /acme\/web/ }).first().waitFor();
      const posted = () => t.sent.filter((s) => s.path === "/api/projects/scoped").map((s) => [s.body.repoUrl, s.body.targetId]);
      return { ...t, box, posted, name: box.getByRole("textbox", { name: "Project name" }) };
    };

    test("creating a repo project binds no runtime even when cloud is off and only shared computers exist", async () => {
      const t = await at({ cloud: false, own: false });
      await t.box.getByRole("option", { name: /acme\/web/ }).click();
      await t.name.waitFor();
      expect(await t.box.getByText("Location", { exact: true }).count()).toBe(0);
      await t.name.press("Enter");
      await t.box.waitFor({ state: "detached" });
      expect(t.posted()).toEqual([["https://github.com/acme/web.git", ""]]);
      expect(t.errors).toEqual([]);
      await t.close();
    }, 30_000);

    test("an address that is pasted picks exactly that repository", async () => {
      const like = Array.from({ length: 201 }, (_, i) => repo("acme", `web-${i}`, 20));
      const t = await at({ cloud: true, own: true, repos: [repo("other-acme", "web", 25), ...like, repo("acme", "web", 1)] });
      const search = t.box.getByRole("textbox", { name: "Search repositories" });
      await search.fill("https://github.com/acme/web.git");
      expect(await t.box.getByRole("option").first().innerText()).toMatch(/^acme\/web\n/);
      await search.press("Enter");
      await t.name.press("Enter");
      await t.box.waitFor({ state: "detached" });
      expect(t.posted()).toEqual([["https://github.com/acme/web.git", ""]]);
      await t.close();
    }, 30_000);

    /** Types and presses Enter so fast that the page only gets to show the new list in between. */
    const typeAndEnter = (field, text) => field.evaluate(async (el, value) => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set.call(el, value);
      el.dispatchEvent(new InputEvent("input", { bubbles: true }));
      for (let i = 0; i < 20; i++) await null;
      el.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }));
    }, text);

    for (const typed of ["https://github.com/acme/web.git", "git@github.com:acme/web.git", "acme/web"]) {
      test(`Enter right after "${typed}" doesn't take the row that was marked before`, async () => {
        const t = await at({ cloud: true, own: true, repos: [repo("leepark", "web", 2), repo("other-acme", "web", 25), repo("acme", "web", 1)] });
        const search = t.box.getByRole("textbox", { name: "Search repositories" });
        await search.press("ArrowDown");
        await t.box.getByRole("option", { name: /other-acme\/web/, selected: true }).waitFor();
        await typeAndEnter(search, typed);
        await t.name.press("Enter");
        await t.box.waitFor({ state: "detached" });
        expect(t.posted()).toEqual([["https://github.com/acme/web.git", ""]]);
        await t.close();
      }, 30_000);
    }

    test("a row that is marked after the search is still the one that Enter takes", async () => {
      const t = await at({ cloud: true, own: true, repos: [repo("leepark", "web", 2), repo("other-acme", "web", 25), repo("acme", "web", 1)] });
      const search = t.box.getByRole("textbox", { name: "Search repositories" });
      await search.fill("acme/web");
      await search.press("ArrowDown");
      await t.box.getByRole("option", { name: /other-acme\/web/, selected: true }).waitFor();
      await search.press("Enter");
      await t.name.press("Enter");
      await t.box.waitFor({ state: "detached" });
      expect(t.posted()).toEqual([["https://github.com/other-acme/web.git", ""]]);
      await t.close();
    }, 30_000);
  });

  describe("the New project dialog at a source", () => {
    const ready = GITHUB;
    const at = (path, github, onRequest) => open({ path, data: { ...answers(), "/api/integrations/github": github }, onRequest });
    const box = (t) => t.page.locator('[data-slot="new-project-dialog"]');
    const pickPersonal = (t) => box(t).getByRole("option", { name: /^Personal/ }).click();

    test("one that is ready asks scope first, advances to its step, and Escape leads back through list and Step 1", async () => {
      const t = await at("/projects?new=github", ready);
      await box(t).getByText("Who is this project for?").waitFor();
      await pickPersonal(t);
      await box(t).getByRole("textbox", { name: "Search repositories" }).waitFor();
      await t.page.keyboard.press("Escape");
      await box(t).getByRole("option", { name: /Empty project/ }).waitFor();
      await t.page.keyboard.press("Escape");
      await box(t).getByText("Who is this project for?").waitFor();
      await t.page.keyboard.press("Escape");
      await box(t).waitFor({ state: "detached" });
      await t.page.getByRole("button", { name: "New project" }).click();
      await box(t).getByText("Who is this project for?").waitFor();
      expect(t.errors).toEqual([]);
      await t.close();
    }, 30_000);

    test("one that opens a common step", async () => {
      const t = await at("/projects?new=folder", ready);
      await pickPersonal(t);
      await box(t).getByRole("option", { name: /MacBook/ }).waitFor();
      await t.close();
    }, 30_000);

    test("a placeholder until the answer is there; one that isn't set up stands marked in the list, and nothing jumps", async () => {
      let answer;
      const wait = new Promise((resolve) => (answer = resolve));
      const t = await at("/projects?new=github", {}, async ({ path }) => (path === "/api/integrations/github" ? (await wait, { json: { appConfigured: true, account: null, installations: [] } }) : undefined));
      await pickPersonal(t);
      await t.page.locator('[data-slot="new-project-placeholder"]').waitFor();
      expect(await box(t).getByRole("option").count()).toBe(0);
      answer();
      await box(t).getByRole("option", { name: /GitHub repository/ }).waitFor();
      expect(await box(t).getByRole("option", { name: /GitHub repository/ }).getAttribute("aria-selected")).toBe("true");
      await t.close();
    }, 30_000);

    test("the rest of the address stays, and the same answer of GitHub counts again when it comes again", async () => {
      const t = await at("/projects?new=folder&keep=1#place", ready);
      await pickPersonal(t);
      await box(t).getByRole("option", { name: /MacBook/ }).waitFor();
      expect(await t.page.evaluate(() => window.address)).toBe("/projects?keep=1#place");
      await t.page.mouse.click(5, 5); // an open dialog keeps what it shows
      await box(t).waitFor({ state: "detached" });
      for (let i = 0; i < 2; i++) {
        await t.page.evaluate(() => window.goTo("/projects?new=github&connected=1#place"));
        await pickPersonal(t);
        await box(t).getByRole("textbox", { name: "Search repositories" }).waitFor();
        expect(await t.page.evaluate(() => window.address)).toBe("/projects#place");
        await t.page.mouse.click(5, 5);
        await box(t).waitFor({ state: "detached" });
      }
      await t.close();
    }, 30_000);

    test("an unknown source shows the list", async () => {
      const t = await at("/projects?new=nobody", ready);
      await pickPersonal(t);
      await box(t).getByRole("option", { name: /Empty project/ }).waitFor();
      expect(await box(t).getByRole("option").count()).toBe(3);
      await t.close();
    }, 30_000);

    test("connecting GitHub from the dialog leads back to scope then its repositories", async () => {
      const asked = [];
      const t = await at("/projects", { appConfigured: true, account: null, installations: [] }, ({ path, body }) => {
        if (path !== "/api/integrations/github/connect") return undefined;
        asked.push(body);
        return { status: 503, json: { code: "x", message: "not in this test" } };
      });
      await t.page.getByRole("button", { name: "New project" }).click();
      await pickPersonal(t);
      await box(t).getByRole("option", { name: /GitHub repository/ }).click();
      await t.page.getByRole("button", { name: "Connect GitHub" }).click();
      await t.page.getByText("not in this test").waitFor();
      expect(asked).toEqual([{ returnTo: "/projects?new=github", intent: "connect" }]);
      await t.close();
      const back = await at("/projects?new=github&connected=1", ready);
      await back.page.getByText("GitHub connected").waitFor();
      await pickPersonal(back);
      await box(back).getByRole("textbox", { name: "Search repositories" }).waitFor();
      expect(back.errors).toEqual([]);
      await back.close();
    }, 30_000);

    describe("a source that creates the project itself", () => {
      const forge = async () => {
        const t = await at("/projects?new=forge", ready);
        await pickPersonal(t);
        const button = (name) => box(t).getByRole("button", { name, exact: true });
        await box(t).getByText("Forge on MacBook Pro of MacBook Pro, Studio server, Mac mini as personal", { exact: true }).waitFor();
        return { ...t, box: box(t), button, question: box(t).getByText("Leave the forge?") };
      };

      test("it gets the chosen scope from Step 1 and keeps it while working and across Back", async () => {
        const t = await forge();
        await t.button("Back").click();
        await t.button("Leave").click();
        await t.page.keyboard.press("Escape");
        await t.box.getByRole("option", { name: /^Workspace/ }).click();
        await t.box.getByRole("option", { name: "Forge" }).click();
        await t.box.getByText(/ as workspace$/).waitFor();
        await t.button("Start").click();
        await t.box.getByText(/ as workspace, working$/).waitFor();
        await t.button("Back").click();
        await t.button("Leave").click();
        await t.box.getByRole("option", { name: "Forge" }).click();
        await t.box.getByText(/ as workspace$/).waitFor();
        await t.close();
      }, 30_000);

      test("Escape, Back and a click outside ask first", async () => {
        const t = await forge();
        const ways = {
          Escape: () => t.page.keyboard.press("Escape"),
          Back: () => t.button("Back").click(),
          outside: () => t.page.mouse.click(5, 5),
        };
        for (const way of Object.values(ways)) {
          await way();
          await t.question.waitFor();
          await way(); // no second question
          await t.button("Stay").click();
          await t.question.waitFor({ state: "detached" });
          await t.page.waitForTimeout(150);
          expect(await t.button("Done").count()).toBe(1);
        }
        await ways.Escape();
        await t.button("Leave").click();
        await t.box.getByRole("option", { name: "Forge" }).click(); // one step back
        await t.button("Done").waitFor();
        await ways.outside();
        await t.button("Leave").click();
        await t.box.waitFor({ state: "detached" });
        expect(t.errors).toEqual([]);
        await t.close();
      }, 30_000);

      const ends = (t, job, project) => t.page.evaluate(([i, p]) => window.jobs[i](p), [job, project]);
      const handbook = { id: "docs", name: "Handbook", targetId: "", cwd: "", createdAt: "", updatedAt: "" };

      test("a creation that ends after its step was left says so, and leaves alone what is open by then", async () => {
        for (const way of ["Back", "closed"]) {
          const t = await forge();
          await t.button("Save").click();
          if (way === "Back") await t.button("Back").click();
          else await t.page.mouse.click(5, 5);
          await t.button("Leave").click();
          if (way === "closed") {
            await t.box.waitFor({ state: "detached" });
            await t.page.getByRole("button", { name: "New project" }).click();
            await t.box.getByRole("option", { name: /^Personal/ }).click();
          }
          await t.box.getByRole("option", { name: /Empty project/ }).click();
          await t.box.getByRole("option", { name: /MacBook/ }).click();
          const name = t.box.getByRole("textbox", { name: "Project name" });
          await name.fill("another draft");
          await ends(t, 0, handbook);
          await t.page.getByText("Created Handbook").waitFor();
          await t.page.waitForTimeout(300);
          expect(await name.inputValue()).toBe("another draft");
          expect(await t.page.getByRole("dialog", { name: "Project", exact: true }).count()).toBe(0);
          expect(t.errors).toEqual([]);
          await t.close();
        }
      }, 30_000);

      test("a creation of an earlier visit doesn't say that the later one has ended", async () => {
        const t = await forge();
        await t.button("Save").click();
        await t.button("Back").click();
        await t.button("Leave").click();
        await t.box.getByRole("option", { name: "Forge" }).click();
        await t.button("Save").click();
        await t.box.getByText(/, working$/).waitFor();
        await ends(t, 0, null);
        await t.page.waitForTimeout(200);
        expect(await t.box.getByText(/, working$/).count()).toBe(1);
        await ends(t, 1, null);
        await t.box.getByText(/, working$/).waitFor({ state: "detached" });
        await t.close();
      }, 30_000);

      test("a yes to a question that was replaced meanwhile doesn't leave, and the new one is asked", async () => {
        const t = await forge();
        await t.button("Back").click();
        await t.question.waitFor();
        await t.button("Ask anew").click();
        await t.button("Leave").click();
        await t.page.waitForTimeout(200);
        expect(await t.button("Done").count()).toBe(1);
        await t.button("Back").click();
        await t.button("Leave").click();
        await t.box.getByRole("option", { name: "Forge" }).waitFor();
        await t.close();
      }, 30_000);

      test("a project that is there closes the dialog without a question, and the page opens it", async () => {
        const t = await forge();
        await t.button("Done").click();
        await t.box.waitFor({ state: "detached" });
        await t.page.getByText("Created Handbook").waitFor();
        await t.page.getByRole("dialog", { name: "Project" }).getByText("Handbook").first().waitFor();
        expect(t.sent.filter((s) => s.path.startsWith("/api/projects"))).toEqual([]);
        expect(t.errors).toEqual([]);
        await t.close();
      }, 30_000);
    });
  });
});
