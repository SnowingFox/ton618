import * as React from "react";
import { Quote } from "lucide-react";
import { cn } from "@ton618/ui";
import { REPLY_FADE_MASK_STYLE, useOverflowFade } from "../composer/composer-reply-banner";
import { ThreadLink } from "../entities/open-thread-beside";
import { useResolvedThreadRef } from "./inbound-message";

/** A message of another chat that was handed over with this one (`ton threads tell --quote`, TON-428). */
export interface QuotedMessage {
  threadCode: string;
  /** "a person", "the thread itself", … as the server wrote it. */
  writtenBy: string;
  ref: string;
  text: string;
}

const HEADER_RE = /^\[quoted from the chat of (\S+), written by (.+?)(?:, cut here and attached in full)? · ref (\S+)\]$/;

/** Takes the quotes out of a message body. Text that only looks like one stays where it is. */
export function splitQuotedMessages(raw: string): { body: string; quotes: QuotedMessage[] } {
  if (!raw.includes("[quoted from the chat of ")) return { body: raw.trim(), quotes: [] };
  const rest: string[] = [];
  const quotes: QuotedMessage[] = [];
  const lines = raw.split("\n");
  for (let i = 0; i < lines.length; i++) {
    const head = HEADER_RE.exec(lines[i]!);
    if (!head || !lines[i + 1]?.startsWith(">")) {
      rest.push(lines[i]!);
      continue;
    }
    const text: string[] = [];
    while (lines[i + 1]?.startsWith(">")) text.push(lines[++i]!.replace(/^> ?/, ""));
    quotes.push({ threadCode: head[1]!, writtenBy: head[2]!, ref: head[3]!, text: text.join("\n").trim() });
  }
  return { body: quotes.length ? rest.join("\n").replace(/\n{3,}/g, "\n\n").trim() : raw.trim(), quotes };
}

/** One quiet line: where it was said and how it starts. A click goes to the message itself. */
export function QuotedMessageCard({ quote }: { quote: QuotedMessage }): React.JSX.Element {
  const thread = useResolvedThreadRef(undefined, quote.threadCode);
  const preview = quote.text.replace(/\s+/g, " ").slice(0, 240);
  const textRef = React.useRef<HTMLSpanElement>(null);
  const faded = useOverflowFade(textRef, preview);
  const label = `Message in ${quote.threadCode}`;
  const line = (
    <>
      <Quote className="size-3 shrink-0" aria-hidden="true" />
      <span
        ref={textRef}
        style={faded ? REPLY_FADE_MASK_STYLE : undefined}
        className="min-w-0 flex-1 overflow-hidden whitespace-nowrap text-left"
      >
        <span className="font-medium text-muted-foreground-1">{label}</span>
        <span className="ml-1.5">{preview}</span>
      </span>
    </>
  );
  const look = "mb-1.5 flex h-7 max-w-full min-w-0 items-center gap-1.5 rounded-md border-[0.5px] border-border-1 px-2 text-[12px] leading-4 text-muted-foreground-2";
  if (!thread) {
    return (
      <div data-slot="quoted-message" className={look}>
        {line}
      </div>
    );
  }
  return (
    <ThreadLink
      thread={{ id: "threadId" in thread ? thread.threadId : thread.id, isCaptain: "isCaptain" in thread ? thread.isCaptain : undefined }}
      turnId={quote.ref.split("/")[0]}
      data-slot="quoted-message"
      aria-label={`${label}: ${preview}`}
      className={cn(look, "transition-colors hover:bg-secondary hover:text-foreground focus-visible:outline-ring-inset")}
    >
      {line}
    </ThreadLink>
  );
}
