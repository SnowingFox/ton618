import type { TurnRecord } from "@ton618/core";

/**
 * What a stopped turn says under its message (TON-635): whether the agent knows of it. An unread one goes to the agent with
 * the next message, unless it went back to the composer.
 */
export function cancelledLabel(turn: Pick<TurnRecord, "delivery">): string {
  if (turn.delivery === "withdrawn") return "Cancelled · back in the composer";
  if (turn.delivery === "pending") return "Cancelled · not read yet, goes along with the next message";
  return "Cancelled";
}
