import type { Flow, FlowStep, FlowStepStatus } from "@ton618/core";

/* -------------------------------------------------------------------------- */
/* Status                                                                     */
/* -------------------------------------------------------------------------- */

export interface FlowStatusMeta {
  label: string;
  /** Tailwind text colour for the glyph and short label. */
  tone: string;
  /** Tailwind bg colour for the progress segment. */
  fill: string;
  /** Live (animated): working steps. */
  live: boolean;
  /** Muted row (not yet reachable). */
  dim: boolean;
  /** Owner attention. */
  attention: boolean;
}

export const FLOW_STATUS_META: Record<FlowStepStatus, FlowStatusMeta> = {
  working: { label: "Working", tone: "text-foreground", fill: "bg-foreground/70", live: true, dim: false, attention: false },
  review: { label: "In review", tone: "text-success", fill: "bg-success", live: false, dim: false, attention: false },
  needs_you: { label: "Needs you", tone: "text-destructive", fill: "bg-destructive", live: false, dim: false, attention: true },
  blocked: { label: "Blocked", tone: "text-warning-fg", fill: "bg-warning-fg", live: false, dim: false, attention: false },
  failed: { label: "Failed", tone: "text-destructive", fill: "bg-destructive/70", live: false, dim: false, attention: true },
  ready: { label: "Ready", tone: "text-muted-foreground-1", fill: "bg-transparent", live: false, dim: false, attention: false },
  todo: { label: "To do", tone: "text-muted-foreground-2", fill: "bg-transparent", live: false, dim: false, attention: false },
  waiting: { label: "Waiting", tone: "text-muted-foreground-3", fill: "bg-transparent", live: false, dim: true, attention: false },
  done: { label: "Done", tone: "text-complete", fill: "bg-complete", live: false, dim: false, attention: false },
  skipped: { label: "Skipped", tone: "text-muted-foreground-3", fill: "bg-muted-foreground-3/40", live: false, dim: true, attention: false },
};

export function flowStatusMeta(status: FlowStepStatus | string | undefined): FlowStatusMeta {
  return FLOW_STATUS_META[(status as FlowStepStatus) ?? "todo"] ?? FLOW_STATUS_META.todo;
}

/** Order of steps in the collapsed progress bar: finished first, then live, then the rest. */
const SEGMENT_RANK: Record<FlowStepStatus, number> = {
  done: 0,
  skipped: 1,
  review: 2,
  working: 3,
  needs_you: 4,
  failed: 5,
  blocked: 6,
  ready: 7,
  todo: 8,
  waiting: 9,
};

/** Progress bar segments, one per step, sorted so the bar fills left to right. */
export function flowSegments(flow: Pick<Flow, "steps">): FlowStep[] {
  return [...flow.steps].sort(
    (a, b) => SEGMENT_RANK[a.status] - SEGMENT_RANK[b.status] || a.position - b.position,
  );
}

/** "3 of 7" style counts; zero counts are dropped (owner rule: show counts only when non-zero). */
export function flowCountParts(flow: Pick<Flow, "progress" | "complete" | "state">): string[] {
  const p = flow.progress;
  const parts: string[] = [];
  if (p.working > 0) parts.push(`${p.working} working`);
  if ((p.review ?? 0) > 0) parts.push(`${p.review} in review`);
  if (p.needsYou > 0) parts.push(`${p.needsYou} needs you`);
  if (p.blocked > 0) parts.push(`${p.blocked} blocked`);
  if ((p.failed ?? 0) > 0) parts.push(`${p.failed} failed`);
  return parts;
}

/** Done count shown next to the bar ("3/7"); skipped steps count as finished. */
export function flowDoneLabel(flow: Pick<Flow, "progress">): string {
  const p = flow.progress;
  return `${p.done + (p.skipped ?? 0)}/${p.total}`;
}

/* -------------------------------------------------------------------------- */
/* Ordering                                                                   */
/* -------------------------------------------------------------------------- */

/**
 * Active flows: the ones that need the owner on top, then newest first by creation (code
 * number), so a step finishing never reshuffles the list. Finished flows behind, newest closed
 * first.
 */
export function orderFlows(flows: readonly Flow[]): { active: Flow[]; finished: Flow[] } {
  const ts = (iso?: string) => (iso ? Date.parse(iso) || 0 : 0);
  const active = flows
    .filter((f) => f.state === "active")
    .sort(
      (a, b) =>
        Number(b.progress.needsYou > 0) - Number(a.progress.needsYou > 0) ||
        b.number - a.number,
    );
  const finished = flows
    .filter((f) => f.state !== "active")
    .sort((a, b) => ts(b.closedAt ?? b.updatedAt) - ts(a.closedAt ?? a.updatedAt) || b.number - a.number);
  return { active, finished };
}

