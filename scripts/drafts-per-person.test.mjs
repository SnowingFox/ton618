import { expect, test } from "bun:test";
import { existsSync } from "node:fs";
import { resolve } from "node:path";
import { chromium } from "playwright";

// TON-394 in a real browser with fixture data only: two people one after the other in the same
// browser, while a tab of the first has not noticed yet. Nobody sees what somebody else wrote.
async function build() {
  const out = await Bun.build({
    entrypoints: [resolve(import.meta.dir, "../packages/views/settings/__tests__/drafts-per-person.fixture.tsx")],
    target: "browser", format: "esm", define: { "process.env.NODE_ENV": '"production"' },
  });
  if (!out.success) throw new AggregateError(out.logs);
  return out.outputs.find((file) => file.path.endsWith(".js")).text();
}

/** One browser profile. `server.user` is who its session belongs to: `null` is no session, "" a caller that is no user. */
async function profile(browser, script, server) {
  const context = await browser.newContext();
  const errors = [];
  return {
    errors,
    close: () => context.close(),
    /**
     * A tab. `tab.hold()` keeps back the server's answer about who this is, until the returned release.
     * `tab.asked()` waits until the server has made that answer.
     */
    async tab() {
      const page = await context.newPage();
      page.setDefaultTimeout(4000);
      page.on("pageerror", (e) => errors.push(e.message));
      let gate = Promise.resolve();
      let asked = Promise.withResolvers();
      await page.route("**/*", async (route) => {
        const { pathname } = new URL(route.request().url());
        if (pathname === "/") return route.fulfill({ contentType: "text/html", body: '<div id="root"></div><script type="module" src="/fixture.js"></script>' });
        if (pathname === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
        if (pathname === "/api/auth/logout") {
          server.user = null;
          await server.logoutAnswer;
        }
        if (pathname === "/api/auth/me") {
          const user = server.user; // the server answers now; the page may hear it later
          asked.resolve();
          await gate;
          if (user === null) return route.fulfill({ status: 401, json: { code: "unauthorized", message: "no session" } });
          const workspaces = [{ id: "team", name: "Team", slug: "team", kind: "team", role: "member" }];
          return route.fulfill({ json: { kind: "user", userId: user || undefined, signedIn: true, activeWorkspaceId: "team", workspaces, onboardedAt: "2026-12-01T00:00:00Z" } });
        }
        return route.fulfill({ json: { ok: true } });
      });
      return {
        page,
        box: page.getByLabel("Message"),
        open: () => page.goto("https://fixture.invalid/"),
        hold() {
          let release;
          gate = new Promise((r) => { release = r; });
          asked = Promise.withResolvers();
          return release;
        },
        asked: () => asked.promise,
        stored: () => page.evaluate(() => JSON.stringify({ ...localStorage })),
      };
    },
  };
}

test.skipIf(!existsSync(chromium.executablePath()))("two people in one browser never see each other's drafts", async () => {
  const [script, browser] = await Promise.all([build(), chromium.launch()]);
  const until = async (read, want) => {
    for (let i = 0; i < 80 && (await read()) !== want; i++) await Bun.sleep(50);
    expect(await read()).toBe(want);
  };
  try {
    const server = { user: "ana" };
    const browserProfile = await profile(browser, script, server);
    const old = await browserProfile.tab();
    await old.open();
    await old.box.fill("ana's words");

    // Somebody else signs in, in another tab. The first tab hears of it only later.
    const notice = old.hold();
    server.user = "ben";
    const next = await browserProfile.tab();
    await next.open();
    await next.box.waitFor();
    expect(await next.box.inputValue()).toBe("");
    await next.box.fill("ben's words");
    await old.box.fill("ana's words, typed late");

    // A fresh page shows nothing until it knows who this is, then only that person's draft.
    const fresh = await browserProfile.tab();
    const answer = fresh.hold();
    await fresh.open();
    await fresh.asked();
    expect(await fresh.page.content()).not.toContain("words");
    answer();
    await fresh.box.waitFor();
    expect(await fresh.box.inputValue()).toBe("ben's words");

    // The first tab notices: Ben's draft. What Ana wrote stays hers.
    await old.page.evaluate(() => void window.askWhoThisIs());
    notice();
    await until(() => old.box.inputValue(), "ben's words");
    expect(await old.page.locator("output").innerText()).toBe("ben");
    server.user = "ana";
    await fresh.page.reload();
    await fresh.box.waitFor();
    expect(await fresh.box.inputValue()).toBe("ana's words, typed late");

    // A page asked while Ana was signed in, and hears it only after Ben is back and has written more.
    const late = await browserProfile.tab();
    const release = late.hold();
    await late.open();
    await late.asked();
    server.user = "ben";
    await next.page.reload();
    await next.box.fill("ben's words, and more");
    release();
    await late.box.waitFor();
    await late.page.evaluate(() => document.dispatchEvent(new Event("visibilitychange"))); // the person looks at it
    await until(() => late.box.inputValue(), "ben's words, and more");
    await fresh.page.reload();
    await fresh.box.waitFor();
    expect(await fresh.box.inputValue()).toBe("ben's words, and more");

    // A caller that is no user: Ben's text leaves the screen, and nothing typed now is saved.
    server.user = "";
    await fresh.page.evaluate(() => void window.askWhoThisIs());
    await until(() => fresh.box.inputValue(), "");
    await fresh.box.fill("nobody's words");
    expect(await fresh.page.locator("output").innerText()).toBe("");
    expect(await fresh.stored()).not.toContain("nobody's words");

    // Logging out removes what this person wrote, and only that.
    server.user = "ben";
    await next.page.reload();
    await next.page.getByRole("button", { name: "Log out" }).click();
    await next.box.waitFor({ state: "detached" });
    await until(async () => (await next.stored()).includes("ben's words"), false);
    expect(await next.stored()).toContain("ana's words, typed late");

    // Ana logs out, and Ben signs in in another tab before the answer arrives.
    server.user = "ana";
    const leaving = await browserProfile.tab();
    await leaving.open();
    await until(() => leaving.box.inputValue(), "ana's words, typed late");
    let answered;
    server.logoutAnswer = new Promise((r) => { answered = r; });
    await leaving.page.getByRole("button", { name: "Log out" }).click();
    await until(() => server.user, null);
    server.user = "ben";
    const arriving = await browserProfile.tab();
    await arriving.open();
    await arriving.box.fill("ben is back");
    await until(() => leaving.page.locator("output").innerText(), "ben");
    answered();
    await until(async () => (await arriving.stored()).includes("ana's words"), false);
    await arriving.page.reload();
    await arriving.box.waitFor();
    expect(await arriving.box.inputValue()).toBe("ben is back");
    // The page Ana left is Ben's now, and the late answer did not sign them out of it.
    expect([await leaving.page.locator("output").innerText(), await leaving.box.count()]).toEqual(["ben", 1]);
    expect(browserProfile.errors).toEqual([]);
    await browserProfile.close();
  } finally {
    await browser.close();
  }
}, 180_000);
