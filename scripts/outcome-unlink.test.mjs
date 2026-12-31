import { expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium } from "./chat-motion-browser.mjs";

// TON-555: work that was linked beyond the plan can be unlinked on the outcome's page, after a question.
const NOW = "2026-12-21T10:00:00Z";
const thread = (id, code, title, costUsd, linked) => ({ kind: "thread", id, code, title, status: "idle", costUsd, lastActivityAt: NOW, via: "started", linked });
const LINKS = [
  thread("t1", "TH-11", "Cache dependencies", 12.4, undefined),
  thread("t2", "TH-12", "Try a larger runner", 31.05, true),
  { kind: "issue", id: "i1", code: "TON-7", title: "Shard the end-to-end tests", status: "in_progress" },
  { kind: "issue", id: "i2", code: "TON-8", title: "Look at flaky tests", status: "todo", linked: true },
];

export const outcomeWithLinks = (patch = {}) => ({
  id: "o1", code: "OC-1", captainId: "cap-1", captain: { id: "cap-1", title: "CI" }, title: "Faster CI", metric: "PR required-CI p90", unit: "min", direction: "lower",
  kind: "one_time", baseline: 9, target: 5, current: 7.9, status: "paused_budget", tasks: [], readings: [], links: LINKS, canManage: true, createdAt: NOW, updatedAt: NOW,
  budget: { oneTimeUsd: 40, totalUsd: 40, spentUsd: 43.45, leftUsd: 0, approved: true }, ...patch,
});

export async function openOutcome(browser, { script, css }, { outcome = outcomeWithLinks(), fail = false, width = 1024, dark = false } = {}) {
  const page = await browser.newPage({ viewport: { width, height: 760 } });
  page.setDefaultTimeout(4000);
  const posts = [], errors = [];
  let now = outcome;
  page.on("pageerror", (e) => errors.push(String(e)));
  await page.route("**/*", (route) => {
    const req = route.request(), { pathname } = new URL(req.url());
    if (pathname === "/") return route.fulfill({ contentType: "text/html", body: `<!doctype html><html class="${dark ? "dark" : ""}"><head><link rel="stylesheet" href="/app.css"></head><body class="bg-panel"><div id="root"></div><script type="module" src="/fixture.js"></script></body></html>` });
    if (pathname === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
    if (pathname === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (pathname === "/api/outcomes/o1/links") {
      const body = req.postDataJSON();
      posts.push(body);
      if (fail) return route.fulfill({ status: 503, json: { code: "unavailable", error: "The server is busy", message: "The server is busy" } });
      now = { ...now, links: now.links.filter((l) => l.id !== (body.thread ?? body.issue)) };
      return route.fulfill({ json: now });
    }
    if (pathname === "/api/outcomes/OC-1") return route.fulfill({ json: { outcome: now, readings: [], events: [] } });
    if (pathname === "/api/auth/me") return route.fulfill({ json: { userId: "owner", kind: "user", role: "owner", activeWorkspaceId: "team" } });
    return route.fulfill({ json: [] });
  });
  await page.goto("https://fixture.invalid/");
  await page.getByText("Threads and issues").waitFor();
  return { page, posts, errors };
}

test.skipIf(!hasChromium())("an outcome's page unlinks what is linked beyond the plan", async () => {
  const [script, css] = await Promise.all([buildFixture("packages/views/outcomes/__tests__/outcome-unlink.fixture.tsx"), buildAppCss()]);
  const browser = await chromium.launch();
  try {
    const { page, posts, errors } = await openOutcome(browser, { script, css });
    const button = (name) => page.getByRole("button", { name: `Unlink ${name}`, exact: true });
    // Work of the plan has none: it leaves with the plan's step.
    expect(await page.getByRole("button", { name: /^Unlink / }).evaluateAll((all) => all.map((b) => b.getAttribute("aria-label")))).toEqual(["Unlink TH-12", "Unlink TON-8"]);
    // The costs stand in one column, with and without the button.
    const right = async (cost) => { const box = await page.getByText(cost, { exact: true }).boundingBox(); return Math.round(box.x + box.width); };
    expect(await right("$12.40")).toBe(await right("$31.05"));
    // It asks first, and Cancel does nothing.
    await button("TH-12").click();
    await page.getByText("Unlink TH-12?").waitFor();
    await page.getByRole("button", { name: "Cancel" }).click();
    await page.getByText("Unlink TH-12?").waitFor({ state: "hidden" });
    expect(posts).toEqual([]);
    // By keyboard too.
    await button("TH-12").focus();
    await page.keyboard.press("Enter");
    await page.getByRole("button", { name: "Unlink", exact: true }).click();
    await button("TH-12").waitFor({ state: "detached" });
    await button("TON-8").click();
    await page.getByRole("button", { name: "Unlink", exact: true }).click();
    await button("TON-8").waitFor({ state: "detached" });
    expect(posts).toEqual([{ thread: "t2", unlink: true }, { issue: "i2", unlink: true }]);
    expect(await page.getByText("TH-11").count()).toBe(1);
    expect(errors).toEqual([]);

    // Refused: it stays, the question stays open, and the person reads why.
    const busy = await openOutcome(browser, { script, css }, { fail: true });
    await busy.page.getByRole("button", { name: "Unlink TH-12" }).click();
    await busy.page.getByRole("button", { name: "Unlink", exact: true }).click();
    await busy.page.getByText("The server is busy").waitFor();
    expect(await busy.page.getByText("Unlink TH-12?").isVisible()).toBe(true);

    // Whoever can't manage the outcome has no Unlink.
    const reader = await openOutcome(browser, { script, css }, { outcome: outcomeWithLinks({ canManage: false }) });
    expect(await reader.page.getByRole("button", { name: /^Unlink / }).count()).toBe(0);
  } finally {
    await browser.close();
  }
}, 180_000);