/** Steps in topological order; ties keep position (creation) order so rows never jump. */
export function topoSteps(steps: readonly FlowStep[]): FlowStep[] {
  const byKey = new Map(steps.map((s) => [s.key, s]));
  const indeg = new Map<string, number>();
  const next = new Map<string, string[]>();
  for (const s of steps) {
    indeg.set(s.key, 0);
    next.set(s.key, []);
  }
  for (const s of steps) {
    for (const a of s.after) {
      if (!byKey.has(a) || a === s.key) continue;
      indeg.set(s.key, (indeg.get(s.key) ?? 0) + 1);
      next.get(a)!.push(s.key);
    }
  }
  const cmp = (a: string, b: string) => {
    const sa = byKey.get(a)!;
    const sb = byKey.get(b)!;
    return sa.position - sb.position || (a < b ? -1 : a > b ? 1 : 0);
  };
  const ready = steps.filter((s) => (indeg.get(s.key) ?? 0) === 0).map((s) => s.key);
  const out: FlowStep[] = [];
  const seen = new Set<string>();
  while (ready.length > 0) {
    ready.sort(cmp);
    const k = ready.shift()!;
    out.push(byKey.get(k)!);
    seen.add(k);
    for (const n of next.get(k) ?? []) {
      const d = (indeg.get(n) ?? 0) - 1;
      indeg.set(n, d);
      if (d === 0) ready.push(n);
    }
  }
  if (out.length < steps.length) {
    const rest = steps.filter((s) => !seen.has(s.key)).map((s) => s.key).sort(cmp);
    for (const k of rest) out.push(byKey.get(k)!);
  }
  return out;
}

/* -------------------------------------------------------------------------- */
/* Lane layout                                                                */
/* -------------------------------------------------------------------------- */

/**
 * One row of the lane graph: the step sits in `lane`; `through` are lanes that pass by this
 * row (other branches still open); `forkTo` are lanes opened right after this step (its
 * extra successors); `joinFrom` are lanes that merge into this step from above.
 */
export interface FlowLaneRow {
  step: FlowStep;
  lane: number;
  /** Lanes with a rail passing this row (excluding `lane`). */
  through: number[];
  /** Rails entering this row from above, by lane (includes `lane` when it has a predecessor). */
  incoming: number[];
  /** Rails leaving this row downwards, by lane. */
  outgoing: number[];
  /** Lanes opened by this step (forks), drawn as a curve from `lane` to each. */
  forkTo: number[];
  /** Lanes that end at this step (joins), drawn as a curve from each into `lane`. */
  joinFrom: number[];
  /** Total lanes in use at this row (for gutter width). */
  width: number;
}

export interface FlowLaneLayout {
  rows: FlowLaneRow[];
  /** Max lanes used by any row. */
  lanes: number;
}

/**
 * Lays steps out as a narrow lane graph (git-graph style). Each step occupies one lane; a
 * step's first successor continues in its lane, further successors fork new lanes; a step
 * with several predecessors pulls their lanes into its own (a join).
 *
 * A "pending edge" is a rail waiting for a successor: pending[lane] = set of step keys the
 * rail leads to. Rows are processed in topological order.
 */
export function layoutFlowLanes(steps: readonly FlowStep[]): FlowLaneLayout {
  const ordered = topoSteps(steps);
  const keys = new Set(ordered.map((s) => s.key));
  const successors = new Map<string, string[]>();
  for (const s of ordered) successors.set(s.key, []);
  for (const s of ordered) {
    for (const a of s.after) if (keys.has(a) && a !== s.key) successors.get(a)!.push(s.key);
  }
  const orderIndex = new Map(ordered.map((s, i) => [s.key, i]));
  for (const list of successors.values()) list.sort((a, b) => orderIndex.get(a)! - orderIndex.get(b)!);

  // lanes[i] = the set of step keys rail i currently leads to (null = free lane).
  const lanes: (Set<string> | null)[] = [];
  const rows: FlowLaneRow[] = [];
  let maxLanes = 1;

  const freeLane = (): number => {
    const idx = lanes.findIndex((l) => l === null);
    if (idx !== -1) return idx;
    lanes.push(null);
    return lanes.length - 1;
  };

  for (const step of ordered) {
    const preds = step.after.filter((a) => keys.has(a) && a !== step.key);
    const incomingLanes: number[] = [];
    lanes.forEach((targets, i) => {
      if (targets?.has(step.key)) incomingLanes.push(i);
    });
    let lane: number;
    if (incomingLanes.length > 0) {
      lane = Math.min(...incomingLanes);
    } else {
      lane = freeLane();
    }
    const joinFrom = incomingLanes.filter((l) => l !== lane);
    // Consume this step from every incoming rail; a rail with no targets left closes.
    for (const l of incomingLanes) {
      lanes[l]!.delete(step.key);
      if (lanes[l]!.size === 0) lanes[l] = null;
    }
    // Lanes still open after consuming (rails passing by), before opening our own.
    const before = new Set<number>();
    lanes.forEach((t, i) => {
      if (t) before.add(i);
    });

    const succ = successors.get(step.key) ?? [];
    const forkTo: number[] = [];
    if (succ.length > 0) {
      // First successor continues in this lane (merging into an existing rail if any).
      const cont = lanes[lane] ?? new Set<string>();
      cont.add(succ[0]!);
      lanes[lane] = cont;
      for (const s of succ.slice(1)) {
        // Reuse a rail already headed to the same successor (diamond), else fork a new lane.
        const existing = lanes.findIndex((t, i) => i !== lane && t?.has(s));
        if (existing !== -1) continue;
        const l = freeLane();
        lanes[l] = new Set([s]);
        forkTo.push(l);
      }
    }
    // Trim trailing free lanes so the gutter shrinks after joins.
    while (lanes.length > 0 && lanes[lanes.length - 1] === null) lanes.pop();

    const outgoing: number[] = [];
    lanes.forEach((t, i) => {
      if (t) outgoing.push(i);
    });
    const through = [...before].filter((l) => l !== lane && !joinFrom.includes(l));
    const incoming = preds.length > 0 ? [...new Set([...incomingLanes, ...through])] : [...through];
    const width = Math.max(lane + 1, ...outgoing.map((l) => l + 1), ...incoming.map((l) => l + 1), 1);
    maxLanes = Math.max(maxLanes, width);
    rows.push({
      step,
      lane,
      through,
      incoming: incoming.sort((a, b) => a - b),
      outgoing: outgoing.sort((a, b) => a - b),
      forkTo,
      joinFrom,
      width,
    });
  }
  return { rows, lanes: maxLanes };
}

