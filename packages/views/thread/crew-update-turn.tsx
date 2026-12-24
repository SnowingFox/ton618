import * as React from "react";
import { useDeliveredCrewReplyIds, type ChatBlock, type TurnRecord } from "@ton618/core";
import { ErrorBoundary, StreamingMarkdown } from "@ton618/ui";
import { ChatAnswerBubble, ChatCaptainColumn, type ChatRoom } from "../workstreams/chat-presentation";
import { formatChatTime, formatChatTimeFull } from "../workstreams/workstream-model";
import { crewRequests, crewSteerLabels, type CrewUpdateDecision } from "./crew-update-decision";
import { crewTurnView, finishedPart, ownerMarks, type CrewTurnView } from "./crew-update-visibility";
import {
  captainOwnerText,
  collectCrewReplies,
  crewUpdateLabel,
  pairCrewReplies,
  unpairedReplies,
  type CrewReplyEntry,
} from "./crew-update-model";
import { CrewUpdateRow } from "./crew-update-row";
import { CAPTAIN_ROW, INBOUND_ROW, UPDATES_LINE, placeTurnRows, type ChatRow } from "./chat-row-groups";
import { ChatRowGap, ChatRowsPublisher } from "./chat-row-rhythm";
import { withNoteForPerson } from "./chat-note-for-person";
import { CrewSteerLabelsContext } from "./crew-steer-labels";
import { EarlierUpdates } from "./earlier-updates";
import { parseTimeMs } from "./transcript-task-resolution";
import type { InboundMessage } from "./inbound-message-model";
import type { TurnSegment } from "./transcript-model";

/** The captain's texts in the turn that `keep` picks, in order, without the silent ones. */
function captainTexts(blocks: readonly ChatBlock[], keep: (block: ChatBlock) => boolean): Array<{ id: string; text: string }> {
  return blocks.flatMap((b) => {
    const text = b.kind === "text" && keep(b) ? captainOwnerText(b.content) : "";
    return text ? [{ id: b.id, text }] : [];
  });
}

/** The full turn, as on main: what any doubt (or error) about the crew line falls back to. */
const FULL_TURN: CrewUpdateDecision = { draw: false, requests: [] };
const NO_REPLIES: CrewReplyEntry[] = [];
const NO_BLOCKS: readonly ChatBlock[] = [];

/** Crew-line derivation never breaks a turn (review v5 M15): on any error the turn draws in full. */
function orFullTurn<T>(derive: () => T, fallback: T): T {
  try {
    return derive();
  } catch (err) {
    console.warn("crew update line skipped", err);
    return fallback;
  }
}

/**
 * The turn as the chat draws it. While a turn that nobody wrote in is running, only its finished part shows,
 * like an ended turn (TON-357). That part keeps its identity while the captain works, so nothing renders.
 */
export function useChatTurn(room: ChatRoom | null, turn: TurnRecord, stored: readonly ChatBlock[], isActiveTurn: boolean) {
  const blocks = React.useMemo(() => (room ? withNoteForPerson(turn, stored) : stored), [room, turn, stored]);
  const last = React.useRef<readonly ChatBlock[]>(NO_BLOCKS);
  const part = React.useMemo(() => {
    if (!room || !(isActiveTurn || turn.status === "running" || turn.status === "queued")) return null;
    const next = orFullTurn(() => finishedPart(turn, blocks), null);
    const same = next && next.length === last.current.length && next.every((b, i) => b === last.current[i]);
    if (next && !same) last.current = next;
    return next && last.current;
  }, [room, turn, blocks, isActiveTurn]);
  const quiet = part !== null;
  const drawn = React.useMemo<TurnRecord>(() => (quiet ? { ...turn, status: "completed" } : turn), [quiet, turn]);
  return { turn: drawn, blocks: part ?? blocks, isActiveTurn: isActiveTurn && !quiet };
}

