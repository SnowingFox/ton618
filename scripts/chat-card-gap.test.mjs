import { expect, test } from "bun:test";
import { chromium } from "playwright";
import { appStylesheet } from "./app-stylesheet.mjs";
import { buildFixture, hasChromium } from "./chat-motion-browser.mjs";

// TON-380: cards outdent by 8px to line their text up with a normal thread's prose. In a captain
// chat that ate the whole gap to the avatar. Real components, real CSS, real Chromium.

const FIXTURE = "packages/views/thread/__tests__/chat-card-gap.fixture.tsx";
const SOURCES = [
  FIXTURE,
  "packages/ui/components/glass/collapsible-step.tsx",
  "packages/ui/components/glass/tool-call-card.tsx",
  "packages/views/thread/bypass-permission-notice.tsx",
  "packages/views/thread/llm-error-notice.tsx",
  "packages/views/thread/machine-turn-status.tsx",
  "packages/views/thread/plan-card.tsx",
  "packages/views/thread/route-error-notice.tsx",
  "packages/views/workstreams/chat-presentation.tsx",
  "packages/views/workstreams/workstream-message-row.tsx",
];
const CARDS = {
  route: "route-error-notice",
  "managed-gateway": "llm-error-notice",
  "user-gateway": "llm-error-notice",
  bypass: "bypass-permission-notice",
  machine: "machine-failure",
  plan: "plan-card",
  tool: "tool-call-card",
  steps: "collapsible-step-panel",
};

/** Edges of each card against its content cell, and its distance from the avatar in a chat. */
const measure = (page, column) =>
  page.evaluate(([name, cards]) => Object.fromEntries(Object.entries(cards).map(([card, slot]) => {
    const row = document.querySelector(`[data-testid="${name}"] [data-card="${card}"]`);
    const el = row.querySelector(`[data-slot="${slot}"]`);
    const box = el.getBoundingClientRect();
    const chat = row.querySelector('[data-slot="chat-captain"]');
    const frame = chat ? chat.lastElementChild : row.firstElementChild;
    const cell = frame.getBoundingClientRect();
    const pad = parseFloat(getComputedStyle(frame).paddingLeft);
    const text = el.querySelector('[data-slot="step-row"]');
    return [card, {
      ...(chat && { avatar: box.left - chat.children[1].getBoundingClientRect().right }),
      left: box.left - (cell.left + pad),
      right: cell.right - pad - box.right,
      ...(text && { text: text.getBoundingClientRect().left - (cell.left + pad) }),
    }];
  })), [column, CARDS]);

test.skipIf(!hasChromium())("cards keep the avatar gap in a captain chat and their outdent in a thread", async () => {
  const [script, css, browser] = await Promise.all([buildFixture(FIXTURE), appStylesheet(SOURCES), chromium.launch()]);
  try {
    for (const width of [1440, 390]) {
      const page = await browser.newPage({ viewport: { width, height: 900 }, reducedMotion: "reduce" });
      await page.route("**/*", (route) => {
        const { pathname } = new URL(route.request().url());
        if (pathname === "/") {
          return route.fulfill({
            contentType: "text/html",
            body: '<!doctype html><link rel="stylesheet" href="/app.css"><body class="bg-panel"><div id="root"></div><script type="module" src="/fixture.js"></script>',
          });
        }
        if (pathname === "/app.css") return route.fulfill({ contentType: "text/css", body: css });
        if (pathname === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
        return route.fulfill({ json: [] });
      });
      await page.goto("https://fixture.invalid/");
      await page.locator('[data-testid="thread"] [data-slot="step-row"]').waitFor();

      const every = (value) => Object.fromEntries(Object.keys(CARDS).map((card) => [card, card === "steps" ? { ...value, text: 0 } : value]));
      expect(await measure(page, "chat")).toEqual(every({ avatar: 8, left: 0, right: 0 }));
      expect(await measure(page, "thread")).toEqual(every({ left: -8, right: -8 }));
      expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBe(0);
      await page.close();
    }
  } finally {
    await browser.close();
  }
}, 30_000);
