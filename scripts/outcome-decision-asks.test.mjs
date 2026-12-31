import { expect, test } from "bun:test";
import { existsSync } from "node:fs";
import { resolve } from "node:path";
import { chromium } from "playwright";

// TON-341 review (TH-2784) in a real browser with fixture data only:
// M1 Tab reaches each card's choices and keys act on the focused card, while the thread dock
//    keeps its body shortcuts; M2 Enter during IME composition never posts a decision;
// M3 a failed Complete never later reads "Completed"; L1 a Decline note never rides an approval.
const NOW = "2026-12-21T10:00:00Z";

function outcome(id, code, patch = {}, budget = {}) {
  return {
    id,
    code,
    captainId: "cap-1",
    captain: { id: "cap-1", title: "outcomes" },
    title: `Outcome ${code}`,
    metric: "open items",
    direction: "lower",
    kind: "one_time",
    target: 3,
    current: 19,
    status: "awaiting_approval",
    budget: { oneTimeUsd: 0, totalUsd: 0, spentUsd: 0, leftUsd: 0, approved: false, ...budget },
    tasks: [],
    readings: [],
    links: [],
    canManage: true,
    createdAt: NOW,
    updatedAt: NOW,
    ...patch,
  };
}

const budgetAsk = (id, amount) => ({
  id,
  oneTimeUsd: amount,
  reason: "one cheap step",
  requestedByName: "outcomes",
  requestedAt: NOW,
});

async function build() {
  const entry = resolve(import.meta.dir, "../packages/views/outcomes/__tests__/outcome-decision-asks.fixture.tsx");
  const out = await Bun.build({
    entrypoints: [entry],
    target: "browser",
    format: "esm",
    define: { "process.env.NODE_ENV": '"production"' },
  });
  if (!out.success) throw new AggregateError(out.logs);
  return out.outputs.find((file) => file.path.endsWith(".js")).text();
}

async function mount(browser, script, state, hash = "") {
  const page = await browser.newPage();
  page.setDefaultTimeout(4000);
  const posts = [];
  await page.route("**/*", async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    if (url.pathname === "/") {
      return route.fulfill({ contentType: "text/html", body: '<div id="root"></div><script type="module" src="/fixture.js"></script>' });
    }
    if (url.pathname === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    const m = url.pathname.match(/^\/api\/outcomes\/([^/]+)(?:\/(.+))?$/);
    if (m) {
      const [, ref, rest] = m;
      const o = state.outcomes.find((x) => x.code === ref || x.id === ref);
      if (!rest && req.method() === "GET") return route.fulfill({ json: { outcome: o, readings: [], events: [] } });
      posts.push({ path: url.pathname, body: req.postDataJSON() });
      const reply = state.reply?.(rest, o, req.postDataJSON());
      if (reply) return route.fulfill(reply);
      return route.fulfill({ json: o });
    }
    if (url.pathname.endsWith("/answer")) {
      posts.push({ path: url.pathname, body: req.postDataJSON() });
      return route.fulfill({ status: 204, body: "" });
    }
    if (url.pathname === "/api/auth/me") return route.fulfill({ json: { userId: "owner", kind: "user", role: "owner", activeWorkspaceId: "team" } });
    return route.fulfill({ json: [] });
  });
  await page.goto(`https://fixture.invalid/${hash}`);
  await page.locator('[data-slot="outcome-ask"]').first().waitFor();
  return { page, posts };
}

const waitFor = async (page, fn, tries = 40) => {
  for (let i = 0; i < tries && !fn(); i++) await page.waitForTimeout(50);
};

