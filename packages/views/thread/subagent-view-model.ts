import type {
  BackgroundTask,
  ChatBlock,
  SubagentMessage,
  TaskBlock,
  ThreadStreamState,
} from "@ton618/core";
import {
  describePeerToolCall,
  entryMatchesRef,
  getTaskFamily,
  isSubagentToolCall,
  parseTimeMs,
  type ThreadTaskEntry,
} from "./transcript-model";

// ---------------------------------------------------------------------------
// Subagent side pane: pure helpers (timeline, prompt preview, actions, tabs)
// ---------------------------------------------------------------------------

export type SubagentTimelineItem =
  | { kind: "steps"; key: string; blocks: ChatBlock[] }
  | { kind: "message"; key: string; message: SubagentMessage }
  /** A step that launched another subagent, shown as that child's row. */
  | { kind: "child"; key: string; block: ChatBlock; child: ThreadTaskEntry };

function normalizeText(text: string | undefined): string {
  return (text ?? "").replace(/\s+/g, " ").trim();
}

function blockTimeMs(block: ChatBlock): number | undefined {
  if (block.kind === "tool_call") {
    return parseTimeMs(block.startedAt) ?? parseTimeMs(block.createdAt);
  }
  return parseTimeMs(block.createdAt);
}

function extractResumedAgentId(output: unknown): string | undefined {
  if (typeof output === "string") {
    const trimmed = output.trim();
    if (trimmed.startsWith("{")) {
      try {
        const parsed = JSON.parse(trimmed) as { resumedAgentId?: unknown };
        if (typeof parsed.resumedAgentId === "string" && parsed.resumedAgentId.trim()) {
          return parsed.resumedAgentId.trim();
        }
      } catch {
        // fall through to regex
      }
    }
    const match = /"resumedAgentId"\s*:\s*"([^"]+)"/.exec(trimmed);
    return match?.[1]?.trim() || undefined;
  }
  if (output && typeof output === "object" && "resumedAgentId" in output) {
    const val = (output as { resumedAgentId?: unknown }).resumedAgentId;
    return typeof val === "string" && val.trim() ? val.trim() : undefined;
  }
  return undefined;
}

/**
 * All messages exchanged with a subagent: the harness's recorded `task.messages`
 * plus every `SendMessage` tool call in the thread addressed to this subagent
 * (by task id, call id, native agent id, or alias). Merging from the stream
 * covers older turns written before the server recorded SendMessage on tasks,
 * as well as follow-up prompts sent from later turns while viewing the original
 * subagent tab.
 */
export function collectSubagentMessages(
  entry: ThreadTaskEntry,
  stream: ThreadStreamState | undefined,
): SubagentMessage[] {
  const base = entry.task.messages ?? [];
  if (!stream) return [...base];

  const out: SubagentMessage[] = [...base];
  const seenIds = new Set(base.map((m) => m.id).filter(Boolean));
  const baseIncomingTexts = new Set(
    base
      .filter((m) => m.direction === "to_subagent")
      .map((m) => normalizeText(m.text))
      .filter(Boolean),
  );

  const matchesEntry = (ref: string | undefined): boolean => {
    if (!ref) return false;
    const trimmed = ref.trim();
    if (!trimmed) return false;
    if (entryMatchesRef(entry, trimmed)) return true;
    if (trimmed.length >= 6) {
      if (entry.task.agentId?.startsWith(trimmed)) return true;
      if (entry.task.taskId.startsWith(trimmed)) return true;
    }
    return false;
  };

  for (const id of stream.blockOrder) {
    const block = stream.blocksById[id];
    if (!block || block.kind !== "tool_call") continue;
    const peer = describePeerToolCall(block);
    if (!peer || peer.kind !== "send_message") continue;
    const text = peer.message?.trim();
    if (!text) continue;

    const resumedId = extractResumedAgentId(block.output);
    if (!matchesEntry(peer.targetRef) && !matchesEntry(resumedId)) continue;

    const msgId = `send-${block.callId}`;
    if (seenIds.has(msgId)) continue;
    const norm = normalizeText(text);
    // Avoid duplicating a message the server already stored under another id
    if (norm && baseIncomingTexts.has(norm)) continue;

    seenIds.add(msgId);
    out.push({
      id: msgId,
      direction: "to_subagent",
      kind: "send_message",
      text,
      ts: block.startedAt ?? block.createdAt,
    });
  }
  return out;
}

