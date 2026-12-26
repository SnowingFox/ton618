import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";

// TON-465 on the real routes in a real browser (HTTP and sockets mocked): the @ and / menus of the
// composer stay inside the window, whatever room there is, and always show the highlighted row.

let browser;
let script;
let css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildFixture("packages/views/workspace-panel/__tests__/thread-tabs.fixture.tsx"), buildAppCss()]);
  browser = await chromium.launch();
}, 30_000);
afterAll(async () => {
  await browser?.close();
});

const at = new Date().toISOString();
const thread = (id, n, title, patch = {}) => ({
  id, code: `TH-${n}`, title, workspaceId: "ws", targetId: "local", cwd: "/repo", harness: "claude-code", modelKey: "m", routeId: "r", effort: "high",
  status: "idle", permissionMode: "default", createdByUserId: "u-me", createdAt: at, updatedAt: at, lastActivityAt: at, ...patch,
});
const threads = { "th-a": thread("th-a", 1, "Checkout release"), "th-b": thread("th-b", 2, "Fix uploads", { captainId: "cap" }), cap: thread("cap", 3, "Atlas", { isCaptain: true, crewCount: 5 }) };
const detail = (t) => ({
  thread: t, latestSeq: 2, totalTurns: 1, liveActive: false,
  turns: [{ id: `turn-${t.id}`, threadId: t.id, userMessage: "Hello", senderUserId: "u-me", harness: "claude-code", modelKey: "m", routeId: "r", status: "completed", startedAt: at, completedAt: at }],
  blocks: [{ id: `text-${t.id}`, turnId: `turn-${t.id}`, seq: 2, kind: "text", content: "See TH-2.", createdAt: at, updatedAt: at }],
});
const mention = (id, label, subtitle) => ({
  key: `threads:${id}`, category: "threads", label, subtitle, token: id, attachment: { id: `thread:${id}`, kind: "thread", name: label, token: `thread:${id}` }, meta: { status: "idle" },
});
const recent = [mention("TH-7", "Release notes", "TH-7 · 5m"), mention("TH-8", "Slow query", "TH-8 · 1h"), mention("TH-9", "Nova", "2 in crew, active now ago")]; // the last as stored before TON-465
const skills = Array.from({ length: 14 }, (_, i) => ({ name: `skill-${i + 1}`, description: "Does a thing", scope: "user", source: "claude", path: `/s/${i}` }));

