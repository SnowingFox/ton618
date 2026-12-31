import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";

// What a stopped thread says (TON-535), on the real thread page with HTTP and sockets mocked: one line, one action, and what
// the action sends.
let browser, script, css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture("packages/views/workspace-panel/__tests__/thread-tabs.fixture.tsx"), buildAppCss()]);
  browser = await chromium.launch();
}, 180_000);
afterAll(() => browser?.close());

const SHOTS = process.env.SHOTS; // a folder for pictures
const at = new Date(Date.now() - 60_000).toISOString();
const inDays = (n) => new Date(Date.now() + n * 86_400_000).toISOString();
const BLOCKED = ["bypass_permissions_disabled", "bypassPermissions mode is disabled by settings"];
const LONGEST = ["run_limit_reached", "On free Cloud time a sandbox runs for at most 1 hour without a pause, so the agent stopped. The files are kept. Send a message to continue."];
const ONLY_THERE = ["project_device_only", "Notes is a folder on one computer and runs only there"];
const REMOVED = ["project_device_only", "Notes has no folder on a computer any more, so nothing can run in it"];
const DISK = { id: "sbx_1", kind: "thread", threadId: "th-a", ownerUserId: "u-me", workspaceId: "ws", provider: "fake", requestId: "req_1", size: "small", state: "paused", display: "paused", used: true, requestedAt: at };

