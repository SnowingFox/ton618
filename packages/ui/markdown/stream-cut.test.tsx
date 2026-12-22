import { describe, expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import { MarkdownPart } from "./Markdown";
import { CodeScan } from "./stream-code";
import { closeOpenMarks, pieceEnd, readyTo, type StreamWait } from "./stream-cut";
import { splitStreamParts } from "./stream-parts";

/* TON-389: what of a streaming text is shown, in which pieces, and that code is never changed. */

const ready = (text: string, wait: StreamWait = "whole") => text.slice(0, readyTo(text, 0, wait));
const closing = (text: string, next = "") => closeOpenMarks(text, next);

describe("what of a streaming text can be shown", () => {
  test("whole words, and after the deadline also the letters of an unfinished one", () => {
    expect(ready("one two thr")).toBe("one two");
    expect(ready("one two thr", "letters")).toBe("one two thr");
    expect(ready("one two thr", "late")).toBe("one two thr");
    expect(ready("one two thr", "done")).toBe("one two thr");
  });

  test("text without spaces never waits for the end of a word", () => {
    for (const text of ["搜索召回率提升", "次の文章です", "ระบบจะบันทึก", "The file is packages/views/thr", "See https://example.com/a/b?c", "Hash 0123456789abcdef01234567"]) expect(ready(text)).toBe(text);
  });

  test("links and inline code wait for their end, and never show their address", () => {
    expect(ready("see [the import gui")).toBe("see");
    expect(ready("see [the import gui", "late")).toBe("see [the import gui");
    const link = "see [the guide](https://e";
    expect(ready(link) + closing(ready(link), "](")).toBe("see [the guide]()");
    expect(ready("see [the guide](https://e.f) now")).toBe("see [the guide](https://e.f)");
    expect(ready("run `bun te")).toBe("run");
    expect(ready("run `bun te", "late") + closing(ready("run `bun te", "late"))).toBe("run `bun te`");
    expect(ready("![alt](http://x", "late")).toBe("");
  });

  test("a marker waits for its text however long it takes", () => {
    for (const text of ["- ", "1. ", "## ", "> ", "- [ ] ", "``", "a\n---", "**"]) expect(ready(text, "late").trim()).toBe(text.startsWith("a") ? "a" : "");
    expect(ready("a **", "late")).toBe("a");
  });

  test("a table shows from its header on, row by row", () => {
    expect(ready("| a | b |\n")).toBe("");
    const head = ready("| a | b |\n", "late");
    expect(renderToStaticMarkup(<MarkdownPart text={head + closing(head)} mode="full" />)).toContain("<table");
    expect(ready("| a | b |\n| - | - |\n| c")).toBe("| a | b |\n| - | - |");
  });

  test("open bold text is closed behind the text; italic waits for its end", () => {
    expect(closing("a **bold")).toBe("**");
    expect(closing("**done** now")).toBe("");
    expect(ready("use _config fi")).toBe("use");
    expect(ready("use _config file", "late")).toBe("use _config file");
    expect(closing("use _config file")).toBe("");
  });
});

describe("the pieces", () => {
  const pieces = (text: string, size: number) => {
    const out: string[] = [];
    for (let at = 0; at < text.length; at += out.at(-1)!.length) out.push(text.slice(at, pieceEnd(text, at, size, text.length)));
    return out;
  };

  test("are whole words, links and characters, and together the whole text", () => {
    const text = "Read [the import guide](https://e.f/x) and run `bun test packages` now, please.";
    expect(pieces(text, 3).join("")).toBe(text);
    expect(pieces(text, 3).some((piece) => piece.includes("[the import guide](https://e.f/x)"))).toBe(true);
    expect(pieces(text, 3).some((piece) => piece.includes("`bun test packages`"))).toBe(true);
    const family = "导入👩‍💻完成了ที่นี่";
    expect(pieces(family, 1).join("")).toBe(family);
    expect(pieces(family, 1).some((piece) => piece.includes("👩‍💻"))).toBe(true);
    for (const piece of pieces(family, 1)) expect(piece).not.toMatch(/^[\p{M}\u200D]/u);
  });
});

const CODE = 'const _config = `a ** b`;\n\nif (a * b > __dirname) [x](y);\n| not | a table |\n- [ ] no list\n``\necho "$USER" _config ~~x';
const indent = (text: string, by: string) => text.split("\n").map((line) => (line ? by + line : line)).join("\n");
const CODE_DOCS: Record<string, string> = {
  "backtick fence": `Run **this** now:\n\n\`\`\`sh\n${CODE}\n\`\`\`\n\nDone _well_.`,
  "tilde fence": `Run:\n~~~\n${CODE}\n~~~\nDone.`,
  "long fence": `Run:\n\n\`\`\`\`md\n\`\`\`js\n${CODE}\n\`\`\`\n\`\`\`\`\n\nDone.`,
  "indented code": `Run this:\n\n${indent(CODE, "    ")}\n\nAll done.`,
  "tab indented code": `Run this:\n\n${indent(CODE, "\t")}\n\nAll done.`,
  "fence in a list": `1. Run:\n\n   \`\`\`sh\n${indent(CODE, "   ")}\n   \`\`\`\n2. Ship.`,
  "indented code in a list": `- Run:\n\n${indent(CODE, "      ")}\n\n- Ship.`,
  "fence in a quote": `> Run:\n>\n> \`\`\`sh\n${CODE.split("\n").map((line) => `> ${line}`).join("\n")}\n> \`\`\`\n\nDone.`,
  "two blocks": `\`\`\`ts\n${CODE}\n\`\`\`\n\n\`\`\`\n${CODE}\n\`\`\`\n`,
};

describe("code is literal", () => {
  const drawn = (text: string, end: string) => {
    const parts = splitStreamParts(text);
    return parts.map((part, i) => renderToStaticMarkup(<MarkdownPart text={i === parts.length - 1 ? part.text + end : part.text} mode="full" />)).join("\n");
  };
  const codeIn = (markup: string) => [...markup.matchAll(/<pre[^>]*>(?:<code[^>]*>)?([\s\S]*?)(?:<\/code>)?<\/pre>/g)].map((m) => m[1]!);

  for (const [name, doc] of Object.entries(CODE_DOCS)) {
    test(`${name}: at every length the shown code is the beginning of the real one`, () => {
      const whole = codeIn(renderToStaticMarkup(<MarkdownPart text={doc} mode="full" />));
      expect(whole.length).toBeGreaterThan(0);
      for (const wait of ["whole", "letters", "late"] as const) {
        const arriving = new CodeScan();
        const showing = new CodeScan();
        for (let end = 1, from = 0; end <= doc.length; end += 1) {
          const content = doc.slice(0, end);
          from = readyTo(content, from, wait, arriving);
          const shown = content.slice(0, from);
          codeIn(drawn(shown, closeOpenMarks(shown, content.slice(from), showing))).forEach((code, i) => {
            if (!whole[i]?.startsWith(code.replace(/\n$/, ""))) throw new Error(`${wait}, after ${JSON.stringify(content.slice(-30))}: ${JSON.stringify(code)}`);
          });
        }
      }
    });

    test(`${name}: after the deadline the shown code is all the code that came`, () => {
      for (let end = 1; end <= doc.length; end += 1) {
        const content = doc.slice(0, end);
        // A line of fence characters may still become the end of the block.
        if (/(?:^|\n)[\s>]*(?:`+|~+)$/.test(content)) continue;
        const shown = content.slice(0, readyTo(content, 0, "late"));
        const trimmed = (text: string) => codeIn(drawn(text, "")).map((code) => code.trimEnd());
        expect(codeIn(drawn(shown, closeOpenMarks(shown, content.slice(shown.length)))).map((code) => code.trimEnd())).toEqual(trimmed(content));
      }
    });

    test(`${name}: a stream that ends anywhere looks like the finished message`, () => {
      for (let end = 1; end <= doc.length; end += 1) {
        const content = doc.slice(0, end);
        expect(readyTo(content, 0, "done")).toBe(end);
        expect(codeIn(drawn(content, ""))).toEqual(codeIn(renderToStaticMarkup(<MarkdownPart text={content} mode="full" />)));
      }
    });
  }
});

describe("every kind of text is only ever a beginning of the finished one", () => {
  const read = (markup: string) => markup.replace(/<svg[\s\S]*?<\/svg>|<button[\s\S]*?<\/button>|<span class="font-mono text-caption[^>]*>[^<]*<\/span>/g, "").replace(/<[^>]*>/g, "").replace(/\s+/g, "");
  const DOCS: Record<string, string> = {
    paragraphs: "One **bold _name_** and `co_de` in a_b_c.\nA second line with ~~old~~ text.\n\nLast *one* here.",
    headings: "# A *title* with `code`\n\nText.\n\n### Sub_title\nmore",
    lists: "- One **two**\n- Three\n  - nested `x` item\n\n1. First\n2. Second _word_ here\n\n- [ ] open\n- [x] done",
    links: "See [the **bold** guide](https://e.f/a_b) and https://e.f/x_y_z now, or [this](https://e.f).",
    table: "Before.\n\n| Name | Value |\n| --- | --- |\n| a_b | **1** |\n| `c` | [d](https://e.f) |\n\nAfter.",
    quote: "> A quote with **bold**\n> and more _text_ in it\n\nEnd.",
    Chinese: "导入**最大 50 MB**的文件，说明是*哪一列*。\n\n- 按 `Esc` 停止，见[导入指南](https://e.f)\n\n| 文件 | 行数 |\n| --- | --- |\n| 客户 | 12 |\n\n完成。",
    Thai: "ระบบจะ**บันทึก**ข้อความ\n\n- ของคุณโดย `auto`\n\nเสร็จ",
    ...CODE_DOCS,
  };
  for (const [name, doc] of Object.entries(DOCS)) {
    test(name, () => {
      const whole = read(renderToStaticMarkup(<MarkdownPart text={doc} mode="full" />));
      for (const wait of ["whole", "letters"] as const) {
        for (let end = 1, from = 0; end <= doc.length; end += 1) {
          const content = doc.slice(0, end);
          from = readyTo(content, from, wait);
          const shown = content.slice(0, from);
          const text = read(renderToStaticMarkup(<MarkdownPart text={shown + closeOpenMarks(shown, content.slice(from))} mode="full" />));
          if (!whole.startsWith(text)) throw new Error(`${wait}, after ${JSON.stringify(content.slice(-30))}: ${JSON.stringify(text.slice(-40))}`);
        }
      }
    });
  }
});
