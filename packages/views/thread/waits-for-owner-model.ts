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

const hint = (...sentences: (string | false)[]) => sentences.filter(Boolean).join(" ") || undefined;

/** One line for all of it (TON-499): how many. Whose they are is its tooltip (TON-535). */
export function waitsForOwnerText(items: readonly WaitsForOwner[]): { text: string; hint?: string } | null {
  const first = items[0];
  if (!first) return null;
  // It doesn't come along with their next message.
  const readNow = items.some((i) => i.readNow);
  const names = new Set(items.map((i) => i.personName ?? ""));
  const whose = names.size === 1 && first.personName ? `${first.personName}'s crew` : null;
  if (items.length > 1) {
    return { text: `${items.length} updates waiting`, hint: hint(whose ? `From ${whose}.` : !readNow && "From crew that other people set to work.", !readNow && "They are read with your next message.") };
  }
  const text = "1 update waiting", then = !readNow && "It is read with your next message.";
  if (!first.threadCode) return { text, hint: hint(!readNow && "Another person set it off.", then) };
  const did = first.kind === "crew_update" ? (DID[first.status ?? ""] ?? "has an update") : "sent a message";
  return { text, hint: hint(`${whose ?? "Crew"} ${first.threadCode} ${did}.`, then) };
}
