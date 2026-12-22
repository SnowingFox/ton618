import { afterEach, describe, expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { TooltipProvider } from "@ton618/ui";
import { ChatLiveSlot } from "./chat-live-slot";
import { ChatSendEnter, SEND_ENTER_MS, sendEntranceElapsed } from "./chat-send-enter";

/*
 * TON-335 motion: Working hands over to the reply, a sent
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
  test("one live slot holds Working while working and the reply after, never both", () => {
    const summary = { threadId: "th", segments: [] };
    const working = renderToStaticMarkup(
      <TooltipProvider>
        <ChatLiveSlot working summary={summary}><p>reply</p></ChatLiveSlot>
      </TooltipProvider>,
    );
    expect(working.match(/data-slot="chat-live-slot"/g)).toHaveLength(1);
    expect(working).toContain('data-state="working"');
    expect(working).toContain('data-slot="chat-working-summary"');
    expect(working).not.toContain("<p>reply</p>");
    const settled = renderToStaticMarkup(<ChatLiveSlot working={false} summary={summary}><p>reply</p></ChatLiveSlot>);
    expect(settled).toContain('data-state="reply"');
    expect(settled).toContain("<p>reply</p>");
    expect(settled).not.toContain("chat-working-summary");
  });

  test("the shared collapse and transcript-enter motion are instant under reduced motion", () => {
    const css = readFileSync(join(import.meta.dir, "../../ui/styles/motion.css"), "utf8");
    const layout = readFileSync(join(import.meta.dir, "../../ui/styles/layout-motion.css"), "utf8");
    const reduced = layout.slice(layout.lastIndexOf("@media (prefers-reduced-motion: reduce)"));
    expect(reduced).toContain(".ton-collapse");
    expect(css).toMatch(/prefers-reduced-motion: reduce\)[\s\S]*\.glass-transcript-enter/);
    expect(css).toMatch(/prefers-reduced-motion: reduce\)[\s\S]*\.sd-fade-in/);
  });
});

describe("send entrance", () => {
  test("the wrapper always renders (children never remount) and marks only a send", () => {
    const history = renderToStaticMarkup(<ChatSendEnter><p>hello</p></ChatSendEnter>);
    expect(history).toContain('data-slot="chat-send-enter"');
    expect(history).not.toContain("data-send-id");
    const sent = renderToStaticMarkup(<ChatSendEnter enterKey="optimistic-1"><p>hello</p></ChatSendEnter>);
    expect(sent).toContain('data-send-id="optimistic-1"');
    expect(sent).toContain("<p>hello</p>");
  });

  test("only a send this tab just made may enter; history and old sends never do", () => {
    expect(sendEntranceElapsed(undefined)).toBeNull();
    expect(sendEntranceElapsed(0)).toBe(0);
    // The confirmed turn remounting 40ms later resumes the same entrance.
    expect(sendEntranceElapsed(40)).toBe(40);
    expect(sendEntranceElapsed(SEND_ENTER_MS)).toBeNull();
    expect(sendEntranceElapsed(2_100)).toBeNull();
  });
});
