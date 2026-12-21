import type { ChatBlock, MessageSourceItem, ToolCallBlock, TurnRecord } from "@ton618/core";
import { isSilentReplyText } from "./chat-silent-turn-model";
import type { InboundMessage } from "./inbound-message-model";

/**
 * Crew traffic in the captain chat (TON-349, Capy model). A captain turn that crew started
 * (a `[crew update]` wake, or a crew thread's `ton threads tell`) is one update line instead of
 * a whole captain turn; what the captain told each crew thread is shown on that line and, in the
 * crew thread, as the captain's own chat message.
 */

/** One crew thread an update line is about. */
export interface CrewUpdateItem {
  threadId: string;
  threadCode?: string;
  title?: string;
  /** completed | failed | plan_proposed | question_requested | approval_requested | message */
  status: string;
  summary?: string;
  issueCode?: string;
}

/** What the captain told one crew thread during the turn. */
export interface CrewReplyEntry {
  /** The crew thread (id when known; the code always when the reply came from a fallback). */
  threadId?: string;
  threadCode?: string;
  title?: string;
  /** tell | answer | approve | plan */
  via: string;
  text: string;
}

export type CrewUpdateLabel = "needs_captain" | "answered" | null;

/** A crew status the captain is expected to act on (until it replies to that crew thread). */
const ACTION_STATUSES = new Set([
  "message",
  "failed",
  "plan_proposed",
  "question_requested",
  "approval_requested",
]);

/**
 * True when a captain turn was started by crew traffic alone: a crew update, or a message from a
 * thread that is not a captain (crew answering or asking). A captain-to-captain message, a
 * person's message, an issue comment or a schedule keep their normal look.
 */
export function isCrewTrafficTurn(inbound: InboundMessage | null): boolean {
  if (!inbound) return false;
  if (inbound.kind === "crew_update") return true;
  return inbound.kind === "thread" && !inbound.isBot;
}

/** The crew threads a crew-traffic turn is about, in the order the server listed them. */
export function crewUpdateItems(inbound: InboundMessage): CrewUpdateItem[] {
  if (inbound.kind === "thread") {
    return [
      {
        threadId: inbound.threadId ?? "",
        threadCode: inbound.threadCode,
        title: inbound.title,
        status: "message",
        summary: firstLine(inbound.body),
      },
    ];
  }
  return inbound.items.map((it: MessageSourceItem) => ({
    threadId: it.threadId,
    threadCode: it.threadCode,
    title: it.title,
    status: it.status || "completed",
    summary: it.summary?.replace(/^[-*•]\s+/, "").trim() || undefined,
    issueCode: it.issueCode,
  }));
}

function inputOf(block: ToolCallBlock): Record<string, unknown> {
  const raw = block.input;
  return raw && typeof raw === "object" && !Array.isArray(raw) ? (raw as Record<string, unknown>) : {};
}

function str(v: unknown): string {
  return typeof v === "string" ? v.trim() : "";
}

/** A captain's crew reply record (`ton618_crew_reply`, server-stamped kind or tool name). */
export function isCrewReplyBlock(block: ChatBlock): block is ToolCallBlock {
  return (
    block.kind === "tool_call" &&
    (block.toolKind === "crew_reply" || block.toolName === "ton618_crew_reply")
  );
}

