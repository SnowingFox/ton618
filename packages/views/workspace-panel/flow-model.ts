import type { Flow, FlowStep, FlowStepStatus } from "@ton618/core";

/* -------------------------------------------------------------------------- */
/* Status (issue statuses)                                                    */
/* -------------------------------------------------------------------------- */

/** Issue status labels, as the issue tracker says them. */
export const FLOW_STATUS_LABEL: Record<FlowStepStatus, string> = {
  needs_you: "Needs you",
  todo: "Todo",
  in_progress: "In progress",
  in_review: "In review",
  done: "Done",
  cancelled: "Cancelled",
};

export function isStepFinished(step: Pick<FlowStep, "status">): boolean {
  return step.status === "done" || step.status === "cancelled";
}

/** A step whose crew thread is running right now (live motion is reserved for these). */
export function isStepLive(step: Pick<FlowStep, "status" | "thread">): boolean {
  return step.status === "in_progress" && step.thread?.status === "running";
}

/** Short state word for a step (waiting todo steps say so). */
export function stepStateLabel(step: Pick<FlowStep, "status" | "waiting">): string {
  if (step.status === "todo" && step.waiting) return "Waiting";
  return FLOW_STATUS_LABEL[step.status] ?? step.status;
}

export function flowDoneLabel(flow: Pick<Flow, "progress">): string {
  const p = flow.progress;
  return `${p.done + (p.cancelled ?? 0)}/${p.total}`;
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
    .sort((a, b) => Number(b.progress.needsYou > 0) - Number(a.progress.needsYou > 0) || b.number - a.number);
  const finished = flows
    .filter((f) => f.state !== "active")
    .sort((a, b) => ts(b.closedAt ?? b.updatedAt) - ts(a.closedAt ?? a.updatedAt) || b.number - a.number);
  return { active, finished };
}

/** Steps in topological order; ties keep position (creation) order so nodes never jump. */
export function topoSteps(steps: readonly FlowStep[]): FlowStep[] {
  const byKey = new Map(steps.map((s) => [s.key, s]));
  const indeg = new Map<string, number>(steps.map((s) => [s.key, 0]));
  const next = new Map<string, string[]>(steps.map((s) => [s.key, []]));
  for (const s of steps) {
    for (const a of s.after) {
      if (!byKey.has(a) || a === s.key) continue;
      indeg.set(s.key, (indeg.get(s.key) ?? 0) + 1);
      next.get(a)!.push(s.key);
    }
  }
  const cmp = (a: string, b: string) => byKey.get(a)!.position - byKey.get(b)!.position || (a < b ? -1 : a > b ? 1 : 0);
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
  for (const s of steps) if (!seen.has(s.key)) out.push(s);
  return out;
}

/* -------------------------------------------------------------------------- */
/* Request line & time                                                        */
/* -------------------------------------------------------------------------- */


/** Live duration of a step, in ms (0 when it never started). */
export function stepElapsedMs(step: Pick<FlowStep, "startedAt" | "finishedAt">, now: number): number {
  if (!step.startedAt) return 0;
  const start = Date.parse(step.startedAt);
  if (!Number.isFinite(start)) return 0;
  const end = step.finishedAt ? Date.parse(step.finishedAt) : now;
  return Math.max(0, (Number.isFinite(end) ? end : now) - start);
}

/** Total time a flow has been running (first step start → now, or to its close). */
export function flowElapsedMs(flow: Pick<Flow, "createdAt" | "closedAt">, now: number): number {
  const start = Date.parse(flow.createdAt);
  if (!Number.isFinite(start)) return 0;
  const end = flow.closedAt ? Date.parse(flow.closedAt) : now;
  return Math.max(0, (Number.isFinite(end) ? end : now) - start);
}

/* -------------------------------------------------------------------------- */
/* Layered graph (canvas + mini-graph)                                        */
/* -------------------------------------------------------------------------- */

export interface GraphGeom {
  nodeW: number;
  nodeH: number;
  /** Horizontal gap between stages. */
  stageGap: number;
  /** Vertical gap between parallel jobs of one stage. */
  laneGap: number;
  pad: number;
}

