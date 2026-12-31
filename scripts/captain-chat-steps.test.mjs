// What a captain chat shows of its work, and how text looks in a thread (TON-620). Real transcript, CSS and Chromium.
import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium, iso, mountChat, shell, text, turn } from "./chat-motion-browser.mjs";

let browser, script, css;
beforeAll(async () => {
  if (!hasChromium()) return;
  [script, css, browser] = await Promise.all([buildFixture(), buildAppCss(), chromium.launch()]);
}, 180_000);
afterAll(() => browser?.close());

const agentCall = (id, status) => ({
  id: `call-${id}`, callId: id, turnId: "t1", seq: 3, kind: "tool_call", toolName: "Task", category: "subagent", toolKind: "other",
  input: { description: "Read the checkout code", prompt: "Read it" }, output: status === "completed" ? "Read 12 files" : undefined, status,
  startedAt: iso(9000), createdAt: iso(9000), updatedAt: iso(2000), completedAt: status === "completed" ? iso(2000) : undefined,
});
const agentTask = (id, status, more = {}) => ({
  id: `task-${id}`, turnId: "t1", seq: 4, kind: "task", createdAt: iso(9000), updatedAt: iso(2000),
  task: { taskId: id, kind: "subagent", title: "Read the checkout code", status, startedAt: iso(9000), completedAt: status === "completed" ? iso(2000) : undefined, ...more },
});
const running = { status: "running", completedAt: undefined, startedAt: iso(10_000) };
const open = async (turnPatch, blocks, { thread = false, dark = false, width = 1440 } = {}) => {
  const page = await mountChat(browser, { script, css, width, reducedMotion: "reduce" });
  if (dark) await page.evaluate(() => document.documentElement.classList.add("dark"));
  await page.evaluate(([thread, t, blocks]) => {
    if (thread) window.fixture.asCrewThread();
    window.fixture.hydrate([t], blocks, t.status === "running" ? t.id : undefined);
  }, [thread, turn("t1", "Look at the checkout", turnPatch), blocks]);
  return page;
};
const styleOf = (locator) => locator.evaluate((el) => { const c = getComputedStyle(el); return { size: c.fontSize, line: c.lineHeight, weight: c.fontWeight, smooth: c.webkitFontSmoothing }; });

describe.skipIf(!hasChromium())("a captain chat", () => {
  test("text between steps has the size of the answer; a thread keeps its own", async () => {
    const blocks = [shell("t1", 1, "ls"), text("t1", 2, "先看一下现在的实现。\n\n- one\n- two"), shell("t1", 3, "rg x", "running")];
    const page = await open(running, blocks);
    await page.locator('[data-slot="chat-working-live"] + button, [aria-label^="Ran"], [aria-label^="Running"]').first().click();
    const step = page.locator('[data-slot="step-text"]');
    await step.waitFor();
    const answer = await mountChat(browser, { script, css, reducedMotion: "reduce" });
    await answer.evaluate(([t, b]) => window.fixture.hydrate([t], b), [turn("t1", "Hi"), [text("t1", 1, "Answer\n\n- one")]]);
    for (const tag of ["p", "li"]) {
      const inStep = await styleOf(step.locator(tag).first());
      expect(inStep).toMatchObject({ size: "12.5px", line: "19.375px" });
      expect(inStep).toEqual(await styleOf(answer.locator(`[data-slot="chat-answer"] ${tag}`).first()));
    }
    await Promise.all([page.close(), answer.close()]);
  }, 30_000);

  test("running subagents get no row of their own; the live line stays, with a first answer too", async () => {
    for (const said of [[], [text("t1", 1, "Two of them look into it.")]]) {
      const page = await open(running, [...said, agentCall("a1", "running"), agentTask("a1", "running")]);
      const live = page.locator('[data-slot="chat-working-live"]');
      await live.waitFor();
      expect(await live.innerText()).toContain("Working");
      expect(await page.locator('[data-slot="chat-crew-activity"], [data-slot="subagent-group"]').count()).toBe(0);
      expect(await page.locator("body").innerText()).not.toContain("1 running");
      await page.close();
    }
  }, 30_000);

  test("a finished turn lists its subagents in the trace, once each, also those without a call", async () => {
    const page = await open({}, [agentCall("a1", "completed"), agentTask("a1", "completed"), { ...agentTask("a2", "completed", { title: "Check the tests" }), seq: 5 }, text("t1", 6, "Done.")]);
    await page.getByText("Done.").hover();
    await page.getByRole("button", { name: "More message actions" }).last().click();
    await page.getByText("View trace").click();
    await page.getByRole("dialog").getByRole("button", { name: /subagents/ }).click();
    const rows = page.locator('[data-slot="subagent-step-row"]');
    await rows.first().waitFor();
    expect((await rows.allInnerTexts()).map((s) => s.replace(/\s+/g, " ").trim())).toEqual(["Ran subagent Read the checkout code", "Ran subagent Check the tests"]);
    await rows.first().click();
    await page.getByRole("dialog").waitFor({ state: "detached" }); // it opens beside the chat
    await page.close();
  }, 30_000);
});

