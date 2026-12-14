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

/** The flow's own status: the most urgent of its steps, like a workflow run. */
export function flowRunStatus(flow: Pick<Flow, "state" | "complete" | "steps">): FlowStepStatus {
  if (flow.state === "done" || flow.complete) return "done";
  if (flow.state === "cancelled") return "cancelled";
  const order: FlowStepStatus[] = ["needs_you", "in_progress", "in_review", "todo"];
  return order.find((s) => flow.steps.some((st) => st.status === s)) ?? "todo";
}

/** "3/7" with cancelled steps counted as finished. */
export function flowDoneLabel(flow: Pick<Flow, "progress">): string {
  const p = flow.progress;
  return `${p.done + (p.cancelled ?? 0)}/${p.total}`;
}

/** Non-zero counts only (owner rule), most urgent first. */
export function flowCountParts(flow: Pick<Flow, "progress">): string[] {
  const p = flow.progress;
  const parts: string[] = [];
  if (p.needsYou > 0) parts.push(`${p.needsYou} needs you`);
  if (p.inProgress > 0) parts.push(`${p.inProgress} in progress`);
  if ((p.inReview ?? 0) > 0) parts.push(`${p.inReview} in review`);
  return parts;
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
/* Actions-style stage layout                                                 */
/* -------------------------------------------------------------------------- */

export interface StageJob {
  step: FlowStep;
  /** Column: the longest dependency chain before this step (like Actions `needs:` depth). */
  stage: number;
  /** Row within the stage, in creation order. */
  row: number;
}

export interface StageLayout {
  jobs: StageJob[];
  stages: StageJob[][];
  /** Rows in the tallest stage. */
  rows: number;
  /** Edges as [from, to] job pairs. */
  edges: [StageJob, StageJob][];
}

/**
 * Lays a flow out the way GitHub Actions draws a workflow run: each job in the column after
 * its deepest `needs:`; jobs of one column stacked in creation order.
 */
export function layoutStages(steps: readonly FlowStep[]): StageLayout {
  const ordered = topoSteps(steps);
  const depth = new Map<string, number>();
  for (const st of ordered) {
    const d = st.after.reduce((max, k) => (depth.has(k) ? Math.max(max, depth.get(k)! + 1) : max), 0);
    depth.set(st.key, d);
  }
  const stages: StageJob[][] = [];
  const byKey = new Map<string, StageJob>();
  for (const st of ordered) {
    const stage = depth.get(st.key) ?? 0;
    while (stages.length <= stage) stages.push([]);
    const job: StageJob = { step: st, stage, row: stages[stage]!.length };
    stages[stage]!.push(job);
    byKey.set(st.key, job);
  }
  const edges: [StageJob, StageJob][] = [];
  for (const job of byKey.values()) {
    for (const k of job.step.after) {
      const from = byKey.get(k);
      if (from) edges.push([from, job]);
    }
  }
  const jobs = stages.flat();
  return { jobs, stages, rows: Math.max(1, ...stages.map((s) => s.length)), edges };
}

/* -------------------------------------------------------------------------- */
/* Request line & time                                                        */
/* -------------------------------------------------------------------------- */

/** One-line request quote with curly quotes; empty string when the flow has no request. */
export function flowRequestQuote(flow: Pick<Flow, "request">, max = 140): string {
  const text = flow.request.text?.replace(/\s+/g, " ").trim() ?? "";
  if (!text) return "";
  const cut = text.length > max ? `${text.slice(0, max - 1).trimEnd()}…` : text;
  return `“${cut}”`;
}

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