/**
 * How TurnView treats the crew messages of a turn: left out, or one update line when they need a look
 * (crew-update-visibility), and the Needs captain / Answered label of each crew steer still drawn in a
 * full turn (L3). Any error here draws the whole turn (M15).
 */
export function useCrewTurnView(args: {
  room: ChatRoom | null;
  inbound: InboundMessage | null;
  turn: TurnRecord;
  segments: readonly TurnSegment[];
  blocks: readonly ChatBlock[];
  chronological: boolean;
  hasSetupView: boolean;
  isActiveTurn: boolean;
}): CrewTurnView & { steerLabels: ReturnType<typeof crewSteerLabels> | null } {
  const { room, inbound, turn, segments, blocks, chronological, hasSetupView, isActiveTurn } = args;
  const inChat = Boolean(room);
  const view = React.useMemo(
    () => orFullTurn<CrewTurnView>(() => crewTurnView({ inChat, inbound, turn, segments, marks: ownerMarks(blocks), chronological, hasSetupView, isActiveTurn }), { mode: "full", hidePrompt: false, segments, decision: FULL_TURN }),
    [inChat, inbound, turn, segments, blocks, chronological, hasSetupView, isActiveTurn],
  );
  const labelled = inChat && view.mode === "full" && view.segments.some((seg) => seg.steerAfter?.source);
  const delivered = useDeliveredCrewReplies(room?.captain.id, labelled ? blocks : NO_BLOCKS);
  const steerLabels = React.useMemo(
    () => (labelled && !delivered.failed ? orFullTurn(() => crewSteerLabels(crewRequests(inbound, turn, segments), delivered.replies), null) : null),
    [labelled, delivered.failed, inbound, turn, segments, delivered.replies],
  );
  return { ...view, steerLabels };
}

/**
 * The captain's replies in a turn. `replies` holds only the ones that count as answers (review
 * v3 M8): a server record with an affirmative delivered (or private) read, or a shell fallback
 * the CLI confirmed as delivered. Loading, failed, pending and cancelled reads never count;
 * `all` keeps every reply to show it (as waiting or cancelled).
 */
export function useDeliveredCrewReplies(captainId: string | undefined, blocks: readonly ChatBlock[]) {
  const collected = React.useMemo(() => orFullTurn<CrewReplyEntry[] | null>(() => collectCrewReplies(blocks), null), [blocks]);
  const all = collected ?? NO_REPLIES;
  const deliveredIds = useDeliveredCrewReplyIds(captainId, all.flatMap((r) => (r.callId ? [{ callId: r.callId, crewId: r.threadId }] : [])));
  const deliveredKey = [...deliveredIds].sort().join(",");
  const replies = React.useMemo(
    () => all.filter((r) => !r.callId || deliveredIds.has(r.callId)),
    // eslint-disable-next-line react-hooks/exhaustive-deps -- keyed by the delivered ids' value
    [all, deliveredKey],
  );
  return { all, replies, failed: collected === null };
}

type CrewUpdateTurnProps = {
  room: ChatRoom;
  turn: TurnRecord;
  blocks: readonly ChatBlock[];
  decision: CrewUpdateDecision;
  /** The captain's texts the turn shows (`captainTexts`). */
  shown: ReadonlySet<ChatBlock> | undefined;
  /** The row above the turn, and the turn below it (message groups, TON-382). */
  prev: ChatRow | undefined;
  /** Answers that stay out of the chat: of this turn, and of the turns above since the last row on screen. */
  kept: readonly ChatBlock[] | undefined;
  keptAbove: readonly ChatBlock[];
  nextTurnId: string | undefined;
  isActiveTurn: boolean;
  durationMs?: number;
  onUrlClick: (url: string) => void;
  onFileClick: (path: string, opts?: { isDir?: boolean }) => void;
};

/**
 * A crew message the captain chat keeps (TON-349, TON-357): one update line (crew, status,
 * Needs captain / Answered, a preview of the last reply, expand for every request and reply). When
 * the captain also wrote something for the owner, that text stays a normal captain bubble below.
 * An error while drawing the line shows `fullTurn` (the turn as on main) instead (review v5 M15).
 */
