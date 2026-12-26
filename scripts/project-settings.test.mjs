import { afterAll, beforeAll, expect, test } from "bun:test";
import { existsSync } from "node:fs";
import { resolve } from "node:path";
import { chromium } from "playwright";

// The project settings form in a real browser with fixture data only (TON-368).
const skip = !existsSync(chromium.executablePath());
const SAVED = "https://github.com/acme/web.git";
let browser, script;

beforeAll(async () => {
  if (skip) return;
  const build = await Bun.build({
    entrypoints: [resolve(import.meta.dir, "../packages/views/projects/__tests__/project-settings.fixture.tsx")],
    target: "browser",
    format: "esm",
    define: { "process.env.NODE_ENV": '"production"' },
  });
  if (!build.success) throw new AggregateError(build.logs);
  script = await build.outputs.find((file) => file.path.endsWith(".js")).text();
  browser = await chromium.launch();
}, 60_000);
afterAll(() => browser?.close());

/** Opens the form; `git` is what GET /git-address answers. */
async function open(repoUrl, git, more = {}) {
  const page = await browser.newPage();
  page.setDefaultTimeout(4000);
  const patches = [];
  // As the server says it (protocol.Project.Places).
  const runsOn = (p) => ({ anyDevice: Boolean(!p.onlyUserId || p.repoUrl), devices: [p.targetId], cloud: Boolean(!p.onlyUserId || p.repoUrl), machines: !p.onlyUserId, why: "It runs only on its device" });
  let project = { id: "p", name: "web", description: "", targetId: "mac", cwd: "/w/web", repoUrl, ...more };
  project.runsOn = runsOn(project);
  await page.route("**/*", (route) => {
    const request = route.request();
    const path = new URL(request.url()).pathname;
    if (path === "/") return route.fulfill({ contentType: "text/html", body: '<div id="root"></div><script type="module" src="/fixture.js"></script>' });
    if (path === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (path === "/api/auth/me") return route.fulfill({ json: { userId: "u", kind: "user", role: "owner", activeWorkspaceId: "team" } });
    if (path === "/api/projects/p/git-address") return route.fulfill(git(project));
    if (path === "/api/projects/p" && request.method() === "PATCH") {
      patches.push(request.postDataJSON());
      if (request.postDataJSON().shared) project = { ...project, onlyUserId: undefined };
      else project = { ...project, repoUrl: SAVED }; // the server saves the https form
    }
    return route.fulfill({ json: path === "/api/projects/p" ? { ...project, runsOn: runsOn(project), shareable: Boolean(project.onlyUserId && project.repoUrl) } : [] });
  });
  await page.goto("https://fixture.invalid/");
  return { page, patches, field: page.getByRole("textbox", { name: "Git address" }) };
}
/** The server has said that this person may change the address, or not. */
const editable = (page, may = true) => page.waitForFunction((want) => document.querySelector("#proj-git-address")?.readOnly === !want, may);
const saved = (page) => page.waitForFunction((address) => document.querySelector("#proj-git-address")?.value === address && !document.querySelector("#proj-git-address").readOnly, SAVED);
/** The server has said that the project may be deleted. */
const deletable = (page) => page.waitForFunction(() => [...document.querySelectorAll("button")].some((b) => b.textContent === "Delete project" && !b.disabled));
const answers = (project) => ({ json: { address: project.repoUrl, canEdit: true, check: { ok: Boolean(project.repoUrl), status: project.repoUrl ? "ok" : "no_remote", message: project.repoUrl ? "Ready" : "No remote" } } });

test.skipIf(skip)("saving the Git address keeps what is typed in the other fields", async () => {
  const { page, patches, field } = await open("", answers);
  await editable(page);
  await page.getByRole("textbox", { name: "Name" }).fill("in progress");
  await page.getByRole("textbox", { name: "Description" }).fill("unfinished");
  await field.fill(SAVED);
  await field.press("Enter");
  await saved(page);
  expect(patches).toEqual([{ repoUrl: SAVED }]);
  expect(await page.getByRole("textbox", { name: "Name" }).inputValue()).toBe("in progress");
  expect(await page.getByRole("textbox", { name: "Description" }).inputValue()).toBe("unfinished");
}, 20_000);

test.skipIf(skip)("another form of the saved address leaves the field clean", async () => {
  const { page, field } = await open(SAVED, answers);
  await editable(page);
  await field.fill("git@github.com:acme/web.git");
  await field.press("Enter");
  await saved(page);
  expect(await field.inputValue()).toBe(SAVED);
}, 20_000);

test.skipIf(skip)("nobody can type an address until the server says that they may", async () => {
  const { page, field } = await open(SAVED, () => ({ status: 503, json: { error: "unavailable" } }));
  await page.getByRole("button", { name: "Check again" }).waitFor();
  expect(await field.isEditable()).toBe(false);
}, 20_000);

// A folder on one computer (TON-537).
test.skipIf(skip)("a folder without a remote says nothing about one, but a check that failed is said", async () => {
  let down = false;
  const { page } = await open("", (project) => (down ? { status: 503, json: { error: "unavailable" } } : answers(project)), { onlyUserId: "u" });
  const state = page.locator("#proj-git-address-state");
  await editable(page);
  expect(await state.innerText()).toBe("");
  down = true;
  await page.reload();
  await page.getByRole("button", { name: "Check again" }).waitFor();
  expect((await state.innerText()).replace("Check again", "").trim()).not.toBe("");
}, 20_000);

test.skipIf(skip)("a folder whose remote can't be read, or can't be cloned, says so", async () => {
  for (const [status, message] of [["device_offline", "The folder's device didn't answer, so its Git remote is unknown"], ["not_cloneable", "The folder's Git remote is not an https or SSH address, so the cloud can't clone it"]]) {
    const { page } = await open("", () => ({ json: { address: "", canEdit: true, check: { ok: false, status, message } } }), { onlyUserId: "u", localFolder: true });
    await page.getByText(message).waitFor();
    expect(await page.getByRole("button", { name: "Check again" }).count()).toBe(1);
    await page.close();
  }
}, 20_000);

// A project only this person sees (TON-369).
test.skipIf(skip)("checking again saves the remote once it works, and shares nothing", async () => {
  let works = false;
  const { page, patches, field } = await open("", (project) => ({ json: project.repoUrl
    ? { address: project.repoUrl, canEdit: true, check: { ok: true, status: "ok", message: "Ready" } }
    : { address: "", detected: SAVED, canEdit: true, check: works ? { ok: true, status: "ok", message: "Ready" } : { ok: false, status: "no_access", message: "No access" } } }), { onlyUserId: "u" });
  await page.getByText("No access").waitFor();
  const share = page.getByRole("button", { name: "Share with the workspace" });
  expect(await share.count()).toBe(0); // a folder on one computer: there is nothing to choose (TON-537)
  await page.getByRole("button", { name: "Check again" }).click();
  await page.getByText("No access").waitFor();
  expect(patches).toEqual([]);
  works = true;
  await page.getByRole("button", { name: "Check again" }).click();
  await page.waitForFunction((saved) => document.querySelector("#proj-git-address")?.value === saved, SAVED);
  expect(patches).toEqual([{ repoUrl: SAVED }]);
  expect(await field.inputValue()).toBe(SAVED);

  await page.waitForFunction(() => [...document.querySelectorAll("button")].some((b) => b.textContent === "Share with the workspace" && !b.disabled));
  await share.click();
  expect(patches).toHaveLength(1); // it asks first
  await page.getByRole("dialog").getByRole("button", { name: "Share with the workspace" }).press("Enter"); // no stylesheet here: the backdrop is on top
  await share.waitFor({ state: "detached" });
  expect(patches).toEqual([{ repoUrl: SAVED }, { shared: true }]);
}, 20_000);

test.skipIf(skip)("a project everybody sees has no access row", async () => {
  const { page } = await open(SAVED, answers);
  await editable(page);
  expect(await page.getByRole("button", { name: "Share with the workspace" }).count()).toBe(0);
}, 20_000);

// Whoever made a workspace project may delete it while nobody else uses it (TON-526).
async function openAs(me, project, deletion) {
  const page = await browser.newPage();
  page.setDefaultTimeout(4000);
  const asked = [];
  const state = { deletion, removal: { status: 204 } };
  await page.route("**/*", (route) => {
    const request = route.request();
    const path = new URL(request.url()).pathname;
    if (path === "/") return route.fulfill({ contentType: "text/html", body: '<div id="root"></div><script type="module" src="/fixture.js"></script>' });
    if (path === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (path === "/api/auth/me") return route.fulfill({ json: { userId: "u", kind: "user", role: "member", activeWorkspaceId: "team", workspaces: [{ id: "team", name: "Team", kind: "team", role: "member" }], ...me } });
    if (path.startsWith("/api/projects/p") && (path.endsWith("/deletion") || request.method() === "DELETE")) asked.push(`${request.method()} ${path}`);
    if (path === "/api/projects/p/deletion") return route.fulfill(state.deletion);
    if (path === "/api/projects/p" && request.method() === "DELETE") return route.fulfill(state.removal);
    if (path === "/api/projects/p/git-address") return route.fulfill({ json: { address: SAVED, canEdit: false, check: { ok: true, status: "ok", message: "Ready" } } });
    return route.fulfill({ json: path === "/api/projects/p" ? { id: "p", name: "web", targetId: "mac", cwd: "/w/web", repoUrl: SAVED, createdByUserId: "u", ...project } : [] });
  });
  await page.goto("https://fixture.invalid/");
  await page.getByRole("textbox", { name: "Git address" }).waitFor();
  return { page, asked, state, remove: page.getByRole("button", { name: "Delete project", exact: true }).first() };
}
const free = { json: { allowed: true, issues: 1, automations: 0 } };
const inUse = "Other people may have work or settings in this project, so only an admin can delete it";
const ALL_GOES = "Its issues, automations and settings are deleted for everyone, and so are copies";

test.skipIf(skip)("a member deletes the workspace project they made, and is told what goes with it", async () => {
  const { page, asked, state, remove } = await openAs({}, {}, free);
  await deletable(page);
  await remove.click();
  const dialog = page.getByRole("dialog");
  await dialog.getByText("Right now that includes 1 issue.", { exact: false }).waitFor();
  expect(await dialog.getByRole("button", { name: "Cancel" }).count()).toBe(0);
  // Somebody else began to use it while the question was open: the server refuses, and the page says so from then on.
  state.removal = { status: 409, json: { code: "project_in_use", error: inUse, message: inUse } };
  state.deletion = { json: { allowed: false, reason: inUse, issues: 0, automations: 0 } };
  await dialog.getByRole("button", { name: "Delete project" }).press("Enter"); // no stylesheet here: the backdrop is on top
  await page.locator('[data-slot="settings-row"]').getByText(inUse).waitFor();
  await dialog.waitFor({ state: "detached" });
  expect(await remove.isDisabled()).toBe(true);
  expect(asked.filter((a) => a.startsWith("DELETE"))).toEqual(["DELETE /api/projects/p"]);
}, 20_000);

test.skipIf(skip)("the button is off with the reason while other people use the project, or nobody knows", async () => {
  const used = await openAs({}, {}, { json: { allowed: false, reason: inUse, issues: 0, automations: 0 } });
  await used.page.getByText(inUse).waitFor();
  expect(await used.remove.isDisabled()).toBe(true);
  const unknown = await openAs({}, {}, { status: 503, json: { error: "unavailable" } });
  await unknown.page.getByText("Couldn't check whether other people use this project.").waitFor();
  expect(await unknown.remove.isDisabled()).toBe(true);
}, 20_000);

test.skipIf(skip)("somebody who didn't make the project sees no deletion, an admin always does", async () => {
  const other = await openAs({}, { createdByUserId: "x" }, free);
  expect(await other.remove.count()).toBe(0);
  expect(other.asked).toEqual([]);
  const admin = await openAs({ workspaces: [{ id: "team", name: "Team", kind: "team", role: "admin" }], role: "admin" }, { createdByUserId: "x" }, { status: 404, json: { error: "not found" } }); // an older server
  await admin.remove.click();
  await admin.page.getByRole("dialog").getByText(ALL_GOES, { exact: false }).waitFor();
}, 20_000);

test.skipIf(skip)("the question counts only what the server says after it was opened, and a refusal stays", async () => {
  const { page, asked, state, remove } = await openAs({}, {}, free);
  await deletable(page);
  state.deletion = { status: 503, json: { error: "unavailable" } };
  await remove.click();
  const dialog = page.getByRole("dialog");
  await dialog.getByText(ALL_GOES, { exact: false }).waitFor();
  await page.waitForTimeout(200);
  expect(await dialog.innerText()).not.toContain("Right now");
  state.removal = { status: 409, json: { code: "project_in_use", error: inUse, message: inUse } };
  await dialog.getByRole("button", { name: "Delete project" }).press("Enter");
  await page.locator('[data-slot="settings-row"]').getByText(inUse).waitFor();
  await page.waitForTimeout(200); // the read after it fails too
  expect(await remove.isDisabled()).toBe(true);
  expect(asked.filter((a) => a.startsWith("DELETE"))).toHaveLength(1);
}, 20_000);