/** Max lanes drawn in the gutter; deeper rows fold their lane into the last visible one. */
export const FLOW_MAX_LANES = 4;

/** Clamp a lane index into the visible gutter. */
export function visibleLane(lane: number): number {
  return Math.min(lane, FLOW_MAX_LANES - 1);
}

/* -------------------------------------------------------------------------- */
/* Windowing (long flows in the collapsed card)                               */
/* -------------------------------------------------------------------------- */

export type FlowRowSlot<T> = { kind: "row"; row: T } | { kind: "gap"; hidden: number; from: number };

/**
 * For long flows, keep the first row, every row near live work (working, needs you, blocked,
 * review, failed and the next ready step), and the last row; fold the rest into "n more" gaps.
 * Flows at or under `limit` rows are returned whole.
 */
export function windowFlowRows<T extends { step: FlowStep }>(rows: readonly T[], limit = 8): FlowRowSlot<T>[] {
  if (rows.length <= limit) return rows.map((row) => ({ kind: "row", row }));
  const keep = new Set<number>([0, rows.length - 1]);
  rows.forEach((r, i) => {
    const st = r.step.status;
    if (st === "working" || st === "needs_you" || st === "blocked" || st === "review" || st === "failed") {
      keep.add(i);
    }
  });
  const firstReady = rows.findIndex((r) => r.step.status === "ready");
  if (firstReady !== -1) keep.add(firstReady);
  // Show the last finished step before the first live one for context.
  const firstLive = rows.findIndex((r, i) => i > 0 && keep.has(i) && i !== rows.length - 1);
  if (firstLive > 1) keep.add(firstLive - 1);
  const out: FlowRowSlot<T>[] = [];
  let gapStart = -1;
  rows.forEach((row, i) => {
    if (keep.has(i)) {
      if (gapStart !== -1) {
        out.push({ kind: "gap", hidden: i - gapStart, from: gapStart });
        gapStart = -1;
      }
      out.push({ kind: "row", row });
    } else if (gapStart === -1) {
      gapStart = i;
    }
  });
  // A gap of one row is not worth a toggle: show the row instead.
  return out.flatMap((slot) =>
    slot.kind === "gap" && slot.hidden === 1 ? [{ kind: "row", row: rows[slot.from]! } as FlowRowSlot<T>] : [slot],
  );
}

/* -------------------------------------------------------------------------- */
/* Request line                                                               */
/* -------------------------------------------------------------------------- */

/** One-line request quote with curly quotes; empty string when the flow has no request. */
export function flowRequestQuote(flow: Pick<Flow, "request">, max = 140): string {
  const text = flow.request.text?.replace(/\s+/g, " ").trim() ?? "";
  if (!text) return "";
  const cut = text.length > max ? `${text.slice(0, max - 1).trimEnd()}…` : text;
  return `“${cut}”`;
}

/** Live duration of a working step, in ms (0 when it never started). */
export function stepElapsedMs(step: FlowStep, now: number): number {
  if (!step.startedAt) return 0;
  const start = Date.parse(step.startedAt);
  if (!Number.isFinite(start)) return 0;
  const end = step.finishedAt ? Date.parse(step.finishedAt) : now;
  return Math.max(0, (Number.isFinite(end) ? end : now) - start);
}