const TELL_RE =
  /\bton\s+threads\s+(tell|answer|approve|plan)\s+(?:--?\S+\s+)*["']?([A-Za-z][A-Za-z0-9]*-\d+|[0-9a-f]{8}[0-9a-f-]*)["']?\s*([\s\S]*)$/;

/** Strips one pair of surrounding shell quotes and `-m` from a `ton threads tell` message. */
function shellMessage(rest: string): string {
  let msg = rest.trim().replace(/^(?:-m|--message)\s+/, "");
  msg = msg.replace(/\s+(?:--ai|--json)\s*$/, "").trim();
  const q = msg[0];
  if ((q === "'" || q === '"') && msg.endsWith(q) && msg.length >= 2) msg = msg.slice(1, -1);
  return msg.replace(/'\\''/g, "'").trim();
}

/**
 * The captain's replies to crew in one turn. The server's `ton618_crew_reply` records come
 * first; turns from before them (or a captain turn that ran on a draining server generation)
 * fall back to the turn's own `ton threads tell|answer|approve|plan <TH-n>` shell calls.
 */
export function collectCrewReplies(blocks: readonly ChatBlock[]): CrewReplyEntry[] {
  const records: CrewReplyEntry[] = [];
  for (const block of blocks) {
    if (!isCrewReplyBlock(block)) continue;
    const input = inputOf(block);
    records.push({
      threadId: str(input.threadId) || undefined,
      threadCode: str(input.threadCode) || undefined,
      title: str(input.title) || undefined,
      via: str(input.via) || "tell",
      text: str(input.text),
    });
  }
  if (records.length > 0) return records;
  const fallback: CrewReplyEntry[] = [];
  for (const block of blocks) {
    if (block.kind !== "tool_call" || block.status === "error") continue;
    const command = str(inputOf(block).command);
    if (!command.includes("ton threads")) continue;
    const m = TELL_RE.exec(command);
    if (!m) continue;
    const via = m[1]!;
    const ref = m[2]!;
    const isCode = /^[A-Za-z][A-Za-z0-9]*-\d+$/.test(ref);
    fallback.push({
      threadId: isCode ? undefined : ref,
      threadCode: isCode ? ref.toUpperCase() : undefined,
      via,
      text: via === "tell" ? shellMessage(m[3] ?? "") : via === "answer" ? "Answered the question" : via === "approve" ? "Decided the approval" : "Decided the plan",
    });
  }
  return fallback;
}

/** True when `reply` went to `item`'s crew thread (by id, else by code). */
export function replyMatches(reply: CrewReplyEntry, item: Pick<CrewUpdateItem, "threadId" | "threadCode">): boolean {
  if (reply.threadId && item.threadId && reply.threadId === item.threadId) return true;
  const a = reply.threadCode?.toUpperCase();
  const b = item.threadCode?.toUpperCase();
  return Boolean(a && b && a === b);
}

/**
 * The label of an update line: `needs_captain` while a crew thread that asked (a message, a
 * gate, a proposed plan, a failure) has no reply from the captain yet, `answered` once every
 * such thread got one, and none for plain completion reports.
 */
export function crewUpdateLabel(
  items: readonly CrewUpdateItem[],
  replies: readonly CrewReplyEntry[],
): CrewUpdateLabel {
  const asking = items.filter((it) => ACTION_STATUSES.has(it.status));
  if (asking.length === 0) return replies.length > 0 ? "answered" : null;
  return asking.every((it) => replies.some((r) => replyMatches(r, it))) ? "answered" : "needs_captain";
}

/** Short status words for an update line. */
export function crewStatusWord(status: string): string {
  switch (status) {
    case "completed":
      return "finished";
    case "failed":
      return "failed";
    case "plan_proposed":
      return "proposed a plan";
    case "question_requested":
      return "has a question";
    case "approval_requested":
      return "needs an approval";
    case "message":
      return "wrote";
    default:
      return status.replace(/_/g, " ");
  }
}

/** First non-empty line of `text`, whitespace collapsed. */
export function firstLine(text: string | undefined): string | undefined {
  for (const line of (text ?? "").split("\n")) {
    const t = line.replace(/\s+/g, " ").trim();
    if (t) return t;
  }
  return undefined;
}

/** The captain's final text in a crew-traffic turn (empty when it ended with `[no-reply]`). */
export function captainOwnerText(finalText: string | undefined): string {
  return finalText && !isSilentReplyText(finalText) ? finalText.trim() : "";
}

/**
 * True when a crew-traffic turn should draw as an update line: it has crew traffic as its
 * prompt, no person steered into it, and it did not fail (a failed turn keeps its full view
 * with Retry).
 */
export function shouldDrawAsCrewUpdate(
  inbound: InboundMessage | null,
  turn: Pick<TurnRecord, "status">,
  personSteered: boolean,
): boolean {
  return isCrewTrafficTurn(inbound) && !personSteered && turn.status !== "failed";
}
