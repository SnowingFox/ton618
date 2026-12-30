import type { TurnRecord } from "@ton618/core";

/** Messages that the server keeps for the next turn, besides a person's own (lastingKinds in message_delivery.go). */
const KEPT_SOURCES = new Set(["thread", "crew_update", "connector", "issue_comment", "pull_request"]);

/**
 * What a stopped turn says under its message (TON-635): whether the agent knows of it. An unread one goes to the agent with
 * the next message, unless it went back to the composer. A command and what ton618 starts by itself don't come again.
 */
export function cancelledLabel(turn: Pick<TurnRecord, "delivery" | "source" | "userMessage">): string {
  if (turn.delivery === "withdrawn") return "Cancelled · back in the composer";
  if (turn.delivery !== "pending") return "Cancelled";
  const kept = !turn.source || KEPT_SOURCES.has(turn.source.kind);
  const command = /^\s*\/[A-Za-z][\w.:-]*(?:\s|$)/.test(turn.userMessage);
  return kept && !command ? "Cancelled · not read yet, goes along with the next message" : "Cancelled";
}