export interface GraphNode {
  step: FlowStep;
  stage: number;
  x: number;
  y: number;
  /** Width of this node's stage (finished stages may be collapsed). */
  w: number;
}

export interface GraphEdge {
  from: GraphNode;
  to: GraphNode;
  /** Points a long edge passes through, one per stage it skips, so it runs in a gap. */
  via: { x: number; y: number; w: number }[];
}

export interface GraphLayout {
  nodes: GraphNode[];
  byKey: Map<string, GraphNode>;
  edges: GraphEdge[];
  stages: number;
  width: number;
  height: number;
}

/**
 * Layered (Sugiyama-style) layout, left to right: a step's stage is its longest `after:` chain,
 * long edges get a dummy slot in every stage they skip so they pass between jobs instead of
 * behind them, and each stage is ordered by the mean row of what feeds it. Stages are centred
 * vertically.
 */
export function layoutGraph(steps: readonly FlowStep[], g: GraphGeom, opts: { collapsedW?: number } = {}): GraphLayout {
  const ordered = topoSteps(steps);
  const keys = new Set(ordered.map((s) => s.key));
  const depth = new Map<string, number>();
  for (const st of ordered) {
    depth.set(st.key, st.after.reduce((m, k) => (depth.has(k) ? Math.max(m, depth.get(k)! + 1) : m), 0));
  }
  type Slot = { id: string; step?: FlowStep; preds: string[]; pos: number };
  const columns: Slot[][] = [];
  const add = (col: number, slot: Slot) => (columns[col] ??= []).push(slot);
  const slots = new Map<string, Slot>();
  for (const st of ordered) {
    const slot: Slot = { id: st.key, step: st, preds: [], pos: st.position };
    slots.set(st.key, slot);
    add(depth.get(st.key) ?? 0, slot);
  }
  const chains = new Map<string, string[]>();
  for (const st of ordered) {
    const to = depth.get(st.key) ?? 0;
    for (const k of st.after) {
      if (!keys.has(k) || k === st.key) continue;
      let prev = k;
      const chain: string[] = [];
      for (let d = (depth.get(k) ?? 0) + 1; d < to; d++) {
        const id = `${k}>${st.key}@${d}`;
        add(d, { id, preds: [prev], pos: st.position });
        chain.push(id);
        prev = id;
      }
      chains.set(`${k}>${st.key}`, chain);
      slots.get(st.key)!.preds.push(prev);
    }
  }
  const rows = Math.max(1, ...columns.map((c) => c?.length ?? 0));
  // A stage whose steps are all finished can shrink to a small pill, so live work keeps the room.
  const colW = columns.map((column) => {
    const real = (column ?? []).filter((sl) => sl.step);
    return opts.collapsedW && real.length > 0 && real.every((sl) => isStepFinished(sl.step!)) ? opts.collapsedW : g.nodeW;
  });
  const colX: number[] = [];
  colW.reduce((x, w, c) => ((colX[c] = x), x + w + g.stageGap), g.pad);
  const rowOf = new Map<string, number>();
  const at = new Map<string, { x: number; y: number; w: number }>();
  columns.forEach((column, c) => {
    if (!column) return;
    const mean = (s: Slot) => {
      const r = s.preds.map((k) => rowOf.get(k)).filter((v): v is number => v !== undefined);
      return r.length ? r.reduce((a, b) => a + b, 0) / r.length : 0;
    };
    const sorted = c === 0 ? column : [...column].sort((a, b) => mean(a) - mean(b) || a.pos - b.pos);
    const offset = (rows - sorted.length) / 2;
    sorted.forEach((slot, i) => {
      rowOf.set(slot.id, offset + i);
      at.set(slot.id, { x: colX[c]!, y: g.pad + (offset + i) * (g.nodeH + g.laneGap), w: colW[c]! });
    });
  });
  const nodes: GraphNode[] = [];
  const byKey = new Map<string, GraphNode>();
  for (const st of ordered) {
    const p = at.get(st.key)!;
    const node = { step: st, stage: depth.get(st.key) ?? 0, x: p.x, y: p.y, w: p.w };
    nodes.push(node);
    byKey.set(st.key, node);
  }
  const edges: GraphEdge[] = [];
  for (const to of nodes) {
    for (const k of to.step.after) {
      const from = byKey.get(k);
      if (from && from !== to) edges.push({ from, to, via: (chains.get(`${k}>${to.step.key}`) ?? []).map((id) => at.get(id)!) });
    }
  }
  const stages = Math.max(1, columns.length);
  return {
    nodes,
    byKey,
    edges,
    stages,
    width: g.pad * 2 + colW.reduce((a, w) => a + w, 0) + Math.max(0, colW.length - 1) * g.stageGap,
    height: g.pad * 2 + rows * (g.nodeH + g.laneGap) - g.laneGap,
  };
}

