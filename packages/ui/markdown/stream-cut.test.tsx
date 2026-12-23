import { describe, expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import { MarkdownPart } from "./Markdown";
import { pieceEnd } from "./stream-cut";
import { HOLD_MS, StreamPlan } from "./stream-plan";

/* TON-389: what of a streaming text is laid out, what of it may be seen, and in which pieces. */

const LIVE = { streaming: true, paced: true, selected: false };

/** What may be seen of a text that came at once: right away, and after it has waited. */
function seen(text: string, waited = false): string {
  const plan = new StreamPlan("", true);
  plan.update(text, LIVE, 0);
  if (waited) plan.update(text, LIVE, HOLD_MS + 1);
  return text.slice(0, plan.ready);
}

/** What is laid out, as it is drawn: open marks at its end look closed. */
function drawn(text: string, waited = true): string {
  const plan = new StreamPlan("", true);
  plan.update(text, LIVE, 0);
  if (waited) plan.update(text, LIVE, HOLD_MS + 1);
  const parts = plan.parts(text);
  return parts.map((part, i) => renderToStaticMarkup(<MarkdownPart text={part.text} mode="full" open={i === parts.length - 1} label={i === parts.length - 1 && text.startsWith("](", plan.length)} />)).join("\n");
}
const words = (markup: string) => markup.replace(/<svg[\s\S]*?<\/svg>|<button[\s\S]*?<\/button>|<span class="font-mono text-caption[^>]*>[^<]*<\/span>/g, "").replace(/<[^>]*>/g, "").replace(/\s+/g, "");

describe("what of a streaming text can be seen", () => {
  test("whole words, and after the wait also the letters of an unfinished one", () => {
    expect(seen("one two thr")).toBe("one two");
    expect(seen("one two thr", true)).toBe("one two thr");
  });

  test("text without spaces never waits for the end of a word", () => {
    for (const text of ["搜索召回率提升", "次の文章です", "ระบบจะบันทึก", "The file is packages/views/thr", "See https://example.com/a/b?c", "Hash 0123456789abcdef01234567"]) expect(seen(text)).toBe(text);
  });

  test("links and inline code wait for their end, and an address never shows", () => {
    expect(seen("see [the import gui")).toBe("see");
    expect(seen("see [the import gui", true)).toBe("see [the import gui");
    expect(seen("see [the guide](https://e")).toBe("see [the guide");
    expect(drawn("see [the guide](https://e")).toMatch(/<a [^>]*>the guide<\/a>/);
    expect(seen("run `bun te")).toBe("run");
    expect(drawn("run `bun te")).toMatch(/<code[^>]*>bun te<\/code>/);
    expect(seen("![alt](http://x", true)).toBe("");
  });

  test("a marker without its text stays out however long it takes", () => {
    for (const text of ["- ", "1. ", "## ", "> ", "- [ ] ", "``", "**", "```s"]) expect(seen(text, true).trim()).toBe("");
    expect(seen("a\n---", true)).toBe("a");
    expect(seen("a **", true)).toBe("a");
  });

  test("a table is one from its first row on, and shows row by row", () => {
    expect(seen("| a | b |\n")).toBe("");
    expect(drawn("| a | **b")).toMatch(/<table[\s\S]*<strong[^>]*>b<\/strong>/);
    expect(seen("| a | b |\n| - | - |\n| c")).toBe("| a | b |\n| - | - |");
  });

  test("an escaped mark is only itself, also while the text pauses", () => {
    const tick = "`";
    for (const [text, shown] of [
      [`Use \\${tick} as the first character.`, `Use${tick}asthefirstcharacter.`],
      ["Type \\**name to search.", "Type**nametosearch."],
      ["Type \\~~name &amp; more", "Type~~name&amp;more"],
      ["See \\[the guide", "See[theguide"],
      [`| Name | Example |\n| --- | --- |\n| Separator | Write \\${tick} then a space.`, `NameExampleSeparatorWrite${tick}thenaspace.`],
    ] as const) {
      const markup = drawn(text);
      expect(words(markup)).toBe(shown);
      expect(markup).not.toMatch(/<(?:code|strong|del|a)[ >]/);
    }
    // At the very end too, where an open mark would still wait for its text.
    for (const [text, shown] of [[`Use \\${tick}`, `Use${tick}`], ["Type \\* ", "Type*"], ["See \\_", "See_"], ["A \\\\", "A\\"]] as const) expect(words(drawn(text))).toBe(shown);
    for (const text of ["A \\", "A \\\\**", `A ${tick}`]) expect(words(drawn(text)).replace("\\", "")).toBe("A");
    // Two backslashes are one backslash: the mark behind them is a mark.
    expect(drawn("a \\\\**bold now")).toMatch(/\\<strong[^>]*>bold now<\/strong>/);
    expect(drawn("a \\\\**R&amp;D now")).toMatch(/\\<strong[^>]*>R&amp;D now<\/strong>/);
  });

  test("a first row with an escape or an entity is a table too, or stays a line of text", () => {
    for (const row of ["| A\\|B | Notes |", "| A &amp; B | Notes |", "| A\\|B | **No"]) expect(drawn(row)).toMatch(/<table[\s\S]*Notes?|<table[\s\S]*No/);
    for (const row of ["|", "||"]) expect(drawn(row)).toBe("");
    for (const row of ["| \\|", "|\\|", "| \\", "| `a\\|b", "| [x\\|", "| &#124;"]) expect(() => drawn(row)).not.toThrow();
  });

  test("open bold and struck text looks closed; italic waits for its end", () => {
    expect(drawn("a **bold and `code` too")).toMatch(/<strong[^>]*>bold and <code[^>]*>code<\/code> too<\/strong>/);
    expect(drawn("a ~~old **both")).toMatch(/<del[^>]*>old <strong[^>]*>both<\/strong><\/del>/);
    expect(drawn("5 ** 3 and x__y")).not.toContain("<strong");
    expect(drawn("\\*\\*a **R&amp;D now")).toMatch(/\*\*a <strong[^>]*>R&amp;D now<\/strong>/);
    expect(drawn("run `a\\*b &amp; c")).toMatch(/<code[^>]*>a\\\*b &amp;amp; c<\/code>/);
    expect(seen("use _config fi")).toBe("use");
    expect(drawn("use _config file")).toContain("use _config file");
  });
});

describe("the pieces", () => {
  const pieces = (text: string, size: number) => {
    const out: string[] = [];
    for (let at = 0; at < text.length; at += out.at(-1)!.length) out.push(text.slice(at, pieceEnd(text, at, size, text.length)));
    return out;
  };

  test("are whole words and characters, and together the whole text", () => {
    const text = "Read the import guide and run it now, please.";
    expect(pieces(text, 3).join("")).toBe(text);
    expect(pieces(text, 3).every((piece) => !/^\w*\w$/.test(piece) || text.endsWith(piece) || text.includes(`${piece} `))).toBe(true);
    const family = "导入👩‍💻完成了ที่นี่";
    expect(pieces(family, 1).join("")).toBe(family);
    expect(pieces(family, 1).some((piece) => piece.includes("👩‍💻"))).toBe(true);
    for (const piece of pieces(family, 1)) expect(piece).not.toMatch(/^[\p{M}\u200D]/u);
  });
});

describe("what is drawn is only ever a beginning of the finished text", () => {
  const DOCS: Record<string, string> = {
    paragraphs: "One **bold _name_** and `co_de` in a_b_c.\nA second line with ~~old~~ text.\n\nLast *one* here.",
    headings: "# A *title* with `code`\n\nText.\n\n### Sub_title\nmore",
    lists: "- One **two**\n- Three\n  - nested `x` item\n\n1. First\n2. Second _word_ here\n\n- [ ] open\n- [x] done",
    links: "See [the **bold** guide](https://e.f/a_b) and https://e.f/x_y_z now, or [this](https://e.f).",
    table: "Before.\n\n| Name | Value |\n| --- | --- |\n| a_b | **1** |\n| `c` | [d](https://e.f) |\n\nAfter.",
    "a table with escapes": "| A\\|B | No&amp;tes | `c\\|d` |\n| --- | --- | --- |\n| 1 \\| 2 | &lt;x&gt; | **y\\|z** |\n\nEnd.",
    "escapes and entities": "A \\*star\\* and **R&amp;D &lt;now&gt;** or `a\\b`.\n\n&copy; 2026 \\[not a link\\] ~~a &amp; b~~.",
    quote: "> A quote with **bold**\n> and more _text_ in it\n\nEnd.",
    Chinese: "导入**最大 50 MB**的文件，说明是*哪一列*。\n\n- 按 `Esc` 停止，见[导入指南](https://e.f)\n\n| 文件 | 行数 |\n| --- | --- |\n| 客户 | 12 |\n\n完成。",
    Thai: "ระบบจะ**บันทึก**ข้อความ\n\n- ของคุณโดย `auto`\n\nเสร็จ",
  };
  for (const [name, doc] of Object.entries(DOCS)) {
    test(name, () => {
      const whole = words(renderToStaticMarkup(<MarkdownPart text={doc} mode="full" />));
      const plan = new StreamPlan("", true);
      for (let end = 1; end <= doc.length; end += 1) {
        const content = doc.slice(0, end);
        plan.update(content, LIVE, end);
        // All of it is laid out; the pieces that may not be seen yet are not counted.
        const hidden = plan.pieces.filter((piece) => piece.start >= plan.ready);
        const markup = renderToStaticMarkup(<MarkdownPart text={content.slice(0, plan.length)} mode="full" pieces={hidden} open label={content.startsWith("](", plan.length)} />);
        const shown = words(markup.replace(/<span class="sd-fade-wait"[^>]*>[\s\S]*?<\/span>/g, ""));
        if (!whole.startsWith(shown)) throw new Error(`after ${JSON.stringify(content.slice(-30))}: ${JSON.stringify(shown.slice(-40))}`);
      }
    });
  }
});
