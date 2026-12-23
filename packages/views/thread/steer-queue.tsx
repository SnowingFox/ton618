import * as React from "react";
import { ArrowUp, ImageIcon, Pencil, X } from "lucide-react";
import {
  withClipboardRanges,
  isIncomplete,
  joinMessages,
  clipboardRanges,
  type ChatBlock,
  type PastedPart,
  type TurnAttachment,
  type TurnReplyRef,
} from "@ton618/core";
import { Pressable,
  TextShimmer,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
} from "@ton618/ui";
import { queuedForCheckoutHint } from "./checkout-status-model";
import { InlineHighlightedText } from "./turn-view";

export type QueuedSteerStatus = "sending" | "queued" | "delivered";

export interface QueuedSteer {
  id: string;
  text: string;
  /** Which parts of `text` are pasted (TON-220). */
  pasted?: readonly PastedPart[];
  attachments?: TurnAttachment[];
  /** Earlier message this steer replies to (TON-316). */
  replyTo?: TurnReplyRef;
  /** Turn the message was sent into. */
  turnId: string | null;
  /** How many identical steers that turn already had when this one was queued. */
  baseline: number;
  /** Server receipt id (absent on older servers that don't return one). */
  steerId?: string;
  status: QueuedSteerStatus;
  createdAt: number;
  /** Set once the row is leaving the queue (delivered, edited or removed). */
  acknowledgedAt?: number;
  /** An action on this row is in flight. */
  busy?: boolean;
  /** Held client-side while a finishing turn settles (auto-merged & sent once ready). */
  localOnly?: boolean;
  /** Queued before this page showed the thread: never sent on its own (TON-129). */
  restored?: boolean;
}

/**
 * Combine multiple queued steers into one message (blank-line separated text +
 * concatenated attachments) so they are delivered together instead of one by one.
 */
export function mergeQueuedSteers(
  items: readonly Pick<QueuedSteer, "text" | "pasted" | "attachments" | "replyTo">[],
): { text: string; pasted: readonly PastedPart[]; attachments?: TurnAttachment[]; replyTo?: TurnReplyRef } {
  const attachments: TurnAttachment[] = [];
  let replyTo: TurnReplyRef | undefined;
  for (const item of items) {
    if (!replyTo && item.replyTo) {
      replyTo = item.replyTo;
    }
    if (item.attachments && item.attachments.length > 0) {
      attachments.push(...item.attachments);
    }
  }
  const message = joinMessages(items.map((item) => ({
    text: item.text, pasted: item.pasted ?? clipboardRanges(item.text, item.attachments),
  })));
  const outgoing = withClipboardRanges(message.text, message.pasted, attachments);
  return {
    ...message,
    attachments: outgoing.length > 0 ? outgoing : undefined,
    ...(replyTo ? { replyTo } : {}),
  };
}

/** Minimum time a queued row stays visible so it never just flashes. */
export const STEER_ROW_MIN_VISIBLE_MS = 900;
/** Exit animation length for a leaving row. */
export const STEER_ROW_EXIT_MS = 200;

/** Steer ids the stream shows as picked up by the agent (including merged ones). */
export function collectDeliveredSteerIds(
  stream:
    | { blockOrder: readonly string[]; blocksById: Readonly<Record<string, ChatBlock>> }
    | undefined,
): Set<string> {
  const ids = new Set<string>();
  if (!stream) return ids;
  for (const id of stream.blockOrder) {
    const blk = stream.blocksById[id];
    if (blk?.kind !== "steer") continue;
    if (blk.steerId) ids.add(blk.steerId);
    for (const mid of blk.mergedSteerIds ?? []) ids.add(mid);
  }
  return ids;
}

/**
 * Mark queued steers delivered once the stream shows them on their turn
 * (pure; unit-tested). Matches by `steerId` when available (preventing stuck
 * rows on duplicate steer text) and falls back to counting turn steers.
 * Returns null when nothing changed.
 */
export function acknowledgeSteers(
  queue: readonly QueuedSteer[],
  getTurnSteers: (turnId: string) => readonly string[] | undefined,
  now: number,
  deliveredSteerIds?: ReadonlySet<string>,
): QueuedSteer[] | null {
  let changed = false;
  const next = queue.map((item) => {
    if (item.acknowledgedAt !== undefined || !item.turnId) return item;
    if (item.steerId && deliveredSteerIds?.has(item.steerId)) {
      changed = true;
      return { ...item, status: "delivered" as const, acknowledgedAt: now };
    }
    const target = item.text.trim();
    const count = (getTurnSteers(item.turnId) ?? []).filter(
      (s) => s.trim() === target,
    ).length;
    if (item.status === "delivered" || count > item.baseline) {
      changed = true;
      return { ...item, status: "delivered" as const, acknowledgedAt: now };
    }
    return item;
  });
  return changed ? next : null;
}

/**
 * Queued steers whose turn is over without them being consumed — they go back
 * to the composer so nothing the user typed is lost (pure; unit-tested).
 * `liveActiveTurnId` (from `detail.liveActive && detail.activeTurnId`) guards
 * against treating steers as undelivered while the server still confirms the
 * turn is live.
 */
