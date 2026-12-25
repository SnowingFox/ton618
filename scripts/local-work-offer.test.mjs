import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";

// Home, New thread and New workstream offer to bring local work into the cloud (TON-372): the same words, the same switch, and
// nothing comes along that the person didn't switch on. In a real browser with fixture data only.
let browser, script, css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture("packages/views/projects/__tests__/only-you-projects.fixture.tsx"), buildAppCss()]);
  browser = await chromium.launch();
}, 60_000);
afterAll(() => browser?.close());

const project = (id, name, more = {}) => ({ id, name, targetId: "mac", cwd: `/w/${id}`, repoUrl: `https://github.com/acme/${id}.git`, defaultBranch: "main", runsOn: { anyDevice: true, cloud: true, machines: false }, ...more });
const WORK = { deviceId: "mac", deviceName: "Studio Mac", online: true, mode: "git", branch: "feature", changes: { files: 3, commits: 1, bytes: 9, secrets: 1 } };
const TITLE = "Bring local work from Studio Mac";
const SHOTS = process.env.LOCAL_WORK_SHOTS; // a folder for pictures

async function open(place, { work = WORK, projects = [project("p", "Notes")], width = 1280, dark = false } = {}) {
  const context = await browser.newContext({ serviceWorkers: "block", viewport: { width, height: 800 }, colorScheme: dark ? "dark" : "light" });
  const page = await context.newPage();
  page.setDefaultTimeout(6000);
  const sent = [], asked = [], errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  const answers = {
    "/api/auth/me": { userId: "u", kind: "user", role: "owner", activeWorkspaceId: "ws" },
    "/api/bootstrap": { workspace: { id: "ws", name: "Acme", allowPrivateThreads: true, defaultThreadVisibility: "workspace" }, user: { id: "u" } },
    "/api/workspaces/ws/members": [{ userId: "u", name: "Lee", role: "owner" }],
    "/api/targets": [{ id: "mac", kind: "local", status: "online", name: "Studio Mac", defaultCwd: "/home/mac", isDefault: true }],
    "/api/machines/config": { enabled: false },
    "/api/cloud": { enabled: true },
    "/api/projects": projects,
    "/api/threads": { id: "thread" },
    "/api/workstreams": { id: "stream" },
  };
  await context.routeWebSocket("**/*", (socket) => socket.close());
  await context.route("**/*", async (route) => {
    const request = route.request(), url = new URL(request.url()), path = url.pathname;
    if (url.hostname !== "fixture.invalid") return route.abort();
    if (path === `/${place}`) return route.fulfill({ contentType: "text/html", body: `<!doctype html><html class="${dark ? "dark" : ""}"><link rel="stylesheet" href="/app.css"><div id="root"></div><script type="module" src="/fixture.js"></script></html>` });
    if (path === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (path === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (path.endsWith("/local-work")) {
      asked.push(path);
      const answer = await (typeof work === "function" ? work(path) : work);
      return answer ? route.fulfill({ json: answer }) : route.fulfill({ status: 503, json: { message: "Unavailable" } });
    }
    if (request.method() !== "GET") sent.push({ path, body: request.postDataJSON() });
    return route.fulfill({ json: answers[path] ?? [] });
  });
  await page.goto(`https://fixture.invalid/${place}`);
  await page.getByRole("button", { name: "Open it" }).click();
  const row = page.locator('[data-slot="local-work"]');
  const start = async () => {
    if (place === "workstream") {
      await page.getByRole("textbox", { name: "Workstream name" }).fill("Go on");
      await page.getByRole("button", { name: "Create workstream" }).click();
    } else {
      const field = page.locator(place === "home" ? '[data-slot="composer-card"] textarea' : "textarea").first();
      await field.fill("Go on");
      await field.press("Enter");
    }
    await page.waitForTimeout(350);
    return sent.filter((s) => s.path === (place === "workstream" ? "/api/workstreams" : "/api/threads")).map((s) => s.body);
  };
  /** The workstream form opens without a project. */
  const pick = async (name) => {
    if (place !== "workstream") return;
    await page.getByRole("combobox", { name: "Project" }).click();
    await page.getByRole("option", { name }).click();
  };
  const shot = (name) => (SHOTS ? page.screenshot({ path: `${SHOTS}/${place}-${name}-${width}-${dark ? "dark" : "light"}.png` }) : undefined);
  return { page, row, start, pick, shot, asked, errors, close: () => context.close() };
}

// Pictures for a person: LOCAL_WORK_SHOTS=<folder> bun test scripts/local-work-offer.test.mjs -t pictures
describe.skipIf(!SHOTS || !hasChromium())("pictures", () => {
  for (const place of ["home", "palette", "workstream"])
    for (const [width, dark] of [[1440, false], [1440, true], [390, false], [390, true]])
      test(`${place} ${width} ${dark ? "dark" : "light"}`, async () => {
        const t = await open(place, { width, dark });
        await t.pick("Notes");
        await t.row.getByRole("switch", { name: TITLE }).click();
        await t.page.waitForTimeout(300);
        await t.shot("on");
        await t.close();
      }, 30_000);
});

describe.skipIf(!hasChromium())("bringing local work into the cloud", () => {
  for (const place of ["home", "palette", "workstream"]) {
    test(`${place}: nothing comes along until the person switches it on`, async () => {
      const t = await open(place);
      await t.pick("Notes");
      await t.row.getByText(TITLE).waitFor();
      expect((await t.row.innerText()).split("\n").filter(Boolean)).toEqual([TITLE, "feature · 1 unpushed commit · 3 changed files", "Stays there: ignored files, 1 secret file"]);
      expect(await t.row.getByRole("switch", { name: TITLE }).isChecked()).toBe(false);
      const sent = await t.start();
      expect(sent).toMatchObject([{ projectId: "p", runOn: "cloud" }]);
      expect(sent[0].carryLocal).toBeUndefined();
      expect(t.errors).toEqual([]);
      await t.close();
    }, 30_000);

    test(`${place}: switched on, it is asked for`, async () => {
      const t = await open(place);
      await t.pick("Notes");
      await t.row.getByRole("switch", { name: TITLE }).click();
      expect(await t.start()).toMatchObject([{ projectId: "p", runOn: "cloud", carryLocal: true }]);
      await t.close();
    }, 30_000);

    test(`${place}: a merge under way is said, and there is no switch`, async () => {
      const t = await open(place, { work: { ...WORK, changes: undefined, refused: "a merge, rebase or similar isn't finished there" } });
      await t.pick("Notes");
      await t.row.getByText("Local work on Studio Mac can't come along").waitFor();
      expect(await t.row.getByText("isn't finished there").count()).toBe(1);
      expect(await t.row.getByRole("switch").count()).toBe(0);
      expect((await t.start())[0].carryLocal).toBeUndefined();
      await t.close();
    }, 30_000);

    test(`${place}: the row keeps its height while the device is asked`, async () => {
      const wait = Promise.withResolvers();
      const t = await open(place, { work: () => wait.promise });
      await t.pick("Notes");
      await t.row.waitFor();
      const height = () => t.row.evaluate((el) => el.offsetHeight); // the layout's, not the opening dialog's
      const before = await height();
      wait.resolve(WORK);
      await t.row.getByText(TITLE).waitFor();
      expect(await height()).toBe(before);
      await t.close();
    }, 30_000);

    test(`${place}: a project without a folder on a device asks nobody`, async () => {
      const t = await open(place, { projects: [project("p", "Notes", { targetId: "", cwd: "" })] });
      await t.pick("Notes");
      await t.page.waitForTimeout(350);
      expect(await t.row.count()).toBe(0);
      expect(t.asked).toEqual([]);
      expect(await t.start()).toMatchObject([{ projectId: "p", runOn: "cloud" }]);
      await t.close();
    }, 30_000);
  }
});
