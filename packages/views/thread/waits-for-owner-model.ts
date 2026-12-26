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

/** One line for all of it (TON-499): how many. Whose they are is its tooltip (TON-535). */
export function waitsForOwnerText(items: readonly WaitsForOwner[]): { text: string; hint: string } | null {
  const first = items[0];
  if (!first) return null;
  const names = new Set(items.map((i) => i.personName ?? ""));
  const whose = names.size === 1 && first.personName ? `${first.personName}'s crew` : null;
  if (items.length > 1) {
    return { text: `${items.length} updates waiting`, hint: `From ${whose ?? "crew that other people set to work"}. They are read with your next message.` };
  }
  const text = "1 update waiting";
  if (!first.threadCode) return { text, hint: "Another person set it off. It is read with your next message." };
  const did = first.kind === "crew_update" ? (DID[first.status ?? ""] ?? "has an update") : "sent a message";
  return { text, hint: `${whose ?? "Crew"} ${first.threadCode} ${did}. It is read with your next message.` };
}
