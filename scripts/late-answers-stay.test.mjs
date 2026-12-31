// Archiving, automations and leaving a workstream: a late answer never leaves the page that was opened since (TON-643).
// The real app in Chromium with invented data. The answer comes when the address is the next page's and the page of the
// click is still drawn (late-answer.mjs), which is where a slow computer went wrong.
import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, hasChromium } from "./chat-motion-browser.mjs";
import { buildApp, CAPTAINS, captain, CREW, crew, openApp, world } from "./captain-menu-page.mjs";
import { answerAt, answerHeld, expectStayed } from "./late-answer.mjs";

let script, css, browser;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildApp(), buildAppCss()]);
  browser = await chromium.launch();
}, 180_000);
afterAll(() => browser?.close());

const REFUSED = { status: 500, json: { code: "internal", message: "The server could not do it", error: "The server could not do it" } };
const plain = (id, title) => ({ ...crew(id, undefined, "idle"), title, crewOfCaptain: false, pinned: true });
const automation = (id, name) => ({
  id, name, workspaceId: "ws", instructions: "Look at the open orders", targetKind: "captain", captainId: "shop", captainTitle: "Storefront", threadMode: "new",
  runAs: { userId: "u", name: "Lee Park" }, enabled: true, maxRunsPerDay: 5, triggers: [], runs30d: 0, costUsd30d: 0, createdAt: "2026-12-01T08:00:00Z", updatedAt: "2026-12-01T08:00:00Z", canEdit: true,
});

function server() {
  const room = captain("room", "Spring launch", 5, { captainKind: "workstream", createdByUserId: "noa" });
  const made = world({ captains: [...CAPTAINS, room], threads: [...CREW, plain("t8", "Old invoices"), plain("t9", "New prices")] });
  const members = [{ userId: "noa", name: "Noa Weiss", owner: true }, { userId: "u", name: "Lee Park" }];
  const project = { id: "p1", name: "Web shop", createdByUserId: "u", targetId: "", cwd: "", createdAt: "2026-11-01T08:00:00Z", updatedAt: "2026-11-01T08:00:00Z", locations: [], folders: [], runsOn: { anyDevice: true, cloud: true, machines: false } };
  Object.assign(made.data, {
    "/api/projects": [project],
    "/api/projects/p1": project,
    "/api/projects/p1/deletion": { allowed: true, issues: 0, automations: 0 },
    "/api/projects/p1/git-address": { canEdit: true, check: { ok: true, message: "Ready" } },
    "/api/workstreams": [{ ...room, members }],
    "/api/workstreams/room": { ...room, members, canManageMembers: false, cloudAvailable: false },
    "/api/automations": [automation("a1", "Morning orders")],
    "/api/automations/a1": { automation: automation("a1", "Morning orders"), runs: [], usage: [] },
    "/api/automations/a2": { automation: automation("a2", "Copy of the orders"), runs: [], usage: [] },
    "/api/automations/a1/duplicate": automation("a2", "Copy of the orders"),
  });
  return made;
}

