import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { Markdown, getMarkdownParseCount } from "./Markdown";
import { STREAM_FADE_WINDOW_MS, advanceStreamFade } from "./stream-fade";

/*
 * TON-335: freshly streamed text fades in briefly (150ms `.sd-fade-in` spans, one per short
 * window), not character by character, and finished text renders exactly as before.
 */

describe("stream fade windows", () => {
  test("a block that just mounted starts without windows (it fades in as a whole)", () => {
    const s = advanceStreamFade(null, 0, 40, 1_000);
    expect(s.marks).toEqual([]);
  });

  test("new text opens a window at the old length, at most one per window length", () => {
    let s = advanceStreamFade(null, 0, 40, 1_000);
    s = advanceStreamFade(s, 0, 52, 1_010);
    expect(s.marks).toEqual([40]);
    // Within the same window, the marks keep their identity (no extra re-parse trigger)
    const same = advanceStreamFade(s, 0, 60, 1_050);
    expect(same.marks).toBe(s.marks);
    const later = advanceStreamFade(same, 0, 75, 1_010 + STREAM_FADE_WINDOW_MS);
    expect(later.marks).toEqual([40, 60]);
  });

  test("a repeated render with the same length changes nothing; a new block resets", () => {
    const s = advanceStreamFade(advanceStreamFade(null, 0, 10, 0), 0, 20, 5);
    expect(advanceStreamFade(s, 0, 20, 9_999)).toBe(s);
    expect(advanceStreamFade(s, 1, 5, 10).marks).toEqual([]);
  });
});

describe("Markdown fade spans", () => {
  test("only text after the first mark is wrapped; earlier text renders plain", () => {
    const html = renderToStaticMarkup(<Markdown mode="full" fadeMarks={[6]}>{"Hello world, again"}</Markdown>);
    expect(html).toContain("Hello ");
    expect(html).toMatch(/<span class="sd-fade-in">world, again<\/span>/);
    expect(html.indexOf("Hello")).toBeLessThan(html.indexOf("sd-fade-in"));
  });

  test("each window gets its own span, and code and links are never split", () => {
    const html = renderToStaticMarkup(
      <Markdown mode="full" fadeMarks={[0, 10]}>{"Run `bun test` and see https://example.com now"}</Markdown>,
    );
    expect((html.match(/sd-fade-in/g) ?? []).length).toBeGreaterThanOrEqual(2);
    expect(html).toContain("bun test</code>");
    expect(html).not.toMatch(/<code[^>]*>[^<]*<span class="sd-fade-in"/);
  });

  test("without marks (finished text) the output is unchanged and still parse-cached", () => {
    const doc = "A finished reply with **bold** text.";
    const plain = renderToStaticMarkup(<Markdown mode="full">{doc}</Markdown>);
    expect(plain).not.toContain("sd-fade-in");
    const before = getMarkdownParseCount();
    renderToStaticMarkup(<Markdown mode="full" fadeMarks={[]}>{doc}</Markdown>);
    expect(getMarkdownParseCount() - before).toBe(0);
  });
});