/**
 * Interleave a subagent's steps with the messages exchanged with it (prompt,
 * SendMessage, notifications) in time order. Consecutive steps stay together
 * so the step list can group them. The initial prompt and the final result
 * have their own sections, so their message copies are dropped.
 * Steps without a timestamp keep their place after the previous step;
 * messages without one go after every step.
 */
export function buildSubagentTimeline(
  blocks: readonly ChatBlock[],
  messages: readonly SubagentMessage[] | undefined,
  opts: {
    prompt?: string;
    result?: string;
    /** The child subagent a step launched, if any (replaces the step). */
    childForStep?: (block: ChatBlock) => ThreadTaskEntry | undefined;
  } = {},
): SubagentTimelineItem[] {
  const prompt = normalizeText(opts.prompt);
  const result = normalizeText(opts.result);
  const shown = (messages ?? []).filter((message) => {
    const text = normalizeText(message.text);
    if (!text) return false;
    if (message.kind === "prompt" && message.direction === "to_subagent") {
      return text !== prompt;
    }
    if (message.kind === "result" && message.direction === "from_subagent") {
      return text !== result;
    }
    return true;
  });
  const timedMessages = shown
    .map((message, index) => ({ message, index, ms: parseTimeMs(message.ts) }))
    .sort((a, b) => {
      const am = a.ms ?? Number.POSITIVE_INFINITY;
      const bm = b.ms ?? Number.POSITIVE_INFINITY;
      return am === bm ? a.index - b.index : am - bm;
    });

  const items: SubagentTimelineItem[] = [];
  let run: ChatBlock[] = [];
  const flushRun = () => {
    if (run.length === 0) return;
    items.push({ kind: "steps", key: `steps-${run[0]!.id}`, blocks: run });
    run = [];
  };
  let cursor = 0;
  const pushMessagesBefore = (limitMs: number) => {
    while (cursor < timedMessages.length) {
      const next = timedMessages[cursor]!;
      if (next.ms === undefined || next.ms > limitMs) break;
      flushRun();
      items.push({
        kind: "message",
        key: `msg-${next.message.id || next.index}`,
        message: next.message,
      });
      cursor += 1;
    }
  };

  let lastMs = Number.NEGATIVE_INFINITY;
  for (const block of blocks) {
    const ms = blockTimeMs(block) ?? lastMs;
    lastMs = Math.max(lastMs, ms);
    // A message sent before (or at the same time as) this step comes first
    pushMessagesBefore(ms);
    const child = opts.childForStep?.(block);
    if (child) {
      flushRun();
      items.push({ kind: "child", key: `child-${block.id}`, block, child });
      continue;
    }
    run.push(block);
  }
  pushMessagesBefore(Number.POSITIVE_INFINITY);
  flushRun();
  while (cursor < timedMessages.length) {
    const next = timedMessages[cursor]!;
    items.push({
      kind: "message",
      key: `msg-${next.message.id || next.index}`,
      message: next.message,
    });
    cursor += 1;
  }
  return items;
}

export const PROMPT_PREVIEW_LINES = 3;

/** First `maxLines` lines of a prompt, and whether anything was cut. */
export function getPromptPreview(
  prompt: string,
  maxLines: number = PROMPT_PREVIEW_LINES,
  maxChars = 320,
): { preview: string; truncated: boolean } {
  const trimmed = prompt.trim();
  const lines = trimmed.split("\n");
  let preview = lines.slice(0, maxLines).join("\n");
  let truncated = lines.length > maxLines;
  if (preview.length > maxChars) {
    preview = `${preview.slice(0, maxChars).trimEnd()}…`;
    truncated = true;
  }
  return { preview, truncated };
}

export interface SubagentPaneActions {
  canStop: boolean;
  canResume: boolean;
}

/**
 * Stop while it runs (only for real task blocks; a synthesized legacy
 * subagent has no handle). Resume once it stopped, failed or was interrupted
 * and the harness reports it can continue (or it failed with an agent id).
 */
