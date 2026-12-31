// The ⋯ menu of a captain, in its sidebar row and at the top of its page, and "Delete captain" (TON-498).
// The real app with invented captains in Chromium, no live API.
import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, hasChromium } from "./chat-motion-browser.mjs";
import { buildApp, buttonOf, captain, CREW, crew, menuOf, menuRows, openApp, rowOf, world } from "./captain-menu-page.mjs";
import { answerAt, answerHeld, expectStayed } from "./late-answer.mjs";

let script, css, browser;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css] = await Promise.all([buildApp(), buildAppCss()]);
  browser = await chromium.launch();
}, 180_000);
afterAll(() => browser?.close());

const SANDBOX_HAS_WORK = { status: 409, json: { code: "sandbox_has_work", message: "Work on disk", error: "Work on disk", details: { disks: [{ id: "d", use: 1, failure: 0 }] } } };
const SHARED_WORK = { status: 409, json: { code: "shared_sandbox_unsaved", message: "Work not saved", error: "Work not saved", details: { sandbox: "d", threads: [{ id: "x", title: "X" }], hidden: 0 } } };
const pathOf = (page) => new URL(page.url()).pathname;
const question = (page) => page.locator('[data-slot="delete-captain-dialog"]');
const names = (page) => page.locator('[data-slot="sidebar-captains"] a[href^="/captains/"]').evaluateAll((rows) => rows.map((a) => a.getAttribute("href").split("/").pop()));

/** Runs `body` on the app and closes it. No page may have thrown. */
async function inApp(options, body) {
  const app = await openApp(browser, { script, css, ...options });
  try {
    await body({ ...app, p: app.page });
    expect(app.errors).toEqual([]);
  } finally {
    await app.close();
  }
}
async function askToDelete(p, title) {
  await rowOf(p, title).hover();
  await buttonOf(p, title).click();
  await p.getByRole("menuitem", { name: "Delete captain", exact: true }).click();
  await question(p).waitFor();
}
const confirm = (p) => question(p).getByRole("button", { name: "Delete captain", exact: true }).click();