/** A thread whose last turn failed with this code, or went well without one. */
async function open([errorCode, errorMessage] = [], { cloud = false, sandbox = null, changes, save, enable, retry, added, worked, projectId, whoAfter = 0, live = false, width = 1280, touch = false, dark = false } = {}) {
  const context = await browser.newContext({ viewport: { width, height: 700 }, hasTouch: touch, isMobile: touch, reducedMotion: "reduce", colorScheme: dark ? "dark" : "light" });
  const sent = [], errors = [], lost = [];
  let wait = 0;
  let turn = { id: "turn-1", threadId: "th-a", turnIndex: 1, userMessage: "Fix the upload", senderUserId: "u-me", harness: "claude-code", modelKey: "m", routeId: "r", status: errorCode ? "failed" : "completed", errorCode, errorMessage, startedAt: at, completedAt: at, ...(cloud ? { sandboxRequestId: "req_1" } : {}) };
  const thread = { id: "th-a", code: "TH-1", title: "Uploads", workspaceId: "ws", projectId, targetId: cloud ? "" : "local", runOn: cloud ? "cloud" : undefined, cwd: "/repo", harness: "claude-code", modelKey: "m", routeId: "r", effort: "high", status: "idle", permissionMode: "default", createdByUserId: "u-me", createdAt: at, updatedAt: at, lastActivityAt: at };
  let events;
  await context.routeWebSocket(/.*/, (socket) => { if (new URL(socket.url()).pathname === "/ws/events") events = socket; });
  if (live) await context.addInitScript(() => { window.liveWorkspace = true; });
  await context.route("**/*", async (route) => {
    const request = route.request(), p = new URL(request.url()).pathname;
    const json = (value, status = 200) => route.fulfill({ status, json: value });
    if (p === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (p === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (!p.startsWith("/api/")) return route.fulfill({ contentType: "text/html", body: `<!doctype html><html class="${dark ? "dark" : ""}"><meta name="viewport" content="width=device-width"><link rel="stylesheet" href="/app.css"><body class="bg-panel"><div id="root"></div><script type="module" src="/fixture.js"></script></body></html>` });
    if (request.method() !== "GET") {
      if (!p.endsWith("/sandbox/wake")) sent.push([p.replace("/api/", ""), request.postDataJSON()]); // opening the thread does that
      if (p.endsWith("/warned")) return route.fulfill({ status: 204 });
      if (p.endsWith("/save") && save) return json(...(await save()));
      if (p.endsWith("/enable-bypass-permissions")) return json(await enable());
      if (request.method() === "PATCH") return json(Object.assign(thread, request.postDataJSON()));
      if (p.endsWith("/sandbox/wake")) return json((sandbox = { ...(sandbox ?? DISK), state: "running", display: "running" }));
      if (p.endsWith("/retry")) {
        if (retry) return json({ code: retry.code, error: retry.code, message: retry.code }, retry.status);
        if (turn.id !== "turn-1") return json({ code: "not_last_turn", error: "something newer", message: "something newer" }, 409);
        if (worked && !request.postDataJSON()?.dropWork) return json({ code: "turn_has_more", error: "worked", message: "worked" }, 409);
      }
      if (p.endsWith("/edit") && turn.id !== "turn-1") lost.push(turn.userMessage); // what the real server would remove
      const message = p.endsWith("/retry") ? turn.userMessage : request.postDataJSON().message;
      turn = { ...turn, id: "turn-2", userMessage: message, status: "running", errorCode: undefined, errorMessage: undefined, completedAt: undefined };
      thread.planMode = turn.planMode = Boolean(request.postDataJSON()?.planMode);
      return json(turn, 201);
    }
    if (p.startsWith("/api/auth/")) await new Promise((resolve) => setTimeout(resolve, whoAfter));
    if (p === "/api/auth/me" || p === "/api/auth/whoami") return json({ userId: "u-me", workspaceId: "ws", kind: "user", role: "owner", name: "Me" });
    if (p === "/api/threads") return json([thread]);
    // The server takes what was added over to the turn that replaces it.
    if (p === "/api/threads/th-a") return json({ thread, turns: [turn], blocks: [
      ...(added ? [{ id: "steer-1", turnId: turn.id, kind: "steer", seq: 2, steerId: "s1", text: added, steerText: added, fromPerson: true, createdAt: at, updatedAt: at }] : []),
      ...(added && turn.id === "turn-1" ? [{ id: "error-1", turnId: "turn-1", kind: "error", seq: 3, code: errorCode, message: errorMessage, createdAt: at, updatedAt: at }] : []),
    ], latestSeq: 4, liveActive: turn.status === "running", totalTurns: 1 });
    if (p === "/api/threads/th-a/sandbox") {
      await new Promise((resolve) => setTimeout(resolve, wait));
      return json(sandbox);
    }
    if (p === "/api/threads/th-a/cloud-changes" && changes) return json(await changes());
    if (p === "/api/models") return json([{ id: "r/m", key: "m", name: "Model", provider: "anthropic", routeId: "r", routeKind: "byok", routeLabel: "Key", harnesses: ["claude-code"], contextWindow: 200_000, efforts: ["high"] }]);
    if (p === "/api/cloud") return json({ enabled: true, provider: { id: "fake", label: "Fake", available: true, pause: true, metrics: false }, sizes: [], limits: { pausedRetentionSeconds: 604_800 }, services: [] });
    if (p === "/api/cloud/memory") return json({ usedMb: 16384, allowedMb: 32768 }); // without an answer its row goes away later
    if (p === "/api/fleet/summary") return json({ threads: [], captains: [], totalThreads: 0, workingCount: 0 });
    return p.endsWith("s") ? json([]) : json({ code: "not_found", error: "not found", message: "not found" }, 404);
  });
  const page = await context.newPage();
  page.setDefaultTimeout(5000);
  page.on("pageerror", (e) => errors.push(e.message));
  await page.goto("https://fixture.invalid/threads/th-a");
  const chat = page.locator('[data-slot="conversation-column"]');
  await chat.locator('[data-transcript-turn="turn-1"]').waitFor();
  await page.waitForTimeout(300);
  return {
    page, chat, sent, errors, lost,
    /** What the sandbox is from the next read on, which gets its answer after ms. */
    becomes: (next, ms) => { sandbox = next; wait = ms; },
    /** The server's live update about it. */
    hears: (next) => { sandbox = next; events.send(JSON.stringify({ workspaceId: "ws", type: "cloud_sandbox.updated", threadId: "th-a", sandbox: next })); },
    line: chat.locator("[data-form]"), box: chat.locator("textarea").first(),
    shot: (name) => SHOTS && page.screenshot({ path: `${SHOTS}/${name}-${width}-${dark ? "dark" : "light"}.png` }),
    close: () => context.close(),
  };
}

describe.skipIf(!hasChromium())("a stopped thread", () => {
  test("blocked permissions: Turn on changes the setting and sends the message again by itself", async () => {
    const t = await open(BLOCKED, { enable: () => ({ enabled: true, configPath: "/Users/me/.claude/settings.json" }) });
    expect(await t.line.innerText()).toMatch(/^Skip permissions is off on this computer\s+Turn on\s+Details$/);
    await t.shot("permissions");
    await t.box.fill("half a sentence");
    await t.page.getByRole("button", { name: "Turn on" }).click();
    await t.page.waitForTimeout(400);
    expect(t.sent.map(([path]) => path)).toEqual(["targets/local/enable-bypass-permissions", "threads/th-a/turns/turn-1/retry"]);
    expect(await t.box.inputValue()).toBe("half a sentence");
    expect(t.errors).toEqual([]);
    await t.close();
  }, 20_000);

  test("Turn on answered after another tab has sent something: that stays, also when Retry is clicked before the page knows", async () => {
    const answer = Promise.withResolvers();
    const t = await open(BLOCKED, { enable: () => answer.promise });
    const other = await t.page.context().newPage();
    await other.goto(t.page.url());
    const box = other.locator('[data-slot="conversation-column"] textarea').first();
    await t.page.getByRole("button", { name: "Turn on" }).click();
    await box.fill("New work");
    const saved = other.waitForResponse((r) => r.url().endsWith("/threads/th-a/turns") && r.status() === 201);
    await box.press("Enter");
    await saved;
    answer.resolve({ enabled: true });
    await t.chat.getByText("New work").waitFor(); // the refused retry makes the page read the thread
    expect(t.sent.map(([path]) => path)).toEqual(["targets/local/enable-bypass-permissions", "threads/th-a/turns", "threads/th-a/turns/turn-1/retry"]);
    expect([t.lost, t.errors]).toEqual([[], []]);
    await t.close();
  }, 20_000);

  test("a message added to the failed turn runs again with it, by itself and with Retry", async () => {
    for (const how of ["Turn on", "Retry"]) {
      const code = how === "Retry" ? ["user_gateway_error", "502 Bad Gateway"] : BLOCKED;
      const t = await open(code, { enable: () => ({ enabled: true }), added: "Keep all examples" });
      await t.page.getByRole("button", { name: how }).click();
      await t.chat.locator('[data-transcript-turn="turn-2"]').waitFor();
      await t.chat.getByText("Keep all examples", { exact: true }).waitFor();
      const [path, body] = t.sent.at(-1);
      expect([path, body?.dropWork, body?.modelKey]).toEqual(["threads/th-a/turns/turn-1/retry", how === "Retry" ? true : undefined, how === "Retry" ? "m" : undefined]);
      await t.shot(`added-again-${how === "Retry" ? "retry" : "turn-on"}`);
      expect([t.lost, t.errors]).toEqual([[], []]);
      await t.close();
    }
  }, 20_000);

  test("Turn on leaves what the agent has done, and Retry is there for the person", async () => {
    const t = await open(BLOCKED, { enable: () => ({ enabled: true }), worked: true });
    await t.page.getByRole("button", { name: "Turn on" }).click();
    await t.page.getByText("Skip permissions is on").waitFor();
    await t.page.waitForTimeout(300);
    expect(t.sent.map(([path, body]) => [path, body?.dropWork])).toEqual([["targets/local/enable-bypass-permissions", undefined], ["threads/th-a/turns/turn-1/retry", undefined]]);
    await t.page.getByRole("button", { name: "Retry" }).click();
    await t.chat.locator('[data-transcript-turn="turn-2"]').waitFor();
    expect([t.sent.length, t.sent.at(-1)[1].dropWork]).toEqual([3, true]);
    await t.close();
  }, 20_000);

  test("Retry behind something that this page has not heard of: that stays, and the page shows it", async () => {
    const t = await open(["user_gateway_error", "502 Bad Gateway"]);
    const other = await t.page.context().newPage();
    await other.goto(t.page.url());
    const box = other.locator('[data-slot="conversation-column"] textarea').first();
    await box.fill("New work");
    const saved = other.waitForResponse((r) => r.url().endsWith("/threads/th-a/turns") && r.status() === 201);
    await box.press("Enter");
    await saved;
    await t.page.getByRole("button", { name: "Retry" }).click();
    await t.chat.getByText("New work").waitFor();
    await t.page.getByText("Couldn't retry: something newer").waitFor();
    expect(t.sent.map(([path]) => path)).toEqual(["threads/th-a/turns", "threads/th-a/turns/turn-1/retry"]);
    expect([t.lost, t.errors]).toEqual([[], []]);
    await t.close();
  }, 20_000);

  test("on a server without the careful retry nothing is sent by itself, and Retry is there for the person", async () => {
    const t = await open(BLOCKED, { enable: () => ({ enabled: true }), retry: { status: 404, code: "not_found" } });
    await t.page.getByRole("button", { name: "Turn on" }).click();
    await t.page.getByText("Skip permissions is on").waitFor();
    await t.page.waitForTimeout(300);
    expect(t.sent.some(([path]) => path.endsWith("/edit"))).toBe(false);
    await t.page.getByRole("button", { name: "Retry" }).click();
    await t.page.waitForTimeout(300);
    expect([t.sent.at(-1)[0], t.sent.at(-1)[1].message]).toEqual(["threads/th-a/turns/turn-1/edit", "Fix the upload"]);
    await t.close();
  }, 20_000);

  test("what still blocks them is a second line, and nothing is sent again", async () => {
    const t = await open(BLOCKED, { enable: () => ({ enabled: false, stillBlockedBy: "project", blockedPath: "/repo/.claude/settings.json" }) });
    await t.page.getByRole("button", { name: "Turn on" }).click();
    const second = t.chat.getByRole("alert").filter({ hasText: "The project settings still block it" });
    await second.waitFor();
    expect(await second.innerText()).toBe("The project settings still block it. Take permissions.disableBypassPermissionsMode out of /repo/.claude/settings.json, then turn it on.");
    await t.shot("permissions-still-blocked");
    expect(t.sent.map(([path]) => path)).toEqual(["targets/local/enable-bypass-permissions"]);
    expect(await t.page.getByRole("button", { name: "Turn on" }).count()).toBe(1);
    await t.close();
  }, 20_000);

  test("Turn on answered after somebody left the thread: nothing is sent", async () => {
    let answer;
    const t = await open(BLOCKED, { enable: () => new Promise((resolve) => (answer = () => resolve({ enabled: true }))) });
    await t.page.getByRole("button", { name: "Turn on" }).click();
    await t.page.locator('[data-slot="outside"]').getByText("TH-2").click();
    await t.chat.locator('[data-transcript-turn="turn-1"]').waitFor({ state: "detached" });
    answer();
    await t.page.waitForTimeout(400);
    expect(t.sent.map(([path]) => path)).toEqual(["targets/local/enable-bypass-permissions"]);
    await t.close();
  }, 20_000);

  test("the longest run: Continue sends a message, never the old one again, and leaves the draft alone", async () => {
    const t = await open(LONGEST, { cloud: true });
    expect(await t.line.innerText()).toMatch(/^Paused after 1 hour\s+Continue\s+Details$/);
    await t.shot("longest-run");
    await t.box.fill("half a sentence");
    await t.page.getByRole("button", { name: "Continue", exact: true }).click();
    await t.page.waitForTimeout(400);
    expect(t.sent.map(([path, body]) => [path, body.message])).toEqual([["threads/th-a/turns", "Continue where you stopped."]]);
    expect(await t.box.inputValue()).toBe("half a sentence");
    expect(await t.page.getByRole("button", { name: "Continue", exact: true }).count()).toBe(0);
    expect(t.errors).toEqual([]);
    await t.close();
  }, 20_000);

  test("Continue leaves a /plan that somebody is writing a plan", async () => {
    const t = await open(LONGEST, { cloud: true });
    await t.box.fill("/plan my draft for later");
    await t.page.waitForTimeout(500);
    await t.page.getByRole("button", { name: "Continue", exact: true }).click();
    await t.page.waitForTimeout(1200);
    expect(t.sent.filter(([path]) => path.endsWith("/turns")).map(([, body]) => [body.message, body.planMode])).toEqual([["Continue where you stopped.", false]]);
    expect(await t.box.inputValue()).toBe("/plan my draft for later");
    await t.close();
  }, 20_000);

  test("a computer that went offline: Retry in the line, the rest behind a tap on a phone", async () => {
    const t = await open(["device_offline", "demo-mac went offline before the agent started. Send again once it's back online."], { width: 390, touch: true });
    expect(await t.line.innerText()).toMatch(/^demo-mac went offline\s+Retry$/);
    const more = t.page.getByText("The agent had not started. Try again once it's back online.");
    expect([await more.count(), await t.line.locator('[data-slot="hint"] svg').isVisible()]).toEqual([0, true]);
    await t.line.locator('[data-slot="hint"]').tap();
    await more.waitFor();
    await t.shot("computer-offline");
    await t.page.getByRole("button", { name: "Retry" }).tap();
    await t.page.waitForTimeout(300);
    expect(t.sent.map(([path, body]) => [path, body.dropWork])).toEqual([["threads/th-a/turns/turn-1/retry", true]]);
    await t.close();
  }, 20_000);
});

describe.skipIf(!hasChromium())("a project that can't run where its thread is (TON-576)", () => {
  for (const [name, code, cloud] of [["only-there", ONLY_THERE, true], ["computer-removed", REMOVED, true], ["on-another-computer", ONLY_THERE, false]]) {
    test(`${name}: the reason and the project, no Retry`, async () => {
      for (const [width, dark] of [[1440, false], [1440, true], [390, false], [390, true]]) {
        const t = await open(code, { cloud, projectId: "p-1", width, dark, touch: width < 500 });
        expect(await t.line.getAttribute("data-tone")).toBe("neutral");
        expect((await t.line.innerText()).replace(/\s+/g, " ")).toBe(`${code[1]}. Open project Details`);
        expect(await t.page.getByRole("button", { name: /retry/i }).count()).toBe(0);
        expect(await t.page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
        await t.shot(name);
        await t.page.getByRole("button", { name: "Open project" }).click();
        await t.page.waitForTimeout(200);
        expect([new URL(t.page.url()).pathname, t.sent, t.errors]).toEqual(["/projects/p-1", [], []]);
        await t.close();
      }
    }, 40_000);
  }
});

describe.skipIf(!hasChromium())("what the Cloud popover says about the work in a sandbox (TON-639)", () => {
  const UNSAVED = { ...DISK, size: "xlarge", vcpu: 8, memoryMb: 16384, diskMb: 40960, useCount: 3, failure: 1, keepUntil: inDays(6) };
  const CASES = {
    saved: { sandbox: { ...DISK, vcpu: 8, memoryMb: 16384, diskMb: 40960, keepUntil: inDays(2) } },
    pushed: { sandbox: { ...UNSAVED, stateReason: "waits_for_person", error: "Everything was pushed when ton618 last looked. Only you can push", pushed: "all", saveReason: "Only you can push" } },
    "left-out": { sandbox: { ...UNSAVED, stateReason: "left_out", error: ".env", pushed: "all", files: [".env"] } },
    failed: { sandbox: { ...UNSAVED, stateReason: "not_pushed", error: "Not pushed: commits on this branch contain .env", pushed: "not", saveReason: "commits on this branch contain .env" }, says: /^Couldn't push the work in this sandbox\. Try again$/ },
    "not-pushed": { sandbox: { ...UNSAVED, stateReason: "waits_for_person", error: "Work in it isn't pushed. Only you can push", pushed: "not", saveReason: "Only you can push" }, says: /^Work in this sandbox isn't pushed\. Save$/ },
    unknown: { sandbox: { ...UNSAVED, stateReason: "waits_for_person", error: "ton618 can't tell whether everything in it is pushed. Only you can push", pushed: "unknown", saveReason: "Only you can push" }, says: /^Can't tell if everything is pushed\. Save$/ },
    "not-pushed-near": { sandbox: { ...UNSAVED, stateReason: "waits_for_person", error: "Work in it isn't pushed. Only you can push", pushed: "not", saveReason: "Only you can push", keepUntil: inDays(2) }, says: /^Work in this sandbox isn't pushed\. It can be deleted from \w{3} \d+, \d\d:\d\d\. Save$/ },
    "left-out-near": { sandbox: { ...UNSAVED, stateReason: "left_out", error: ".env", pushed: "all", files: [".env"], keepUntil: inDays(2) }, says: /^Only here: \.env\. It can be deleted from \w{3} \d+, \d\d:\d\d\.$/ },
    lost: { sandbox: { ...DISK, state: "killed", display: "ended", endReason: "retention", workLost: true } },
  };
  const VIEWS = [[1280, false], ...(SHOTS ? [[1280, true], [390, false], [390, true]] : [])];
  for (const [name, { sandbox, says }] of Object.entries(CASES)) {
    test(`${name}: ${says ? "one line, reported once" : "no line, and nobody is told that the person has seen one"}`, async () => {
      for (const [width, dark] of VIEWS) {
        const t = await open([], { cloud: true, sandbox, width, dark, touch: width < 500 });
        const warned = () => t.sent.filter(([p]) => p.endsWith("/warned")).map(([, body]) => body);
        const chip = t.page.locator('[data-slot="composer-target-footer"]');
        await chip.waitFor();
        expect([await t.line.count(), warned()]).toEqual([0, []]); // nothing in the chat, and the chip alone is no warning
        await chip.click();
        const popover = t.page.locator('[data-slot="footer-cloud-summary"]');
        await popover.waitFor();
        await t.page.waitForTimeout(400);
        const line = popover.locator('[data-slot="footer-sandbox-warning"]');
        expect(await line.count()).toBe(says ? 1 : 0);
        if (says) expect((await line.innerText()).replace(/\s+/g, " ").trim()).toMatch(says);
        expect(await popover.innerText()).not.toMatch(/Kept at least|Work saved|was pushed when/);
        expect(warned()).toEqual(says ? [{ id: "sbx_1", use: 3, failure: 1 }] : []);
        expect(t.errors).toEqual([]);
        await t.shot(name);
        await t.close();
      }
    }, 60_000);
  }

  const COPY = { threadId: "th-a", mode: "folder", hasChanges: false, notSaved: "the sandbox couldn't be reached" };
  test("a line that comes while the popover is open waits for the next time, so nothing in it moves", async () => {
    let answer;
    const t = await open([], { cloud: true, sandbox: CASES.saved.sandbox, changes: () => new Promise((resolve) => (answer = () => resolve(COPY))) });
    const chip = t.page.locator('[data-slot="composer-target-footer"]'), popover = t.page.locator('[data-slot="footer-cloud-summary"]');
    const line = popover.locator('[data-slot="footer-sandbox-warning"]');
    await chip.click();
    await popover.waitFor();
    await t.page.waitForTimeout(300);
    const before = await popover.boundingBox();
    answer();
    await t.page.waitForTimeout(400);
    expect([await line.count(), await popover.boundingBox()]).toEqual([0, before]);
    await t.page.keyboard.press("Escape");
    await popover.waitFor({ state: "detached" });
    await chip.click();
    await line.waitFor();
    expect((await line.innerText()).trim()).toBe("The newest work isn't saved.");
    await t.shot("copy-not-saved");
    await t.close();
  }, 30_000);

  test("a save that fails: the button stays pressed until the answer, and then says why", async () => {
    let answer;
    const t = await open([], { cloud: true, sandbox: CASES.failed.sandbox, save: () => new Promise((resolve) => (answer = () => resolve([{ code: "not_saved", error: "The network is away", message: "The network is away" }, 409]))) });
    await t.page.locator('[data-slot="composer-target-footer"]').click();
    const line = t.page.locator('[data-slot="footer-sandbox-warning"]');
    await line.getByRole("button", { name: "Try again" }).click();
    const pushing = line.getByRole("button", { name: "Pushing" });
    await pushing.waitFor();
    expect(await pushing.isDisabled()).toBe(true);
    answer();
    await t.page.getByText("The network is away").waitFor();
    await line.getByRole("button", { name: "Try again" }).waitFor();
    expect(t.sent.filter(([p]) => p.includes("/save")).length).toBe(1);
    await t.close();
  }, 30_000);

  test("a line that turns into another kind goes away, so an open popover never grows", async () => {
    const t = await open([], { cloud: true, sandbox: CASES.saved.sandbox, changes: () => COPY });
    const popover = t.page.locator('[data-slot="footer-cloud-summary"]'), line = popover.locator('[data-slot="footer-sandbox-warning"]');
    t.becomes(CASES.failed.sandbox, 500);
    await t.page.locator('[data-slot="composer-target-footer"]').click();
    await line.waitFor();
    const before = (await popover.boundingBox()).height;
    await t.page.waitForTimeout(900);
    expect([await line.count(), (await popover.boundingBox()).height <= before]).toEqual([0, true]);
    expect(t.sent.filter(([p]) => p.endsWith("/warned"))).toEqual([]);
    await t.close();
  }, 30_000);

  test("a save after the date that fails: the line stays, and the button works again", async () => {
    const past = { ...CASES.pushed.sandbox, keepUntil: inDays(-1) };
    let answer;
    const t = await open([], { cloud: true, sandbox: past, save: () => new Promise((resolve) => (answer = () => resolve([{ code: "not_saved", error: "The network is away", message: "The network is away" }, 409]))) });
    await t.page.locator('[data-slot="composer-target-footer"]').click();
    const popover = t.page.locator('[data-slot="footer-cloud-summary"]'), line = popover.locator('[data-slot="footer-sandbox-warning"]');
    await line.getByRole("button", { name: "Save" }).click();
    await line.getByRole("button", { name: "Pushing" }).waitFor();
    const before = await popover.boundingBox();
    t.becomes({ ...past, useCount: 4, keepUntil: inDays(7) }, 0); // the save began, so the date is a week away
    await t.page.waitForTimeout(100);
    answer();
    await t.page.getByText("The network is away").waitFor();
    await line.getByRole("button", { name: "Save" }).waitFor();
    await t.page.waitForTimeout(400); // the page has read it again
    // A week from now it can't be deleted "soon" any more.
    expect((await line.innerText()).replace(/\s+/g, " ").trim()).toBe("Can't tell if everything is still pushed. Save");
    expect([(await popover.boundingBox()).height <= before.height, t.sent.filter(([p]) => p.includes("/save")).length]).toEqual([true, 1]);
    expect(t.errors).toEqual([]);
    await t.shot("save-after-date-failed");
    await t.close();
  }, 30_000);

  test("a save that finds another problem: it counts as seen only once its own line is there, and that gets its room", async () => {
    const first = CASES["not-pushed"].sandbox, next = { ...CASES.failed.sandbox, useCount: 4, failure: 2 };
    let answer;
    const t = await open([], { cloud: true, live: true, sandbox: first, save: () => new Promise((resolve) => (answer = () => resolve([{ code: "not_saved", error: "It was refused", message: "It was refused" }, 409]))) });
    const told = () => t.sent.filter(([p]) => p.endsWith("/warned")).map(([, b]) => b.failure);
    await t.page.locator('[data-slot="composer-target-footer"]').click();
    const line = t.page.locator('[data-slot="footer-sandbox-warning"]');
    await line.getByRole("button", { name: "Save" }).click();
    await line.getByRole("button", { name: "Pushing" }).waitFor();
    t.hears({ ...next, state: "running", display: "running" }); // the end of the save comes before its answer
    await t.page.waitForTimeout(500);
    expect([await line.innerText(), told()]).toEqual([expect.stringContaining("isn't pushed"), [1]]);
    t.hears(next);
    answer();
    await line.getByRole("button", { name: "Try again" }).waitFor();
    await t.page.waitForTimeout(400);
    expect([await line.innerText(), told()]).toEqual([expect.stringContaining("Couldn't push the work"), [1, 2]]);
    expect(t.errors).toEqual([]);
    await t.close();
  }, 30_000);

  test("who is signed in comes late: the line stays and gets its button", async () => {
    const t = await open([], { cloud: true, sandbox: CASES["not-pushed"].sandbox, whoAfter: 1500 });
    await t.page.locator('[data-slot="composer-target-footer"]').click();
    const line = t.page.locator('[data-slot="footer-sandbox-warning"]');
    await line.waitFor();
    expect(await line.getByRole("button").count()).toBe(0);
    await line.getByRole("button", { name: "Save" }).waitFor();
    await t.close();
  }, 30_000);

  test("a save after the date that works: the line goes", async () => {
    const past = { ...CASES.pushed.sandbox, keepUntil: inDays(-1) }, saved = { ...CASES.saved.sandbox, useCount: 4 };
    const t = await open([], { cloud: true, sandbox: past, save: () => { t.becomes(saved, 0); return [saved, 200]; } });
    await t.page.locator('[data-slot="composer-target-footer"]').click();
    const line = t.page.locator('[data-slot="footer-sandbox-warning"]');
    await line.getByRole("button", { name: "Save" }).click();
    await line.waitFor({ state: "detached" });
    await t.close();
  }, 30_000);

  for (const [name, first, next] of [
    ["another problem", CASES["not-pushed"].sandbox, { ...CASES["not-pushed-near"].sandbox, useCount: 4, failure: 2 }],
    ["the date comes near", CASES["left-out-near"].sandbox, { ...CASES["left-out-near"].sandbox, files: ["a-long-name-of-a-file.pem", "another-long-name.pem", "and-one-more.pem"], useCount: 4, failure: 2 }],
    ["the service is back", { ...CASES["not-pushed-near"].sandbox, unavailable: true }, CASES["not-pushed-near"].sandbox],
  ]) {
    test(`${name}: a line that needs more room waits for the next time`, async () => {
      const t = await open([], { cloud: true, sandbox: first });
      const chip = t.page.locator('[data-slot="composer-target-footer"]'), popover = t.page.locator('[data-slot="footer-cloud-summary"]'), line = popover.locator('[data-slot="footer-sandbox-warning"]');
      t.becomes(next, 500); // the read when the popover opens
      await chip.click();
      await line.waitFor();
      const before = (await popover.boundingBox()).height, told = t.sent.length;
      await t.page.waitForTimeout(900);
      expect((await popover.boundingBox()).height).toBeLessThanOrEqual(before);
      expect(await line.count()).toBe(0);
      expect(t.sent.slice(told).filter(([p, b]) => p.endsWith("/warned") && b.failure === next.failure && next.failure !== first.failure)).toEqual([]);
      await t.page.keyboard.press("Escape");
      await popover.waitFor({ state: "detached" });
      await chip.click();
      await line.waitFor();
      expect((await popover.boundingBox()).height).toBeGreaterThan(before);
      expect(t.errors).toEqual([]);
      await t.close();
    }, 30_000);
  }
});
