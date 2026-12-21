import * as React from "react";
import { cn, Skeleton } from "@ton618/ui";
import { useChatRoom } from "../workstreams/chat-presentation";
import { TranscriptSkeleton } from "./transcript-skeleton";

/**
 * Placeholder turns: your message on the right, then the captain's answer on the left (avatar,
 * name line, bubble). Widths are stable shares of the column, not random.
 */
const CHAT_SKELETON_TURNS: readonly { mine: string; answer: string; lines: number }[] = [
  { mine: "w-[38%]", answer: "w-[70%]", lines: 2 },
  { mine: "w-[24%]", answer: "w-[56%]", lines: 1 },
  { mine: "w-[46%]", answer: "w-[74%]", lines: 3 },
];

/** Bubble geometry shared with `chatBubbleClass` / `ChatAnswerBubble`: same padding and line box. */
const BUBBLE = "rounded-2xl px-2.5 py-1.5 text-[12.5px] leading-[1.55]";

/** Empty line boxes at the bubble's text size, so a bubble of N lines is as tall as the real one. */
function BubbleLines({ lines }: { lines: number }): React.JSX.Element {
  return (
    <>
      {Array.from({ length: lines }, (_, i) => (
        <span key={i} className="block h-[1lh]" />
      ))}
    </>
  );
}

function ChatTurnSkeleton({ index }: { index: number }): React.JSX.Element {
  const turn = CHAT_SKELETON_TURNS[index % CHAT_SKELETON_TURNS.length]!;
  return (
    // Same rhythm as a chat-mode TurnView (TON-335): `gap-1 pt-1`, plus the 10px sender-change
    // spacer (`chat-row-gap`) before a row whose sender differs from the row above.
    <div data-slot="chat-turn-skeleton" className="flex flex-col gap-1 pt-1">
      {index > 0 && <div aria-hidden="true" className="h-2.5 shrink-0" />}
      {/* Your message: right-aligned bubble, no avatar or name (ChatHumanMessage, mine) */}
      <div className="flex min-w-0 flex-col items-end">
        <Skeleton
          data-slot="chat-skel-bubble"
          className={cn(BUBBLE, "max-w-[92%] rounded-br-md sm:max-w-[77%]", turn.mine)}
        >
          <BubbleLines lines={1} />
        </Skeleton>
      </div>
      <div aria-hidden="true" className="h-2.5 shrink-0" />
      {/* The captain: name line above, bottom-aligned 24px avatar, answer bubble (ChatCaptainColumn) */}
      <div className="grid min-w-0 grid-cols-[1.5rem_minmax(0,1fr)] gap-x-2">
        <div className="col-start-2 row-start-1 mb-0.5 flex h-4 min-w-0 items-center px-0.5">
          <Skeleton className="h-2.5 w-16 rounded-[3px]" />
        </div>
        <span className="col-start-1 row-start-2 flex w-6 self-end pb-0.5">
          <Skeleton className="size-6 rounded-(--radius-inner)" />
        </span>
        <div className="col-start-2 row-start-2 flex min-w-0 flex-col items-start">
          <Skeleton
            data-slot="chat-skel-bubble"
            className={cn(BUBBLE, "max-w-[92%] rounded-bl-md sm:max-w-[77%]", turn.answer)}
          >
            <BubbleLines lines={turn.lines} />
          </Skeleton>
        </div>
      </div>
    </div>
  );
}

/**
 * Cold-load placeholder for a captain or workstream chat (TON-345): chat rows inside the same
 * scroll column, top inset and side insets as `TranscriptList`, so swapping it for the chat moves
 * nothing and never shows the transcript look first.
 */
export function ChatTranscriptSkeleton({
  turns = 3,
  className,
}: {
  turns?: number;
  className?: string;
}): React.JSX.Element {
  return (
    <div
      data-slot="chat-transcript-skeleton"
      aria-busy="true"
      aria-label="Loading conversation"
      className={cn("relative flex min-h-0 flex-1 flex-col", className)}
    >
      {/* Top-anchored like TranscriptList's column (short chats start under the header; a long
          one fills the column either way), so the first bubble lands where the real one does. */}
      <div className="flex min-h-0 flex-1 flex-col overflow-hidden px-3 sm:px-5">
        <div className="mx-auto flex w-full max-w-[var(--conversation-width,740px)] flex-col pt-3 pb-14">
          {Array.from({ length: turns }, (_, i) => (
            <ChatTurnSkeleton key={i} index={i} />
          ))}
        </div>
      </div>
    </div>
  );
}

/** The conversation placeholder for the room on screen: chat rows for a captain, turns otherwise. */
export function ConversationSkeleton({ className }: { className?: string }): React.JSX.Element {
  return useChatRoom() ? (
    <ChatTranscriptSkeleton className={className} />
  ) : (
    <TranscriptSkeleton className={className} />
  );
}
