import * as React from "react";
import { Check, ChevronRight, CornerDownRight } from "lucide-react";
import { useShellStore, type ChatBlock, type TurnRecord } from "@ton618/core";
import {
  DotGridLoader,
  Pressable,
  StreamingMarkdown,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
} from "@ton618/ui";
import { CaptainAvatar } from "../captains/captain-avatar";
import { ThreadEntityChip } from "../entities/entity-chips";
import type { ChatRoom } from "../workstreams/chat-presentation";
import { formatChatTime, formatChatTimeFull } from "../workstreams/workstream-model";
import { ChatTraceDialog } from "./chat-trace-dialog";
import {
  crewStatusWord,
  firstLine,
  replyMatches,
  type CrewReplyEntry,
  type CrewUpdateItem,
  type CrewUpdateLabel,
} from "./crew-update-model";
import { useResolvedThreadRef } from "./inbound-message";

/** Opens a crew thread in the captain's right pane (TON-349); the captain page routes it. */
export function openCrewInPane(captainId: string, crewId: string): void {
  if (!captainId || !crewId) return;
  useShellStore.getState().openRightPanel({ kind: "crew", threadId: captainId, crewId });
}

/** A crew thread chip that opens the crew beside the captain chat instead of navigating. */
function CrewChip({ item, captainId }: { item: { threadId?: string; threadCode?: string; title?: string }; captainId: string }) {
  const resolved = useResolvedThreadRef(item.threadId || undefined, item.threadCode);
  const id = item.threadId || (resolved ? ("threadId" in resolved ? resolved.threadId : resolved.id) : "");
  const title = item.title || resolved?.title;
  if (!id) {
    return <span className="truncate font-mono text-[11.5px] text-muted-foreground-1">{item.threadCode || "crew"}</span>;
  }
  return (
    <ThreadEntityChip
      variant="reference"
      thread={{ id, code: item.threadCode || resolved?.code, title }}
      onNavigateThread={(threadId) => openCrewInPane(captainId, threadId)}
      className="min-w-0 max-w-[16rem] text-[12px] text-foreground/90"
    />
  );
}

const LABEL_TEXT: Record<Exclude<CrewUpdateLabel, null>, string> = {
  needs_captain: "Needs captain",
  answered: "Answered",
};
const LABEL_TIP: Record<Exclude<CrewUpdateLabel, null>, string> = {
  needs_captain: "Waiting for the captain's answer",
  answered: "The captain answered in the crew thread",
};

function CrewLabel({ label }: { label: Exclude<CrewUpdateLabel, null> }) {
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <span
            data-slot="crew-update-label"
            data-label={label}
            className={cn(
              "inline-flex h-[18px] shrink-0 items-center gap-1 rounded-full px-1.5 text-[11px] leading-none",
              label === "needs_captain"
                ? "bg-warning-subtle text-warning-fg"
                : "bg-secondary/80 text-muted-foreground-2",
            )}
          />
        }
      >
        {label === "answered" && <Check className="size-2.5" aria-hidden="true" />}
        {LABEL_TEXT[label]}
      </TooltipTrigger>
      <TooltipContent side="top">{LABEL_TIP[label]}</TooltipContent>
    </Tooltip>
  );
}

/** One reply the captain sent, in the expanded line: "→ TH-7 · Restack on main…". */
function ReplyRow({ reply, captainId }: { reply: CrewReplyEntry; captainId: string }) {
  return (
    <div data-slot="crew-update-reply" className="flex min-w-0 flex-col gap-0.5">
      <div className="flex min-w-0 items-center gap-1 text-micro text-muted-foreground-3">
        <CornerDownRight className="size-3 shrink-0" aria-hidden="true" />
        <span className="shrink-0">{reply.via === "tell" ? "To" : reply.via === "answer" ? "Answered" : reply.via === "approve" ? "Approval for" : "Plan for"}</span>
        <CrewChip item={reply} captainId={captainId} />
      </div>
      {reply.text && (
        <div className="ml-4 min-w-0 rounded-xl rounded-tl-md bg-secondary/60 px-2.5 py-1.5">
          <StreamingMarkdown
            content={reply.text}
            isStreaming={false}
            className="text-[12.5px] leading-[1.55] text-foreground/90 [&_p]:leading-[1.55]"
          />
        </div>
      )}
    </div>
  );
}

export interface CrewUpdateRowProps {
  room: ChatRoom;
  turn: TurnRecord;
  blocks: readonly ChatBlock[];
  items: readonly CrewUpdateItem[];
  replies: readonly CrewReplyEntry[];
  label: CrewUpdateLabel;
  working: boolean;
  durationMs?: number;
  /** The captain's own text in this turn (the owner-facing part stays a normal bubble below). */
  narration?: string;
}

/**
 * One crew update in the captain chat (TON-349, Capy's update line): the captain's avatar, the
 * crew thread(s), what they did and whether they are waiting on the captain; collapsed, a muted
 * preview of the captain's last reply; expanded, each crew item's report, every reply and the
 * turn's steps. Chips open the crew thread in the right pane.
 */
