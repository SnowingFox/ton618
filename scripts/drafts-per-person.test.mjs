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

/** One browser profile. `server.user` is who its session belongs to; `null` is nobody. */
async function profile(browser, script, server) {
  const context = await browser.newContext();
  const errors = [];
  return {
    errors,
    close: () => context.close(),
    /** A tab. `tab.hold()` keeps back the server's answer about who this is, until the returned release. */
    async tab() {
      const page = await context.newPage();
      page.setDefaultTimeout(4000);
      page.on("pageerror", (e) => errors.push(e.message));
      let gate = Promise.resolve();
      await page.route("**/*", async (route) => {
        const { pathname } = new URL(route.request().url());
        if (pathname === "/") return route.fulfill({ contentType: "text/html", body: '<div id="root"></div><script type="module" src="/fixture.js"></script>' });
        if (pathname === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
        if (pathname === "/api/auth/logout") server.user = null;
        if (pathname === "/api/auth/me") {
          await gate;
          if (!server.user) return route.fulfill({ status: 401, json: { code: "unauthorized", message: "no session" } });
          const workspaces = [{ id: "team", name: "Team", slug: "team", kind: "team", role: "member" }];
          return route.fulfill({ json: { kind: "user", userId: server.user, signedIn: true, activeWorkspaceId: "team", workspaces, onboardedAt: "2026-12-01T00:00:00Z" } });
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
          return release;
        },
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

    // Somebody else signs in, in another tab. The first tab's own check is still under way.
    const release = old.hold();
    await old.page.evaluate(() => void window.askWhoThisIs());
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
    await fresh.page.getByText("Checking session").or(fresh.page.getByLabel("Checking session")).first().waitFor();
    expect(await fresh.page.content()).not.toContain("words");
    answer();
    await fresh.box.waitFor();
    expect(await fresh.box.inputValue()).toBe("ben's words");

    // The first tab catches up: Ben's draft, and nothing of Ana's stays behind.
    release();
    await until(() => old.box.inputValue(), "ben's words");
    expect(await old.page.locator("output").innerText()).toBe("ben");
    expect(await old.stored()).not.toContain("ana's words");
    await fresh.page.reload();
    await fresh.box.waitFor();
    expect(await fresh.box.inputValue()).toBe("ben's words");

    // Logging out removes the person's drafts from the browser.
    await fresh.page.getByRole("button", { name: "Log out" }).click();
    await fresh.box.waitFor({ state: "detached" });
    await until(async () => (await fresh.stored()).includes("ben's words"), false);
    expect(browserProfile.errors).toEqual([]);
    await browserProfile.close();
  } finally {
    await browser.close();
  }
}, 60_000);
