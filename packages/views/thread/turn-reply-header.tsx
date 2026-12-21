import * as React from "react";
import { Reply } from "lucide-react";
import type { TurnReplyRef } from "@ton618/core";
import { Pressable, cn } from "@ton618/ui";
import {
  REPLY_FADE_MASK_STYLE,
  formatReplyPreview,
  useOverflowFade,
} from "../composer/composer-reply-banner";
import { requestFocusTurn } from "./use-focus-turn";

export interface TurnReplyHeaderProps {
  threadId: string;
  replyTo: TurnReplyRef;
  /** "end" above own right-aligned bubbles; "start" above left-aligned bubbles. */
  align?: "start" | "end";
  className?: string;
}

/**
 * Compact single-line reply reference header rendered above sent messages whose `replyTo` is set
 * (TON-316): `↩  <senderName>  <truncated single-line preview with right fade>`. Clicking smoothly
 * scrolls to and briefly highlights `#turn-<replyTo.turnId>`.
 */
export function TurnReplyHeader({
  threadId,
  replyTo,
  align = "end",
  className,
}: TurnReplyHeaderProps): React.JSX.Element | null {
  const textRef = React.useRef<HTMLSpanElement>(null);
  const senderLabel = replyTo.senderName?.trim() || "Message";
  const previewText = replyTo.preview ? formatReplyPreview(replyTo.preview, "") : "";
  const combined = previewText ? `${senderLabel} ${previewText}` : senderLabel;
  const faded = useOverflowFade(textRef, combined);

  if (!replyTo.turnId) return null;

  return (
    <Pressable
      type="button"
      data-slot="turn-reply-header"
      data-reply-turn-id={replyTo.turnId}
      data-align={align}
      onClick={() => requestFocusTurn({ threadId, turnId: replyTo.turnId })}
      aria-label={
        previewText
          ? `Jump to replied message from ${senderLabel}: ${previewText}`
          : `Jump to replied message from ${senderLabel}`
      }
      title={previewText ? `${senderLabel}: ${previewText}` : senderLabel}
      className={cn(
        "group/reply mb-1 inline-flex max-w-[77%] min-w-0 cursor-pointer items-center gap-1.5 rounded-md px-0.5 py-0.5 text-[12px] leading-4 text-muted-foreground-2 transition-colors hover:text-foreground focus-visible:text-foreground",
        align === "end" ? "self-end" : "self-start",
        className,
      )}
    >
      <Reply
        className="size-3 shrink-0 text-muted-foreground-2 transition-colors group-hover/reply:text-foreground"
        aria-hidden="true"
      />
      <span
        ref={textRef}
        data-slot="turn-reply-preview"
        data-faded={faded ? "true" : undefined}
        style={faded ? REPLY_FADE_MASK_STYLE : undefined}
        className="min-w-0 flex-1 overflow-hidden whitespace-nowrap text-left"
      >
        <span className="font-medium text-muted-foreground-1 transition-colors group-hover/reply:text-foreground">
          {senderLabel}
        </span>
        {previewText ? (
          <span className="ml-1.5 text-muted-foreground-2 transition-colors group-hover/reply:text-muted-foreground-1">
            {previewText}
          </span>
        ) : null}
      </span>
    </Pressable>
  );
}
