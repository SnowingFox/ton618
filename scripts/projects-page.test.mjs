import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";
import { answers, openPage } from "./projects-page-data.mjs";

// The Projects page in a real browser with invented data (TON-408).
let browser, script, css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture("packages/views/projects/__tests__/projects-page.fixture.tsx"), buildAppCss()]);
  browser = await chromium.launch();
}, 60_000);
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
    await drawer.getByText("Personal project of Noa Weiss").waitFor();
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
    await t.page.getByRole("button", { name: "Open project" }).waitFor();
    expect(await share.count()).toBe(0); // a local folder is its person's alone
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
      const data = answers();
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
      const start = () => t.page.getByRole("button", { name: "New project" }).click();
      const search = box.getByRole("textbox", { name: "Search repositories" });
      const create = box.getByRole("button", { name: /Create$/ }); // "Creating project" while it works
      const posts = () => t.sent.filter((s) => s.path === "/api/projects/scoped").length;
      const change = (who) => changeReader(t.page, data, who);
      const createFirst = async () => {
        await start();
        await search.fill("acme/first");
        await create.click();
        await sent.promise;
      };
      return { ...t, data, box, start, search, create, posts, change, createFirst, stopList: () => (listStops = true), sent: sent.promise, end: end.resolve };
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

    for (const [answer, note] of [[undefined, "Created first"], [refused, "first wasn't created"]]) {
      test(`closed meanwhile: "${note}" is said, and the next search stays`, async () => {
        const t = await slow(answer);
        await t.createFirst();
        await t.page.mouse.click(5, 5);
        await t.box.waitFor({ state: "detached" });
        await t.start();
        await t.search.fill("orders");
        t.end();
        await t.page.getByText(note).first().waitFor();
        await t.page.waitForTimeout(300);
        expect(await t.search.inputValue()).toBe("orders");
        expect(await t.create.isEnabled()).toBe(true);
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

    test("another person doesn't see the search in an open dialog", async () => {
      const t = await slow();
      await t.start();
      await t.search.fill("private/draft");
      await t.change("person");
      await t.box.waitFor({ state: "detached" });
      await t.start();
      expect(await t.search.inputValue()).toBe("");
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

    test("nothing else can be chosen while it is created, and it isn't created twice", async () => {
      const t = await slow();
      await t.createFirst();
      expect([await t.search.isEditable(), await t.create.isDisabled(), await t.box.getByRole("tab", { name: "Local folder" }).isDisabled(), await t.box.getByRole("radio", { name: "Workspace" }).isDisabled()]).toEqual([false, true, true, true]);
      await t.search.press("Enter");
      expect(t.posts()).toBe(1);
      t.end();
      await t.box.waitFor({ state: "detached" });
      expect(t.errors).toEqual([]);
      await t.close();
    }, 30_000);

    test("a failure is said in the dialog, it can be tried again, and it goes with the tab", async () => {
      const t = await slow(refused);
      await t.createFirst();
      t.end();
      await t.box.getByText("The disk is full").waitFor();
      await t.create.click();
      await t.page.waitForTimeout(200);
      expect(t.posts()).toBe(2);
      await t.box.getByText("The disk is full").waitFor();
      await t.box.getByRole("tab", { name: "Local folder" }).click();
      await t.box.getByRole("option", { name: /notes/ }).waitFor();
      expect(await t.box.getByText("The disk is full").count()).toBe(0);
      await t.close();
    }, 30_000);
  });

  describe("New project", () => {
    const at = (path, more = {}, onRequest, options = {}) => open({ path, data: { ...answers(), ...more }, onRequest, ...options });
    const box = (t) => t.page.locator('[data-slot="new-project-dialog"]');
    const made = (t) => t.sent.filter((s) => s.path === "/api/projects/scoped").map((s) => s.body);
    const start = (t) => t.page.getByRole("button", { name: "New project" }).click();
    const create = (t) => box(t).getByRole("button", { name: "Create", exact: true });
    const rows = (t) => box(t).getByRole("option");
    const provider = (codeProvider) => ({ "/api/bootstrap": { ...answers()["/api/bootstrap"], codeProvider } });

    test("a repository: a click picks it, Create makes it, for its person or for the workspace", async () => {
      for (const scope of ["personal", "workspace"]) {
        const t = await at("/projects");
        await start(t);
        await rows(t).first().waitFor();
        expect((await rows(t).allInnerTexts()).map((text) => text.split("\n")[0])).toEqual(["acme/storefront", "acme/first", "leepark/site", "acme/orders-api"]);
        await rows(t).nth(1).click();
        expect(made(t)).toEqual([]); // the click alone makes nothing
        if (scope === "workspace") await box(t).getByRole("radio", { name: "Workspace" }).click();
        await create(t).click();
        await box(t).waitFor({ state: "detached" });
        expect(made(t)).toEqual([{ name: "first", scope, cwd: "", targetId: "cloud", repoUrl: "https://github.com/acme/first.git", clone: true, defaultBranch: "main" }]);
        expect(t.errors).toEqual([]);
        await t.close();
      }
    }, 30_000);

    test("an address in the search finds the repository, also one that isn't in the list", async () => {
      const t = await at("/projects");
      await start(t);
      const search = box(t).getByRole("textbox", { name: "Search repositories" });
      await search.fill("https://github.com/acme/storefront/tree/main/src");
      expect(await rows(t).count()).toBe(1);
      expect(await rows(t).first().innerText()).toContain("acme/storefront");
      await search.fill("git@github.com:else/where.git");
      expect((await rows(t).allInnerTexts()).map((text) => text.trim())).toEqual(["else/where"]);
      await search.press("Enter");
      await box(t).waitFor({ state: "detached" });
      expect(made(t)).toMatchObject([{ name: "where", repoUrl: "https://github.com/else/where.git" }]);
      await t.close();
      const other = await at("/projects");
      await start(other);
      await box(other).getByRole("textbox", { name: "Search repositories" }).fill("https://gitlab.com/acme/handbook.git");
      expect([await rows(other).count(), await create(other).isDisabled()]).toEqual([0, true]);
      await other.close();
    }, 30_000);

    // Without a cloud the repository is cloned on a computer, and whoever owns that one can read it (TON-537, H1).
    const byId = Object.fromEntries(answers()["/api/targets"].map((t) => [t.id, t]));
    const offline = (t) => ({ ...t, status: "offline" });
    const without = (targets) => ({ "/api/targets": targets, "/api/cloud": { ...answers()["/api/cloud"], enabled: false }, "/api/machines/config": { enabled: true } });
    const computerRow = (t) => box(t).locator('[data-slot="new-project-computer"]');

    for (const [name, data, goesTo] of [
      ["the cloud where there is one", { "/api/targets": [byId.mac, byId.studio] }, "cloud"],
      ["the own computer, also when a shared one is the default", without([{ ...byId.studio, isDefault: true }, { ...byId.mac, isDefault: false }]), "mac"],
    ]) {
      test(`a private repository goes to ${name}, without a question`, async () => {
        const t = await at("/projects", data);
        await start(t);
        await rows(t).nth(1).click();
        expect(await computerRow(t).count()).toBe(0);
        await create(t).click();
        await box(t).waitFor({ state: "detached" });
        expect(made(t).map((body) => body.targetId)).toEqual([goesTo]);
        await t.close();
      }, 30_000);
    }

    test("a shared computer is taken only when the person chooses it, by its name", async () => {
      const t = await at("/projects", without([offline(byId.mac), byId.studio]));
      await start(t);
      await rows(t).nth(1).click();
      await computerRow(t).getByText("Choose a computer").waitFor();
      expect(await create(t).isDisabled()).toBe(true);
      await box(t).getByRole("textbox", { name: "Search repositories" }).press("Enter");
      expect(made(t)).toEqual([]);
      await computerRow(t).getByRole("button", { name: "Computer" }).click();
      const items = t.page.getByRole("menuitem");
      await items.first().waitFor();
      expect((await items.allInnerTexts()).map((text) => text.replace(/\s+/g, " ").trim())).toEqual(["MacBook Pro Offline", "Studio server Shared"]);
      expect(await items.first().getAttribute("aria-disabled")).toBe("true");
      await items.nth(1).click();
      await computerRow(t).getByText("Studio server").waitFor();
      await create(t).click();
      await box(t).waitFor({ state: "detached" });
      expect(made(t)).toMatchObject([{ name: "first", scope: "personal", targetId: "studio" }]);
      expect(t.errors).toEqual([]);
      await t.close();
    }, 30_000);

    test("GitHub isn't connected: that comes first, and nobody is asked for a computer", async () => {
      const t = await at("/projects", { ...without([offline(byId.mac), byId.studio]), "/api/integrations": [{ id: "github", status: "not_connected" }], "/api/integrations/github": { appConfigured: true, account: null, installations: [] } });
      await start(t);
      await box(t).getByRole("button", { name: "Connect GitHub" }).waitFor();
      expect(await computerRow(t).count()).toBe(0);
      await t.close();
    }, 30_000);

    test("the only computer is offline: it says so, and nothing can be created; without any there is one button", async () => {
      const t = await at("/projects", without([offline(byId.mac)]));
      await start(t);
      await rows(t).first().click();
      expect((await computerRow(t).innerText()).replace(/\s+/g, " ").trim()).toBe("MacBook Pro Offline");
      expect(await create(t).isDisabled()).toBe(true);
      await t.close();
      const none = await at("/projects", without([]));
      await start(none);
      await box(none).getByRole("button", { name: "Add a device" }).waitFor();
      expect(await create(none).count()).toBe(0);
      await none.close();
    }, 30_000);

    test("nothing is created before the server has said whether it has a cloud", async () => {
      const answer = Promise.withResolvers();
      const t = await at("/projects", {}, ({ path }) => (path === "/api/cloud" ? answer.promise : undefined));
      await start(t);
      await rows(t).first().click();
      expect(await create(t).isDisabled()).toBe(true);
      answer.resolve({ json: { ...answers()["/api/cloud"], enabled: false } });
      await create(t).click();
      await box(t).waitFor({ state: "detached" });
      expect(made(t)).toMatchObject([{ targetId: "mac" }]);
      await t.close();
    }, 30_000);

    test("a shared computer that comes before its device isn't opened", async () => {
      const read = [];
      const fresh = { id: "tgt-n-new", nodeId: "n-new", name: "New server", kind: "local", status: "online" };
      const t = await at("/projects?new=folder", { "/api/targets": [fresh], "/api/targets/tgt-n-new/dirs": [{ path: "/home/noa/notes", name: "notes", isGitRepo: true }] }, ({ path }) => void read.push(path));
      await box(t).getByRole("button", { name: "Add a device" }).waitFor();
      expect(read.filter((path) => path.endsWith("/dirs"))).toEqual([]);
      await t.close();
    }, 30_000);

    test("a server that doesn't say what it has: nothing is guessed, and it can be asked again", async () => {
      const read = [];
      let down = true;
      const t = await at("/projects?new=github", {}, ({ path }) => { read.push(path); return down && path === "/api/bootstrap" ? { status: 503, json: { message: "Unavailable" } } : undefined; });
      const again = box(t).getByRole("button", { name: "Try again" });
      await again.waitFor({ timeout: 15_000 });
      expect([await box(t).getByText("GitHub").count(), read.filter((path) => path.includes("github"))]).toEqual([0, []]);
      down = false;
      await again.click();
      await rows(t).first().waitFor();
      await t.close();
    }, 40_000);

    test("a local folder: only own computers, only a Git repository, always personal", async () => {
      const t = await at("/projects");
      await start(t);
      await box(t).getByRole("tab", { name: "Local folder" }).click();
      await rows(t).first().waitFor();
      expect(await box(t).getByRole("radio").count()).toBe(0);
      await box(t).getByRole("button", { name: "Computer" }).click();
      await t.page.getByRole("menuitem").first().waitFor();
      expect((await t.page.getByRole("menuitem").allInnerTexts()).map((text) => text.split("\n")[0])).toEqual(["MacBook Pro", "Mac mini"]); // not Noa's shared server
      await t.page.keyboard.press("Escape");
      // A folder without Git can't be a project: it looks like the others, has an arrow, and a click opens it.
      const color = (name) => rows(t).filter({ hasText: name }).locator("span").first().evaluate((el) => getComputedStyle(el).color);
      expect(await color("design")).toBe(await color("notes"));
      const arrow = (name) => box(t).getByRole("button", { name: `Open ${name}` }).evaluate((el) => getComputedStyle(el).opacity);
      expect([await arrow("design"), await arrow("notes")]).toEqual(["1", "0"]);
      const path = box(t).getByRole("textbox", { name: "Folder on MacBook Pro" });
      await rows(t).filter({ hasText: "design" }).click();
      expect(await path.inputValue()).toBe("~/design/");
      expect(await create(t).isDisabled()).toBe(true);
      await box(t).getByRole("button", { name: "Folder above" }).click();
      await rows(t).filter({ hasText: "notes" }).click();
      await create(t).click();
      await box(t).waitFor({ state: "detached" });
      expect(made(t)).toEqual([{ name: "notes", scope: "personal", cwd: "/Users/lee/notes", targetId: "mac" }]);
      expect(t.errors).toEqual([]);
      await t.close();
    }, 30_000);

    test("a computer that is offline: grey, Offline, and nothing to create", async () => {
      const t = await at("/projects?new=folder");
      await rows(t).first().waitFor();
      await box(t).getByRole("button", { name: "Computer" }).click();
      await t.page.getByRole("menuitem", { name: /Mac mini/ }).click();
      await box(t).getByText("Offline", { exact: true }).waitFor();
      expect([await rows(t).count(), await create(t).isDisabled()]).toEqual([0, true]);
      await t.close();
    }, 30_000);

    test("the keyboard: into a folder and back, and a repository that was gone into can be created", async () => {
      const inside = [{ path: "/Users/lee/notes/drafts", name: "drafts", isGitRepo: false }];
      const t = await at("/projects?new=folder", {}, undefined);
      await t.page.route("**/api/targets/mac/dirs*", (route) => {
        const path = new URL(route.request().url()).searchParams.get("q") ?? "";
        if (/notes\/$/.test(path)) return route.fulfill({ json: inside });
        return route.fulfill({ json: answers()["/api/targets/mac/dirs"].filter((d) => !/notes$/.test(path) || d.name === "notes") });
      });
      const path = box(t).getByRole("textbox", { name: "Folder on MacBook Pro" });
      await rows(t).filter({ hasText: "notes" }).waitFor();
      await path.press("ArrowDown");
      await path.press("ArrowRight");
      await rows(t).filter({ hasText: "drafts" }).waitFor();
      expect(await path.inputValue()).toBe("~/notes/");
      await t.page.waitForFunction(() => ![...document.querySelectorAll("button")].find((b) => b.textContent === "Create")?.disabled);
      await path.press("Backspace");
      await rows(t).filter({ hasText: "storefront" }).waitFor();
      await path.fill("~/notes/");
      await rows(t).filter({ hasText: "drafts" }).waitFor();
      await t.page.waitForFunction(() => ![...document.querySelectorAll("button")].find((b) => b.textContent === "Create")?.disabled);
      await path.press("Enter");
      await box(t).waitFor({ state: "detached" });
      expect(made(t)).toMatchObject([{ name: "notes", scope: "personal", targetId: "mac" }]);
      expect(t.errors).toEqual([]);
      await t.close();
    }, 30_000);

    test("not connected: one button and nothing else, and GitHub leads back to the list", async () => {
      const asked = [];
      const t = await at("/projects", { "/api/integrations/github": { appConfigured: true, account: null, installations: [] } }, ({ path, body }) => {
        if (path !== "/api/integrations/github/connect") return undefined;
        asked.push(body);
        return { status: 503, json: { code: "x", message: "not in this test" } };
      });
      await start(t);
      await box(t).getByRole("button", { name: "Connect GitHub" }).waitFor();
      expect((await box(t).innerText()).split("\n").map((l) => l.trim()).filter(Boolean)).toEqual(["New project", "Choose where the project lives.", "GitHub", "Local folder", "Connect GitHub"]);
      await box(t).getByRole("button", { name: "Connect GitHub" }).click();
      await t.page.getByText("not in this test").waitFor();
      expect(asked).toEqual([{ returnTo: "/projects?new=github", intent: "connect" }]);
      await t.close();
      const back = await at("/projects?new=github&connected=1");
      await back.page.getByText("GitHub connected").waitFor();
      await box(back).getByRole("textbox", { name: "Search repositories" }).waitFor();
      expect(back.errors).toEqual([]);
      await back.close();
    }, 30_000);

    test("a server without a code provider: only the folder, no tabs", async () => {
      const t = await at("/projects", provider(null));
      await start(t);
      await rows(t).filter({ hasText: "notes" }).waitFor();
      expect([await box(t).getByRole("tab").count(), await box(t).getByText("GitHub").count()]).toEqual([0, 0]);
      await t.close();
    }, 30_000);

    test("the height follows the rows, from about 200 to seven, and the top edge stays", async () => {
      const many = Array.from({ length: 12 }, (_, i) => ({ path: `/Users/lee/f${i}`, name: `f${i}`, isGitRepo: true }));
      const t = await at("/projects");
      const place = async () => {
        await t.page.waitForTimeout(350); // the height glides
        return box(t).evaluate((el) => { const r = el.getBoundingClientRect(); return [Math.round(r.top), Math.round(r.height)]; });
      };
      await start(t);
      await rows(t).first().waitFor();
      const [top, listed] = await place();
      const count = await rows(t).count();
      expect(Math.abs(listed - (136 + 6 + 40 * count))).toBeLessThan(6);
      await box(t).getByRole("textbox", { name: "Search repositories" }).fill("nothing like it");
      const [, none] = await place();
      expect(none).toBeGreaterThanOrEqual(196);
      expect(none).toBeLessThan(230);
      await t.page.route("**/api/targets/mac/dirs*", (route) => route.fulfill({ json: many }));
      await box(t).getByRole("tab", { name: "Local folder" }).click();
      await rows(t).filter({ hasText: "f11" }).waitFor({ state: "attached" });
      const [folderTop, seven] = await place();
      expect(folderTop).toBe(top);
      expect(Math.abs(seven - (136 + 6 + 40 * 7))).toBeLessThan(6);
      await t.close();
    }, 30_000);

    test("the rest of the address stays, and the same answer of GitHub counts again when it comes again", async () => {
      const t = await at("/projects?new=folder&keep=1#place");
      await rows(t).filter({ hasText: "notes" }).waitFor();
      expect(await t.page.evaluate(() => window.address)).toBe("/projects?keep=1#place");
      await t.page.mouse.click(5, 5);
      await box(t).waitFor({ state: "detached" });
      for (let i = 0; i < 2; i++) {
        await t.page.evaluate(() => window.goTo("/projects?new=github&connected=1#place"));
        await box(t).getByRole("textbox", { name: "Search repositories" }).waitFor();
        expect(await t.page.evaluate(() => window.address)).toBe("/projects#place");
        await t.page.mouse.click(5, 5);
        await box(t).waitFor({ state: "detached" });
      }
      await t.close();
    }, 30_000);

    test("an unknown tab in the address shows the first one", async () => {
      const t = await at("/projects?new=git-url");
      await box(t).getByRole("textbox", { name: "Search repositories" }).waitFor();
      await t.close();
    }, 30_000);

    describe("a code provider that creates the project itself", () => {
      const forge = async () => {
        const t = await at("/projects?new=forge", provider({ id: "forge", name: "Forge", connect: { label: "Connect Forge", page: "/settings/account/integrations/forge" } }));
        const button = (name) => box(t).getByRole("button", { name, exact: true });
        await box(t).getByText("Forge as personal", { exact: true }).waitFor();
        expect(await box(t).getByRole("tab").allInnerTexts()).toEqual(["Forge", "Local folder"]); // no GitHub here
        const tab = (name) => box(t).getByRole("tab", { name }).click();
        return { ...t, box: box(t), button, tab, question: box(t).getByText("Leave the forge?") };
      };

      test("it gets the choice Personal or Workspace, and nothing else can be chosen while it works", async () => {
        const t = await forge();
        await t.box.getByRole("radio", { name: "Workspace" }).click();
        await t.box.getByText("Forge as workspace", { exact: true }).waitFor();
        await t.button("Start").click();
        await t.box.getByText("Forge as workspace, working", { exact: true }).waitFor();
        expect([await t.box.getByRole("radio", { name: "Personal" }).isDisabled(), await t.box.getByRole("tab", { name: "Local folder" }).isDisabled()]).toEqual([true, true]);
        await t.close();
      }, 30_000);

      test("Escape, the X, another tab and a click outside ask first", async () => {
        const t = await forge();
        const ways = { Escape: () => t.page.keyboard.press("Escape"), X: () => t.button("Close").click(), tab: () => t.tab("Local folder"), outside: () => t.page.mouse.click(5, 5) };
        for (const way of Object.values(ways)) {
          await way();
          await t.question.waitFor();
          await way(); // no second question
          await t.button("Stay").click();
          await t.question.waitFor({ state: "detached" });
          await t.page.waitForTimeout(150);
          expect(await t.button("Done").count()).toBe(1);
        }
        await ways.tab();
        await t.button("Leave").click();
        await t.box.getByRole("option", { name: /notes/ }).waitFor();
        await t.tab("Forge");
        await t.button("Done").waitFor();
        await ways.outside();
        await t.button("Leave").click();
        await t.box.waitFor({ state: "detached" });
        expect(t.errors).toEqual([]);
        await t.close();
      }, 30_000);

      const ends = (t, job, project) => t.page.evaluate(([i, p]) => window.jobs[i](p), [job, project]);
      const handbook = { id: "docs", name: "Handbook", targetId: "", cwd: "", createdAt: "", updatedAt: "" };

      test("a creation that ends after the dialog was left says so, and leaves alone what is open by then", async () => {
        const t = await forge();
        await t.button("Save").click();
        await t.page.mouse.click(5, 5);
        await t.button("Leave").click();
        await t.box.waitFor({ state: "detached" });
        await t.page.getByRole("button", { name: "New project" }).click();
        await t.tab("Local folder");
        await t.button("Leave").click();
        const path = t.box.getByRole("textbox", { name: "Folder on MacBook Pro" });
        await path.fill("~/no");
        await ends(t, 0, handbook);
        await t.page.getByText("Created Handbook").waitFor();
        await t.page.waitForTimeout(300);
        expect(await path.inputValue()).toBe("~/no");
        expect(await t.page.getByRole("dialog", { name: "Project", exact: true }).count()).toBe(0);
        expect(t.errors).toEqual([]);
        await t.close();
      }, 30_000);

      test("a creation of an earlier visit doesn't say that the later one has ended", async () => {
        const t = await forge();
        await t.button("Save").click();
        await t.page.keyboard.press("Escape");
        await t.button("Leave").click();
        await t.box.waitFor({ state: "detached" });
        await t.page.getByRole("button", { name: "New project" }).click();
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
        await t.page.keyboard.press("Escape");
        await t.question.waitFor();
        await t.button("Ask anew").click();
        await t.button("Leave").click();
        await t.page.waitForTimeout(200);
        expect(await t.button("Done").count()).toBe(1);
        await t.page.keyboard.press("Escape");
        await t.button("Leave").click();
        await t.box.waitFor({ state: "detached" });
        await t.close();
      }, 30_000);

      test("a project that is there closes the dialog without a question, and the page opens it", async () => {
        const t = await forge();
        await t.button("Done").click();
        await t.box.waitFor({ state: "detached" });
        await t.page.getByRole("dialog", { name: "Project" }).getByText("Handbook").first().waitFor();
        expect(await t.page.getByText("Created Handbook").count()).toBe(0); // it would lie on the drawer's buttons
        expect(t.sent.filter((s) => s.path.startsWith("/api/projects"))).toEqual([]);
        expect(t.errors).toEqual([]);
        await t.close();
      }, 30_000);
    });
  });
});
