import * as React from "react";
import { Inbox } from "lucide-react";
import type { TurnAttachment } from "@ton618/core";
import { cn } from "@ton618/ui";
import { formatChatTime, formatChatTimeFull } from "../workstreams/workstream-model";
import { groupAttachments, groupParagraphs } from "./coalesced-steer-model";
import { CollapsibleMessageText } from "./collapsible-message-text";
import { AttachmentThumbnails } from "./turn-attachments";

/**
 * Messages that reached the turn together and can't be attributed one by one (TON-332): steers
 * an older server folded into a single block (the owner's message next to a crew report), or a
 * steer whose sender was lost. Everything stays visible, in the order it was received: every
 * paragraph and every image or file, under a neutral caption. No avatar, no "mine" bubble, no
 * one-line inbound row, and no reply or command claimed for any one part.
 */
export function SteerReceivedGroup({
  text,
  attachments,
  createdAt,
  animate,
  onOpenDrivePath,
}: {
  text: string;
  attachments?: readonly TurnAttachment[];
  createdAt?: string;
  animate?: boolean;
  onOpenDrivePath?: (drivePath: string) => void;
}): React.JSX.Element | null {
  const paragraphs = groupParagraphs(text);
  const files = groupAttachments(attachments);
  if (paragraphs.length === 0 && files.length === 0) return null;
  const time = createdAt ? formatChatTime(createdAt) : "";
  return (
    <div className="flex min-w-0 justify-end py-1">
      <section
        data-slot="steer-received-group"
        aria-label="Messages received together"
        className={cn(
          "flex w-full min-w-0 max-w-full flex-col gap-2 rounded-xl border-[0.5px] border-border-1 px-3.5 py-2.5 sm:max-w-[85%]",
          animate && "glass-rise-in",
        )}
      >
        <header className="flex min-w-0 items-center gap-1.5 text-micro leading-5 text-muted-foreground-2">
          <Inbox aria-hidden="true" className="size-3.5 shrink-0" />
          <span className="truncate">Messages received together</span>
          {time && (
            <time
              dateTime={createdAt}
              title={formatChatTimeFull(createdAt) || undefined}
              className="ml-auto shrink-0 text-[10.5px] tabular-nums"
            >
              {time}
            </time>
          )}
        </header>
        {files.length > 0 && <AttachmentThumbnails attachments={files} onOpenDrivePath={onOpenDrivePath} />}
        {paragraphs.length > 0 && (
          <CollapsibleMessageText>
            <div className="flex flex-col gap-2 text-[13px] leading-[1.58] text-foreground">
              {paragraphs.map((p, i) => (
                <p key={i} data-slot="steer-received-part" className="whitespace-pre-wrap break-words">
                  {p}
                </p>
              ))}
            </div>
          </CollapsibleMessageText>
        )}
      </section>
    </div>
  );
}
