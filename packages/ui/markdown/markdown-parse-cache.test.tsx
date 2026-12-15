import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";

/*
 * TON-147 / TON-44: during a stream the thread page re-rendered on every delta, and every
 * mounted Markdown (settled answers, thinking blocks) re-ran remark over its whole text, also
 * because the entity resolver context changed identity. A Markdown now parses only when its
 * text or mode changes, and a remount (thread switch, a turn scrolled back into view) reuses
 * the parse.
 */

import { Markdown, getMarkdownParseCount } from "./Markdown";
import {
  MarkdownEntityResolverProvider,
  type MarkdownEntityResolver as Resolver,
} from "./MarkdownEntityResolver";

const DOC = "## Plan\n\n- one\n- two\n\n```js\nconst a = 1\n```\n\nSee TON-147 and https://example.com.";

describe("Markdown parses once per text (TON-147)", () => {
  test("300 renders of the same text with a new resolver each time parse it once", () => {
    const before = getMarkdownParseCount();
    for (let i = 0; i < 300; i += 1) {
      const resolver: Resolver = () => null;
      renderToStaticMarkup(
        <MarkdownEntityResolverProvider resolveEntity={resolver}>
          <Markdown mode="full">{DOC}</Markdown>
        </MarkdownEntityResolverProvider>,
      );
    }
    expect(getMarkdownParseCount() - before).toBe(1);
  });

  test("a streamed text parses once per new length, not once per render", () => {
    const before = getMarkdownParseCount();
    let text = "";
    for (let i = 0; i < 50; i += 1) {
      text += ` word${i}`;
      // Three renders per delta (parent, resolver, store) used to mean three parses
      for (let r = 0; r < 3; r += 1) renderToStaticMarkup(<Markdown>{text}</Markdown>);
    }
    expect(getMarkdownParseCount() - before).toBe(50);
  });

  test("a changed text renders the new text", () => {
    const a = renderToStaticMarkup(<Markdown>{"first **bold**"}</Markdown>);
    const b = renderToStaticMarkup(<Markdown>{"second *em*"}</Markdown>);
    expect(a).toContain("<strong");
    expect(a).toContain(">first");
    expect(b).toContain("<em");
    expect(b).not.toContain(">first");
  });

  test("the same text in another mode is parsed for that mode", () => {
    const full = renderToStaticMarkup(<Markdown mode="full">{"# Title"}</Markdown>);
    const terminal = renderToStaticMarkup(<Markdown mode="terminal">{"# Title"}</Markdown>);
    expect(full).toContain("<h1");
    expect(full).not.toBe(terminal);
  });

  test("entity links still resolve through the current resolver", () => {
    const resolve: Resolver = (ref) =>
      ref.kind === "issue" ? <b data-issue={ref.id}>chip</b> : null;
    const html = renderToStaticMarkup(
      <MarkdownEntityResolverProvider resolveEntity={resolve}>
        <Markdown mode="full">{"Fixes TON-147 today"}</Markdown>
      </MarkdownEntityResolverProvider>,
    );
    expect(html).toContain('data-issue="TON-147"');
    // Same text, no resolver: the cached parse renders the plain token
    const plain = renderToStaticMarkup(<Markdown mode="full">{"Fixes TON-147 today"}</Markdown>);
    expect(plain).not.toContain("data-issue");
    expect(plain).toContain("TON-147");
  });
});