export function getSubagentPaneActions(
  task: BackgroundTask,
  opts: { synthesized: boolean; running: boolean },
): SubagentPaneActions {
  if (opts.synthesized) return { canStop: false, canResume: false };
  if (opts.running) return { canStop: true, canResume: false };
  // A stopped, interrupted or failed Claude Code subagent with a native agent id can continue via SendMessage
  const canContinueViaClaude =
    Boolean(task.agentId) && (!task.harness || task.harness === "claude-code");
  const resumable =
    Boolean(task.resumable) ||
    ((Boolean(task.interrupted) || task.status === "stopped" || task.status === "error") &&
      canContinueViaClaude);
  return { canStop: false, canResume: resumable && task.status !== "completed" };
}

/** Subagents launched by this one (nested only through an explicit link). */
export function getSubagentChildren(
  entries: readonly ThreadTaskEntry[],
  parent: ThreadTaskEntry,
): ThreadTaskEntry[] {
  return entries.filter(
    (entry) =>
      entry.parentBlockId === parent.blockId && getTaskFamily(entry.task) === "subagent",
  );
}

/**
 * Find the task a subagent step launched: by call id (with or without the
 * `tool-` block-id prefix) or any id the task is known by.
 */
export function findStepChildEntry(
  entries: readonly ThreadTaskEntry[],
  stepCallId: string,
): ThreadTaskEntry | undefined {
  const bare = stepCallId.replace(/^tool-/, "");
  return entries.find(
    (entry) =>
      getTaskFamily(entry.task) === "subagent" &&
      (entryMatchesRef(entry, stepCallId) || entryMatchesRef(entry, bare)),
  );
}

/**
 * Resolve a pane tab id to its entry. A tab opened from an older turn (or by a
 * native twin id) still resolves through aliases; while the stream briefly
 * drops the task (rehydrate, reconnect) the last known entry is kept.
 */
export function resolvePaneEntry(
  entries: readonly ThreadTaskEntry[],
  tabId: string,
  lastKnown: ReadonlyMap<string, ThreadTaskEntry>,
): { entry: ThreadTaskEntry; stale: boolean } | null {
  const live = entries.find((entry) => entryMatchesRef(entry, tabId));
  if (live) return { entry: live, stale: false };
  const cached = lastKnown.get(tabId);
  return cached ? { entry: cached, stale: true } : null;
}

/** Tab label tooltip: full title plus type and model. */
export function describePaneTab(name: string, task: BackgroundTask): string {
  const meta = [task.subagentType ?? task.role, task.model].filter(
    (part): part is string => Boolean(part?.trim()),
  );
  return meta.length > 0 ? `${name} · ${meta.join(" · ")}` : name;
}

/** The ChatBlock shape child rows render from. */
export function entryToTaskBlock(entry: ThreadTaskEntry): TaskBlock {
  return {
    kind: "task",
    id: entry.blockId,
    turnId: entry.turnId,
    seq: entry.seq,
    task: entry.task,
  };
}

/** The tool-call id a step carries (tool steps), else undefined. */
export function getStepCallId(block: ChatBlock): string | undefined {
  return block.kind === "tool_call" && isSubagentToolCall(block) ? block.callId : undefined;
}

/** Newest timeline items a long settled log keeps visible when it collapses. */
export const COLLAPSED_TIMELINE_TAIL = 2;

/**
 * How many leading timeline items a subagent pane folds behind "Show N earlier
 * items". Only a log that was already settled when the pane opened folds: one the
 * reader watched while it ran stays as it is when the subagent finishes, so its
 * steps don't vanish from under them.
 */
export function getHiddenTimelineCount(opts: {
  running: boolean;
  /** The pane showed this subagent while it was running. */
  watchedLive: boolean;
  /** The reader asked to see everything. */
  expanded: boolean;
  itemCount: number;
  hasResult: boolean;
  tail?: number;
}): number {
  const tail = opts.tail ?? COLLAPSED_TIMELINE_TAIL;
  if (opts.running || opts.watchedLive || opts.expanded || !opts.hasResult) return 0;
  return opts.itemCount > tail + 1 ? opts.itemCount - tail : 0;
}

/** Key of the timeline's last step run, the one a running subagent is adding to. */
export function getLiveStepRunKey(
  timeline: readonly SubagentTimelineItem[],
  running: boolean,
): string | undefined {
  if (!running) return undefined;
  const last = timeline[timeline.length - 1];
  return last?.kind === "steps" ? last.key : undefined;
}