describe.skipIf(!hasChromium())("subagents in the trace", () => {
  const traceOf = async (turnPatch, blocks) => {
    const page = await open(turnPatch, [...blocks, text("t1", 9, "That is all.")]);
    await page.getByText("That is all.").hover();
    await page.getByRole("button", { name: "More message actions" }).last().click();
    await page.getByText("View trace").click();
    const dialog = page.getByRole("dialog");
    await dialog.waitFor();
    const rows = dialog.locator('[data-slot="subagent-step-row"]');
    // Behind a header ("Ran 1 subagent") that says how many there are.
    if (!(await rows.first().isVisible())) await dialog.getByRole("button", { name: /\d+ subagents?/ }).click();
    await rows.first().waitFor();
    const texts = (await rows.allInnerTexts()).map((s) => s.replace(/\s+/g, " ").trim());
    await page.close();
    return texts;
  };

  test("a failed one says so, and one that never reported its end doesn't run for good", async () => {
    const [failed, cut] = await Promise.all([
      traceOf({}, [{ ...agentCall("a1", "error"), error: "No access" }, agentTask("a1", "error", { error: "No access" })]),
      traceOf({ status: "cancelled" }, [agentTask("a1", "running")]),
    ]);
    expect(failed).toEqual(["Ran subagent Read the checkout code error"]);
    expect(cut).toEqual(["Ran subagent Read the checkout code stopped"]);
  }, 30_000);

  test("one that is stored by its call and by its own id is listed once", async () => {
    const call = { ...agentCall("toolu_1", "completed"), output: "Launched. agentId: abcd1234" };
    const own = { ...agentTask("abcd1234", "completed"), seq: 5 };
    expect(await traceOf({}, [call, agentTask("toolu_1", "completed"), own])).toEqual(["Ran subagent Read the checkout code"]);
  }, 30_000);

  test("after a message added during the turn, the live line still says Working while they run", async () => {
    const steer = { id: "s1", turnId: "t1", seq: 5, kind: "steer", steerId: "st1", text: "And the tests", status: "delivered", senderUserId: "u-me", createdAt: iso(3000), updatedAt: iso(3000) };
    const page = await open(running, [agentCall("a1", "running"), agentTask("a1", "running"), steer]);
    const live = page.locator('[data-slot="chat-working-live"]');
    await live.waitFor();
    expect(await live.innerText()).toContain("Working");
    await page.close();
  }, 30_000);
});

describe.skipIf(!hasChromium())("text in a thread", () => {
  // TON-620: people read messages and answers. TON-634: the lines about the work look as they did before.
  const thinking = (seq, more) => ({ id: `th-${seq}`, turnId: "t1", seq, kind: "thinking", content: "The retry makes a new key.", createdAt: iso(5000), updatedAt: iso(4000), ...more });
  const work = [thinking(1, { durationMs: 4000 }), shell("t1", 2, "ls"), shell("t1", 3, "rg key"), text("t1", 4, "先查一下。The retry path."), shell("t1", 5, "cat a"), shell("t1", 6, "cat b")];
  const answer = text("t1", 9, "已经查清了。The fix keeps one key.\n\n```ts\nconst a = 1\n```");
  const plan = { id: "pl-8", turnId: "t1", seq: 7, kind: "plan", planId: "p1", title: "Retry key", markdown: "先写测试。Then keep one key.", status: "approved", createdAt: iso(1500), updatedAt: iso(1500) };
  const row = (page, find) => page.locator('[data-slot="collapsible-step-trigger"]', { hasText: find }).first();
  const label = (at) => at.locator('[data-slot="collapsible-step-action"], [data-slot="text-shimmer"]').first();

  const look = async (options) => {
    const [live, done] = await Promise.all([open(running, [...work, thinking(7, { streaming: true })], options), open({}, [...work, plan, answer], options)]);
    if (options.thread) {
      const verb = '[data-slot="work-group-trigger"]';
      await Promise.all([live.locator(verb).click(), done.locator(verb).click()]);
      await row(done, /^Ran\s*2/).click();
      await row(done, "Plan approved").click();
      await Promise.all([row(done, "Thought").waitFor(), done.getByText("先写测试").waitFor()]);
    }
    const at = {
      ...(options.thread && {
        message: done.locator('[data-slot="user-message"] p'), between: done.locator('[data-slot="step-text"] p'), plan: done.locator(".markdown-content p", { hasText: "先写测试" }), approved: label(row(done, "Plan approved")),
        working: live.locator('[data-slot="work-group-verb"]'), tokens: live.locator('[data-slot="work-group-tokens"]'), thinking: label(row(live, "Thinking")),
        worked: done.locator('[data-slot="work-group-header"]').getByText("Worked"), duration: done.locator('[data-slot="work-group-duration"]'),
        ran: label(row(done, /^Ran\s*2/)), command: label(row(done, /^Ran\s*ls/)), thought: label(row(done, "Thought")),
      }),
      answer: done.locator(".markdown-content p", { hasText: "已经查清了" }), code: done.locator(".markdown-content pre"),
    };
    const out = Object.fromEntries(await Promise.all(Object.entries(at).map(async ([name, place]) => [name, await styleOf(place.first())])));
    await Promise.all([live.close(), done.close()]);
    return out;
  };
  const smoothing = (styles) => Object.fromEntries(Object.entries(styles).map(([name, s]) => [name, s.smooth]));

  test("messages and the agent's text keep the system's smoothing; the lines about its work stay light", async () => {
    const [light, dark, chat] = await Promise.all([look({ thread: true }), look({ thread: true, dark: true }), look({})]);
    const { message, between, plan: planned, answer: said, ...around } = smoothing(light);
    expect({ message, between, planned, said }).toEqual({ message: "auto", between: "auto", planned: "auto", said: "auto" });
    expect(around).toEqual(Object.fromEntries(["working", "tokens", "thinking", "worked", "duration", "ran", "command", "thought", "approved", "code"].map((name) => [name, "antialiased"])));
    for (const styles of [dark, chat]) expect(new Set(Object.values(smoothing(styles)))).toEqual(new Set(["antialiased"]));
    for (const { answer: a } of [light, dark, chat]) expect(a.weight).toBe("400"); // above that, Chinese jumps to Medium
  }, 30_000);
});
