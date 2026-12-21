import * as React from "react";
import type { ChatBlock, SteerBlock, TurnRecord } from "@ton618/core";
import { StreamingMarkdown } from "@ton618/ui";
import { ChatAnswerBubble, ChatCaptainColumn, type ChatRoom } from "../workstreams/chat-presentation";
import { formatChatTime, formatChatTimeFull } from "../workstreams/workstream-model";
import { steerPresentation } from "./coalesced-steer-model";
import {
  captainOwnerText,
  collectCrewReplies,
  crewUpdateItems,
  crewUpdateLabel,
  isCrewTrafficTurn,
  type CrewUpdateItem,
} from "./crew-update-model";
import { CrewUpdateRow } from "./crew-update-row";
import { resolveInboundMessage, type InboundMessage } from "./inbound-message-model";
import type { TurnSegment } from "./transcript-model";

/** True when a person steered into the turn: it then keeps its full chat look. */
function personSteered(segments: readonly TurnSegment[], turn: Pick<TurnRecord, "steers">, chronological: boolean): boolean {
  const steers = segments.map((s) => s.steerAfter).filter((s): s is SteerBlock => Boolean(s));
  if (steers.some((s) => steerPresentation(s) !== "inbound")) return true;
  return !chronological && (turn.steers ?? []).some((t) => t.trim() && !resolveInboundMessage(t));
}

/** Crew items from the crew updates that steered into this turn (each one more update). */
function steeredCrewItems(segments: readonly TurnSegment[]): CrewUpdateItem[] {
  const items: CrewUpdateItem[] = [];
  for (const seg of segments) {
    const steer = seg.steerAfter;
    if (!steer || steerPresentation(steer) !== "inbound") continue;
    const inbound = resolveInboundMessage(steer.steerText || steer.text || "", steer.source);
    if (isCrewTrafficTurn(inbound)) items.push(...crewUpdateItems(inbound!));
  }
  return items;
}

/** The captain's last text in the turn, the part it wrote for the owner. */
function lastCaptainText(segments: readonly TurnSegment[]): string {
  for (let i = segments.length - 1; i >= 0; i -= 1) {
    const seg = segments[i]!;
    const text = seg.finalTextBlock?.content ?? seg.pureTextBlocks[seg.pureTextBlocks.length - 1]?.content;
    if (text !== undefined) return captainOwnerText(text);
  }
  return "";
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

export interface CrewUpdateDecision {
  draw: boolean;
  items: CrewUpdateItem[];
}

/**
 * Whether a captain turn draws as a crew update line (TON-349): its prompt is crew traffic, no
 * person steered into it, and it did not fail (a failed turn keeps Retry).
 */
export function useCrewUpdateDecision({
  room,
  inbound,
  turn,
  segments,
  chronological,
}: {
  room: ChatRoom | null;
  inbound: InboundMessage | null;
  turn: TurnRecord;
  segments: readonly TurnSegment[];
  chronological: boolean;
}): CrewUpdateDecision {
  return React.useMemo(() => {
    if (!room || !isCrewTrafficTurn(inbound) || turn.status === "failed") return { draw: false, items: [] };
    if (personSteered(segments, turn, chronological)) return { draw: false, items: [] };
    return { draw: true, items: [...crewUpdateItems(inbound!), ...steeredCrewItems(segments)] };
  }, [room, inbound, turn, segments, chronological]);
}

/**
 * A crew-triggered captain turn in the captain chat (TON-349): one update line (crew, status,
 * Needs captain / Answered, the last reply's preview, expand for replies and steps). When the
 * captain also wrote something for the owner, that text stays a normal captain bubble below.
 */
export function CrewUpdateTurn({
  room,
  turn,
  blocks,
  segments,
  items,
  isActiveTurn,
  durationMs,
  onUrlClick,
  onFileClick,
}: {
  room: ChatRoom;
  turn: TurnRecord;
  blocks: readonly ChatBlock[];
  segments: readonly TurnSegment[];
  items: CrewUpdateItem[];
  isActiveTurn: boolean;
  durationMs?: number;
  onUrlClick: (url: string) => void;
  onFileClick: (path: string, opts?: { isDir?: boolean }) => void;
}): React.JSX.Element {
  const replies = React.useMemo(() => collectCrewReplies(blocks), [blocks]);
  const label = crewUpdateLabel(items, replies);
  const working = isActiveTurn || turn.status === "running" || turn.status === "queued";
  const ownerText = working ? "" : lastCaptainText(segments);
  const narration = working ? "" : narrationText(segments, ownerText);
  const endIso = turn.completedAt ?? turn.startedAt;
  return (
    <article
      data-slot="turn-view"
      data-turn-id={turn.id}
      data-crew-update="true"
      id={`turn-${turn.id}`}
      className="flex flex-col gap-1.5 py-1"
    >
      <CrewUpdateRow
        room={room}
        turn={turn}
        blocks={blocks}
        items={items}
        replies={replies}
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