export function findUndeliveredSteers(
  queue: readonly QueuedSteer[],
  activeTurnId: string | null,
  liveActiveTurnId?: string | null,
): QueuedSteer[] {
  return queue.filter(
    (item) =>
      item.acknowledgedAt === undefined &&
      !item.localOnly &&
      !item.restored &&
      item.status === "queued" &&
      item.turnId !== null &&
      item.turnId !== activeTurnId &&
      item.turnId !== (liveActiveTurnId ?? null),
  );
}

export interface RestoredSteerSettlement {
  /** Rows to forget: their turn is gone (rewound or deleted). */
  drop: QueuedSteer[];
  /** Rows to put back in the composer: their turn ended without them, or it is unknown. */
  toComposer: QueuedSteer[];
}

/**
 * Settle queued messages restored from storage on a page load against the server's view of
 * the thread (pure; unit-tested). They are never sent on their own (TON-129): another tab or
 * browser may have rewound the conversation, consumed or withdrawn the steer since.
 * - While the server confirms their turn is still live they wait (the server still holds
 *   them; the stream marks them delivered when the agent picks them up).
 * - When their turn no longer exists (`turnExists` is false) they are dropped.
 * - Otherwise (the turn ended, or a message held locally that never reached the server) they
 *   go back to the composer, so nothing the user typed is lost and nothing is replayed.
 * Call only once the thread's server detail has loaded, never on a disk snapshot.
 */
export function settleRestoredSteers(
  queue: readonly QueuedSteer[],
  opts: {
    liveActiveTurnId: string | null;
    turnExists: (turnId: string) => boolean;
  },
): RestoredSteerSettlement {
  const drop: QueuedSteer[] = [];
  const toComposer: QueuedSteer[] = [];
  for (const item of queue) {
    if (
      !item.restored ||
      item.acknowledgedAt !== undefined ||
      item.status !== "queued" ||
      item.busy
    ) {
      // Not restored, already leaving, or a request about it is still in flight.
      continue;
    }
    if (item.turnId && opts.liveActiveTurnId && item.turnId === opts.liveActiveTurnId) {
      continue;
    }
    if (item.turnId && !opts.turnExists(item.turnId)) {
      drop.push(item);
      continue;
    }
    toComposer.push(item);
  }
  return { drop, toComposer };
}

/**
 * Locally-held steers (`localOnly`) only auto-flush once the thread is idle
 * (`!isStreaming`). Retrying on a timer while a turn is still streaming (e.g.
 * draining with closed stdin, or after reloading a `"sending"` row) would
 * bounce off `409 turn_already_active` and flicker the queue + transcript.
 */
export function shouldAutoFlushLocalSteers(
  queue: readonly QueuedSteer[],
  opts: { ready: boolean; isStreaming: boolean },
): boolean {
  if (!opts.ready || opts.isStreaming) return false;
  return queue.some(
    (item) =>
      item.localOnly && !item.restored && item.acknowledgedAt === undefined && !item.busy,
  );
}

export interface SteerQueueProps {
  items: readonly QueuedSteer[];
  onEdit: (item: QueuedSteer) => void;
  onSendNow: (item: QueuedSteer) => void;
  onRemove: (item: QueuedSteer) => void;
  interruptPending?: boolean;
  /**
   * Set while the thread's repository is still being cloned or prepared ("acme/web"): queued
   * rows say they start when it is ready, and there is no running turn to interrupt.
   */
  waitingFor?: string;
}

function QueueIconButton({
  label,
  hint,
  onClick,
  disabled,
  children,
  slot,
}: {
  label: string;
  hint: string;
  onClick: () => void;
  disabled?: boolean;
  children: React.ReactNode;
  slot: string;
}): React.JSX.Element {
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <Pressable
            type="button"
            aria-label={label}
            disabled={disabled}
            onClick={onClick}
            data-slot={slot}
            className="inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:bg-secondary focus-visible:text-foreground disabled:cursor-default disabled:opacity-40 disabled:hover:bg-transparent"
          />
        }
      >
        {children}
      </TooltipTrigger>
      <TooltipContent side="top">{hint}</TooltipContent>
    </Tooltip>
  );
}

