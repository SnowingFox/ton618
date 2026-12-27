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
const WORK = { source: "s-mac", deviceId: "mac", deviceName: "Studio Mac", online: true, mode: "git", branch: "feature", changes: { files: 3, commits: 1, bytes: 9, secrets: 1 } };
const TITLE = "Bring local work from Studio Mac";
const SHOTS = process.env.LOCAL_WORK_SHOTS; // a folder for pictures

const until = async (done) => {
  for (let i = 0; i < 60 && !done(); i++) await new Promise((r) => setTimeout(r, 50));
  expect(done()).toBe(true);
};

async function open(place, { refuse, work = WORK, projects = [project("p", "Notes")], width = 1280, dark = false } = {}) {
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
    "/api/threads": { id: "thread", firstMessage: { stored: true } },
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
    if (request.method() !== "GET") {
      sent.push({ path, body: request.postDataJSON() });
      if (refuse && ["/api/threads", "/api/workstreams"].includes(path)) return route.fulfill(refuse);
    }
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
      expect(await t.start()).toMatchObject([{ projectId: "p", runOn: "cloud", carryLocal: true, localWorkSource: "s-mac" }]);
      await t.close();
    }, 30_000);

    // The project keeps its id while its folder, its device or its Git address changes in another tab.
    for (const [what, more, work] of [
      ["another device", { targetId: "other", cwd: "/w/other", repoUrl: "https://github.com/acme/other.git" }, { ...WORK, source: "s-other", deviceId: "other", deviceName: "Other Mac" }],
      ["another folder there", { cwd: "/w/other" }, { ...WORK, source: "s-folder" }],
      ["no Git address any more", { repoUrl: "" }, { source: "s-copy", deviceId: "mac", deviceName: "Studio Mac", online: true, mode: "folder" }],
    ])
      test(`${place}: ${what} turns the switch off`, async () => {
        const projects = [project("p", "Notes")];
        let now = WORK;
        const t = await open(place, { projects, work: () => now });
        await t.pick("Notes");
        await t.row.getByRole("switch", { name: TITLE }).click();
        [projects[0], now] = [project("p", "Notes", more), work];
        await t.page.evaluate(() => window.projectsUpdated());
        await until(() => t.asked.length === 2);
        const choice = t.row.getByRole("switch");
        await choice.waitFor();
        expect(await choice.isChecked()).toBe(false);
        await choice.click(); // it can be chosen again, for what is there now
        expect(await choice.isChecked()).toBe(true);
        await choice.click();
        const [sent] = await t.start();
        expect(sent.projectId).toBe("p");
        expect(sent.carryLocal).toBeUndefined();
        expect(sent.localWorkSource).toBeUndefined();
        await t.close();
      }, 30_000);

    test(`${place}: a refused start keeps the draft and asks again`, async () => {
      let now = WORK;
      const t = await open(place, { work: () => now, refuse: { status: 409, json: { code: "local_work_changed", message: "Look at the local work again" } } });
      await t.pick("Notes");
      await t.row.getByRole("switch", { name: TITLE }).click();
      now = { ...WORK, source: "s-other", deviceName: "Other Mac" };
      expect(await t.start()).toMatchObject([{ carryLocal: true, localWorkSource: "s-mac" }]);
      const choice = t.row.getByRole("switch", { name: "Bring local work from Other Mac" });
      await choice.waitFor();
      expect(await choice.isChecked()).toBe(false);
      const field = place === "workstream" ? t.page.getByRole("textbox", { name: "Workstream name" }) : t.page.locator(place === "home" ? '[data-slot="composer-card"] textarea' : "textarea").first();
      expect(await field.inputValue()).toBe("Go on");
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

    test(`${place}: an old ton618 on the device is said, and the switch can't be turned on`, async () => {
      const t = await open(place, { work: { source: "s-mac", deviceId: "mac", deviceName: "Studio Mac", online: true, mode: "git", needsUpdate: true, refused: "Run the install command from Add a device on it once" } });
      await t.pick("Notes");
      const choice = t.row.getByRole("switch", { name: "ton618 on Studio Mac needs an update" });
      await choice.waitFor();
      expect(await t.row.getByText("Run the install command from Add a device").count()).toBe(1);
      await choice.click({ force: true });
      expect(await choice.isChecked()).toBe(false);
      expect(await choice.isDisabled()).toBe(true);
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
