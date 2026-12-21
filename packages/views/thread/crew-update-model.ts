import type { ChatBlock, MessageSourceItem, ToolCallBlock, TurnAttachment } from "@ton618/core";
import { isSilentReplyText } from "./chat-silent-turn-model";
import type { InboundMessage } from "./inbound-message-model";

/**
 * Crew traffic in the captain chat (TON-349, Capy model). A captain turn started by crew (a
 * `[crew update]` wake, or a crew thread's `ton threads tell`) can be one update line instead of
 * a whole captain turn. CONSERVATIVE by rule (review of #314): the line is only used when every
 * message in the turn is known crew traffic and the turn holds nothing the line would hide; any
 * doubt draws the full turn as before.
 */

/** One crew request an update line is about (a report, a question, a message), in order. */
export interface CrewUpdateItem {
  threadId: string;
  threadCode?: string;
  title?: string;
  /** completed | failed | plan_proposed | question_requested | approval_requested | message */
  status: string;
  /** One line for the collapsed row. */
  summary?: string;
  /** The whole message or report for the expanded row (never truncated). */
  body?: string;
  attachments?: TurnAttachment[];
  issueCode?: string;
}

/**
 * What the captain did for one crew thread: ids only (the server's record never carries text).
 * The text is read from the crew thread on expand, with the viewer's access to that crew.
 */
export interface CrewReplyEntry {
  /** The captain turn's record call id (absent for a shell-confirmed fallback). */
  callId?: string;
  threadId?: string;
  threadCode?: string;
  /** tell | answer | approve | plan */
  via: string;
  /** Order inside the turn (block seq), to pair replies with earlier requests. */
  seq: number;
}

/** A request and the reply that answered it (paired in order). */
export interface CrewRequestPair {
  item: CrewUpdateItem;
  reply?: CrewReplyEntry;
  /** True when this request expects the captain (a message, gate, plan or failure). */
  asking: boolean;
}

export type CrewUpdateLabel = "needs_captain" | "answered" | null;

/** A crew status the captain is expected to act on. */
const ASKING = new Set(["message", "failed", "plan_proposed", "question_requested", "approval_requested"]);

/** True when an inbound message is crew traffic: a crew update, or a message from a non-captain. */
export function isCrewTraffic(inbound: InboundMessage | null): boolean {
  if (!inbound) return false;
  if (inbound.kind === "crew_update") return true;
  return inbound.kind === "thread" && !inbound.isBot && Boolean(inbound.threadId || inbound.threadCode);
}

/** The crew requests of one crew-traffic message, in the order the server listed them. */
export function crewUpdateItems(inbound: InboundMessage, attachments?: readonly TurnAttachment[]): CrewUpdateItem[] {
  if (inbound.kind === "thread") {
    const body = inbound.body.trim();
    return [
      {
        threadId: inbound.threadId ?? "",
        threadCode: inbound.threadCode,
        title: inbound.title,
        status: "message",
        summary: firstLine(body) ?? (attachments?.length ? attachmentsLabel(attachments.length) : undefined),
        body: body || undefined,
        attachments: attachments && attachments.length > 0 ? [...attachments] : undefined,
      },
    ];
  }
  return inbound.items.map((it: MessageSourceItem) => {
    const summary = it.summary?.replace(/^[-*•]\s+/, "").trim() || undefined;
    return {
      threadId: it.threadId,
      threadCode: it.threadCode,
      title: it.title,
      status: it.status || "completed",
      summary: firstLine(summary),
      body: summary,
      issueCode: it.issueCode,
    };
  });
}

function attachmentsLabel(n: number): string {
  return n === 1 ? "1 attachment" : `${n} attachments`;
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
  return block.kind === "tool_call" && (block.toolKind === "crew_reply" || block.toolName === "ton618_crew_reply");
}

/** A shell tool call (server-stamped category/kind, else the Bash name). */
function isShellCall(block: ToolCallBlock): boolean {
  return block.toolKind === "shell" || block.category === "shell" || block.toolName.toLowerCase() === "bash";
}

