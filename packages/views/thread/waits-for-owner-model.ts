import type { WaitsForOwner } from "@ton618/core";

/** What "Read now" sends: the owner's own message, so the turn runs on their account and reads all that waits. */
export const READ_WAITING_MESSAGE = "Read what is waiting for you.";

const DID: Record<string, string> = {
  completed: "is done",
  failed: "failed",
  question_requested: "has a question",
  approval_requested: "asks for approval",
  plan_proposed: "proposed a plan",
};

/** One line for all of it (TON-499): the update itself when it is one, else how many. */
export function waitsForOwnerText(items: readonly WaitsForOwner[]): string | null {
  const first = items[0];
  if (!first) return null;
  // It doesn't come along with their next message.
  const readNow = items.some((i) => i.readNow);
  const names = new Set(items.map((i) => i.personName ?? ""));
  const whose = names.size === 1 && first.personName ? `${first.personName}'s crew` : null;
  if (items.length > 1) {
    if (readNow) return `${items.length} updates${whose ? ` from ${whose}` : ""} are waiting.`;
    return `${items.length} updates from ${whose ?? "crew that other people set to work"} are waiting. They are read with your next message.`;
  }
  if (!first.threadCode) return readNow ? "An update is waiting." : "An update that another person set off is waiting. It is read with your next message.";
  const did = first.kind === "crew_update" ? (DID[first.status ?? ""] ?? "has an update") : "sent a message";
  return `${whose ?? "Crew"} ${first.threadCode} ${did}.${readNow ? "" : " It is read with your next message."}`;
}
