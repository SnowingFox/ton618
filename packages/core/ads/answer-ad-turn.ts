import type { TurnRecord } from "../protocol/targets";

/** Where the newest turn stands with its ad. */
export interface AnswerAdTurn {
  turnId: string;
  message: string;
  /** The answer is being written in front of the reader: the moment to ask for its ad. */
  ask: boolean;
  /** The answer is finished, so its ad may show under it. */
  show: boolean;
}

/**
 * The turn an ad belongs to, or null for no ad: only the newest one, and only the reader's own
 * message (never a teammate's, an agent's or an integration's). An ad is asked for only while the
 * answer is written, so opening or reloading a finished thread never makes one pop in. A turn that
 * failed or was stopped has no answer to stand under.
 */
export function answerAdTurn(
  turn: Pick<TurnRecord, "id" | "status" | "userMessage" | "source" | "senderUserId"> | undefined,
  viewerId: string | undefined,
  busy: boolean,
): AnswerAdTurn | null {
  if (!turn || turn.source || !turn.userMessage) return null;
  // The placeholder of a send lasts until the server names the turn; its id is no stable key.
  if (turn.id.startsWith("optimistic-")) return null;
  if (turn.senderUserId && turn.senderUserId !== viewerId) return null;
  const ask = turn.status === "running" || turn.status === "queued";
  if (!ask && turn.status !== "completed") return null;
  return { turnId: turn.id, message: turn.userMessage, ask, show: !busy && !ask };
}