const SEND_RE = /^\s*(?:cd\s+\S+\s*&&\s*)?ton\s+threads\s+(tell|answer|approve|plan)\s+["']?([A-Za-z][A-Za-z0-9]*-\d+|[0-9a-f]{8}[0-9a-f-]{0,28})["']?(?:\s|$)/;

/** The CLI's own success lines (apps/cli threads tell/answer/approve/plan). */
const CONFIRMED_RE = /^(Told thread |Answered question |Skipped question |Resolved approval |Submitted plan decision )|"ok"\s*:\s*true|"steered"\s*:\s*true|"status"\s*:\s*"(running|queued|completed)"/m;

function outputText(block: ToolCallBlock): string {
  const out = block.output;
  if (typeof out === "string") return out;
  if (out && typeof out === "object") {
    try {
      return JSON.stringify(out);
    } catch {
      return "";
    }
  }
  return "";
}

/**
 * The captain's replies to crew in one turn, ids only. The server's `ton618_crew_reply` records
 * come first. Turns from before them fall back to the turn's own shell calls, but only a
 * COMPLETED `ton threads tell|answer|approve|plan <that crew>` whose output shows the CLI's
 * success line counts (running, denied, cancelled or failed calls stay unconfirmed).
 */
export function collectCrewReplies(blocks: readonly ChatBlock[]): CrewReplyEntry[] {
  const records: CrewReplyEntry[] = [];
  for (const block of blocks) {
    if (!isCrewReplyBlock(block)) continue;
    const input = inputOf(block);
    records.push({ callId: block.callId, threadId: str(input.threadId) || undefined, via: str(input.via) || "tell", seq: block.seq });
  }
  if (records.length > 0) return records;
  const fallback: CrewReplyEntry[] = [];
  for (const block of blocks) {
    if (block.kind !== "tool_call" || block.status !== "completed" || !isShellCall(block)) continue;
    const m = SEND_RE.exec(str(inputOf(block).command));
    if (!m || !CONFIRMED_RE.test(outputText(block))) continue;
    const ref = m[2]!;
    const isCode = /^[A-Za-z][A-Za-z0-9]*-\d+$/.test(ref);
    fallback.push({ threadId: isCode ? undefined : ref, threadCode: isCode ? ref.toUpperCase() : undefined, via: m[1]!, seq: block.seq });
  }
  return fallback;
}

/** True when `reply` went to `item`'s crew thread: by id when both have one, else by code. */
export function replyMatches(reply: Pick<CrewReplyEntry, "threadId" | "threadCode">, item: Pick<CrewUpdateItem, "threadId" | "threadCode">): boolean {
  if (reply.threadId && item.threadId) return reply.threadId === item.threadId;
  const a = reply.threadCode?.toUpperCase();
  const b = item.threadCode?.toUpperCase();
  return Boolean(a && b && a === b);
}

/** A request with where it arrived in the turn (0 = the prompt, else the steer's block seq). */
export interface SequencedItem {
  item: CrewUpdateItem;
  seq: number;
}

/**
 * Pairs replies with requests in order: each reply answers the earliest still-unanswered asking
 * request of the same crew thread that arrived before it. A later request stays pending; a
 * completion-only report is never "answered"; each reply is used once.
 */
export function pairCrewReplies(requests: readonly SequencedItem[], replies: readonly CrewReplyEntry[]): CrewRequestPair[] {
  const pairs: CrewRequestPair[] = requests.map(({ item }) => ({ item, asking: ASKING.has(item.status) }));
  const sorted = [...replies].sort((a, b) => a.seq - b.seq);
  for (const reply of sorted) {
    const idx = pairs.findIndex((p, i) => p.asking && !p.reply && requests[i]!.seq <= reply.seq && replyMatches(reply, p.item));
    if (idx >= 0) pairs[idx]!.reply = reply;
  }
  return pairs;
}

/** Replies that answered no request (shown once each, after the requests). */
export function unpairedReplies(pairs: readonly CrewRequestPair[], replies: readonly CrewReplyEntry[]): CrewReplyEntry[] {
  const used = new Set(pairs.map((p) => p.reply).filter(Boolean));
  return replies.filter((r) => !used.has(r));
}

/** `needs_captain` while any asking request has no reply; `answered` once all do; none otherwise. */
export function crewUpdateLabel(pairs: readonly CrewRequestPair[]): CrewUpdateLabel {
  const asking = pairs.filter((p) => p.asking);
  if (asking.length === 0) return null;
  return asking.every((p) => p.reply) ? "answered" : "needs_captain";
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
