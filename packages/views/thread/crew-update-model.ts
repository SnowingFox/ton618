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
  /** Fallback only: the 8-char thread id the CLI confirmed (matches a full id by prefix). */
  shortId?: string;
  /** Fallback only: the id prefix the command named (the CLI resolved it uniquely). */
  idPrefix?: string;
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

/** One `ton threads <verb> <target>` and nothing else: no `;`, `&&`, `||`, pipes or new lines. */
const SINGLE_SEND_RE = /^\s*ton\s+threads\s+(tell|answer|approve|plan)\s+["']?(TH-\d+|[0-9a-f]{8}[0-9a-f-]{0,28})["']?(?:\s[^;&|\n]*)?$/i;

/** A thread code exactly as the CLI reads one (`^th-\d+$`, any case); anything else is an id. */
const THREAD_CODE_RE = /^th-\d+$/i;

/**
 * The CLI's COMPLETE delivered-success line for each verb (apps/cli threads), naming the target's
 * short id (review v3 M6). A tell counts only when it started a turn: "steered running turn …
 * status=queued" and "queued until the running turn ends" are accepted but not delivered yet.
 */
const SUCCESS_RE: ReadonlyMap<string, RegExp> = new Map([
  ["tell", /^Told thread ([0-9a-f]{8}): started turn \S+\s+status=\S+$/],
  ["answer", /^(?:Answered|Skipped) question \S+ on thread ([0-9a-f]{8})\.$/],
  ["approve", /^Resolved approval \S+ on thread ([0-9a-f]{8}) with "[^"]+"\.$/],
  ["plan", /^Submitted plan decision "[^"]+" for plan \S+ on thread ([0-9a-f]{8})\.$/],
]);

function outputText(block: ToolCallBlock): string {
  return typeof block.output === "string" ? block.output : "";
}

/**
 * The one target a shell send confirmed, or null when anything is ambiguous (TON-349 review v2
 * M6): the command is exactly one send, and its whole output is exactly one CLI success line for
 * that verb. The success line names the thread's short id; a code target (TH-7) is taken from
 * the command, an id target must match the confirmed short id.
 */
function confirmedShellSend(block: ToolCallBlock): { via: string; threadId?: string; threadCode?: string; idPrefix?: string; shortId: string } | null {
  if (block.kind !== "tool_call" || block.status !== "completed" || !isShellCall(block)) return null;
  const m = SINGLE_SEND_RE.exec(str(inputOf(block).command));
  if (!m) return null;
  const lines = outputText(block).split("\n").map((l) => l.trim()).filter(Boolean);
  // The verb in one case (the pattern takes any, review v5 M15); an unknown one confirms nothing.
  const via = m[1]!.toLowerCase();
  const ok = lines.length === 1 ? SUCCESS_RE.get(via)?.exec(lines[0]!) : null;
  if (!ok) return null;
  const ref = m[2]!;
  const shortId = ok[1]!;
  if (THREAD_CODE_RE.test(ref)) return { via, threadCode: ref.toUpperCase(), shortId };
  // An id or id prefix: the CLI resolved it to the thread whose id starts with it, and printed
  // that thread's first 8 characters. Both must agree; full-length ids are kept as-is.
  if (!(ref.startsWith(shortId) || shortId.startsWith(ref))) return null;
  return { via, threadId: ref.length >= 36 ? ref : undefined, idPrefix: ref.length < 36 ? ref : undefined, shortId };
}

/**
 * The captain's replies to crew in one turn, ids only. The server's `ton618_crew_reply` records
 * come first. Turns from before them fall back to the turn's own shell calls, but only an
 * unambiguous, confirmed single send counts (see confirmedShellSend); anything else stays pending.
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
    if (block.kind !== "tool_call") continue;
    const sent = confirmedShellSend(block);
    if (sent) fallback.push({ threadId: sent.threadId, threadCode: sent.threadCode, idPrefix: sent.idPrefix, shortId: sent.shortId, via: sent.via, seq: block.seq });
  }
  return fallback;
}

/** True when `reply` went to `item`'s crew thread: by id when both have one, else by code. */
export function replyMatches(reply: Pick<CrewReplyEntry, "threadId" | "threadCode" | "shortId" | "idPrefix">, item: Pick<CrewUpdateItem, "threadId" | "threadCode">): boolean {
  if (reply.threadId && item.threadId) return reply.threadId === item.threadId;
  if (reply.idPrefix && item.threadId && !item.threadId.startsWith(reply.idPrefix)) return false;
  // A confirmed short id must agree with the item's full id whenever both are known (M6).
  if (reply.shortId && item.threadId) {
    if (!item.threadId.startsWith(reply.shortId)) return false;
    if (!reply.threadCode) return true;
  }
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