export function CrewUpdateRow({
  room,
  turn,
  blocks,
  items,
  replies,
  label,
  working,
  durationMs,
  narration,
}: CrewUpdateRowProps): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  const [traceOpen, setTraceOpen] = React.useState(false);
  const captainId = room.captain.id;
  const lastReply = replies[replies.length - 1];
  const first = items[0];
  const extra = items.length - 1;
  const endIso = turn.completedAt ?? turn.startedAt;
  const time = formatChatTime(endIso);
  const steps = blocks.filter((b) => b.kind === "tool_call").length;
  const status = first ? crewStatusWord(first.status) : "";
  const summary = items.length === 1 ? first?.summary : undefined;
  const bodyId = `crew-update-${turn.id}`;

  return (
    <div
      data-slot="crew-update-row"
      data-label={label ?? undefined}
      data-open={open ? "true" : undefined}
      className="group/crewrow grid min-w-0 grid-cols-[1.5rem_minmax(0,1fr)] gap-x-2"
    >
      <span className="flex w-6 pt-px">
        <CaptainAvatar
          avatar={room.captain.avatar}
          name={room.captain.name}
          seed={room.captain.id}
          size={20}
          className="size-5 rounded-(--radius-inner)"
        />
      </span>
      <div className="flex min-w-0 flex-col gap-0.5">
        <div className="flex min-h-6 min-w-0 items-center gap-1.5 text-[12.5px] text-muted-foreground-2">
          <span className="flex min-w-0 shrink items-center gap-1 overflow-hidden">
            {first && <CrewChip item={first} captainId={captainId} />}
            {extra > 0 && <span className="shrink-0 text-muted-foreground-3 tabular-nums">+{extra}</span>}
          </span>
          {status && <span className="shrink-0">{status}</span>}
          {summary && (
            <span className="hidden min-w-0 truncate text-muted-foreground-3 sm:inline" title={summary}>
              · {summary}
            </span>
          )}
          {label && <CrewLabel label={label} />}
          <span className="ml-auto flex shrink-0 items-center gap-1 pl-1">
            {working ? (
              <DotGridLoader size={10} label="Captain is working" className="text-muted-foreground-2" />
            ) : (
              time && (
                <time
                  dateTime={endIso}
                  title={formatChatTimeFull(endIso)}
                  className="text-[10.5px] text-muted-foreground-3 tabular-nums"
                >
                  {time}
                </time>
              )
            )}
            <Pressable
              type="button"
              aria-expanded={open}
              aria-controls={bodyId}
              aria-label={open ? "Hide what the captain did" : "Show what the captain did"}
              onClick={() => setOpen((o) => !o)}
              className="inline-flex size-5 cursor-pointer items-center justify-center rounded-[4px] text-muted-foreground-3 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40"
            >
              <ChevronRight
                className={cn("size-3.5 transition-transform duration-150 motion-reduce:transition-none", open && "rotate-90")}
                aria-hidden="true"
              />
            </Pressable>
          </span>
        </div>
        {!open && lastReply?.text && (
          <p
            data-slot="crew-update-preview"
            className="min-w-0 truncate text-[12px] text-muted-foreground-3"
            title={lastReply.text}
          >
            <span className="text-muted-foreground-2">{room.captain.name}:</span> {firstLine(lastReply.text)}
          </p>
        )}
        {open && (
          <div id={bodyId} data-slot="crew-update-body" className="glass-rise-in flex min-w-0 flex-col gap-2 pt-1 pb-1">
            {items.map((it, idx) => (
              <div key={`${it.threadId || it.threadCode}-${idx}`} className="flex min-w-0 flex-col gap-1">
                <div className="flex min-w-0 items-center gap-1.5 text-micro text-muted-foreground-2">
                  <CrewChip item={it} captainId={captainId} />
                  <span className="shrink-0">{crewStatusWord(it.status)}</span>
                  {it.issueCode && <span className="shrink-0 font-mono text-muted-foreground-3">{it.issueCode}</span>}
                </div>
                {it.summary && <p className="text-[12px] leading-[1.5] break-words text-muted-foreground-1">{it.summary}</p>}
                {replies.filter((r) => replyMatches(r, it)).map((r, ri) => (
                  <ReplyRow key={ri} reply={r} captainId={captainId} />
                ))}
              </div>
            ))}
            {replies
              .filter((r) => !items.some((it) => replyMatches(r, it)))
              .map((r, ri) => (
                <ReplyRow key={`other-${ri}`} reply={r} captainId={captainId} />
              ))}
            {narration && (
              <p className="text-[12px] leading-[1.5] break-words whitespace-pre-wrap text-muted-foreground-2">{narration}</p>
            )}
            {steps > 0 && (
              <Pressable
                type="button"
                onClick={() => setTraceOpen(true)}
                className="w-fit cursor-pointer text-micro text-muted-foreground-3 outline-none hover:text-foreground focus-visible:underline"
              >
                View steps · {steps}
              </Pressable>
            )}
          </div>
        )}
      </div>
      {traceOpen && (
        <ChatTraceDialog
          open
          onOpenChange={setTraceOpen}
          turnId={turn.id}
          blocks={blocks}
          threadId={captainId}
          captainName={room.captain.name}
          timestamp={time}
          stepCount={steps}
          durationMs={durationMs}
        />
      )}
    </div>
  );
}
