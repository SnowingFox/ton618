import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MarkdownPart } from "./Markdown";
import { closeEmphasis, streamCut } from "./stream-cut";
import { needsWholeParse, splitStreamParts } from "./stream-parts";

/* TON-389: a streaming message is drawn in parts and cut between words. Neither may show. */

const DOCS = [
  "One.\n\nTwo **bold** and `code`.\n\n## Head\ntext below\n\n- a\n- b\n\n- c\n\nAfter.",
  "Steps:\n1. First\n\n2. Second\n   with a line\n   - nested\n\n     more\n\n3. Third\n\nEnd.",
  "Text\n```js\nconst a = 1;\n\nconst b = 2;\n```\nright after\n\n    indented\n\n---\n\n> quote\n> two\n\nlast",
  "1. Run:\n   ```sh\n   make test\n\n   make lint\n   ```\n2. Ship.\n\n| a | b |\n| --- | --- |\n| 1 | [x](https://e.f) |\n\nDone.",
  "~~~\nraw\n~~~\n\n* [ ] open\n* [x] done\n\n第一段。\n\n第二段 **粗体**。",
];
const markup = (text: string) => renderToStaticMarkup(<MarkdownPart text={text} mode="full" />);

describe("parts of a streaming message", () => {
  test("drawn one after the other they are the whole document, wherever the stream is cut", () => {
    for (const doc of DOCS) {
      for (let end = streamCut(doc, 0, 1, true); ; end = streamCut(doc, end, end + 1, true)) {
        const text = doc.slice(0, end);
        const parts = splitStreamParts(text);
        expect(parts.every((part) => text.startsWith(part.text, part.start))).toBe(true);
        expect(parts.map((part) => markup(part.text)).join("\n")).toBe(markup(text).replace(/\n$/, ""));
        if (end === doc.length) break;
      }
    }
  });

  test("link definitions and footnotes keep the document in one piece", () => {
    expect(needsWholeParse("A [ref][1].\n\n[1]: https://e.f")).toBe(true);
    expect(needsWholeParse("A [link](https://e.f) and [x] y")).toBe(false);
  });
});

describe("where streamed text is cut", () => {
  const cuts = (text: string, done = false) => {
    const out: string[] = [];
    for (let from = 0; from < text.length; ) {
      const next = streamCut(text, from, from + 1, done);
      if (next === from) break;
      out.push(text.slice(from, next));
      from = next;
    }
    return out;
  };

  test("between words, and an unfinished last word waits", () => {
    expect(cuts("one two thr").join("")).toBe("one two ");
    expect(cuts("one two thr", true).join("")).toBe("one two thr");
    expect(cuts("one two three four").every((w) => !/\S\s+\S/.test(w))).toBe(true);
  });

  test("Chinese text has no spaces to wait for", () => {
    expect(cuts("搜索召回率提升了").length).toBeGreaterThan(5);
  });

  test("links and inline code come whole, and wait for their end", () => {
    expect(cuts("see [the import guide](https://e.f/x) now ")).toContain("[the import guide](https://e.f/x)");
    expect(cuts("see [the import gui").join("")).toBe("see ");
    expect(cuts("run `bun test packages` now ").some((c) => c.includes("`bun test packages`"))).toBe(true);
    expect(cuts("run `bun te").join("")).toBe("run ");
    expect(cuts("[no brackets left open here", true).join("")).toBe("[no brackets left open here");
  });

  test("a list marker never shows without its text, and table and code lines come whole", () => {
    expect(cuts("- ")).toEqual([]);
    expect(cuts("- first item ")[0]).toBe("- first");
    expect(cuts("| a | b |\n")).toEqual([]);
    expect(cuts("| a | b |\n| - | - |\n| c | d |\n")).toEqual(["| a | b |\n| - | - |\n", "| c | d |\n"]);
    expect(cuts("```ts\nconst a = 1;\nconst b")).toEqual(["```ts\n", "const a = 1;\n"]);
  });

  test("whatever the pieces, the whole text comes out once the stream is done", () => {
    for (const doc of DOCS) expect(cuts(doc, true).join("")).toBe(doc);
  });

  test("open bold and italic are closed behind the text only", () => {
    expect(closeEmphasis("a **bold")).toBe("a **bold**");
    expect(closeEmphasis("a *it and **both")).toBe("a *it and **both***");
    expect(closeEmphasis("2 * 3 and snake_case and `a*b`")).toBe("2 * 3 and snake_case and `a*b`");
    expect(closeEmphasis("**done** now")).toBe("**done** now");
    expect(closeEmphasis("- item")).toBe("- item");
  });
});