const inMenu = async (p, button, item) => {
  await p.getByRole("button", { name: button, exact: true }).click();
  await p.getByRole("menuitem", { name: item }).click();
};
const openSetup = async (p) => {
  await p.getByRole("button", { name: "New tab" }).click();
  await p.getByText("Setup", { exact: true }).first().click();
};
/** Every click whose answer moves the page: where it is made, the answer's method, where it leads and what it says. */
const CLICKS = [
  { what: "archiving a thread from its page", from: "/threads/t8", shows: "Hello Old invoices", method: "PATCH", leads: "/new", says: "Thread archived", click: (p) => inMenu(p, "Thread actions", /^Archive/) },
  { what: "archiving a thread from its row", from: "/threads/t8", shows: "Hello Old invoices", method: "PATCH", leads: "/new", says: "Archived", click: async (p) => {
    await p.locator('[data-flip-key="thread:t8"]').click({ button: "right" });
    await p.getByRole("menuitem", { name: /^Archive/ }).click();
  } },
  { what: "archiving a captain from its page", from: "/captains/shop", shows: "Hello Storefront", method: "PATCH", leads: "/new", says: "Captain archived", click: (p) => inMenu(p, "Thread actions", /^Archive/) },
  { what: "archiving a captain in Setup", from: "/captains/shop", shows: "Hello Storefront", method: "PATCH", leads: "/fleet", says: "Captain archived", click: async (p) => {
    await openSetup(p);
    await p.locator('[data-slot="setup-lifecycle-card"]').getByRole("button", { name: "Archive", exact: true }).click();
  } },
  { what: "archiving a captain in the Edit dialog", from: "/captains/shop", shows: "Hello Storefront", method: "PATCH", leads: "/fleet", says: "Captain archived", closes: true, click: async (p) => {
    await openSetup(p);
    await p.getByRole("button", { name: "Edit", exact: true }).click();
    await p.getByRole("dialog").getByRole("button", { name: "Archive", exact: true }).click();
  } },
  { what: "deleting an automation", from: "/automations/a1", shows: "Morning orders", method: "DELETE", leads: "/automations", says: "Deleted", click: (p) => inMenu(p, "More", "Delete") },
  { what: "duplicating an automation", from: "/automations/a1", shows: "Morning orders", method: "POST", leads: "/automations/a2", says: "Duplicated", quiet: true, click: async (p) => {
    await inMenu(p, "More", "Duplicate to");
    await p.getByRole("menuitem", { name: "Handbook" }).click();
  } },
  { what: "deleting a project", from: "/projects/p1?tab=settings", shows: "Delete project", method: "DELETE", leads: "/projects", says: 'Deleted project "Web shop"', click: async (p) => {
    await p.locator("main").getByRole("button", { name: "Delete project", exact: true }).click();
    await p.getByRole("dialog").getByRole("button", { name: "Delete project", exact: true }).click();
  } },
  { what: "leaving a workstream", from: "/workstreams/room", shows: "Hello Spring launch", method: "DELETE", leads: "/fleet", closes: true, click: async (p) => {
    await p.locator('[data-slot="workstream-header-people"]').click();
    await p.getByRole("dialog").getByRole("button", { name: "Leave", exact: true }).click();
  } },
];
const NEXT = "/threads/t9";
/** A click in the sidebar as the page gets it: an open dialog would catch the pointer. */
const goTo = (p, path) => p.locator(`aside a[href="${path}"]`).first().evaluate((link) => link.click());

async function inApp({ from, shows, method }, refuse, body) {
  const app = await openApp(browser, { script, css, path: from, server: server(), onDelete: () => (refuse ? REFUSED : { status: 204 }), onPatch: () => (refuse ? REFUSED : undefined) });
  try {
    if (refuse && method === "POST") await app.page.route("**/duplicate", (route) => route.fulfill(REFUSED));
    await app.page.locator("main").getByText(shows).first().waitFor();
    await body(app.page);
    expect(app.errors).toEqual([]);
  } finally {
    await app.close();
  }
}
const pathOf = (p) => new URL(p.url()).pathname;

describe.skipIf(!hasChromium())("a late answer", () => {
  for (const one of CLICKS) {
    test(`${one.what}: whoever opened another page stays there, whether it worked or not`, async () => {
      for (const refuse of [false, true]) {
        await inApp(one, refuse, async (p) => {
          await answerAt(p, NEXT, one.method);
          await one.click(p);
          await answerHeld(p);
          await goTo(p, NEXT);
          await p.getByText("Hello New prices").first().waitFor();
          const says = refuse ? "The server could not do it" : one.says;
          if (says) await p.getByText(says, { exact: true }).waitFor();
          await expectStayed(p, NEXT, one.shows);
        });
      }
    }, 40_000);

    test(`${one.what}: whoever stayed goes on, also after a look at another page`, async () => {
      for (const looked of [false, true]) {
        await inApp(one, false, async (p) => {
          if (looked) {
            await answerAt(p, "not yet", one.method);
            await one.click(p);
            await answerHeld(p);
            await goTo(p, NEXT);
            await p.getByText("Hello New prices").first().waitFor();
            await answerAt(p, one.from.split("?")[0], one.method);
            await p.evaluate((to) => window.goTo(to), one.from);
            expect(await p.evaluate(() => window.lateAnswer.drawn)).toContain("Hello New prices");
          } else await one.click(p);
          await p.waitForURL(`**${one.leads}`);
          await p.waitForTimeout(150);
          expect(pathOf(p)).toBe(one.leads);
          if (one.closes) expect(await p.getByRole("dialog").count()).toBe(0);
          if (one.quiet) expect(await p.getByText(one.says, { exact: true }).count()).toBe(0); // the copy itself is on the page
        });
      }
    }, 40_000);
  }
});
