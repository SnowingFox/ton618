import type {
  BackgroundTask,
  BackgroundTaskStep,
  ChatBlock,
  SubagentMessage,
  TaskBlock,
  ThreadStreamState,
} from "@galaxia/core";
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
 * Resolve a pane tab id to its entry. Exact taskId / blockId matches beat
 * native-id or alias matches, and newer runs win over older stopped runs of
 * the same agent. While the stream briefly drops the task (rehydrate,
 * reconnect) the last known entry is kept.
 */
export function resolvePaneEntry(
  entries: readonly ThreadTaskEntry[],
  tabId: string,
  lastKnown: ReadonlyMap<string, ThreadTaskEntry>,
): { entry: ThreadTaskEntry; stale: boolean } | null {
  for (let i = entries.length - 1; i >= 0; i -= 1) {
    const candidate = entries[i]!;
    if (candidate.task.taskId === tabId || candidate.blockId === tabId) {
      return { entry: candidate, stale: false };
    }
  }
  for (let i = entries.length - 1; i >= 0; i -= 1) {
    const candidate = entries[i]!;
    if (entryMatchesRef(candidate, tabId)) {
      return { entry: candidate, stale: false };
    }
  }
  const cached = lastKnown.get(tabId);
  return cached ? { entry: cached, stale: true } : null;
}

function sameSubagentLineage(a: ThreadTaskEntry, b: ThreadTaskEntry): boolean {
  if (b.task.resumedFrom && entryMatchesRef(a, b.task.resumedFrom)) return true;
  if (a.task.resumedFrom && entryMatchesRef(b, a.task.resumedFrom)) return true;
  if (a.task.agentId && entryMatchesRef(b, a.task.agentId)) return true;
  if (b.task.agentId && entryMatchesRef(a, b.task.agentId)) return true;
  return false;
}

function mergeSubagentLineage(lineage: readonly ThreadTaskEntry[]): ThreadTaskEntry {
  if (lineage.length === 1) return lineage[0]!;
  const ordered = [...lineage].sort((a, b) => {
    const aActive = a.task.status === "running" || a.task.status === "waiting" ? 1 : 0;
    const bActive = b.task.status === "running" || b.task.status === "waiting" ? 1 : 0;
    if (aActive !== bActive) return aActive - bActive;
    const aMs = parseTimeMs(a.task.startedAt) ?? 0;
    const bMs = parseTimeMs(b.task.startedAt) ?? 0;
    if (aMs !== bMs) return aMs - bMs;
    return a.seq - b.seq;
  });
  const first = ordered[0]!;
  const latest = ordered[ordered.length - 1]!;

  // Collect steps and messages chronologically across all runs, deduplicated by id
  const seenStepIds = new Set<string>();
  const mergedSteps: BackgroundTaskStep[] = [];
  const seenMsgIds = new Set<string>();
  const mergedMessages: SubagentMessage[] = [];
  const aliasSet = new Set<string>(latest.aliases ?? []);

  let prompt: string | undefined;
  let agentId: string | undefined;
  let subagentType: string | undefined;
  let role: string | undefined;
  let harness = latest.task.harness;
  let model = latest.task.model;
  let usage = latest.task.usage;
  let toolCall = latest.toolCall;
  let parentBlockId = first.parentBlockId ?? latest.parentBlockId;

  for (const run of ordered) {
    for (const id of [run.task.taskId, run.task.callId, run.task.agentId, ...(run.aliases ?? [])]) {
      if (id && id !== latest.task.taskId) aliasSet.add(id);
    }
    if (!prompt && run.task.prompt?.trim()) prompt = run.task.prompt;
    if (!agentId && run.task.agentId?.trim()) agentId = run.task.agentId;
    if (!subagentType && run.task.subagentType?.trim()) subagentType = run.task.subagentType;
    if (!role && run.task.role?.trim()) role = run.task.role;
    if (!harness && run.task.harness) harness = run.task.harness;
    if (!model && run.task.model) model = run.task.model;
    if (!toolCall && run.toolCall) toolCall = run.toolCall;
    if (!parentBlockId && run.parentBlockId) parentBlockId = run.parentBlockId;
    if (run.task.usage) usage = run.task.usage;

    for (const step of run.task.steps ?? []) {
      if (step.id && seenStepIds.has(step.id)) continue;
      if (step.id) seenStepIds.add(step.id);
      mergedSteps.push(step);
    }
    for (const msg of run.task.messages ?? []) {
      if (msg.id && seenMsgIds.has(msg.id)) continue;
      if (msg.id) seenMsgIds.add(msg.id);
      mergedMessages.push(msg);
    }
  }

  return {
    ...latest,
    toolCall,
    parentBlockId,
    aliases: aliasSet.size > 0 ? Array.from(aliasSet) : undefined,
    task: {
      ...latest.task,
      agentId: latest.task.agentId ?? agentId,
      prompt: latest.task.prompt || prompt,
      subagentType: latest.task.subagentType ?? subagentType,
      role: latest.task.role ?? role,
      harness,
      model,
      usage: latest.task.usage ?? usage,
      steps: mergedSteps.length > 0 ? mergedSteps : latest.task.steps,
      messages: mergedMessages.length > 0 ? mergedMessages : latest.task.messages,
    },
  };
}

/**
 * Collapse multiple runs of the same resumed subagent (linked by `resumedFrom`
 * or a shared native `agentId`) into one logical entry representing its live
 * state (from the newest run) plus its full prompt, steps, and message history
 * across runs. Clicking either an older interrupted card or the active resumed
 * card opens the same live subagent view.
 */
export function collapseSubagentLineages(
  entries: readonly ThreadTaskEntry[],
): ThreadTaskEntry[] {
  if (entries.length <= 1) return [...entries];

  const groups: ThreadTaskEntry[][] = [];
  for (const item of entries) {
    const existing = groups.find((group) =>
      group.some((member) => sameSubagentLineage(member, item)),
    );
    if (existing) {
      existing.push(item);
    } else {
      groups.push([item]);
    }
  }

  const blockIdRemap = new Map<string, string>();
  const collapsed = groups.map((group) => {
    const merged = mergeSubagentLineage(group);
    for (const member of group) {
      if (member.blockId !== merged.blockId) {
        blockIdRemap.set(member.blockId, merged.blockId);
      }
    }
    return merged;
  });

  if (blockIdRemap.size === 0) return collapsed;
  return collapsed.map((item) => {
    const remappedParent = item.parentBlockId ? blockIdRemap.get(item.parentBlockId) : undefined;
    return remappedParent ? { ...item, parentBlockId: remappedParent } : item;
  });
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