/** A page with the caret in its composer. `side`: in that of the thread open in the panel. */
async function run({ width, height, path = "/new", style = "", side = false }, body) {
  const context = await browser.newContext({ viewport: { width, height } });
  const errors = [];
  try {
    await context.addInitScript((list) => localStorage.setItem("ton618.recentMentions.v1", JSON.stringify(list)), recent);
    await context.routeWebSocket(/.*/, () => {});
    await context.route("**/*", (route) => {
      const p = new URL(route.request().url()).pathname;
      if (p === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
      if (p === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
      if (!p.startsWith("/api/")) return route.fulfill({ contentType: "text/html", body: `<!doctype html><meta name="viewport" content="width=device-width, initial-scale=1"><link rel="stylesheet" href="/app.css"><style>[data-slot=outside]{display:none}${style}</style><body class="bg-panel"><div id="root"></div><script type="module" src="/fixture.js"></script></body>` });
      if (p === "/api/auth/me") return route.fulfill({ json: { userId: "u-me", kind: "user", role: "owner", name: "Me" } });
      if (p === "/api/threads") return route.fulfill({ json: Object.values(threads) });
      if (p === "/api/captains") return route.fulfill({ json: [threads.cap] });
      if (p === "/api/targets") return route.fulfill({ json: [{ id: "local", name: "Mac", kind: "local", status: "online", defaultCwd: "/repo" }] });
      if (p.endsWith("/skills")) return route.fulfill({ json: skills });
      const id = /^\/api\/threads\/([^/]+)$/.exec(p)?.[1];
      if (threads[id]) return route.fulfill({ json: detail(threads[id]) });
      return p.endsWith("s") ? route.fulfill({ json: [] }) : route.fulfill({ status: 404, json: { code: "not_found", error: "not found", message: "not found" } });
    });
    const page = await context.newPage();
    page.setDefaultTimeout(5000);
    page.on("pageerror", (e) => errors.push(e.message));
    await page.goto(`https://fixture.invalid${path}`);
    if (side) await page.locator('[data-slot="conversation-column"] [data-slot="thread-entity-chip"]').first().click();
    const box = page.locator(`${side ? '[data-slot="side-thread-view"]' : '[data-slot="composer-card"]'} textarea`).first();
    await box.click();
    const menu = page.locator('[data-slot="composer-mention-menu"], [data-slot="composer-slash-menu"]');
    await body({
      page, box, menu,
      type: async (text) => {
        await box.fill("");
        await page.keyboard.type(text);
        await menu.waitFor();
      },
      look: () => menu.evaluate(look),
    });
    expect(errors).toEqual([]);
  } finally {
    await context.close();
  }
}

/** What a person sees of the open menu. A row is seen when both of its ends are on top at their place. */
function look(menu) {
  const card = [...document.querySelectorAll('[data-slot="composer-card"]')].find((c) => c.contains(document.activeElement)).getBoundingClientRect();
  const box = menu.getBoundingClientRect();
  const rows = [...menu.querySelectorAll("[role=option]")];
  const seen = (row) => {
    const r = row.getBoundingClientRect();
    return [r.top + 1, r.bottom - 1].every((y) => row.contains(document.elementFromPoint(r.left + r.width / 2, y)));
  };
  const fade = (edge) => Number(getComputedStyle(menu.querySelector(`[data-slot="composer-menu-fade-${edge}"]`)).opacity);
  const active = rows.findIndex((row) => row.ariaSelected === "true");
  return {
    side: box.bottom <= card.top ? "above" : "below",
    room: [Math.round(box.top), Math.round(innerHeight - box.bottom)],
    gap: Math.round(box.bottom <= card.top ? card.top - box.bottom : box.top - card.bottom),
    rows: rows.length, active, firstSeen: seen(rows[0]), activeSeen: seen(rows[active]), fades: [fade("top"), fade("bottom")],
  };
}

const TIMEOUT = 30_000;
const PLACES = {
  "the New thread page": { width: 1280, height: 800 },
  "the New thread page in a low window": { width: 1280, height: 420 },
  "a thread in a low window": { width: 1280, height: 420, path: "/threads/th-a" },
  "a captain's chat": { width: 1280, height: 480, path: "/captains/cap" },
  "a thread in the docked panel": { width: 1280, height: 480, path: "/threads/th-a", side: true },
  "a thread in the panel over the page": { width: 900, height: 480, path: "/threads/th-a", side: true },
  "a phone with its keyboard open": { width: 390, height: 460 },
};

describe.skipIf(!hasChromium())("the @ and / menus fit in the window (TON-465)", () => {
  for (const [name, place] of Object.entries(PLACES)) {
    test.concurrent(name, () => run(place, async ({ page, box, type, look }) => {
      for (const key of ["@", "/"]) {
        await type(key);
        const open = await look();
        expect(open).toMatchObject({ gap: 8, active: 0, firstSeen: true, activeSeen: true });
        expect(Math.min(...open.room)).toBeGreaterThanOrEqual(8);
        // Down to the last row, around to the first, and back up to the last.
        for (const press of [...Array(open.rows).fill("ArrowDown"), "ArrowUp"]) {
          await page.keyboard.press(press);
          expect(await look()).toMatchObject({ activeSeen: true, side: open.side });
        }
        expect((await look()).active).toBe(open.rows - 1);
        expect(await box.evaluate((el) => el === document.activeElement)).toBe(true);
      }
    }), TIMEOUT);
  }

  for (const width of [1280, 390]) {
    test.concurrent(`the highlighted draft and caret share the same type at ${width}px`, () =>
      run({ width, height: 720, path: "/threads/th-a" }, async ({ page, box }) => {
        await box.fill("/plan " + "检查CSV文件第12行。".repeat(7));
        const mirror = page.locator('[data-slot="composer-highlight-backdrop"]').first();
        const metrics = (el) => {
          const style = getComputedStyle(el);
          return [style.fontSize, style.lineHeight, style.fontFamily, style.textAutospace];
        };
        expect(await mirror.evaluate(metrics)).toEqual(await box.evaluate(metrics));
      }), TIMEOUT);
  }

  const atTop = { width: 1280, height: 640, style: '[data-slot="home-page"] > div:last-of-type{justify-content:flex-start}' };
  test.concurrent("opens below when there is clearly more room, and stays on its side while typing", () => run(atTop, async ({ page, type, look }) => {
    await type("/");
    expect(await look()).toMatchObject({ side: "below", gap: 8, firstSeen: true });
    await page.keyboard.type("outc");
    await page.waitForFunction(() => document.querySelectorAll('[data-slot="composer-slash-menu"] [role=option]').length === 1);
    expect(await look()).toMatchObject({ side: "below", gap: 8, firstSeen: true });
  }), TIMEOUT);

  test.concurrent("fades an edge only when rows are hidden behind it", () => run({ width: 1280, height: 640 }, async ({ page, type, menu, look }) => {
    const fades = async (want) => {
      for (let i = 0; i < 40 && JSON.stringify((await look()).fades) !== JSON.stringify(want); i += 1) await Bun.sleep(25);
      expect((await look()).fades).toEqual(want);
    };
    await type("@");
    await fades([0, 1]);
    await page.keyboard.press("ArrowUp");
    await fades([1, 0]);
    await type("/model");
    await menu.getByText("Model", { exact: true }).waitFor();
    await fades([0, 0]);
  }), TIMEOUT);

  test.concurrent("rows moving under a resting pointer don't take the highlight, a moved pointer does", () => run({ width: 1280, height: 640 }, async ({ page, type, menu, look }) => {
    await type("/");
    const row = await menu.getByRole("option").nth(2).boundingBox();
    await page.mouse.move(row.x + 40, row.y + 10);
    expect((await look()).active).toBe(2);
    for (let i = 0; i < 12; i += 1) {
      await page.keyboard.press("ArrowDown");
      await Bun.sleep(30);
    }
    expect(await look()).toMatchObject({ active: 14, activeSeen: true });
  }), TIMEOUT);

  for (const height of [440, 580, 640]) {
    test.concurrent(`rows stay where they are while the pointer moves over them, ${height} px high`, () => run({ width: 1280, height }, async ({ page, type, menu, look }) => {
      const tops = () => menu.getByRole("option").evaluateAll((rows) => rows.map((row) => row.getBoundingClientRect().top));
      for (const key of ["@", "/"]) {
        await page.mouse.move(5, 5);
        await type(key);
        const before = await tops();
        const list = await menu.locator('[data-slot="composer-menu-viewport"]').boundingBox();
        // Every row in sight, also the last one that is only half there.
        const inSight = before.flatMap((top, i) => (top + 6 < list.y + list.height ? [i] : []));
        expect(inSight.length).toBeGreaterThan(3);
        for (const i of inSight) {
          await page.mouse.move(list.x + 60, before[i] + 5);
          await Bun.sleep(60);
          expect((await look()).active).toBe(i);
          expect(await tops()).toEqual(before);
        }
        // The keys go on from the row under the pointer, and scroll again.
        await page.keyboard.press("ArrowDown");
        expect(await look()).toMatchObject({ active: inSight.at(-1) + 1, activeSeen: true });
      }
    }), TIMEOUT);
  }

  test.concurrent("the highlight follows the wheel, so it never stays on a row out of sight", () => run({ width: 1280, height: 440 }, async ({ page, type, menu, look }) => {
    await type("/");
    const list = await menu.locator('[data-slot="composer-menu-viewport"]').boundingBox();
    await page.mouse.move(list.x + 60, list.y + 80);
    await page.mouse.wheel(0, 200);
    for (let i = 0; i < 40 && (await look()).active < 5; i += 1) await Bun.sleep(25);
    expect((await look()).active).toBeGreaterThanOrEqual(5);
    expect((await look()).activeSeen).toBe(true);
  }), TIMEOUT);

  test.concurrent("a click picks the row the pointer rests on, and the draft stays", () => run({ width: 1280, height: 440 }, async ({ page, box, menu }) => {
    await box.fill(" Check the outstanding release tasks for me.");
    await box.evaluate((el) => el.setSelectionRange(0, 0));
    await page.keyboard.type("/");
    const row = await menu.getByRole("option", { name: /Outcomes/ }).boundingBox();
    await page.mouse.move(row.x + row.width / 2, row.y + row.height / 2);
    await Bun.sleep(160);
    await page.mouse.down();
    await page.mouse.up();
    for (let i = 0; i < 40 && (await box.inputValue()).startsWith("/ "); i += 1) await Bun.sleep(25);
    expect(await box.inputValue()).toBe("/outcomes Check the outstanding release tasks for me.");
  }), TIMEOUT);

  test.concurrent("Escape goes one step back, a click elsewhere closes, and a click on a row picks it", () => run({ width: 900, height: 560, path: "/threads/th-a", side: true }, async ({ page, box, type, menu }) => {
    await type("/reasoning");
    await page.keyboard.press("Enter");
    await menu.getByText("XHigh").waitFor();
    await page.keyboard.press("Escape");
    await menu.getByText("/reasoning").waitFor();
    await page.keyboard.press("Escape");
    await menu.waitFor({ state: "detached" });
    expect(await box.inputValue()).toBe("/reasoning");

    await type("@");
    await page.locator('[data-slot="side-thread-view"]').getByText("Hello").click();
    await menu.waitFor({ state: "detached" });

    await type("@");
    await menu.getByRole("option", { name: /Slow query/ }).click();
    await menu.waitFor({ state: "detached" });
    expect(await box.inputValue()).toMatch(/Slow\squery/);
    expect(await box.evaluate((el) => el === document.activeElement)).toBe(true);
  }), TIMEOUT);

  test.concurrent("a captain who works right now is \"active now\"", () => run({ width: 1280, height: 640 }, async ({ type, menu }) => {
    await type("@");
    await menu.getByText("2 in crew, active now", { exact: true }).waitFor();
    await type("@captain:");
    await menu.getByText("5 in crew, active now", { exact: true }).waitFor();
  }), TIMEOUT);
});
