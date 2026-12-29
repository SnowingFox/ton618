import * as React from "react";
import type { ChatBlock, TurnRecord } from "@ton618/core";
import type { ChatRoom } from "../workstreams/chat-presentation";
import { normalizeAutomationSilentBlocks } from "./chat-silent-turn-model";
import { withNoteForPerson } from "./chat-note-for-person";
import { crewTurnView, finishedPart, type CrewTurnView } from "./crew-update-visibility";
import type { TurnSegment } from "./transcript-model";

const NO_BLOCKS: readonly ChatBlock[] = [];

/** What decides about crew messages never breaks a turn (review v5 M15): on any error the turn draws in full. */
function orFullTurn<T>(derive: () => T, fallback: T): T {
  try {
    return derive();
  } catch (err) {
    console.warn("crew messages not left out", err);
    return fallback;
  }
}

/**
 * The turn as the chat draws it. While a turn that nobody wrote in is running, only its finished part shows,
 * like an ended turn (TON-357). That part keeps its identity while the captain works, so nothing renders.
 */
export function useChatTurn(room: ChatRoom | null, turn: TurnRecord, stored: readonly ChatBlock[], isActiveTurn: boolean) {
  const blocks = React.useMemo(
    () => (room ? withNoteForPerson(turn, normalizeAutomationSilentBlocks(turn, stored)) : stored),
    [room, turn, stored],
  );
  const running = isActiveTurn || turn.status === "running" || turn.status === "queued";
  const last = React.useRef<readonly ChatBlock[]>(NO_BLOCKS);
  const part = React.useMemo(() => {
    if (!room || !running) return null;
    const next = orFullTurn(() => finishedPart(turn, blocks), null);
    const same = next && next.length === last.current.length && next.every((b, i) => b === last.current[i]);
    if (next && !same) last.current = next;
    return next && last.current;
  }, [room, turn, blocks, running]);
  const quiet = part !== null;
  const drawn = React.useMemo<TurnRecord>(() => (quiet ? { ...turn, status: "completed" } : turn), [quiet, turn]);
  return { turn: drawn, blocks: part ?? blocks, isActiveTurn: isActiveTurn && !quiet, ended: !running };
}

/** The turn without the crew messages that stay out of the chat (crew-update-visibility). */
export function useCrewTurnView({ room, turn, segments, blocks, isActiveTurn, ended }: {
  room: ChatRoom | null;
  turn: TurnRecord;
  segments: readonly TurnSegment[];
  blocks: readonly ChatBlock[];
  isActiveTurn: boolean;
  ended: boolean;
}): CrewTurnView {
  const inChat = Boolean(room);
  return React.useMemo(
    () => orFullTurn<CrewTurnView>(() => crewTurnView({ inChat, turn, segments, blocks, isActiveTurn, ended }), { hidePrompt: false, segments }),
    [inChat, turn, segments, blocks, isActiveTurn, ended],
  );
}