export function CrewUpdateTurn({ fullTurn, ...props }: CrewUpdateTurnProps & { fullTurn: React.ReactNode }): React.JSX.Element {
  return (
    <ErrorBoundary fallback={fullTurn}>
      <CrewUpdateLine {...props} />
    </ErrorBoundary>
  );
}

function CrewUpdateLine({
  room,
  turn,
  blocks,
  decision,
  shown,
  prev,
  kept = NO_BLOCKS,
  keptAbove,
  nextTurnId,
  isActiveTurn,
  durationMs,
  onUrlClick,
  onFileClick,
}: CrewUpdateTurnProps): React.JSX.Element {
  // A reply the crew hasn't taken yet is not an answer (review v2 M8).
  const { all: allReplies, replies } = useDeliveredCrewReplies(room.captain.id, blocks);
  const pairs = React.useMemo(() => pairCrewReplies(decision.requests, replies), [decision.requests, replies]);
  // Pending replies still show (as waiting), after the requests, never as an answer.
  const extra = React.useMemo(() => unpairedReplies(pairs, allReplies), [pairs, allReplies]);
  const label = crewUpdateLabel(pairs);
  const working = isActiveTurn || turn.status === "running" || turn.status === "queued";
  const answers = working ? [] : captainTexts(blocks, (b) => Boolean(shown?.has(b)));
  const narration = working ? "" : captainTexts(blocks, (b) => !shown?.has(b) && !kept.includes(b)).map((n) => n.text).join("\n\n");
  const endIso = turn.completedAt ?? turn.startedAt;
  const startMs = parseTimeMs(turn.startedAt);
  const rows: ChatRow[] = [{ sender: INBOUND_ROW, named: false, startMs, endMs: startMs }];
  if (answers.length > 0) rows.push({ sender: CAPTAIN_ROW, named: true, startMs, endMs: parseTimeMs(endIso) });
  const [line, answer] = placeTurnRows(rows, kept.length > 0 ? UPDATES_LINE : prev, nextTurnId);
  return (
    <article data-slot="turn-view" data-turn-id={turn.id} data-crew-update="true" id={`turn-${turn.id}`} className="flex flex-col gap-1 pt-1">
      <ChatRowsPublisher turnId={turn.id} head={rows[0]} tail={rows[rows.length - 1]} keptFirst={kept} />
      <EarlierUpdates updates={[...keptAbove, ...kept]} onUrlClick={onUrlClick} onFileClick={onFileClick} />
      {line?.gap && <ChatRowGap />}
      <CrewUpdateRow
        room={room}
        turn={turn}
        blocks={blocks}
        pairs={pairs}
        extraReplies={extra}
        label={label}
        working={working}
        durationMs={durationMs}
        narration={narration || undefined}
      />
      {answer?.gap && <ChatRowGap />}
      {answer && (
        <ChatCaptainColumn
          room={room}
          place={answer}
          working={false}
          timestamp={formatChatTime(endIso) || undefined}
          timestampTooltip={formatChatTimeFull(endIso) || undefined}
          timestampIso={endIso}
        >
          {answers.map(({ id, text }) => <ChatAnswerBubble key={id}>
            <StreamingMarkdown
              content={text}
              isStreaming={false}
              mode="full"
              onUrlClick={onUrlClick}
              onFileClick={onFileClick}
              className="text-[12.5px] leading-[1.55] text-foreground [&_li]:leading-[1.55] [&_p]:leading-[1.55]"
            />
          </ChatAnswerBubble>)}
        </ChatCaptainColumn>
      )}
    </article>
  );
}

/** Provides the crew steer labels of one full turn to its steer rows (TON-349 L3). */
export function CrewSteerLabels({ labels, children }: { labels: ReturnType<typeof crewSteerLabels> | null; children: React.ReactNode }) {
  return <CrewSteerLabelsContext.Provider value={labels}>{children}</CrewSteerLabelsContext.Provider>;
}
