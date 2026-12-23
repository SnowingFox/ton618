import type {
  ChatBlock,
  QueuedMessage,
  TaskBlock,
  TurnRecord,
  WorkstreamMember,
} from "@ton618/core";
import type { ChatRoom } from "./chat-presentation";

/** Whether a chat turn has active crew work that should own the live status line. */
export function hasActiveCrewInChat(
  room: ChatRoom | null,
  segments: readonly { subagentTasks: readonly TaskBlock[] }[],
): boolean {
  return Boolean(
    room &&
      segments.some((segment) =>
        segment.subagentTasks.some(
          (task) => task.task.status === "running" || task.task.status === "waiting",
        ),
      ),
  );
}

/**
 * Workstream chat model (TON-228): who sent a message, how a chat message reads without the
 * agent-facing connector metadata, and the people line of a workstream.
 */

/** A person shown in the chat: a member, else a quiet unknown. */
export interface ChatPerson {
  userId: string;
  name: string;
  avatarUrl?: string;
  /** The person viewing the page. */
  isYou: boolean;
}

/** Resolves a sender id to a person (members first). Unknown ids keep their id hidden. */
export function resolveChatPerson(
  userId: string | undefined,
  members: readonly WorkstreamMember[] | undefined,
  viewerId: string | undefined,
): ChatPerson {
  const id = (userId ?? "").trim();
  const member = id ? members?.find((m) => m.userId === id) : undefined;
  const isYou = Boolean(id && viewerId && id === viewerId);
  return {
    userId: id,
    name: member?.name?.trim() || (isYou ? "You" : "Former member"),
    avatarUrl: member?.avatarUrl || undefined,
    isYou,
  };
}

/**
 * The sender of a turn in a workstream: the server's `senderUserId`, else (an optimistic turn
 * the viewer just sent) the viewer.
 */
export function turnSenderId(turn: Pick<TurnRecord, "senderUserId" | "id">, viewerId: string | undefined): string | undefined {
  if (turn.senderUserId) return turn.senderUserId;
  if (turn.id.startsWith("optimistic-")) return viewerId;
  return undefined;
}

// Agent-facing lines a chat connector puts around the person's words (TON-229): the via header,
// the recent-group context block, ids, and file/image notes. They are for the captain, not people.
const CONNECTOR_HEADER_RE = /^\[via [^\]]*\]\s*$/;
const CONTEXT_START_RE = /^\[recent group messages[^\]]*\]\s*$/;
const CONTEXT_END_RE = /^\[end of context\]\s*$/;
const CONNECTOR_LINE_RE = /^\[(?:[a-z0-9_-]+ ids|file|image)\b[^\]]*\]\s*$/i;
const FROM_LINE_RE = /^\[from [^\]]+\]\s*$/;

/**
 * The words a person wrote, without the bracketed connector metadata around them. Only whole
 * lines that are metadata are removed; brackets inside a sentence stay.
 */
export function stripConnectorMetadata(text: string): string {
  const lines = (text ?? "").split("\n");
  const out: string[] = [];
  let inContext = false;
  for (const line of lines) {
    const t = line.trim();
    if (inContext) {
      if (CONTEXT_END_RE.test(t)) inContext = false;
      continue;
    }
    if (CONTEXT_START_RE.test(t)) {
      inContext = true;
      continue;
    }
    if (CONNECTOR_HEADER_RE.test(t) || CONNECTOR_LINE_RE.test(t) || FROM_LINE_RE.test(t)) continue;
    out.push(line);
  }
  return out.join("\n").trim();
}

/** Where a chat message came from, for its small origin mark ("" = typed in ton618). */
export function messageOrigin(source: { kind?: string; via?: string; title?: string } | undefined): {
  via: "lark" | "slack" | "";
  where?: string;
} {
  if (!source || source.kind !== "connector") return { via: "" };
  const via = (source.via ?? "").toLowerCase();
  if (via === "lark" || via === "feishu") return { via: "lark", where: source.title || undefined };
  if (via === "slack") return { via: "slack", where: source.title || undefined };
  return { via: "" };
}

/** Members line for a card: "Alice, Bob and 3 others" ("Only you" with nobody else). */
export function membersLabel(members: readonly WorkstreamMember[], viewerId?: string): string {
  if (members.length === 0) return "";
  if (members.length === 1 && members[0]!.userId === viewerId) return "Only you";
  const names = members.map((m) => (m.userId === viewerId ? "You" : m.name || "Someone"));
  if (names.length <= 3) {
    return names.length === 1 ? names[0]! : `${names.slice(0, -1).join(", ")} and ${names[names.length - 1]}`;
  }
  return `${names.slice(0, 2).join(", ")} and ${names.length - 2} others`;
}

