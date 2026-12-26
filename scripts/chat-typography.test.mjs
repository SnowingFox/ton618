import { expect, test } from "bun:test";
import { chromium } from "playwright";
import { buildAppCss, buildFixture, hasChromium, mountChat, text, turn } from "./chat-motion-browser.mjs";

// Use the real transcript and compiled utilities: a class on a caller can silently replace
// the type scale, and a valid-looking text-autospace declaration can be ignored by a browser.
test.skipIf(!hasChromium())("messages use the reading measure without changing text or narrowing tables", async () => {
  const [script, css, browser] = await Promise.all([buildFixture(), buildAppCss(), chromium.launch()]);
  const prompt = "第12行CSV数据";
  const paragraph = "The preview checks each row before import. ".repeat(6).trim();
  const fields = Array.from({ length: 10 }, (_, i) => `column-${i}-value`);
  const table = [fields, fields.map(() => "---"), fields].map((cells) => `| ${cells.join(" | ")} |`).join("\n");
  const reply = `## Import\n\n${paragraph}\n\n\`UTF-8\` and \`这是一个需要自动折行的长文件名称示例\`\n\n${table}`;
  try {
    for (const width of [1440, 390]) {
      const page = await mountChat(browser, { script, css, width, reducedMotion: "reduce" });
      await page.evaluate(([t, block]) => window.fixture.hydrate([t], [block]), [turn("a", prompt), text("a", 1, reply)]);
      const answer = page.locator('[data-slot="chat-answer"] .markdown-content');
      await answer.waitFor();
      const result = await answer.evaluate((frame) => {
        const question = document.querySelector('[data-slot="user-message"] p');
        const p = frame.querySelector("p");
        const [short, long] = frame.querySelectorAll("code");
        const metrics = (el) => [getComputedStyle(el).fontSize, getComputedStyle(el).lineHeight];
        return {
          question: question.textContent, promptType: metrics(question), answerType: metrics(p),
          prose: p.clientWidth, table: frame.querySelector('[data-slot="table-scroll"]').clientWidth,
          wraps: [short, long].map((code) => getComputedStyle(code).whiteSpace !== "nowrap"),
          fits: frame.scrollWidth <= frame.clientWidth + 1,
          spacing: CSS.supports("text-autospace", "normal") && [getComputedStyle(p).textAutospace, getComputedStyle(short).textAutospace],
        };
      });
      expect(result.question).toBe(prompt);
      expect(result.promptType).toEqual(result.answerType);
      expect(result.answerType).toEqual(width === 390 ? ["14px", "22.4px"] : ["15px", "24px"]);
      expect(result.wraps).toEqual([false, true]);
      expect(result.fits).toBe(true);
      if (result.spacing) expect(result.spacing).toEqual(["normal", "no-autospace"]);
      if (width === 1440) {
        expect(result.prose).toBe(630);
        expect(result.table).toBeGreaterThan(result.prose);
      }
      await page.close();
    }
  } finally {
    await browser.close();
  }
}, 30_000);
