import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";

// Where a new thread or workstream runs, on Home, in New thread and in New workstream (TON-533): one chip and one menu with
// the cloud, the computers and, below a line, the checkout. Local work (TON-372) comes along only when it is picked there.
// In a real browser with fixture data only.
let browser, script, css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture("packages/views/projects/__tests__/only-you-projects.fixture.tsx"), buildAppCss()]);
  browser = await chromium.launch();
}, 60_000);
afterAll(() => browser?.close());

const project = (id, name, more = {}) => ({ id, name, targetId: "tgt-mac", cwd: `/w/${id}`, repoUrl: `https://github.com/acme/${id}.git`, defaultBranch: "main", runsOn: { anyDevice: true, cloud: true, machines: false }, ...more });
// A folder on one computer, as the server names it today and after TON-534.
const folder = project("p", "Budget", { repoUrl: "", defaultBranch: "", onlyUserId: "u", runsOn: { anyDevice: false, devices: ["tgt-mac"], cloud: false, machines: false, why: "Budget runs only on its device" } });
const WORK = { source: "s-mac", deviceId: "tgt-mac", deviceName: "Studio Mac", online: true, mode: "git", branch: "feature", changes: { files: 3, commits: 1, bytes: 9, secrets: 1 } };
const MAC = { id: "tgt-mac", nodeId: "mac", kind: "local", status: "online", name: "Studio Mac", defaultCwd: "/home/mac", isDefault: true };
// An SSH host's state is what the last check found: it stays a choice.
const BOX = { id: "box", nodeId: "ssh-box", kind: "ssh", status: "offline", name: "Build box", defaultCwd: "/home/box" };
const MINI = { id: "tgt-mini", nodeId: "mini", kind: "local", status: "offline", name: "Mac mini", defaultCwd: "/home/mini" };
const DETAILS = ["From Studio Mac", "feature · 1 unpushed commit · 3 changed files", "Stays there", "Ignored files, 1 secret file"];
const PLACES = ["home", "palette", "workstream"];
const SLOT = { home: "target-select", palette: "palette-machine", workstream: "workstream-machine" };
const lines = async (l) => (await l.innerText()).split("\n").map((x) => x.trim()).filter(Boolean);
const SHOTS = process.env.LOCAL_WORK_SHOTS; // a folder for pictures

const until = async (done) => {
  for (let i = 0; i < 60 && !(await done()); i++) await new Promise((r) => setTimeout(r, 50));
  expect(await done()).toBe(true);
};