/** Steps a settled turn folded away: tool calls and thinking, counted for "Show steps". */
export function countSteps(blocks: readonly ChatBlock[]): number {
  let n = 0;
  for (const b of blocks) {
    if (b.kind === "tool_call" || b.kind === "thinking" || b.kind === "task") n += 1;
  }
  return n;
}

/**
 * Compact clock timestamp for chat hover metadata (e.g. "10:39 AM" today, "Dec 19, 10:39 AM"
 * on earlier days). Returns empty string for missing/invalid timestamps.
 */
export function formatChatTime(iso: string | undefined, nowMs: number = Date.now()): string {
  if (!iso) return "";
  const ts = Date.parse(iso);
  if (Number.isNaN(ts)) return "";
  const date = new Date(ts);
  const now = new Date(nowMs);
  const time = date.toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit" });
  const sameDay =
    date.getFullYear() === now.getFullYear() &&
    date.getMonth() === now.getMonth() &&
    date.getDate() === now.getDate();
  if (sameDay) return time;
  const day = date.toLocaleDateString(undefined, { month: "short", day: "numeric" });
  return `${day}, ${time}`;
}

/** Full date + time string for hover tooltips on chat timestamps. */
export function formatChatTimeFull(iso: string | undefined): string {
  if (!iso) return "";
  const ts = Date.parse(iso);
  if (Number.isNaN(ts)) return "";
  return new Date(ts).toLocaleString(undefined, {
    month: "short",
    day: "numeric",
    year: "numeric",
    hour: "numeric",
    minute: "2-digit",
  });
}

/**
 * The queued messages people wrote. While turns are held, crew updates, timers and automations wait
 * in the same queue; a thread's page shows them only once they run.
 */
export function peopleQueue(queue: readonly QueuedMessage[]): QueuedMessage[] {
  return queue.filter((q) => !q.source || q.source.kind === "connector" || q.source.kind === "thread");
}

/** Why the queue waits, or null when it waits for a running turn. */
export function holdNotice(queue: readonly QueuedMessage[], viewerId: string | undefined): string | null {
  const held = queue.filter((q) => q.held);
  if (held.length === 0) return null;
  const mine = peopleQueue(held).filter((q) => !q.source && viewerId && q.senderUserId === viewerId).length;
  if (mine === 0) return "Updates are being installed. Waiting messages run afterwards.";
  return mine === 1
    ? "Updates are being installed. Your message is saved and will run afterwards."
    : "Updates are being installed. Your messages are saved and will run afterwards.";
}

/**
 * The cut turn that messages wait behind (the latest one), what the thread says about it, and how many of
 * them have no row of their own (comments on issues).
 */
export function afterCutNotice(queue: readonly QueuedMessage[]): { turnId: string; text: string; hidden: number } | null {
  const turnId = queue.findLast((q) => q.afterCut)?.afterCut;
  if (!turnId) return null;
  const waiting = queue.filter((q) => q.afterCut === turnId);
  return { turnId, text: "Check what the last run did, then send", hidden: waiting.length - peopleQueue(waiting).length };
}

/** Queued messages grouped by consecutive sender, the way the server sends them (one turn each). */
export function groupQueued(queue: readonly QueuedMessage[]): QueuedMessage[][] {
  const out: QueuedMessage[][] = [];
  for (const q of queue) {
    const last = out[out.length - 1];
    const head = last?.[0];
    const sameOrigin =
      head &&
      (head.source?.kind ?? "") === (q.source?.kind ?? "") &&
      (head.source?.via ?? "") === (q.source?.via ?? "") &&
      (head.source?.conversationId ?? "") === (q.source?.conversationId ?? "") &&
      (head.source?.threadId ?? "") === (q.source?.threadId ?? "");
    const sameState = (head?.startError ?? "") === (q.startError ?? "") && (head?.afterCut ?? "") === (q.afterCut ?? "");
    if (last && head && head.senderUserId === q.senderUserId && !head.intent && !q.intent && sameOrigin && sameState) {
      last.push(q);
    } else {
      out.push([q]);
    }
  }
  return out;
}
