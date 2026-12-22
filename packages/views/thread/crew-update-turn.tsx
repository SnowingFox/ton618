import * as React from "react";
import { useDeliveredCrewReplyIds, type ChatBlock, type TurnRecord } from "@ton618/core";
import { ErrorBoundary, StreamingMarkdown } from "@ton618/ui";
import { ChatAnswerBubble, ChatCaptainColumn, type ChatRoom } from "../workstreams/chat-presentation";
import { formatChatTime, formatChatTimeFull } from "../workstreams/workstream-model";
import { crewRequests, crewSteerLabels, type CrewUpdateDecision } from "./crew-update-decision";
import { crewTurnView, type CrewTurnView } from "./crew-update-visibility";
import {
  captainOwnerText,
  collectCrewReplies,
  crewUpdateLabel,
  pairCrewReplies,
  unpairedReplies,
  type CrewReplyEntry,
} from "./crew-update-model";
import { CrewUpdateRow } from "./crew-update-row";
import { CrewSteerLabelsContext } from "./crew-steer-labels";
import type { InboundMessage } from "./inbound-message-model";
import type { TurnSegment } from "./transcript-model";

/** The captain's text for the owner: the last one the turn shows. */
function lastCaptainText(blocks: readonly ChatBlock[], shown: ReadonlySet<ChatBlock> | undefined): string {
  const last = blocks.findLast((b) => b.kind === "text" && shown?.has(b));
  return last?.kind === "text" ? captainOwnerText(last.content) : "";
}

/** Earlier captain narration in the turn (everything but the last text), for the expanded line. */
function narrationText(segments: readonly TurnSegment[], last: string): string {
  const parts: string[] = [];
  for (const seg of segments) {
    for (const b of seg.pureTextBlocks) parts.push(b.content);
    if (seg.finalTextBlock) parts.push(seg.finalTextBlock.content);
  }
  return parts
    .map((p) => captainOwnerText(p))
    .filter((p) => p && p !== last)
    .join("\n\n");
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
    () => orFullTurn<CrewTurnView>(() => crewTurnView({ inChat, inbound, turn, segments, chronological, hasSetupView, isActiveTurn }), { mode: "full", hidePrompt: false, segments, decision: FULL_TURN }),
    [inChat, inbound, turn, segments, chronological, hasSetupView, isActiveTurn],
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
  segments: readonly TurnSegment[];
  decision: CrewUpdateDecision;
  /** The captain's texts the turn shows (`shownTexts`). */
  shown: ReadonlySet<ChatBlock> | undefined;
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
  segments,
  decision,
  shown,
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
  const ownerText = working ? "" : lastCaptainText(blocks, shown);
  const narration = working ? "" : narrationText(segments, ownerText);
  const endIso = turn.completedAt ?? turn.startedAt;
  return (
    <article data-slot="turn-view" data-turn-id={turn.id} data-crew-update="true" id={`turn-${turn.id}`} className="flex flex-col gap-1.5 py-1">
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
      {ownerText && (
        <ChatCaptainColumn
          room={room}
          working={false}
          timestamp={formatChatTime(endIso) || undefined}
          timestampTooltip={formatChatTimeFull(endIso) || undefined}
          timestampIso={endIso}
        >
          <ChatAnswerBubble>
            <StreamingMarkdown
              content={ownerText}
              isStreaming={false}
              mode="full"
              onUrlClick={onUrlClick}
              onFileClick={onFileClick}
              className="text-[12.5px] leading-[1.55] text-foreground [&_li]:leading-[1.55] [&_p]:leading-[1.55]"
            />
          </ChatAnswerBubble>
        </ChatCaptainColumn>
      )}
    </article>
  );
}

/** Provides the crew steer labels of one full turn to its steer rows (TON-349 L3). */
export function CrewSteerLabels({ labels, children }: { labels: ReturnType<typeof crewSteerLabels> | null; children: React.ReactNode }) {
  return <CrewSteerLabelsContext.Provider value={labels}>{children}</CrewSteerLabelsContext.Provider>;
}
