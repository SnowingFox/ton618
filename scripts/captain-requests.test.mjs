import { expect, test } from "bun:test";
import { existsSync } from "node:fs";
import { resolve } from "node:path";
import { chromium } from "playwright";

// TON-387 in a real browser with fixture data only: the button never opens by itself or takes the
// focus, a live update that arrives before the reply keeps the reason on screen, a submission
// settles after the tray was closed, and drafts survive a reload.
const at = (n) => `2026-12-22T0${n}:00:00Z`;
const issue = (n, question, options, askId = `ask-${n}`) => ({
  id: `i${n}`, code: `TON-${n}`, number: n, title: `Issue ${n}`, captainId: "cap", status: "needs_you", priority: "normal",
  createdAt: at(1), updatedAt: at(n),
  activeAsk: { id: askId, issueId: `i${n}`, question, options: options.map((label) => ({ label })), allowOther: false, status: "pending", createdAt: at(n) },
});
const three = () => [issue(1, "Which backend?", ["R2", "Local disk"]), issue(2, "Who gets the notes?", ["Everyone", "Beta"]), issue(3, "Which organisation?", [])];
const done = (it) => ({ ...it, status: "in_progress", activeAsk: undefined });

const PERSON = "ton618.person:ana:"; // what a person wrote lies under their id (TON-394)
const stored = (page) => page.evaluate((person) => Object.keys(localStorage).filter((key) => key.startsWith(`${person}needs-you`)).map((key) => key.slice(person.length)).sort(), PERSON);

async function build() {
  const out = await Bun.build({
    entrypoints: [resolve(import.meta.dir, "../packages/views/thread/__tests__/captain-requests.fixture.tsx")],
    target: "browser", format: "esm", define: { "process.env.NODE_ENV": '"production"' },
  });
  if (!out.success) throw new AggregateError(out.logs);
  return out.outputs.find((file) => file.path.endsWith(".js")).text();
}

async function mount(browser, script, state) {
  const page = await browser.newPage(); // of a browser: a profile of its own; of a context: one more tab
  page.setDefaultTimeout(4000);
  const app = { page, posts: [], ids: [], errors: [] };
  page.on("pageerror", (e) => app.errors.push(e.message));
  await page.route("**/*", async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname === "/") return route.fulfill({ contentType: "text/html", body: '<div id="root"></div><script type="module" src="/fixture.js"></script>' });
    if (url.pathname === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (url.pathname === "/api/issues/answers") {
      const body = route.request().postDataJSON();
      app.posts.push(body.items);
      app.ids.push(body.submissionId);
      const results = await state.reply(body.items);
      return results ? route.fulfill({ json: { results } }) : route.fulfill({ status: 502, body: "bad gateway" });
    }
    if (url.pathname === "/api/issues") {
      expect(url.searchParams.get("answerable")).toBe("true");
      return route.fulfill({ json: state.open });
    }
    return route.fulfill({ json: [] });
  });
  app.pill = page.locator('[data-slot="captain-requests-pill"]');
  app.tray = page.locator('[data-slot="question-tray"]');
  app.chip = (name) => app.tray.getByRole("tab", { name });
  app.submit = () => app.tray.getByRole("button", { name: "Submit", exact: true });
  app.refresh = () => page.evaluate(() => window.refresh());
  app.focused = () => page.evaluate(() => document.activeElement?.getAttribute("aria-label") ?? document.activeElement?.getAttribute("role") ?? document.activeElement?.tagName);
  await page.goto("https://fixture.invalid/");
  await app.pill.waitFor();
  return app;
}