function QueueRow({
  item,
  onEdit,
  onSendNow,
  onRemove,
  interruptPending,
  waitingFor,
}: {
  item: QueuedSteer;
  onEdit: (item: QueuedSteer) => void;
  onSendNow: (item: QueuedSteer) => void;
  onRemove: (item: QueuedSteer) => void;
  interruptPending: boolean;
  waitingFor?: string;
}): React.JSX.Element {
  // Grow from 0 → full height on mount and back to 0 when leaving, so the
  // composer below never jumps.
  const [entered, setEntered] = React.useState(false);
  React.useEffect(() => {
    const raf = window.requestAnimationFrame(() => setEntered(true));
    return () => window.cancelAnimationFrame(raf);
  }, []);
  const leaving = item.acknowledgedAt !== undefined;
  const open = entered && !leaving;
  // Local-only items and server-queued items with a receipt id can be edited/removed.
  const cancellable = (Boolean(item.localOnly) || Boolean(item.steerId)) && item.status === "queued";
  const incomplete = isIncomplete(item.pasted);
  const imageCount = (item.attachments ?? []).filter((a) => a.kind === "image").length;
  const waiting = waitingFor !== undefined && item.status !== "delivered";
  const label =
    item.status === "sending"
      ? "Sending"
      : item.status === "delivered"
        ? "Injected"
        : waiting
          ? "Queued"
          : "Next step";
  const statusHint =
    item.status === "sending"
      ? "Sending steer to the running agent…"
      : item.status === "delivered"
        ? "Picked up by the agent"
        : waiting
          ? queuedForCheckoutHint(waitingFor)
          : item.localOnly
          ? "Queued — will combine and send automatically as soon as the thread is ready"
          : "Will steer the running turn at the next step (multiple queued messages merge together)";

  return (
    <div
      data-slot="steer-queue-row"
      data-status={item.status}
      data-leaving={leaving || undefined}
      aria-hidden={leaving || undefined}
      className={cn(
        "grid transition-[grid-template-rows,opacity] duration-200 ease-out",
        open ? "grid-rows-[1fr] opacity-100" : "grid-rows-[0fr] opacity-0",
      )}
    >
      <div className="min-h-0 overflow-hidden">
        <div className="flex items-start gap-2.5 px-3 py-2">
          <Tooltip>
            <TooltipTrigger
              render={
                <span className="mt-[3px] w-16 shrink-0 cursor-default text-[11px] leading-4 font-medium text-muted-foreground-3" />
              }
            >
              {item.status === "sending" || item.status === "queued" ? (
                <TextShimmer tone="tertiary" className="text-[11px]">
                  {label}
                </TextShimmer>
              ) : (
                label
              )}
            </TooltipTrigger>
            <TooltipContent side="top">{statusHint}</TooltipContent>
          </Tooltip>
          <div className="min-w-0 flex-1">
            <p className="line-clamp-2 text-[13px] leading-5 break-words whitespace-pre-wrap text-foreground/90">
              <InlineHighlightedText text={item.text} attachments={item.attachments} pasted={item.pasted} />
            </p>
            {imageCount > 0 && (
              <span className="mt-0.5 inline-flex items-center gap-1 text-[11.5px] text-muted-foreground-3">
                <ImageIcon className="size-3" />
                {imageCount === 1 ? "1 image" : `${imageCount} images`}
              </span>
            )}
            {waiting && (
              <span
                data-slot="steer-queue-waiting"
                className="mt-0.5 block truncate text-[11.5px] leading-4 text-muted-foreground-3"
              >
                {queuedForCheckoutHint(waitingFor)}
              </span>
            )}
          </div>
          <div className="-my-0.5 flex shrink-0 items-center gap-0.5">
            <QueueIconButton
              slot="steer-edit"
              label="Edit queued message"
              hint="Edit — take it back into the composer"
              onClick={() => onEdit(item)}
              // Taking back a message the server still has whole would lose its pasted text.
              disabled={!cancellable || item.busy || leaving || Boolean(item.steerId && incomplete)}
            >
              <Pencil className="size-3.5" />
            </QueueIconButton>
            {!waiting && (
            <QueueIconButton
              slot="steer-send-now"
              label="Send now"
              hint="Send queued messages together without stopping subagents"
              onClick={() => onSendNow(item)}
              disabled={interruptPending || item.busy || leaving || item.status === "sending" || incomplete}
            >
              <ArrowUp className="size-3.5" />
            </QueueIconButton>
            )}
            <QueueIconButton
              slot="steer-remove"
              label="Remove queued message"
              hint="Remove"
              onClick={() => onRemove(item)}
              disabled={!cancellable || item.busy || leaving}
            >
              <X className="size-3.5" />
            </QueueIconButton>
          </div>
        </div>
      </div>
    </div>
  );
}

/**
 * Queued message stack docked above the composer: messages sent while the agent
 * runs wait here ("Queued") until the harness consumes them, and can be edited,
 * sent right away (interrupt), or removed.
 */
export function SteerQueue({
  items,
  onEdit,
  onSendNow,
  onRemove,
  interruptPending = false,
  waitingFor,
}: SteerQueueProps): React.JSX.Element | null {
  if (items.length === 0) return null;
  const allLeaving = items.every((item) => item.acknowledgedAt !== undefined);
  return (
    <div
      data-slot="steer-queue"
      className={cn(
        "overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-[var(--card-hairline)] bg-card shadow-[var(--sh-card)] transition-opacity duration-200",
        allLeaving && "opacity-0",
      )}
    >
      <div className="no-scrollbar max-h-[148px] overflow-y-auto [&>[data-slot=steer-queue-row]+[data-slot=steer-queue-row]]:border-t-[0.5px] [&>[data-slot=steer-queue-row]+[data-slot=steer-queue-row]]:border-border-1">
        {items.map((item) => (
          <QueueRow
            key={item.id}
            item={item}
            onEdit={onEdit}
            onSendNow={onSendNow}
            onRemove={onRemove}
            interruptPending={interruptPending}
            waitingFor={waitingFor}
          />
        ))}
      </div>
    </div>
  );
}