/** Smooth port-to-port path (right edge of `from` → left edge of `to`), through any dummy slots. */
export function graphEdgePath(e: GraphEdge, g: GraphGeom): string {
  const curve = (x1: number, y1: number, x2: number, y2: number) => {
    const dx = Math.max(6, (x2 - x1) / 2);
    return `C${x1 + dx} ${y1}, ${x2 - dx} ${y2}, ${x2} ${y2}`;
  };
  let x = e.from.x + e.from.w;
  let y = e.from.y + g.nodeH / 2;
  let d = `M${x} ${y}`;
  for (const p of e.via) {
    d += ` ${curve(x, y, p.x, p.y + g.nodeH / 2)} L${p.x + p.w} ${p.y + g.nodeH / 2}`;
    x = p.x + p.w;
    y = p.y + g.nodeH / 2;
  }
  return `${d} ${curve(x, y, e.to.x, e.to.y + g.nodeH / 2)}`;
}

/* -------------------------------------------------------------------------- */
/* Board columns & PRs                                                        */
/* -------------------------------------------------------------------------- */

/** Where a step sits on the status board under the graph. */
export type StepColumn = "needs_you" | "up_next" | "working" | "in_review" | "done";

export function stepColumn(step: Pick<FlowStep, "status">): StepColumn {
  switch (step.status) {
    case "needs_you":
      return "needs_you";
    case "in_progress":
      return "working";
    case "in_review":
      return "in_review";
    case "done":
    case "cancelled":
      return "done";
    default:
      return "up_next";
  }
}

export interface FlowPRRef {
  url: string;
  number?: number;
  /** owner/repo, when the URL is a GitHub PR URL. */
  fullRepo?: string;
  repo?: string;
  /** Step keys this PR belongs to. */
  steps: string[];
}

/** owner/repo from a GitHub PR URL. */
export function fullRepoFromPRUrl(url: string): string | undefined {
  const m = /github\.com\/([^/\s]+)\/([^/\s]+)\/pull\/\d+/i.exec(url);
  return m ? `${m[1]}/${m[2]}` : undefined;
}

/** Every PR the flow's steps reach, de-duplicated by URL, in step order. */
export function flowPRs(flow: Pick<Flow, "steps">): FlowPRRef[] {
  const byUrl = new Map<string, FlowPRRef>();
  for (const st of topoSteps(flow.steps)) {
    for (const pr of st.prs ?? []) {
      if (!pr.url) continue;
      const hit = byUrl.get(pr.url);
      if (hit) {
        if (!hit.steps.includes(st.key)) hit.steps.push(st.key);
        continue;
      }
      byUrl.set(pr.url, { url: pr.url, number: pr.number, repo: pr.repo, fullRepo: fullRepoFromPRUrl(pr.url), steps: [st.key] });
    }
  }
  return [...byUrl.values()];
}

/** The steps that wait on this one (for "then: …" in hovers). */
export function stepSuccessors(flow: Pick<Flow, "steps">, key: string): FlowStep[] {
  return flow.steps.filter((s) => s.after.includes(key));
}

/**
 * Applies the owner's saved strip order: saved codes first in their saved order, then any new
 * flows in the default order. Unknown codes in the saved list are ignored.
 */
export function applyFlowOrder(flows: readonly Flow[], saved: readonly string[] | undefined): Flow[] {
  if (!saved?.length) return [...flows];
  const rank = new Map(saved.map((c, i) => [c, i]));
  const known = flows.filter((f) => rank.has(f.code)).sort((a, b) => rank.get(a.code)! - rank.get(b.code)!);
  const fresh = flows.filter((f) => !rank.has(f.code));
  return [...fresh, ...known];
}
