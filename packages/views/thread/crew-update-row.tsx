import * as React from "react";
import { Check, ChevronRight } from "lucide-react";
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
import { CrewReplyPreview, CrewReplyRow } from "./crew-reply-text";
import {
  crewStatusWord,
  isCrewReplyBlock,
  type CrewReplyEntry,
  type CrewRequestPair,
  type CrewUpdateItem,
  type CrewUpdateLabel,
} from "./crew-update-model";
import { useResolvedThreadRef } from "./inbound-message";
import { presentToolCall } from "./tool-presentation";
import { AttachmentThumbnails } from "./turn-attachments";

/** Opens a crew thread in the captain's right pane (TON-349); the captain page routes it. */
export function openCrewInPane(captainId: string, crewId: string): void {
  if (!captainId || !crewId) return;
  useShellStore.getState().openRightPanel({ kind: "crew", threadId: captainId, crewId });
}

/** A crew thread chip that opens the crew beside the captain chat instead of navigating. */
export function CrewChip({ item, captainId }: { item: { threadId?: string; threadCode?: string; title?: string }; captainId: string }) {
  const resolved = useResolvedThreadRef(item.threadId || undefined, item.threadCode);
  const id = item.threadId || (resolved ? ("threadId" in resolved ? resolved.threadId : resolved.id) : "");
  const title = item.title || resolved?.title;
  if (!id) {
    return <span className="truncate font-mono text-[11.5px] text-muted-foreground-1">{item.threadCode || "crew thread"}</span>;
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

const LABEL_TEXT: Record<Exclude<CrewUpdateLabel, null>, string> = { needs_captain: "Needs captain", answered: "Answered" };
const LABEL_TIP: Record<Exclude<CrewUpdateLabel, null>, string> = {
  needs_captain: "Waiting for the captain's answer",
  answered: "The captain answered in the crew thread",
};

/** The Needs captain / Answered pill (also used on crew rows inside a person's turn, L3). */
export function CrewLabel({ label }: { label: Exclude<CrewUpdateLabel, null> }) {
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <span
            data-slot="crew-update-label"
            data-label={label}
            className={cn(
              "inline-flex h-[18px] shrink-0 items-center gap-1 rounded-full px-1.5 text-[11px] leading-none",
              label === "needs_captain" ? "bg-warning-subtle text-warning-fg" : "bg-secondary/80 text-muted-foreground-2",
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

/** One crew request in the expanded line: who, what, the whole message and its files. */
function RequestBody({ item, captainId }: { item: CrewUpdateItem; captainId: string }) {
  return (
    <div className="flex min-w-0 flex-col gap-1">
      <div className="flex min-w-0 items-center gap-1.5 text-micro text-muted-foreground-2">
        <CrewChip item={item} captainId={captainId} />
        <span className="shrink-0">{crewStatusWord(item.status)}</span>
        {item.issueCode && <span className="shrink-0 font-mono text-muted-foreground-3">{item.issueCode}</span>}
      </div>
      {item.attachments && item.attachments.length > 0 && <AttachmentThumbnails attachments={item.attachments} />}
      {item.body && (
        <StreamingMarkdown
          content={item.body}
          isStreaming={false}
          className="text-[12px] leading-[1.5] text-muted-foreground-1 [&_p]:leading-[1.5]"
        />
      )}
    </div>
  );
}

/** Steps the trace dialog can actually show (the hidden crew-reply records don't count, L1). */
function displayableSteps(blocks: readonly ChatBlock[]): ChatBlock[] {
  return blocks.filter((b) => b.kind === "tool_call" && !isCrewReplyBlock(b) && presentToolCall(b)?.kind !== "hidden");
}

export interface CrewUpdateRowProps {
  room: ChatRoom;
  turn: TurnRecord;
  blocks: readonly ChatBlock[];
  pairs: readonly CrewRequestPair[];
  extraReplies: readonly CrewReplyEntry[];
  label: CrewUpdateLabel;
  working: boolean;
  durationMs?: number;
  /** The captain's own text in this turn other than its final message. */
  narration?: string;
}

/**
 * One crew update in the captain chat (TON-349, Capy's update line): the captain's avatar, the
 * crew thread(s), what they did and whether they wait on the captain; collapsed, a preview of the
 * captain's last reply (read with the viewer's crew access); expanded, every request in full with
 * its files, the reply under the request it answered, and the turn's steps.
 */
export function CrewUpdateRow({ room, turn, blocks, pairs, extraReplies, label, working, durationMs, narration }: CrewUpdateRowProps): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  const [traceOpen, setTraceOpen] = React.useState(false);
  const captainId = room.captain.id;
  const allReplies = React.useMemo(
    () => [...pairs.map((p) => p.reply).filter((r): r is CrewReplyEntry => Boolean(r)), ...extraReplies].sort((a, b) => a.seq - b.seq),
    [pairs, extraReplies],
  );
  const lastReply = allReplies[allReplies.length - 1];
  const first = pairs[0]?.item;
  const extra = pairs.length - 1;
  const endIso = turn.completedAt ?? turn.startedAt;
  const time = formatChatTime(endIso);
  const steps = React.useMemo(() => displayableSteps(blocks), [blocks]);
  const status = first ? crewStatusWord(first.status) : "";
  const summary = pairs.length === 1 ? first?.summary : undefined;
  const bodyId = `crew-update-${turn.id}`;

  return (
    <div
      data-slot="crew-update-row"
      data-label={label ?? undefined}
      data-open={open ? "true" : undefined}
      className="group/crewrow grid min-w-0 grid-cols-[1.5rem_minmax(0,1fr)] gap-x-2"
    >
      <span className="flex w-6 pt-px">
        <CaptainAvatar avatar={room.captain.avatar} name={room.captain.name} seed={room.captain.id} size={20} className="size-5 rounded-(--radius-inner)" />
      </span>
      <div className="flex min-w-0 flex-col gap-0.5">
        <div className="flex min-h-6 min-w-0 items-center gap-1.5 text-[12.5px] text-muted-foreground-2">
          <span className="flex min-w-0 shrink items-center gap-1 overflow-hidden">
            {first && <CrewChip item={first} captainId={captainId} />}
            {extra > 0 && <span className="shrink-0 text-muted-foreground-3 tabular-nums">+{extra}</span>}
          </span>
          {status && <span className="shrink-0">{status}</span>}
          {summary && (
            <span className="hidden min-w-0 truncate text-muted-foreground-3 sm:inline">· {summary}</span>
          )}
          {label && <CrewLabel label={label} />}
          <span className="ml-auto flex shrink-0 items-center gap-1 pl-1">
            {working ? (
              <DotGridLoader size={10} label="Captain is working" className="text-muted-foreground-2" />
            ) : (
              time && (
                <time dateTime={endIso} title={formatChatTimeFull(endIso)} className="text-[10.5px] text-muted-foreground-3 tabular-nums">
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
              <ChevronRight className={cn("size-3.5 transition-transform duration-150 motion-reduce:transition-none", open && "rotate-90")} aria-hidden="true" />
            </Pressable>
          </span>
        </div>
        {!open && <CrewReplyPreview captainId={captainId} captainName={room.captain.name} reply={lastReply} />}
        {open && (
          <div id={bodyId} data-slot="crew-update-body" className="glass-rise-in flex min-w-0 flex-col gap-2.5 pt-1 pb-1">
            {pairs.map((p, idx) => (
              <div key={`${p.item.threadId || p.item.threadCode}-${idx}`} data-slot="crew-update-request" className="flex min-w-0 flex-col gap-1">
                <RequestBody item={p.item} captainId={captainId} />
                {p.reply && <CrewReplyRow captainId={captainId} reply={p.reply} chip={<CrewChip item={p.reply} captainId={captainId} />} />}
              </div>
            ))}
            {extraReplies.map((r, ri) => (
              <CrewReplyRow key={`extra-${r.callId ?? ri}`} captainId={captainId} reply={r} chip={<CrewChip item={r} captainId={captainId} />} />
            ))}
            {narration && <p className="text-[12px] leading-[1.5] break-words whitespace-pre-wrap text-muted-foreground-2">{narration}</p>}
            {steps.length > 0 && (
              <Pressable
                type="button"
                onClick={() => setTraceOpen(true)}
                className="w-fit cursor-pointer text-micro text-muted-foreground-3 outline-none hover:text-foreground focus-visible:underline"
              >
                View steps · {steps.length}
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
          blocks={steps}
          threadId={captainId}
          captainName={room.captain.name}
          timestamp={time}
          stepCount={steps.length}
          durationMs={durationMs}
        />
      )}
    </div>
  );
}
