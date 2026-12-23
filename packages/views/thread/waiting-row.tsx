import * as React from "react";
import { Check, Copy, X } from "lucide-react";
import { Button, Tooltip, TooltipContent, TooltipTrigger, cn, copyText } from "@ton618/ui";
import { formatChatTimeFull } from "../workstreams/workstream-model";
import type { RowPlace } from "./chat-row-groups";
import { CREW_MESSAGE_GOES_ONCE_STARTED } from "./crew-update-visibility";
import type { InboundMessage } from "./inbound-message-model";

/** A message that waits for its turn (TON-433): what its row shows in place of the time and the actions. */
export interface WaitingRow {
  sentAt: string;
  /** Who wrote it, where a row has no name: another editor of a plain thread. */
  from?: string;
  /** Why it could not start. It stays until somebody withdraws it. */
  error?: string;
  /** Set when the viewer may take it back. */
  onWithdraw?: () => void;
}

/** What a row knows about the time its message waited. Nothing for any other row. */
export interface MessageRowState {
  waiting?: WaitingRow;
  /** Its message waited while it was on screen: a thread's message keeps its name, avatar and size. */
  waited?: boolean;
  /** Its place among the waiting messages, outside a chat. */
  place?: RowPlace;
  /** The send of this tab that the message was: its entrance goes on. */
  sendId?: string;
  /** The rows that went into this one when its turn started. */
  joined?: readonly string[];
  /** Fade out now, then call this. */
  onGone?: () => void;
}

export const SENT_ROW: MessageRowState = {};

export const MessageRowContext = React.createContext<MessageRowState>(SENT_ROW);

export function useMessageRow(): MessageRowState {
  return React.useContext(MessageRowContext);
}

/**
 * The thread whose name and avatar a row shows, or undefined for every other row. After its turn has started
 * a message keeps the look it had while it waited; later the chat draws it like any message from a thread.
 */
export function namedThread(row: MessageRowState, message: InboundMessage | null | undefined): string | undefined {
  if (message?.kind !== "thread" || !(row.waiting || row.waited || !CREW_MESSAGE_GOES_ONCE_STARTED)) return undefined;
  return message.threadId || message.threadCode || "";
}

/** The page saw the row's message wait on its own, so its text is one message. Of others only the text is known. */
export function isOneMessage(row: MessageRowState): boolean {
  return Boolean(row.waiting || (row.waited && !row.joined?.length));
}

/** The quiet word where the time of a sent message stands. */
export function WaitingWord({ waiting }: { waiting: WaitingRow }): React.JSX.Element {
  return (
    <time
      data-slot="waiting-word"
      dateTime={waiting.sentAt}
      title={formatChatTimeFull(waiting.sentAt) || undefined}
      className="shrink-0 text-[10.5px] whitespace-nowrap text-muted-foreground-2 select-none"
    >
      {waiting.from && `${waiting.from} · `}
      {waiting.error ? "not sent" : "waiting"}
    </time>
  );
}

function RowAction({ label, hint, onClick, children }: { label: string; hint: string; onClick: () => void; children: React.ReactNode }) {
  return (
    <Tooltip>
      <TooltipTrigger
        render={<Button type="button" variant="ghost" size="icon-xs" aria-label={label} onClick={onClick} className="text-muted-foreground-2 hover:text-foreground" />}
      >
        {children}
      </TooltipTrigger>
      <TooltipContent side="top">{hint}</TooltipContent>
    </Tooltip>
  );
}

/**
 * Copy and Withdraw of a waiting message, where a sent one has its actions: beside the bubble in a chat
 * (`start` for your own, `end` for the others) and in the row below it elsewhere. On hover, always on touch.
 * `word` puts "waiting" in it, for a message without a name line.
 */
export function WaitingActions({ waiting, text, at, word }: {
  waiting: WaitingRow;
  text: string;
  at: "start" | "end" | "below";
  word: boolean;
}): React.JSX.Element {
  const [copied, setCopied] = React.useState(false);
  const copy = async () => {
    if (!(await copyText(text))) return;
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1600);
  };
  const reveal = "opacity-0 transition-opacity duration-150 group-focus-within/row:opacity-100 group-hover/row:opacity-100 max-sm:opacity-100 pointer-coarse:opacity-100";
  const actions = (
    <span className={cn("flex items-center gap-0.5", reveal)}>
      {text && (
        <RowAction label="Copy message" hint={copied ? "Copied" : "Copy"} onClick={() => void copy()}>
          {copied ? <Check className="size-3" /> : <Copy className="size-3" />}
        </RowAction>
      )}
      {waiting.onWithdraw && (
        <RowAction label="Withdraw this message" hint="Withdraw" onClick={waiting.onWithdraw}>
          <X className="size-3" />
        </RowAction>
      )}
    </span>
  );
  return (
    <div
      data-slot="waiting-actions"
      className={cn(
        "flex h-6 w-max items-center gap-1",
        at === "start" && "sm:absolute sm:top-1 sm:right-full sm:pr-1.5",
        at === "end" && "sm:absolute sm:top-1 sm:left-full sm:pl-1.5",
      )}
    >
      {at !== "end" && actions}
      {/* Later messages of a group say it on hover, as they do their time */}
      {word && <span className={cn("flex", at === "end" && !waiting.error && reveal)}><WaitingWord waiting={waiting} /></span>}
      {at === "end" && actions}
    </div>
  );
}

/** Under a message that could not start: why, and what to do. `atEnd` below a message on the right side. */
export function WaitingError({ waiting, atEnd }: { waiting: WaitingRow | undefined; atEnd: boolean }): React.JSX.Element | null {
  if (!waiting?.error) return null;
  return (
    <p data-slot="queued-start-error" className={cn("pt-1 text-micro break-words text-destructive", atEnd ? "text-right" : "pl-8")}>
      Couldn't start: {waiting.error}. Copy the text and send it again.
    </p>
  );
}