async function open(place, { refuse, work = WORK, projects = [project("p", "Notes")], targets = [MAC, BOX, MINI], cloud = true, width = 1280, dark = false } = {}) {
  const phone = width < 640;
  const context = await browser.newContext({ serviceWorkers: "block", viewport: { width, height: 800 }, hasTouch: phone, isMobile: phone, colorScheme: dark ? "dark" : "light" });
  const page = await context.newPage();
  page.setDefaultTimeout(6000);
  const sent = [], asked = [], errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  const answers = {
    "/api/auth/me": { userId: "u", kind: "user", role: "owner", activeWorkspaceId: "ws" },
    "/api/bootstrap": { workspace: { id: "ws", name: "Acme", allowPrivateThreads: true, defaultThreadVisibility: "workspace" }, user: { id: "u" } },
    "/api/workspaces/ws/members": [{ userId: "u", name: "Lee", role: "owner" }, { userId: "s", name: "Sam", role: "member" }],
    "/api/machines/config": { enabled: false },
    "/api/cloud": { enabled: cloud, running: 0 },
    "/api/models": [{ id: "m", key: "m", name: "Claude Opus 5.6", provider: "anthropic", routeId: "r", routeKind: "byok", routeLabel: "Anthropic", harnesses: ["claude-code"], contextWindow: 200000, efforts: ["high"] }],
    "/api/threads": { id: "thread", firstMessage: { stored: true } },
    "/api/workstreams": { id: "stream" },
  };
  await context.routeWebSocket("**/*", (socket) => socket.close());
  await context.route("**/*", async (route) => {
    const request = route.request(), url = new URL(request.url()), path = url.pathname;
    if (url.hostname !== "fixture.invalid") return route.abort();
    if (path === `/${place}`) return route.fulfill({ contentType: "text/html", body: `<!doctype html><html class="${dark ? "dark" : ""}"><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="stylesheet" href="/app.css"><body class="bg-panel"><div id="root" style="min-height:100dvh;display:flex;flex-direction:column"></div><script type="module" src="/fixture.js"></script></html>` });
    if (path === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (path === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (path === "/api/projects") return route.fulfill({ json: projects });
    if (path === "/api/targets") return route.fulfill({ json: await (typeof targets === "function" ? targets() : targets) });
    if (path.endsWith("/local-work")) {
      asked.push(path);
      const answer = await (typeof work === "function" ? work(path) : work);
      return answer ? route.fulfill({ json: answer }) : route.fulfill({ status: 503, json: { message: "Unavailable" } });
    }
    if (request.method() !== "GET") {
      sent.push({ path, body: request.postDataJSON() });
      if (refuse && ["/api/threads", "/api/workstreams"].includes(path)) return route.fulfill(refuse);
    }
    return route.fulfill({ json: request.method() === "GET" && ["/api/threads", "/api/workstreams"].includes(path) ? [] : (answers[path] ?? []) });
  });
  await page.goto(`https://fixture.invalid/${place}`);
  await page.getByRole("button", { name: "Open it" }).click();
  const chip = page.locator(`[data-slot="${SLOT[place]}"]`), menu = page.locator('[data-slot="machine-menu"]'), details = page.locator('[data-slot="local-work-details"]');
  const latest = menu.locator('[data-slot="latest-branch"]'), local = menu.locator('[data-slot="local-work"]');
  const field = place === "workstream" ? page.getByRole("textbox", { name: "Workstream name" }) : page.locator(place === "home" ? '[data-slot="composer-card"] textarea' : "textarea").first();
  const show = async () => {
    if (!(await menu.isVisible())) await chip.click();
    await menu.waitFor();
  };
  const checked = (item) => item.getByLabel("Selected").count().then((n) => n === 1);
  const closed = () => menu.waitFor({ state: "hidden" });
  const choose = async (item) => {
    await show();
    await item.click();
    await closed();
  };
  const bring = () => choose(local);
  const start = async () => {
    await field.fill("Go on");
    if (place === "workstream") {
      const create = page.getByRole("button", { name: "Create workstream" });
      if (await create.isEnabled()) await create.click();
    } else await field.press("Enter");
    await page.waitForTimeout(350);
    return sent.filter((s) => s.path === (place === "workstream" ? "/api/workstreams" : "/api/threads")).map((s) => s.body);
  };
  /** The workstream form opens without a project. */
  const pick = async (name) => {
    if (place !== "workstream") return;
    await page.getByRole("combobox", { name: "Project" }).click();
    await page.getByRole("option", { name }).click();
  };
  const shot = (name) => page.addStyleTag({ content: "#root > button { display: none }" }).then(() => page.screenshot({ path: `${SHOTS}/${place}-${name}-${width}-${dark ? "dark" : "light"}.png` }));
  return { page, chip, menu, details, latest, local, field, show, closed, choose, checked, bring, start, pick, shot, asked, errors, close: () => context.close() };
}

/** A finger that rests on `item` for `ms`, with the browser's own touch events. */
async function touch(page, item, ms) {
  const box = await item.boundingBox();
  const point = { x: box.x + box.width / 2, y: box.y + box.height / 2 };
  const cdp = await page.context().newCDPSession(page);
  await cdp.send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [point] });
  await page.waitForTimeout(ms);
  await cdp.send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });
}

// Pictures for a person: LOCAL_WORK_SHOTS=<folder> bun test scripts/local-work-offer.test.mjs -t pictures
describe.skipIf(!SHOTS || !hasChromium())("pictures", () => {
  for (const place of PLACES)
    for (const [width, dark] of [[1440, false], [1440, true], [390, false], [390, true]])
      test(`${place} ${width} ${dark ? "dark" : "light"}`, async () => {
        const t = await open(place, { width, dark });
        await t.pick("Notes");
        await until(() => t.asked.length > 0);
        await t.page.waitForTimeout(300);
        await t.shot("closed");
        await t.show();
        await t.local.waitFor();
        await t.page.waitForTimeout(300);
        await t.shot("menu");
        if (width < 640) await touch(t.page, t.local, 650);
        else await t.local.hover();
        await t.details.waitFor();
        await t.page.waitForTimeout(300);
        await t.shot("details");
        await t.local.click();
        await t.menu.waitFor({ state: "hidden" });
        await t.page.mouse.move(2, 2);
        await t.page.waitForTimeout(300);
        await t.shot("with-changes");
        await t.close();
        for (const status of ["online", "offline"]) {
          const one = await open(place, { width, dark, projects: [folder], targets: [{ ...MAC, status }, BOX] });
          await one.pick("Budget");
          await one.chip.getByText("Studio Mac").waitFor();
          if (place !== "workstream") await one.field.fill("Add the December numbers");
          await one.page.waitForTimeout(300);
          await one.shot(`folder-${status}`);
          await one.close();
        }
      }, 60_000);
});

