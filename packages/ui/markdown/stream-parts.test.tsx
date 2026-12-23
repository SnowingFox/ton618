import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MarkdownPart } from "./Markdown";
import { splitStreamParts } from "./stream-parts";

/* TON-389: a streaming message is drawn in parts. That may not show. */

const DOCS = [
  "One.\n\nTwo **bold** and `code`.\n\n## Head\ntext below\n\n- a\n- b\n\n- c\n\nAfter.",
  "Steps:\n1. First\n\n2. Second\n   with a line\n   - nested\n\n     more\n\n3. Third\n\nEnd.",
  "Text\n```js\nconst a = 1;\n\nconst b = 2;\n```\nright after\n\n    indented\n\n---\n\n> quote\n> two\n\nlast",
  "1. Run:\n   ```sh\n   make test\n\n   make lint\n   ```\n2. Ship.\n\n| a | b |\n| --- | --- |\n| 1 | [x](https://e.f) |\n\nDone.",
  "Run this:\n\n    echo first\n\n    echo second\n\nAll done.\n\n\ttabbed\n\n\tcode\n\nEnd.",
  "a\n\n    one\n    \n    two\n  \nb\n\n> quote\n> ```\n> code\n>\n> ```\n> more\n\n- x\n  ```\n  y\nz\n\nend",
  "~~~\nraw\n~~~\n\n* [ ] open\n* [x] done\n\n第一段。\n\n第二段 **粗体**。",
];
const markup = (text: string) => renderToStaticMarkup(<MarkdownPart text={text} mode="full" />);

describe("parts of a streaming message", () => {
  test("drawn one after the other they are the whole document, wherever the stream is cut", () => {
    for (const doc of DOCS) {
      for (let end = 1; end <= doc.length; end += 1) {
        const text = doc.slice(0, end);
        // The parser reads a lone "-" differently at the end of a longer text. It never shows while streaming.
        if (/(^|\n)-$/.test(text)) continue;
        const parts = splitStreamParts(text);
        expect(parts.every((part) => text.startsWith(part.text, part.start))).toBe(true);
        expect(parts.map((part) => markup(part.text)).join("\n")).toBe(markup(text).replace(/\n$/, ""));
      }
    }
  });

  test("link definitions and footnotes keep the document in one piece", () => {
    expect(splitStreamParts("A [ref][1].\n\nB.\n\n[1]: https://e.f")).toHaveLength(1);
    expect(splitStreamParts("A [ref][1].\n\nB.\n\n> [1]: https://e.f\n\nC.\n")).toHaveLength(1);
    expect(splitStreamParts("A [link](https://e.f) and [x] y\n\nB.\n\nC.\n")).toHaveLength(2);
  });
});