test.skipIf(!existsSync(chromium.executablePath()))(
  "outcome decision cards: keyboard per card, IME, failed Complete, per-choice notes",
  async () => {
    const script = await build();
    const browser = await chromium.launch();
    try {
      // ── M1: two cards (budget + completion), Tab and keys stay with the focused card ──
      {
        const state = {
          outcomes: [
            outcome("o1", "OC-1", {}, { pendingRequest: budgetAsk("r1", 5) }),
            outcome("o2", "OC-2", { status: "running", pendingCompletion: { summary: "Target met.", at: NOW } }, { approved: true }),
          ],
        };
        const { page, posts } = await mount(browser, script, state);
        await page.locator('section[data-outcome="OC-2"] [data-slot="outcome-ask"]').waitFor();
        const lists = page.getByRole("listbox");
        expect(await lists.count()).toBe(2);
        // Tab from the button before the cards lands on the first card's choices, then the second's.
        await page.getByRole("button", { name: "Before", exact: true }).focus();
        await page.keyboard.press("Tab");
        expect(await page.evaluate(() => document.activeElement?.getAttribute("role"))).toBe("listbox");
        expect(await page.evaluate(() => document.activeElement?.closest("section")?.dataset.outcome)).toBe("OC-1");
        await page.keyboard.press("Tab");
        expect(await page.evaluate(() => document.activeElement?.closest("section")?.dataset.outcome)).toBe("OC-2");
        // Focus shows on the list (visible ring) and a highlighted row.
        expect(await page.evaluate(() => document.activeElement?.getAttribute("aria-activedescendant"))).toBeTruthy();
        // Number keys act on the focused (first) card, not the last mounted one.
        await page.keyboard.press("Shift+Tab");
        await page.keyboard.press("2");
        await page.locator('section[data-outcome="OC-1"] [data-slot="outcome-ask-editor"]').waitFor();
        expect(await page.locator('section[data-outcome="OC-2"] [data-slot="outcome-ask-editor"]').count()).toBe(0);
        expect(posts).toHaveLength(0);
        // Escape leaves the editor; Enter on the second card's highlighted row picks it there.
        await page.keyboard.press("Escape");
        await page.locator('section[data-outcome="OC-2"] [role="listbox"]').focus();
        await page.keyboard.press("ArrowDown");
        await page.keyboard.press("Enter");
        await waitFor(page, () => posts.length > 0);
        expect(posts.map((p) => p.path)).toEqual(["/api/outcomes/o2/resume"]);
        // Keys on the page body do nothing to the inline cards.
        await page.evaluate(() => document.activeElement?.blur());
        await page.keyboard.press("1");
        await page.waitForTimeout(150);
        expect(posts).toHaveLength(1);
        await page.close();
      }

      // ── M1 (dock): the thread dock keeps its body shortcuts while inline cards are mounted ──
      {
        const state = { outcomes: [outcome("o1", "OC-1", {}, { pendingRequest: budgetAsk("r1", 5) }), outcome("o2", "OC-2", { status: "running" }, { approved: true })] };
        const { page, posts } = await mount(browser, script, state, "#dock");
        await page.locator('[data-slot="fixture-dock"] [role="listbox"]').waitFor();
        await page.evaluate(() => document.activeElement?.blur());
        await page.keyboard.press("2");
        await waitFor(page, () => posts.length > 0);
        expect(posts).toEqual([{ path: "/api/threads/th-1/questions/dock-q/answer", body: { answers: { q1: "Local disk" } } }]);
        expect(await page.locator('[data-slot="outcome-ask-editor"]').count()).toBe(0);
        await page.close();
      }

      // ── Issue ask card (same QuestionCard): tabbable, keys answer only when focused ──
      {
        const state = { outcomes: [outcome("o1", "OC-1", { status: "running" }, { approved: true }), outcome("o2", "OC-2", { status: "running" }, { approved: true })] };
        const page = await browser.newPage();
        page.setDefaultTimeout(4000);
        const posts = [];
        await page.route("**/*", async (route) => {
          const url = new URL(route.request().url());
          if (url.pathname === "/") return route.fulfill({ contentType: "text/html", body: '<div id="root"></div><script type="module" src="/fixture.js"></script>' });
          if (url.pathname === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
          const m = url.pathname.match(/^\/api\/outcomes\/([^/]+)$/);
          if (m) return route.fulfill({ json: { outcome: state.outcomes.find((o) => o.code === m[1]), readings: [], events: [] } });
          if (url.pathname === "/api/issues/iss-1/answer") {
            posts.push(route.request().postDataJSON());
            return route.fulfill({ json: { id: "iss-1", code: "TON-1", status: "in_progress" } });
          }
          return route.fulfill({ json: [] });
        });
        await page.goto("https://fixture.invalid/#issue");
        const list = page.locator('section[data-outcome="issue"] [role="listbox"]');
        await list.waitFor();
        await page.keyboard.press("2");
        await page.waitForTimeout(150);
        expect(posts).toHaveLength(0);
        // The issue card sits after the fixture's buttons: Tab from the last one enters its choices.
        await page.getByRole("button", { name: "Toggle dock", exact: true }).focus();
        await page.keyboard.press("Tab");
        expect(await page.evaluate(() => document.activeElement?.closest("section")?.dataset.outcome)).toBe("issue");
        await page.keyboard.press("2");
        await waitFor(page, () => posts.length > 0);
        expect(posts).toEqual([{ askId: "ask-1", answer: "Local" }]);
        // Skip gives up on the question (TON-358): the button only, never a stray Escape.
        await page.reload();
        await list.waitFor();
        await list.focus();
        await page.keyboard.press("Escape");
        await page.waitForTimeout(150);
        expect(posts).toHaveLength(1);
        await page.locator('section[data-outcome="issue"]').getByRole("button", { name: "Skip", exact: true }).click();
        await waitFor(page, () => posts.length > 1);
        expect(posts[1]).toEqual({ askId: "ask-1", skipped: true });
        await page.close();
      }

      // ── M2: Enter while an IME composes never posts; a deliberate Enter posts once ──
      {
        const state = { outcomes: [outcome("o1", "OC-1", {}, { pendingRequest: budgetAsk("r1", 5) }), outcome("o2", "OC-2", { status: "running" }, { approved: true })] };
        const { page, posts } = await mount(browser, script, state);
        const card = page.locator('section[data-outcome="OC-1"]');
        const compose = (locator) =>
          locator.evaluate((el) => {
            el.dispatchEvent(new CompositionEvent("compositionstart", { bubbles: true }));
            el.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", keyCode: 229, bubbles: true, cancelable: true, isComposing: true }));
            el.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", keyCode: 13, bubbles: true, cancelable: true, isComposing: true }));
            el.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", keyCode: 229, bubbles: true, cancelable: true, isComposing: true }));
          });
        await card.getByText("Change amount", { exact: true }).click();
        const amount = card.locator('[data-slot="budget-inline-input"]');
        await amount.fill("4");
        await compose(amount);
        await card.getByText("Add a note", { exact: true }).click();
        const note = card.locator('[data-slot="budget-note"]');
        await note.fill("先试一下");
        await compose(note);
        await page.waitForTimeout(200);
        expect(posts).toHaveLength(0);
        expect(await card.locator('[data-slot="outcome-ask-editor"]').count()).toBe(1);
        await note.evaluate((el) => el.dispatchEvent(new CompositionEvent("compositionend", { bubbles: true })));
        await note.press("Enter");
        await waitFor(page, () => posts.length > 0);
        await page.waitForTimeout(150);
        expect(posts).toEqual([{ path: "/api/outcomes/o1/budget/decide", body: { approve: true, requestId: "r1", oneTimeUsd: 4, note: "先试一下" } }]);
        await page.close();
      }

      // ── M2 (decline note) + L1: a Decline note never rides an approval, and vice versa ──
      {
        const state = { outcomes: [outcome("o1", "OC-1", {}, { pendingRequest: budgetAsk("r1", 5) }), outcome("o2", "OC-2", { status: "running" }, { approved: true })] };
        const { page, posts } = await mount(browser, script, state);
        const card = page.locator('section[data-outcome="OC-1"]');
        await card.getByText("Decline", { exact: true }).click();
        const note = card.locator('[data-slot="budget-note"]');
        await note.fill("不行");
        await note.evaluate((el) => {
          el.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", keyCode: 229, bubbles: true, cancelable: true, isComposing: true }));
        });
        await page.waitForTimeout(150);
        expect(posts).toHaveLength(0);
        await card.getByText("Change amount", { exact: true }).click();
        expect(await card.locator('[data-slot="budget-note"]').count()).toBe(0);
        await card.locator('[data-slot="budget-inline-input"]').fill("3");
        await card.locator('[data-slot="outcome-ask-confirm"]').click();
        await waitFor(page, () => posts.length > 0);
        expect(posts).toEqual([{ path: "/api/outcomes/o1/budget/decide", body: { approve: true, requestId: "r1", oneTimeUsd: 3 } }]);
        await page.close();
      }

      // ── M3: Complete fails with 409; a later refresh never shows "Completed" ──
      {
        const state = {
          outcomes: [
            outcome("o1", "OC-1", { status: "running" }, { approved: true }),
            outcome("o2", "OC-2", { status: "met_monitoring", pendingCompletion: { summary: "Target met.", at: NOW } }, { approved: true }),
          ],
          reply: (rest) =>
            rest === "complete"
              ? { status: 409, json: { code: "conflict", error: "already decided", message: "already decided" } }
              : null,
        };
        const { page, posts } = await mount(browser, script, state);
        const card = page.locator('section[data-outcome="OC-2"]');
        await card.getByText("Complete", { exact: true }).click();
        await waitFor(page, () => posts.length > 0);
        // Someone else chose Keep monitoring meanwhile: the completion is gone, still monitoring.
        state.outcomes[1] = outcome("o2", "OC-2", { status: "met_monitoring" }, { approved: true });
        await page.getByRole("button", { name: "Refresh", exact: true }).click();
        await card.locator('[data-slot="outcome-ask"]').waitFor({ state: "detached" });
        await page.waitForTimeout(300);
        expect(await card.innerText()).not.toContain("Completed");
        expect(await card.locator('[data-slot="outcome-ask-resolved"]').count()).toBe(0);
        await page.close();
      }

      // ── New proof (TON-565): each choice answers the request that is on the card; a replaced one stays open ──
      for (const [label, approve, answer] of [["Approve", true, "Approved"], ["Keep current", false, "Kept the current proof"], ["Approve", true, null]]) {
        const waits = outcome("o2", "OC-2", { status: "running", pendingProof: { id: "pr-1", proof: "p90 of the last 14 days", requestedByName: "Nora", requestedAt: NOW } }, { approved: true });
        const state = {
          outcomes: [outcome("o1", "OC-1", { status: "running" }, { approved: true }), waits],
          reply: () => {
            if (!answer) return { status: 409, json: { code: "request_stale", error: "replaced", message: "replaced" } };
            state.outcomes[1] = outcome("o2", "OC-2", { status: "running" }, { approved: true });
            return null;
          },
        };
        const { page, posts } = await mount(browser, script, state);
        const card = page.locator('section[data-outcome="OC-2"]');
        await card.getByText("p90 of the last 14 days", { exact: true }).waitFor();
        await card.getByText(label, { exact: true }).click();
        await waitFor(page, () => posts.length > 0);
        expect(posts).toEqual([{ path: "/api/outcomes/o2/proof/decide", body: { requestId: "pr-1", approve } }]);
        if (answer) expect(await card.locator('[data-slot="outcome-ask-resolved"]').innerText()).toContain(answer);
        else {
          await page.waitForTimeout(300);
          expect(await card.locator('[data-slot="outcome-ask"]').count()).toBe(1);
          expect(await card.locator('[data-slot="outcome-ask-resolved"]').count()).toBe(0);
        }
        await page.close();
      }
    } finally {
      await browser.close();
    }
  },
  180_000,
);