describe.skipIf(!hasChromium())("the ⋯ menu of a captain", () => {
  test("the row and the page have the same menu, and nothing in the row moves for the button", () => inApp({}, async ({ p }) => {
    await rowOf(p, "Handbook").waitFor();
    const boxes = () => rowOf(p, "Handbook").locator("span, a").evaluateAll((all) => all.map((el) => { const r = el.getBoundingClientRect(); return [r.x, r.y, r.width, r.height].map(Math.round); }));
    const shown = () => buttonOf(p, "Handbook").evaluate((el) => Number(getComputedStyle(el.parentElement).opacity));
    await p.mouse.move(900, 500);
    const atRest = await boxes();
    expect(await shown()).toBe(0);
    await rowOf(p, "Handbook").hover();
    await p.waitForFunction((el) => getComputedStyle(el.parentElement).opacity === "1", await buttonOf(p, "Handbook").elementHandle());
    expect(await boxes()).toEqual(atRest);
    expect(await rowOf(p, "Handbook").getByRole("button").count()).toBe(1); // no arrow, no pencil

    await buttonOf(p, "Handbook").click();
    await menuOf(p).waitFor();
    const inRow = await menuRows(p);
    expect(inRow).toEqual(["Move to a device", "Captain settings", "Pin", "Mark as unread U", "Share Workspace", "Copy link", "Archive A", "Delete captain"]);
    await p.mouse.move(900, 500);
    expect(await shown()).toBe(1); // while its menu is open
    await p.keyboard.press("Escape");
    await menuOf(p).waitFor({ state: "detached" });

    await p.getByRole("button", { name: "Thread actions" }).click();
    await menuOf(p).waitFor();
    expect(await menuRows(p)).toEqual(inRow);
  }), 30_000);

  test("a right click opens it at the pointer, and the keyboard reaches the button", () => inApp({}, async ({ p }) => {
    const row = await rowOf(p, "Handbook").boundingBox();
    await p.mouse.click(row.x + 60, row.y + 20, { button: "right" });
    await menuOf(p).waitFor();
    const menu = await menuOf(p).boundingBox();
    expect(Math.abs(menu.x - (row.x + 60))).toBeLessThan(6);
    expect(Math.abs(menu.y - (row.y + 20))).toBeLessThan(12);
    expect(await menuRows(p)).toContain("Delete captain");
    expect(pathOf(p)).toBe("/captains/shop");
    await p.keyboard.press("Escape");
    await menuOf(p).waitFor({ state: "detached" });
    await p.locator('a[href="/captains/docs"]').first().focus();
    await p.keyboard.press("Tab");
    expect(await p.evaluate(() => document.activeElement.getAttribute("aria-label"))).toBe("Actions for Handbook");
    await p.keyboard.press("Enter");
    await menuOf(p).waitFor();
  }), 30_000);

  test("a touch screen shows the button without a hover, and it covers nothing", () => inApp({ width: 1024, touch: true }, async ({ p }) => {
    // Chromium reports a coarse pointer only when it emulates a phone or tablet.
    const cdp = await p.context().newCDPSession(p);
    await cdp.send("Emulation.setEmulatedMedia", { features: [{ name: "pointer", value: "coarse" }, { name: "hover", value: "none" }] });
    const coarse = await p.evaluate(() => matchMedia("(pointer: coarse)").matches);
    if (!coarse) return console.log("no coarse pointer in this Chromium: not checked");
    const button = await buttonOf(p, "Handbook").boundingBox();
    expect(await buttonOf(p, "Handbook").evaluate((el) => getComputedStyle(el.parentElement).opacity)).toBe("1");
    expect(Math.min(button.width, button.height)).toBeGreaterThanOrEqual(36);
    const texts = await rowOf(p, "Storefront").locator("a span").evaluateAll((all) => Math.max(...all.map((el) => el.getBoundingClientRect().right)));
    expect(texts).toBeLessThanOrEqual((await buttonOf(p, "Storefront").boundingBox()).x + 1);
    await buttonOf(p, "Handbook").tap();
    await menuOf(p).waitFor();
  }), 30_000);

  test("Pin, Mark as unread and Archive work from the row and show there at once", () => inApp({}, async ({ p, calls }) => {
    await rowOf(p, "Release desk").hover();
    await buttonOf(p, "Release desk").click();
    await p.getByRole("menuitem", { name: "Pin", exact: true }).click();
    await p.waitForFunction(() => document.querySelector('[data-slot="sidebar-captains"] a[href^="/captains/"]').getAttribute("href") === "/captains/ops");
    await rowOf(p, "Release desk").hover(); // it moved to the top
    await buttonOf(p, "Release desk").click();
    await menuOf(p).waitFor();
    await p.keyboard.press("u");
    await menuOf(p).waitFor({ state: "detached" });
    await buttonOf(p, "Release desk").click();
    await p.getByRole("menuitem", { name: /Mark as read/ }).waitFor();
    await p.keyboard.press("a");
    await rowOf(p, "Release desk").waitFor({ state: "detached" });
    expect(calls).toEqual(['PATCH {"pinned":true}', "unread", 'PATCH {"archived":true}']);
    expect(pathOf(p)).toBe("/captains/shop"); // another captain was archived
  }), 30_000);

  test("the saved open rows of earlier versions go", () => inApp({}, async ({ p }) => {
    await rowOf(p, "Storefront").waitFor();
    await p.evaluate(() => localStorage.setItem("ton618.sidebar.captains.expanded", '{"shop":true}'));
    await p.reload();
    await rowOf(p, "Storefront").waitFor();
    expect(await p.evaluate(() => localStorage.getItem("ton618.sidebar.captains.expanded"))).toBeNull();
    expect(await p.locator('[data-slot="sidebar-captains"]').getByText("Crew c1").count()).toBe(0);
  }), 30_000);
});

