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
const answers = (project) => ({ json: { address: project.repoUrl, canEdit: true, check: { ok: Boolean(project.repoUrl), status: "ok", message: project.repoUrl ? "Ready" : "No remote" } } });

test.skipIf(skip)("saving the Git address keeps what is typed in the other fields", async () => {
  const { page, patches, field } = await open("", answers);
  await page.getByText("No remote").waitFor();
  await page.getByRole("textbox", { name: "Name" }).fill("in progress");
  await page.getByRole("textbox", { name: "Description" }).fill("unfinished");
  await field.fill(SAVED);
  await field.press("Enter");
  await page.getByText("Ready").waitFor();
  expect(patches).toEqual([{ repoUrl: SAVED }]);
  expect(await page.getByRole("textbox", { name: "Name" }).inputValue()).toBe("in progress");
  expect(await page.getByRole("textbox", { name: "Description" }).inputValue()).toBe("unfinished");
}, 20_000);

test.skipIf(skip)("another form of the saved address leaves the field clean", async () => {
  const { page, field } = await open(SAVED, answers);
  await page.getByText("Ready").waitFor();
  await field.fill("git@github.com:acme/web.git");
  await field.press("Enter");
  await page.getByText("Ready").waitFor();
  expect(await field.inputValue()).toBe(SAVED);
}, 20_000);

test.skipIf(skip)("nobody can type an address until the server says that they may", async () => {
  const { page, field } = await open(SAVED, () => ({ status: 503, json: { error: "unavailable" } }));
  await page.getByRole("button", { name: "Check again" }).waitFor();
  expect(await field.isEditable()).toBe(false);
}, 20_000);

// A project only this person sees (TON-369).
test.skipIf(skip)("checking again saves the remote once it works, and shares nothing", async () => {
  let works = false;
  const { page, patches, field } = await open("", (project) => ({ json: project.repoUrl
    ? { address: project.repoUrl, canEdit: true, check: { ok: true, status: "ok", message: "Ready" } }
    : { address: "", detected: SAVED, canEdit: true, check: works ? { ok: true, status: "ok", message: "Ready" } : { ok: false, status: "no_access", message: "No access" } } }), { onlyUserId: "u" });
  await page.getByText("No access").waitFor();
  const share = page.getByRole("button", { name: "Share with the workspace" });
  expect(await share.isDisabled()).toBe(true);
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
  await page.getByText("Ready").waitFor();
  expect(await page.getByRole("button", { name: "Share with the workspace" }).count()).toBe(0);
}, 20_000);
