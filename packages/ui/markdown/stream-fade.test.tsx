import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { Markdown, MarkdownPart, getMarkdownParseCount } from "./Markdown";
import type { StreamPiece } from "./stream-plan";

/* TON-389: every piece of streamed text gets a span with its own fade, in every kind of text. */

const now = () => performance.now();
const html = (text: string, starts: number[], offset = 0) =>
  renderToStaticMarkup(<MarkdownPart text={text} mode="full" offset={offset} pieces={starts.map((start): StreamPiece => ({ start, begun: now(), spans: new Set() }))} />);
const faded = (markup: string) => [...markup.matchAll(/<span class="sd-fade-in"[^>]*>(.*?)<\/span>/g)].map((m) => m[1]!);
const plain = (markup: string) => markup.replace(/<\/?span[^>]*>/g, "");

describe("pieces of streamed text", () => {
  test("each piece gets its own span; text before the first one stays plain", () => {
    expect(faded(html("Hello world, again and more", [6, 13]))).toEqual(["world, ", "again and more"]);
    expect(html("Hello world", [6])).toContain(">Hello <span");
  });

  test("offsets count in the whole message, not in the part", () => {
    expect(faded(html("second part", [107], 100))).toEqual(["part"]);
    expect(faded(html("second part", [40], 100))).toEqual(["second part"]);
  });

  test("bold, headings, list items and table cells fade like paragraphs", () => {
    expect(faded(html("## A **bold** head", [3]))).toEqual(["A ", "bold", " head"]);
    expect(faded(html("- one\n- two", [8]))).toEqual(["two"]);
    expect(faded(html("| a | b |\n| - | - |\n| c | d |", [20]))).toEqual(["c", "d"]);
  });

  test("a link and inline code fade as one, with their own markup inside", () => {
    const markup = html("See `bun test` and [the guide](https://example.com) now", [0]);
    expect(markup).toMatch(/<span class="sd-fade-in"[^>]*><code[^>]*>bun test<\/code><\/span>/);
    expect(markup).toMatch(/<span class="sd-fade-in"[^>]*><a [^>]*>the guide<\/a><\/span>/);
  });

  test("a line inside a quote or a list item keeps its place", () => {
    expect(faded(html("> one\n> two three", [12])).join("")).toBe("three");
    expect(faded(html("- one\n  two three", [12])).join("")).toBe("three");
    expect(faded(html("1. First\n2", [8]))).toEqual(["2"]);
  });

  test("escapes and entities before a piece do not move it", () => {
    expect(faded(html("5 &lt; 7 \\*yes\\* and more", [21])).join("")).toBe("more");
  });

  test("the spans change nothing else in the document", () => {
    for (const text of ["A **b** `c` [d](https://e.f)", "- [ ] x\n- [x] y", "> q\n> r", "a  \nb\nc"]) {
      expect(plain(html(text, [0]))).toBe(plain(renderToStaticMarkup(<MarkdownPart text={text} mode="full" />)));
    }
  });

  test("finished text has no spans and is parsed once", () => {
    const doc = "A finished reply with **bold** text.";
    expect(renderToStaticMarkup(<Markdown mode="full">{doc}</Markdown>)).not.toContain("sd-fade-in");
    const before = getMarkdownParseCount();
    renderToStaticMarkup(<Markdown mode="full">{doc}</Markdown>);
    expect(getMarkdownParseCount() - before).toBe(0);
  });
});