describe.skipIf(!hasChromium())("Delete captain", () => {
  test("Captain settings and the Edit dialog ask the same question, over themselves, and close with the captain", async () => {
    for (const from of ["settings", "edit"]) {
      await inApp({}, async ({ p, calls }) => {
        if (from === "settings") {
          await rowOf(p, "Storefront").hover();
          await buttonOf(p, "Storefront").click();
          await p.getByRole("menuitem", { name: "Captain settings" }).click();
        } else {
          await p.getByRole("button", { name: "New tab" }).click();
          await p.getByText("Setup", { exact: true }).first().click();
          await p.getByRole("button", { name: "Edit", exact: true }).click();
        }
        const dialog = p.getByRole("dialog").filter({ hasText: from === "settings" ? "Turn back" : "Edit Captain" });
        await dialog.getByRole("button", { name: "Delete", exact: true }).click();
        await question(p).getByText("3 crew threads.").waitFor();
        await p.waitForFunction(() => document.activeElement.closest('[data-slot="delete-captain-dialog"]'));
        await p.keyboard.press("Escape");
        await question(p).waitFor({ state: "detached" });
        expect(await dialog.count()).toBe(1);
        await dialog.getByRole("button", { name: "Delete", exact: true }).click();
        await confirm(p);
        await p.waitForURL("**/captains/docs");
        await dialog.waitFor({ state: "detached" });
        expect(calls).toEqual(["DELETE /api/bots/shop"]);
      });
    }
  }, 40_000);

  // The desktop app has a router for the open tab only, and its dialogs outlive a switch of tabs (review of TON-643).
  test("a late deletion from the Edit dialog leaves the dialog that was opened since, after another tab was shown", async () => {
    for (const next of ["New Captain", "the same captain"]) {
      const answer = Promise.withResolvers();
      await inApp({ onDelete: () => answer.promise }, async ({ p }) => {
        const edit = async () => {
          await p.getByRole("button", { name: "New tab" }).click();
          await p.getByText("Setup", { exact: true }).first().click();
          await p.getByRole("button", { name: "Edit", exact: true }).click();
        };
        await edit();
        const dialog = p.getByRole("dialog").filter({ hasText: "Edit Captain" });
        await dialog.getByRole("button", { name: "Delete", exact: true }).click();
        await confirm(p);
        await question(p).waitFor({ state: "detached" });
        await p.evaluate(() => window.otherTab());
        if (next === "New Captain") {
          await p.keyboard.press("Escape");
          await dialog.waitFor({ state: "detached" });
          await p.getByRole("button", { name: "New Captain", exact: true }).first().click();
          const form = p.getByRole("dialog").getByRole("textbox").first();
          await form.fill("Typed since");
          answer.resolve(undefined);
          await p.getByText("Captain deleted", { exact: true }).waitFor();
          await p.waitForTimeout(150);
          expect(await form.inputValue()).toBe("Typed since");
        } else {
          answer.resolve(undefined);
          await p.getByText("Captain deleted", { exact: true }).waitFor();
          await dialog.waitFor({ state: "detached" }); // still about the captain that is gone
        }
      });
    }
  }, 40_000);

  test("asks once, with what goes and what stays, and then opens the next captain", () => inApp({}, async ({ p, calls }) => {
    await askToDelete(p, "Storefront");
    await question(p).getByText("3 crew threads. 2 are working right now, and their turns are stopped.").waitFor();
    const text = (await question(p).innerText()).replace(/\s+/g, " ");
    for (const part of ["Delete Storefront?", "Chat, memory, Drive files, flows, automations, outcomes, chat connections.", "Issues, without a captain. Files in its home folder on the computer.", "This can’t be undone."]) expect(text).toContain(part);
    expect(calls).toEqual([]);
    await p.keyboard.press("Escape");
    await question(p).waitFor({ state: "detached" });
    expect(calls).toEqual([]);

    await askToDelete(p, "Storefront");
    await confirm(p);
    await p.waitForURL("**/captains/docs");
    expect(await names(p)).toEqual(["docs", "ops"]);
    expect(calls).toEqual(["DELETE /api/bots/shop"]);
  }), 30_000);

  test("Enter pressed twice in the menu asks and deletes nothing", () => inApp({}, async ({ p, calls }) => {
    await rowOf(p, "Storefront").hover();
    await buttonOf(p, "Storefront").click();
    await menuOf(p).waitFor();
    await p.waitForFunction(() => document.activeElement.closest('[data-slot="thread-actions-menu"]'));
    await p.keyboard.press("End");
    await p.waitForFunction(() => document.activeElement.innerText === "Delete captain");
    await p.keyboard.press("Enter");
    await question(p).waitFor();
    await p.waitForFunction(() => document.activeElement.closest('[data-slot="delete-captain-dialog"]'));
    await p.keyboard.press("Enter");
    await p.waitForTimeout(300);
    expect(await question(p).count()).toBe(1);
    expect(calls).toEqual([]);
    await p.keyboard.press("Tab");
    expect(await p.evaluate(() => document.activeElement.innerText)).toBe("Delete captain");
  }), 30_000);

  test("a private captain takes its issues with it, and a cloud one has no folder on a computer", () => inApp(
    { server: world({ captains: [captain("shop", "Storefront", 2, { visibility: "private", runOn: "cloud" })], threads: [] }) },
    async ({ p }) => {
      await askToDelete(p, "Storefront");
      const text = (await question(p).innerText()).replace(/\s+/g, " ");
      expect(text).toContain("its issues, because it is private.");
      expect(text).not.toContain("Stays");
      expect(text).not.toContain("Archived");
      await confirm(p);
      await p.waitForURL("**/new"); // it was the last one
    },
  ), 30_000);

  test("another captain than the open one: the page stays", () => inApp({}, async ({ p }) => {
    await askToDelete(p, "Handbook");
    await confirm(p);
    await rowOf(p, "Handbook").waitFor({ state: "detached" });
    expect(pathOf(p)).toBe("/captains/shop");
  }), 30_000);

  // The answer comes when the address is the next page's and the deleted one is still drawn (TON-538).
  const FAILED = { status: 500, json: { code: "internal", message: "The server could not delete it", error: "The server could not delete it" } };
  const goesOn = async (p, to, left, says, shows) => {
    await answerHeld(p);
    await p.locator(`aside a[href="${to}"]`).first().click();
    await p.getByText(says, { exact: true }).waitFor();
    await p.getByText(shows).first().waitFor();
    await expectStayed(p, to, left);
    expect(await p.getByRole("dialog").count()).toBe(0);
  };
  const plain = { ...crew("t9", undefined, "idle"), title: "Old invoices", crewOfCaptain: false, pinned: true };
  for (const [what, answer, says] of [["success", undefined, "Captain deleted"], ["failure", FAILED, "The server could not delete it"], ["question", SANDBOX_HAS_WORK, "Storefront wasn't deleted: work in its cloud sandbox isn't saved."]]) {
    test(`a late ${what} for a captain never leaves the captain or thread that was opened since`, async () => {
      for (const [to, shows] of [["/captains/ops", "Hello Release desk"], ["/threads/t9", "Hello Old invoices"]]) {
        await inApp({ server: world({ threads: [...CREW, plain] }), onDelete: () => answer }, async ({ p, calls }) => {
          await p.getByText("Hello Storefront").first().waitFor();
          await answerAt(p, to);
          await askToDelete(p, "Storefront");
          await confirm(p);
          await goesOn(p, to, "Hello Storefront", says, shows); // the captain after it would be "docs"
          expect(calls.filter((call) => call.startsWith("DELETE"))).toEqual(["DELETE /api/bots/shop"]);
        });
      }
    }, 40_000);
  }

  test("a late answer for a crew thread never leaves its captain, opened since", async () => {
    for (const [answer, says] of [[undefined, "Thread deleted"], [FAILED, "The server could not delete it"]]) {
      await inApp({ path: "/threads/c3", onDelete: () => answer }, async ({ p, calls }) => {
        await p.getByText("Hello Crew c3").first().waitFor();
        await answerAt(p, "/captains/shop");
        await p.getByRole("button", { name: "Thread actions" }).click();
        await p.getByRole("menuitem", { name: "Delete thread", exact: true }).click();
        await goesOn(p, "/captains/shop", "Hello Crew c3", says, "Hello Storefront");
        expect(calls.filter((call) => call.startsWith("DELETE"))).toEqual(["DELETE /api/threads/c3"]);
      });
    }
  }, 40_000);

  test("work in a cloud sandbox has its own question first, and a refusal deletes nothing", () => {
    let asked = 0;
    const onDelete = () => (asked++ === 0 ? SANDBOX_HAS_WORK : undefined);
    return inApp({ onDelete }, async ({ p, calls }) => {
      await askToDelete(p, "Storefront");
      await confirm(p);
      await p.locator('[data-slot="delete-sandbox-dialog"]').waitFor();
      expect(await names(p)).toEqual(["shop", "docs", "ops"]);
      await p.getByRole("button", { name: "Delete both", exact: true }).click();
      await p.waitForURL("**/captains/docs");
      expect(calls).toEqual(["DELETE /api/bots/shop", "DELETE /api/bots/shop"]);
    });
  }, 30_000);

  test("a late answer about one captain asks nothing over the question about another", async () => {
    for (const refusal of [SANDBOX_HAS_WORK, SHARED_WORK]) {
      const answer = Promise.withResolvers();
      await inApp({ onDelete: () => answer.promise }, async ({ p, calls }) => {
        await askToDelete(p, "Handbook");
        await confirm(p);
        await askToDelete(p, "Release desk");
        answer.resolve(refusal);
        await p.getByText("Handbook wasn't deleted: work in its cloud sandbox isn't saved.").waitFor();
        expect(await p.getByRole("dialog").count()).toBe(1);
        expect(await question(p).innerText()).toContain("Delete Release desk?");
        expect(calls).toEqual(["DELETE /api/bots/docs"]);
      });
    }
  }, 40_000);

  test("an open sandbox question closes when the person asks about another captain", () => inApp({ onDelete: (id) => (id === "docs" ? SANDBOX_HAS_WORK : undefined) }, async ({ p, calls }) => {
    await askToDelete(p, "Handbook");
    await confirm(p);
    await p.locator('[data-slot="delete-sandbox-dialog"]').getByText("Delete Handbook and its sandbox?").waitFor();
    await p.keyboard.press("Escape");
    await askToDelete(p, "Release desk");
    expect(await p.getByRole("dialog").count()).toBe(1);
    await confirm(p);
    await rowOf(p, "Release desk").waitFor({ state: "detached" });
    expect(calls).toEqual(["DELETE /api/bots/docs", "DELETE /api/bots/ops"]);
  }), 30_000);

  test("the question follows the captain: its new name, and it ends when other things would go or the captain is gone", async () => {
    const event = (sockets, type, threadId, thread) => {
      for (const s of sockets) if (new URL(s.url()).pathname === "/ws/events") s.send(JSON.stringify({ type, workspaceId: "ws", threadId, thread }));
    };
    const sockets = [];
    await inApp({ sockets }, async ({ p, server, calls }) => {
      await askToDelete(p, "Storefront");
      event(sockets, "thread.updated", "shop", server.patch("shop", { title: "Mobile shop", updatedAt: new Date().toISOString() }));
      await question(p).getByText("Delete Mobile shop?").waitFor();
      event(sockets, "thread.updated", "shop", server.patch("shop", { visibility: "private", updatedAt: new Date(Date.now() + 1000).toISOString() }));
      await question(p).waitFor({ state: "detached" });
      await p.getByText("The captain was changed, so nothing was deleted.").waitFor();
      await askToDelete(p, "Mobile shop");
      expect(await question(p).innerText()).toContain("its issues, because it is private.");
      await p.keyboard.press("Escape");
      await question(p).waitFor({ state: "detached" });

      await askToDelete(p, "Handbook");
      server.remove("docs");
      event(sockets, "thread.deleted", "docs");
      await question(p).waitFor({ state: "detached" });
      expect(calls).toEqual([]);
    });
  }, 40_000);

  test("nothing names a private captain any more after a change of person or workspace", async () => {
    const roadmap = () => world({ captains: [captain("shop", "Storefront", 2), captain("plan", "Private roadmap", 45, { visibility: "private" })], threads: [] });
    for (const who of ["person", "workspace"]) {
      for (const phase of ["sandbox question", "shared question", "late notice"]) {
        const answer = Promise.withResolvers();
        await inApp({ server: roadmap(), path: who === "person" ? "/captains/shop" : "/new", onDelete: () => answer.promise }, async ({ p, server, calls }) => {
          await askToDelete(p, "Private roadmap");
          await confirm(p);
          if (phase === "late notice") await askToDelete(p, "Storefront");
          answer.resolve(phase === "shared question" ? SHARED_WORK : SANDBOX_HAS_WORK);
          await p.getByText({ "sandbox question": "Delete Private roadmap and its sandbox?", "shared question": "After Private roadmap is deleted", "late notice": "Private roadmap wasn't deleted" }[phase]).waitFor();

          const next = world({ me: who === "person" ? "noa" : "u", captains: [captain("office", "Office", 4)], threads: [] }).data;
          if (who === "workspace") {
            Object.assign(next["/api/auth/me"], { activeWorkspaceId: "ws2", workspaces: [{ id: "ws2", role: "member", name: "Other", kind: "team" }] });
            next["/api/workspaces"] = next["/api/auth/me"].workspaces;
          }
          server.remove("plan");
          Object.assign(server.data, next);
          await p.evaluate(() => window.dispatchEvent(new StorageEvent("storage", { key: "ton618.activeWorkspaceId" })));
          await rowOf(p, "Office").waitFor();
          await p.getByText("Private roadmap").waitFor({ state: "detached" });
          expect(await p.getByRole("dialog").count()).toBe(0);
          expect(calls).toEqual(["DELETE /api/bots/plan"]);
        });
      }
    }
  }, 90_000);

  test("the sandbox questions end too when other things would go with the captain, and follow its name", async () => {
    for (const [refusal, slot] of [[SANDBOX_HAS_WORK, "delete-sandbox-dialog"], [SHARED_WORK, "shared-work-dialog"]]) {
      const sockets = [];
      await inApp({ sockets, onDelete: () => refusal }, async ({ p, server, calls }) => {
        const change = (patch, later) => {
          const thread = server.patch("docs", { ...patch, updatedAt: new Date(Date.now() + later).toISOString() });
          for (const s of sockets) if (new URL(s.url()).pathname === "/ws/events") s.send(JSON.stringify({ type: "thread.updated", workspaceId: "ws", threadId: "docs", thread }));
        };
        await askToDelete(p, "Handbook");
        await confirm(p);
        const next = p.locator(`[data-slot="${slot}"]`);
        await next.waitFor();
        change({ title: "Guide" }, 0);
        await next.getByText(/Guide/).waitFor();
        change({ visibility: "private" }, 1000);
        await next.waitFor({ state: "detached" });
        await p.getByText("The captain was changed, so nothing was deleted.").waitFor();
        expect(calls).toEqual(["DELETE /api/bots/docs"]);
      });
    }
  }, 40_000);

  test("Setup and the Edit dialog offer an editor no deletion", () => inApp({ server: world({ me: "noa", captains: [captain("shop", "Storefront", 2, { editorUserIds: ["noa"] })], threads: [] }) }, async ({ p }) => {
    await p.getByRole("button", { name: "New tab" }).click();
    await p.getByText("Setup", { exact: true }).first().click();
    const card = p.locator('[data-slot="setup-lifecycle-card"]');
    await card.getByRole("button", { name: "Archive" }).waitFor();
    expect(await card.getByRole("button", { name: "Delete captain" }).count()).toBe(0);
    await p.getByRole("button", { name: "Edit", exact: true }).click();
    const edit = p.getByRole("dialog").filter({ hasText: "Edit Captain" });
    await edit.getByRole("button", { name: "Archive" }).waitFor();
    expect(await edit.getByRole("button", { name: "Delete", exact: true }).count()).toBe(0);
  }), 30_000);

  test("an editor can't delete it, and a viewer has only what changes nothing", async () => {
    const shared = (more) => ({ server: world({ me: "noa", captains: [captain("shop", "Storefront", 2, more)], threads: [] }) });
    for (const [more, rows] of [
      [{ editorUserIds: ["noa"] }, ["Move to a device", "Captain settings", "Pin", "Mark as unread U", "Share Workspace", "Copy link", "Archive A"]],
      [{}, ["Mark as unread U", "Share Workspace", "Copy link"]],
    ]) {
      await inApp(shared(more), async ({ p }) => {
        await rowOf(p, "Storefront").hover();
        await buttonOf(p, "Storefront").click();
        await menuOf(p).waitFor();
        expect(await menuRows(p)).toEqual(rows);
      });
    }
  }, 30_000);

  test("another window loses the row at once, without reading the list again", () => {
    const sockets = [];
    return inApp({ sockets, path: "/captains/docs" }, async ({ p, page }) => {
      await rowOf(p, "Storefront").waitFor();
      await p.waitForTimeout(500);
      let held = 0;
      await page.context().route("**/api/captains", (route) => { held++; return new Promise(() => route); });
      const events = sockets.filter((s) => new URL(s.url()).pathname === "/ws/events");
      expect(events.length).toBeGreaterThan(0);
      for (const s of events) s.send(JSON.stringify({ type: "thread.deleted", workspaceId: "ws", threadId: "shop" }));
      await rowOf(p, "Storefront").waitFor({ state: "detached", timeout: 1500 });
      expect(await names(p)).toEqual(["docs", "ops"]);
      expect(pathOf(p)).toBe("/captains/docs");
    });
  }, 30_000);

  test("another window that has it open says that it is gone", () => {
    const sockets = [];
    return inApp({ sockets }, async ({ p, server }) => {
      await p.getByText("Hello Storefront").first().waitFor();
      server.remove("shop");
      for (const s of sockets) if (new URL(s.url()).pathname === "/ws/events") s.send(JSON.stringify({ type: "thread.deleted", workspaceId: "ws", threadId: "shop" }));
      await p.getByText("This thread was deleted, or it isn't shared with you.").waitFor();
      expect(await p.getByText("Hello Storefront").count()).toBe(0);
      expect(await names(p)).toEqual(["docs", "ops"]);
    });
  }, 30_000);
});