test.skipIf(!existsSync(chromium.executablePath()))("a captain's open requests: focus, live updates, closing, drafts", async () => {
  const [script, browser] = await Promise.all([build(), chromium.launch()]);
  try {
    // ── Only a click opens the tray, and someone who types keeps the focus ──
    {
      const state = { open: three().slice(0, 1) };
      const { page, pill, tray, refresh, focused, chip, errors } = await mount(browser, script, state);
      const message = page.getByLabel("Message");
      await message.click();
      state.open = three();
      await refresh();
      await page.getByLabel("Needs you, 3 open questions").waitFor();
      expect([await tray.count(), await focused()]).toEqual([0, "Message"]);
      await pill.click();
      await tray.waitFor();
      await page.waitForTimeout(100);
      expect(await focused()).toBe("Which backend?");
      await message.click();
      await page.keyboard.type("2 weeks");
      state.open = three().slice(1);
      await refresh();
      await chip("TON-1").waitFor({ state: "detached" });
      expect([await message.inputValue(), await focused()]).toEqual(["2 weeks", "Message"]);
      // The issue opens from its code; Escape closes the tray, skips nothing and returns to the button.
      await tray.locator('[data-slot="issue-entity-chip"]').click();
      expect(await page.locator("output").innerText()).toBe("TON-2");
      await tray.getByRole("listbox").focus();
      await page.keyboard.press("Escape");
      await tray.waitFor({ state: "detached" });
      await page.waitForTimeout(100);
      expect(errors).toEqual([]);
      await page.close();
    }

    // ── One answered elsewhere, one replaced, one sent; the live update is faster than the reply ──
    {
      const [a, b, c] = three();
      const replaced = issue(2, "Today or Monday?", ["Today", "Monday"], "ask-new");
      let answer;
      const state = { open: [a, b, c], reply: () => new Promise((r) => { answer = r; }) };
      const { page, pill, tray, chip, submit, refresh, posts, errors } = await mount(browser, script, state);
      await pill.click();
      await tray.getByRole("option", { name: /Local disk/ }).click();
      await tray.getByText("Who gets the notes?").waitFor();
      await tray.getByText("Other…").click();
      await tray.getByLabel("Your answer").fill("Beta first");
      await chip("TON-3").click();
      await tray.getByLabel("Your answer").fill("acme");
      await chip("Submit").click();
      await submit().click();
      await page.waitForTimeout(100);
      expect(posts).toEqual([[
        { issueId: "i1", askId: "ask-1", answer: "Local disk" }, { issueId: "i2", askId: "ask-2", answer: "Beta first" }, { issueId: "i3", askId: "ask-3", answer: "acme" },
      ]]);
      state.open = [replaced];
      await refresh();
      await page.waitForTimeout(150);
      expect(await chip("TON-1").count()).toBe(1); // nothing moves until the reply says why
      answer([
        { issueId: "i1", askId: "ask-1", status: "taken", by: "Alice", issue: done(a) },
        { issueId: "i2", askId: "ask-2", status: "changed", issue: replaced },
        { issueId: "i3", askId: "ask-3", status: "sent", issue: done(c) },
      ]);
      await tray.getByText("Alice answered this first. Your answer was not sent.").waitFor();
      expect(await chip("TON-3").count()).toBe(0);
      // Keys do nothing on the closed question, and its old answer never goes out.
      await page.keyboard.press("1");
      await chip("TON-2").click();
      await tray.getByText("The question was updated after you wrote this").waitFor();
      await chip("Submit").click();
      expect(await submit().isDisabled()).toBe(true);
      await chip("TON-2").click();
      await tray.getByText("Beta first").click();
      await chip("Submit").click();
      state.reply = async () => [{ issueId: "i2", askId: "ask-new", status: "sent", issue: done(replaced) }];
      state.open = [];
      await submit().click();
      await tray.waitFor({ state: "detached" });
      expect(posts[1]).toEqual([{ issueId: "i2", askId: "ask-new", answer: "Beta first" }]);
      expect([await pill.count(), errors.length]).toEqual([0, 0]);
      await page.close();
    }

    // ── Closed while sending: the answer still settles. Drafts and skips survive a reload ──
    {
      const [a, b, c] = three();
      let answer;
      const state = { open: [a, b, c], reply: () => new Promise((r) => { answer = r; }) };
      const { page, pill, tray, chip, submit, posts, errors } = await mount(browser, script, state);
      await pill.click();
      await chip("TON-2").click();
      await tray.getByRole("button", { name: "Skip" }).click();
      await tray.getByLabel("Your answer").fill("acme");
      await page.reload();
      await pill.click();
      await chip("Submit").click();
      await tray.getByText("Review your answers").waitFor();
      const review = (await tray.innerText()).replace(/\s+/g, "");
      expect(review).toContain("Whichbackend?StaysopenWhogetsthenotes?SkippedWhichorganisation?acme");
      await submit().click();
      await page.waitForTimeout(100);
      await tray.getByRole("button", { name: "Minimize question" }).click();
      await tray.waitFor({ state: "detached" });
      state.open = [a];
      answer([{ issueId: "i2", askId: "ask-2", status: "sent", issue: done(b) }, { issueId: "i3", askId: "ask-3", status: "sent", issue: done(c) }]);
      await page.getByLabel("Needs you, 1 open question").waitFor();
      expect(posts).toEqual([[{ issueId: "i2", askId: "ask-2", skipped: true }, { issueId: "i3", askId: "ask-3", answer: "acme" }]]);
      expect(await stored(page)).toEqual([]);
      expect(errors).toEqual([]);
      await page.close();
    }

    // ── No reply at all: the tray shows what was sent, also after a reload, and sends exactly that ──
    {
      const [a, b, c] = three();
      const state = { open: [a, b, c], reply: () => null };
      const { page, pill, tray, chip, submit, posts, ids, errors } = await mount(browser, script, state);
      await pill.click();
      await tray.getByRole("option", { name: /Local disk/ }).click();
      await tray.getByText("Who gets the notes?").waitFor();
      await chip("TON-3").click();
      await tray.getByLabel("Your answer").fill("acme");
      await chip("Submit").click();
      await submit().click();
      const again = tray.getByRole("button", { name: "Send again" });
      await again.waitFor();
      await page.reload();
      await pill.click();
      await tray.getByText("Your answers may not have been sent").waitFor();
      const words = async () => (await tray.innerText()).replace(/\s+/g, "");
      expect(await words()).toContain("Whichbackend?LocaldiskWhichorganisation?acmeYouranswers");
      expect(await tray.getByRole("button", { name: /Next|Submit|Skip/ }).count()).toBe(0);
      await chip("TON-1").click();
      await tray.getByRole("option", { name: /R2/ }).click(); // nothing can be changed under it
      await chip("TON-3").click();
      expect(await tray.getByLabel("Your answer").isEnabled()).toBe(false);
      state.open = [b];
      const both = [a, b, c];
      state.reply = async (items) => items.map(({ issueId, askId }) => ({ issueId, askId, status: "sent", issue: done(both.find((it) => it.id === issueId)) }));
      await again.click();
      await page.getByLabel("Needs you, 1 open question").waitFor();
      expect([new Set(ids).size, posts.length]).toEqual([1, 3]);
      expect(posts[2]).toEqual([{ issueId: "i1", askId: "ask-1", answer: "Local disk" }, { issueId: "i3", askId: "ask-3", answer: "acme" }]);
      await pill.click();
      expect(await tray.getByText("may not have been sent").count()).toBe(0);
      expect([await stored(page), errors]).toEqual([[], []]);
      await page.close();
    }

    // ── Its questions closed meanwhile: the submission stays until the server answers for it ──
    {
      const [a, , c] = three();
      const state = { open: [a], reply: () => null };
      const { page, pill, tray, chip, refresh, ids, errors } = await mount(browser, script, state);
      await pill.click();
      await tray.getByRole("option", { name: /Local disk/ }).click(); // a lone question is sent at once
      await tray.getByRole("button", { name: "Send again" }).waitFor();
      state.open = [];
      await refresh();
      await page.waitForTimeout(200);
      expect(await tray.getByRole("button", { name: "Send again" }).count()).toBe(1);
      const left = await stored(page);
      expect([left.length, left[0].startsWith("needs-you-submission:cap:")]).toEqual([1, true]);
      // The next page still knows it, and says what became of an answer whose question is gone.
      state.open = [c];
      state.reply = async () => [{ issueId: "i1", askId: "ask-1", status: "taken", by: "Alice", issue: done(a) }];
      await page.reload();
      await pill.click();
      await tray.getByText("Which backend?").waitFor();
      await tray.getByRole("button", { name: "Send again" }).click();
      await tray.getByText("Alice answered this first. Your answer was not sent.").waitFor();
      await chip("TON-3").click();
      expect(await tray.getByLabel("Your answer").isEnabled()).toBe(true);
      expect([await stored(page), new Set(ids).size, errors]).toEqual([[], 1, []]);
      await page.close();
    }

    // ── Another tab writes something else meanwhile: shown and sent is the submission, until given up ──
    {
      const context = await browser.newContext();
      const state = { open: three(), reply: () => null };
      const [a, b] = [await mount(context, script, state), await mount(context, script, state)];
      const field = (app) => app.tray.getByLabel("Your answer");
      await a.pill.click();
      await b.pill.click();
      for (const app of [a, b]) await app.chip("TON-3").click();
      await field(a).fill("north");
      await a.chip("Submit").click();
      await a.submit().click();
      await a.tray.getByRole("button", { name: "Send again" }).waitFor();
      await field(b).fill("south");
      await a.page.reload();
      await a.pill.click();
      await a.tray.getByRole("button", { name: "Send again" }).waitFor();
      expect([await field(a).inputValue(), await field(a).isEnabled()]).toEqual(["north", false]);
      await a.tray.getByRole("button", { name: "Send again" }).click();
      await a.page.waitForTimeout(1200);
      expect(a.posts.map(([item]) => item.answer)).toEqual(["north", "north", "north", "north"]);
      expect(new Set(a.ids).size).toBe(1);
      // Given up: back to the drafts, and a new submission.
      await a.tray.getByRole("button", { name: "Change answers" }).click();
      expect(await stored(a.page)).toEqual(["needs-you:ask-3"]);
      await a.chip("TON-3").click();
      expect([await field(a).inputValue(), await field(a).isEnabled()]).toEqual(["south", true]);
      state.reply = async (items) => items.map(({ issueId, askId }) => ({ issueId, askId, status: "sent", issue: done(three()[2]) }));
      await a.chip("Submit").click();
      await a.submit().click();
      await a.tray.waitFor({ state: "detached" });
      expect([a.posts.at(-1)[0].answer, new Set(a.ids).size, b.posts, a.errors, b.errors]).toEqual(["south", 2, [], [], []]);
      await context.close();
    }

    // ── Two tabs: each writes only what its person types, also when a question changes under them ──
    {
      const context = await browser.newContext();
      const state = { open: [issue(1, "Where?", []), issue(2, "Who?", [])] };
      const [a, b] = [await mount(context, script, state), await mount(context, script, state)];
      const field = (app) => app.tray.getByLabel("Your answer");
      await a.pill.click();
      await b.pill.click();
      await b.chip("TON-2").click();
      for (let i = 1; i <= 15; i++) await Promise.all([field(a).fill(`left ${i}`), field(b).fill(`right ${i}`)]);
      const drafts = await Promise.all(["ask-1", "ask-2"].map((id) => a.page.evaluate((key) => JSON.parse(localStorage.getItem(key)).otherText, `${PERSON}needs-you:${id}`)));
      expect(drafts).toEqual(["left 15", "right 15"]);

      // The first question is replaced. A answers the new one, then B hears about it and types nothing.
      state.open = [issue(1, "Which region?", [], "ask-new"), state.open[1]];
      await a.refresh();
      await a.tray.getByText("Which region?").waitFor();
      expect(await field(a).inputValue()).toBe("left 15");
      expect(await stored(a.page)).toEqual(["needs-you:ask-2"]); // a suggestion is not stored
      await field(a).fill("eu-west");
      await b.refresh();
      await b.chip("TON-1").click();
      await b.tray.getByText("Which region?").waitFor();
      expect(await field(b).inputValue()).toBe("eu-west");
      await a.page.reload();
      await a.pill.click();
      expect(await field(a).inputValue()).toBe("eu-west");
      expect([a.posts, b.posts, a.errors, b.errors]).toEqual([[], [], [], []]);
      await context.close();
    }
  } finally {
    await browser.close();
  }
}, 180_000);