describe.skipIf(!hasChromium())("where new work runs", () => {
  for (const place of PLACES) {
    test(`${place}: the menu has the cloud, the computers and, below a line, the checkout`, async () => {
      const t = await open(place);
      await t.pick("Notes");
      await until(() => t.asked.length === 1);
      expect(await lines(t.chip)).toEqual(["Cloud"]);
      await t.show();
      await t.local.waitFor();
      expect(await lines(t.menu)).toEqual(["Cloud", "Studio Mac", "Build box", "Mac mini", "Offline", "Latest main", "With local changes", "4"]);
      expect(await t.menu.getByRole("menuitem", { name: /Mac mini/ }).isDisabled()).toBe(true);
      expect(await t.menu.getByRole("menuitem", { name: /Studio Mac/ }).getByLabel("online").count()).toBe(1);
      expect(await t.menu.getByRole("menuitem", { name: /Build box/ }).isEnabled()).toBe(true);
      expect([await t.checked(t.menu.locator('[data-slot="cloud-place"]')), await t.checked(t.latest), await t.checked(t.local)]).toEqual([true, true, false]);
      const [above, line, below] = await Promise.all([t.menu.getByRole("menuitem", { name: /Mac mini/ }), t.menu.getByRole("separator"), t.latest].map((l) => l.boundingBox()));
      expect(above.y < line.y && line.y < below.y).toBe(true);
      // Nothing about it stands on the page itself.
      await t.page.keyboard.press("Escape");
      await t.closed();
      expect(await t.menu.getByRole("menuitem", { name: /Build box/ }).count()).toBe(0);
      if (place !== "workstream") expect(await t.page.getByText(/local changes|unpushed|Studio Mac/i).filter({ visible: true }).count()).toBe(0);
      expect(t.errors).toEqual([]);
      await t.close();
    }, 30_000);

    test(`${place}: nothing comes along until the person picks it`, async () => {
      const t = await open(place);
      await t.pick("Notes");
      await until(() => t.asked.length === 1);
      const sent = await t.start();
      expect(sent).toMatchObject([{ projectId: "p", runOn: "cloud" }]);
      expect(sent[0].carryLocal).toBeUndefined();
      await t.close();
    }, 30_000);

    test(`${place}: picked, the chip says so and it is asked for`, async () => {
      const t = await open(place);
      await t.pick("Notes");
      await t.bring();
      expect(await lines(t.chip)).toEqual(["Cloud + 4"]);
      await t.show();
      expect([await t.checked(t.latest), await t.checked(t.local)]).toEqual([false, true]);
      await t.page.keyboard.press("Escape");
      await t.closed();
      expect(await t.start()).toMatchObject([{ projectId: "p", runOn: "cloud", carryLocal: true, localWorkSource: "s-mac" }]);
      await t.close();
    }, 30_000);

    test(`${place}: "Latest main" takes it back, and so does a computer`, async () => {
      const t = await open(place);
      await t.pick("Notes");
      await t.bring();
      await t.choose(t.latest);
      expect(await lines(t.chip)).toEqual(["Cloud"]);
      await t.bring();
      await t.choose(t.menu.getByRole("menuitem", { name: /Studio Mac/ }));
      await t.chip.getByText("Studio Mac").waitFor();
      await t.show();
      expect([await t.latest.count(), await t.local.count(), await t.menu.getByRole("separator").count()]).toEqual([0, 0, 0]); // a computer has its own checkout
      await t.page.keyboard.press("Escape");
      await t.closed();
      const [sent] = await t.start();
      expect(sent).toMatchObject({ projectId: "p", runOn: "target", targetId: "tgt-mac" });
      expect(sent.carryLocal).toBeUndefined();
      await t.close();
    }, 30_000);

    test(`${place}: a tooltip says what comes along and what stays, and picks nothing`, async () => {
      const t = await open(place);
      await t.pick("Notes");
      await t.show();
      await t.local.hover();
      await t.details.waitFor();
      expect(await lines(t.details)).toEqual(DETAILS);
      expect(await t.local.evaluate((el) => document.getElementById(el.getAttribute("aria-describedby")).textContent)).toBe("From Studio Mac: feature · 1 unpushed commit · 3 changed files. Stays there: Ignored files, 1 secret file.");
      await t.page.keyboard.press("Escape");
      await t.closed();
      expect(await lines(t.chip)).toEqual(["Cloud"]);
      await t.close();
    }, 30_000);

    test(`${place}: on a phone a long press shows it, and a tap picks`, async () => {
      const t = await open(place, { width: 390 });
      await t.pick("Notes");
      await t.show();
      await t.local.waitFor();
      await t.page.waitForTimeout(250);
      await touch(t.page, t.local, 650);
      await t.details.waitFor();
      expect(await lines(t.details)).toEqual(DETAILS);
      expect(await t.menu.isVisible()).toBe(true); // it was no tap
      const inside = (l) => l.evaluate((el) => { const r = el.getBoundingClientRect(); return r.left >= 0 && r.right <= innerWidth && r.top >= 0 && r.bottom <= innerHeight; });
      expect([await inside(t.menu), await inside(t.details)]).toEqual([true, true]);
      await t.page.waitForTimeout(250);
      await touch(t.page, t.local, 60);
      await t.menu.waitFor({ state: "hidden" });
      expect(await lines(t.chip)).toEqual(["Cloud + 4"]);
      expect(await t.page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBeLessThanOrEqual(0);
      await t.close();
    }, 30_000);

    // The project keeps its id while its folder, its device or its Git address changes in another tab.
    for (const [what, more, work] of [
      ["another device", { targetId: "other", cwd: "/w/other", repoUrl: "https://github.com/acme/other.git" }, { ...WORK, source: "s-other", deviceId: "other", deviceName: "Other Mac" }],
      ["another folder there", { cwd: "/w/other" }, { ...WORK, source: "s-folder" }],
      ["no Git address any more", { repoUrl: "" }, { source: "s-copy", deviceId: "tgt-mac", deviceName: "Studio Mac", online: true, mode: "folder" }],
    ])
      test(`${place}: ${what} takes the choice back`, async () => {
        const projects = [project("p", "Notes")];
        let now = WORK;
        const t = await open(place, { projects, work: () => now });
        await t.pick("Notes");
        await t.bring();
        [projects[0], now] = [project("p", "Notes", more), work];
        await t.page.evaluate(() => window.projectsUpdated());
        await until(() => t.asked.length === 2);
        await until(async () => (await t.chip.innerText()).trim() === "Cloud");
        await t.bring(); // it can be chosen again, for what is there now
        expect(await t.chip.innerText()).toMatch(/^Cloud \+ (4|local)/);
        await t.choose(more.repoUrl === "" ? t.local : t.latest);
        expect(await lines(t.chip)).toEqual(["Cloud"]);
        const [sent] = await t.start();
        expect(sent.projectId).toBe("p");
        expect([sent.carryLocal, sent.localWorkSource]).toEqual([undefined, undefined]);
        await t.close();
      }, 30_000);

    test(`${place}: a refused start keeps the draft and asks again`, async () => {
      let now = WORK;
      const t = await open(place, { work: () => now, refuse: { status: 409, json: { code: "local_work_changed", message: "Look at the local work again" } } });
      await t.pick("Notes");
      await t.bring();
      now = { ...WORK, source: "s-other", deviceName: "Other Mac" };
      expect(await t.start()).toMatchObject([{ carryLocal: true, localWorkSource: "s-mac" }]);
      await until(async () => (await t.chip.innerText()).trim() === "Cloud");
      await t.show();
      await t.local.hover();
      expect((await lines(t.details))[0]).toBe("From Other Mac");
      expect(await t.field.inputValue()).toBe("Go on");
      await t.close();
    }, 30_000);

    // Whatever the reason: no entry, no text.
    for (const [what, work] of [
      ["nothing to bring", { ...WORK, empty: true, changes: { files: 0, bytes: 0, secrets: 1 } }],
      ["the computer is offline", { ...WORK, online: false, changes: undefined }],
      ["ton618 there needs an update", { ...WORK, changes: undefined, needsUpdate: true, refused: "Run the install command from Add a device on it once" }],
      ["a merge under way there", { ...WORK, changes: undefined, refused: "a merge, rebase or similar isn't finished there" }],
      ["no answer", null],
    ])
      test(`${place}: ${what}: only "Latest main"`, async () => {
        const t = await open(place, { work });
        await t.pick("Notes");
        await until(() => t.asked.length > 0);
        await t.page.waitForTimeout(200);
        await t.show();
        expect(await t.checked(t.latest)).toBe(true);
        expect(await t.local.count()).toBe(0);
        expect(await t.page.getByText(/needs an update|isn't finished|come along|unpushed/i).filter({ visible: true }).count()).toBe(0);
        await t.page.keyboard.press("Escape");
        await t.closed();
        expect((await t.start())[0].carryLocal).toBeUndefined();
        await t.close();
      }, 30_000);

    test(`${place}: the answer about local work moves nothing on the page`, async () => {
      const wait = Promise.withResolvers();
      const t = await open(place, { work: () => wait.promise });
      await t.pick("Notes");
      await until(() => t.asked.length === 1);
      const below = place === "workstream" ? t.page.getByRole("button", { name: "Create workstream" }) : t.field;
      await t.page.waitForTimeout(400); // the dialog has opened
      const before = [await t.chip.boundingBox(), await below.boundingBox()];
      wait.resolve(WORK);
      await t.page.waitForTimeout(200);
      expect([await t.chip.boundingBox(), await below.boundingBox()]).toEqual(before);
      await t.close();
    }, 30_000);

    test(`${place}: a project without a folder on a device asks nobody`, async () => {
      const t = await open(place, { projects: [project("p", "Notes", { targetId: "", cwd: "" })] });
      await t.pick("Notes");
      await t.page.waitForTimeout(350);
      expect(t.asked).toEqual([]);
      expect(await t.start()).toMatchObject([{ projectId: "p", runOn: "cloud" }]);
      await t.close();
    }, 30_000);

    test(`${place}: a folder project shows its computer and a lock, and no choice`, async () => {
      const t = await open(place, { projects: [folder] });
      await t.pick("Budget");
      await t.chip.getByText("Studio Mac").waitFor();
      expect(await lines(t.chip)).toEqual(["Studio Mac"]);
      expect(await t.chip.getByLabel("online").count()).toBe(1);
      await t.chip.click();
      expect(await t.menu.count()).toBe(0);
      expect(await t.page.getByLabel("Only you see it").filter({ visible: true }).count()).toBe(1);
      expect(await t.page.locator('[data-slot="thread-visibility-toggle"], [data-slot="branch-select"], [data-slot="palette-branch"], [data-slot="place-problem"]').count()).toBe(0);
      expect(await t.page.getByText(/Cloud|only you|runs only/i).filter({ visible: true }).count()).toBe(0);
      expect(t.asked).toEqual([]);
      expect(await t.start()).toMatchObject([{ projectId: "p", runOn: "target", targetId: "tgt-mac" }]);
      expect(t.errors).toEqual([]);
      await t.close();
    }, 30_000);

    test(`${place}: its computer is offline: grey, nothing is sent, and it goes on when it is back`, async () => {
      let status = "offline";
      const t = await open(place, { projects: [folder], targets: () => [{ ...MAC, status }, BOX] });
      await t.pick("Budget");
      await t.chip.getByText("Offline").waitFor();
      expect(await lines(t.chip)).toEqual(["Studio Mac", "Offline"]);
      expect(await t.start()).toEqual([]);
      expect(await t.field.inputValue()).toBe("Go on");
      if (place === "home") expect(await t.page.getByRole("button", { name: /^Send/ }).isDisabled()).toBe(true);
      if (place === "workstream") expect(await t.page.getByRole("button", { name: "Create workstream" }).isDisabled()).toBe(true);
      expect(await t.page.locator('[data-slot="place-problem"], [role="alert"]').filter({ visible: true }).count()).toBe(0);
      status = "online";
      await t.page.evaluate(() => window.computerChanged("online"));
      await t.chip.getByText("Offline").waitFor({ state: "detached" });
      expect(await t.start()).toMatchObject([{ projectId: "p", targetId: "tgt-mac" }]);
      await t.close();
    }, 30_000);
  }

  test("a server without Cloud offers the computers only", async () => {
    const t = await open("home", { cloud: false });
    await t.chip.getByText("Studio Mac").waitFor();
    await t.show();
    expect(await lines(t.menu)).toEqual(["Studio Mac", "Build box", "Mac mini", "Offline"]);
    await t.close();
  }, 30_000);
});
