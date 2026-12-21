import { afterEach, describe, expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { TooltipProvider } from "@ton618/ui";
import { ChatAnswerBubble } from "../workstreams/chat-presentation";
import { ChatSendEnter, isSendEntering } from "./chat-send-enter";
import { PresenceCollapse } from "./chat-working-presence";

/*
 * TON-335 motion: Working hands over to the reply, a streaming bubble eases its size, a sent
 * message enters from the composer side. Every piece uses the shared motion tokens and is
 * instant under prefers-reduced-motion.
 */

const g = globalThis as { matchMedia?: unknown };
const saved = g.matchMedia;
afterEach(() => {
  if (saved === undefined) delete g.matchMedia;
  else g.matchMedia = saved;
});

describe("Working → reply handover", () => {
  test("Working renders inside the shared collapse while present; nothing once gone", () => {
    const html = renderToStaticMarkup(<PresenceCollapse><span>Working</span></PresenceCollapse>);
    expect(html).toContain('data-slot="chat-working-presence"');
    expect(html).toContain("ton-collapse");
    expect(html).toContain('data-open="true"');
    expect(renderToStaticMarkup(<PresenceCollapse>{null}</PresenceCollapse>)).toBe("");
  });

  test("the shared collapse and transcript-enter motion are instant under reduced motion", () => {
    const css = readFileSync(join(import.meta.dir, "../../ui/styles/motion.css"), "utf8");
    const reduced = css.slice(css.lastIndexOf("@media (prefers-reduced-motion: reduce)"));
    expect(reduced).toContain(".ton-collapse");
    expect(css).toMatch(/prefers-reduced-motion: reduce\)[\s\S]*\.glass-transcript-enter/);
    expect(css).toMatch(/prefers-reduced-motion: reduce\)[\s\S]*\.sd-fade-in/);
  });
});

describe("streaming bubble growth", () => {
  test("a growing bubble eases width/height with the motion tokens and stops under reduced motion", () => {
    const html = renderToStaticMarkup(<ChatAnswerBubble growing>text</ChatAnswerBubble>);
    expect(html).toContain('data-growing="true"');
    expect(html).toContain("transition-[width,height]");
    expect(html).toContain("var(--motion-base)");
    expect(html).toContain("motion-reduce:transition-none");
    expect(renderToStaticMarkup(<ChatAnswerBubble>text</ChatAnswerBubble>)).not.toContain("transition-[width,height]");
  });
});

describe("send entrance", () => {
  test("wraps the sent row without changing its markup and never marks history as entering", () => {
    const html = renderToStaticMarkup(
      <TooltipProvider>
        <ChatSendEnter enterKey="k"><p>hello</p></ChatSendEnter>
      </TooltipProvider>,
    );
    expect(html).toContain('data-slot="chat-send-enter"');
    expect(html).toContain("<p>hello</p>");
    expect(isSendEntering("never-sent")).toBe(false);
  });
});
