import { isThreadStatusWorking, type Flow, type FlowStep, type FlowStepStatus, type FlowStepThreadRef } from "@ton618/core";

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

/** Every thread a step reaches (its own thread, then its issue's assignee), each once. */
export function stepThreads(step: Pick<FlowStep, "thread" | "issue">): FlowStepThreadRef[] {
  const out: FlowStepThreadRef[] = [];
  for (const t of [step.thread, step.issue?.assignee]) {
    if (t?.id && !out.some((o) => o.id === t.id)) out.push(t);
  }
  return out;
}

/**
 * The crew thread working on a step: its own thread, else the thread its issue is assigned to.
 * The flow's captain is never a step's crew: it runs for many reasons, so its activity says
 * nothing about this step.
 */
export function stepCrew(step: Pick<FlowStep, "thread" | "issue">, captainId?: string): FlowStepThreadRef | undefined {
  return stepThreads(step).find((t) => t.id !== captainId);
}

/**
 * A step being worked on right now, which shows the loader (TON-151): it is in progress and its
 * crew thread is working. `crewStatus` is the crew thread's live status (the TON-138 caches);
 * without it, the status the flow carried is used. An in-progress step with no crew thread has
 * only its status to go on, so it counts as working.
 */
export function isStepWorking(
  step: Pick<FlowStep, "status" | "thread" | "issue" | "idle">,
  crewStatus?: string,
  captainId?: string,
): boolean {
  if (step.status !== "in_progress") return false;
  const crew = stepCrew(step, captainId);
  // With no crew thread only the step's word is left, and an idle step (TON-205) is not at work.
  if (!crew) return !step.idle;
  return isThreadStatusWorking(crewStatus ?? crew.status);
}

/**
 * The quiet hint after a step's note: "idle 14h" for work that sat still (TON-205), "ready" for a
 * gate step whose predecessors are all finished, "ready 2h" once it waited past the ready window
 * (TON-350). Coarse: minutes under an hour, hours under two days, then days. Empty when there is
 * nothing to say or the step is at work now.
 */
export function stepIdleLabel(step: Pick<FlowStep, "idle" | "ready">, now: number, working = false): string {
  if (working) return "";
  const word = step.ready ? "ready" : "idle";
  if (!step.idle) return step.ready ? "ready" : "";
  const since = Date.parse(step.idle.since);
  if (!Number.isFinite(since)) return word;
  const m = Math.max(1, Math.floor((now - since) / 60_000));
  if (m < 60) return `${word} ${m}m`;
  const h = Math.floor(m / 60);
  if (h < 48) return `${word} ${h}h`;
  return `${word} ${Math.floor(h / 24)}d`;
}

/**
 * The hover's quiet line under the title: "idle 14h · crew released", "idle 3h · crew finished its
 * turn", "ready · everything before it is finished" (TON-205, TON-350).
 */
export function stepIdleHoverLine(step: Pick<FlowStep, "idle" | "ready">, now: number): string {
  const label = stepIdleLabel(step, now);
  if (!label) return "";
  if (step.ready) return `${label} · everything before it is finished`;
  if (step.idle?.released) return `${label} · crew released`;
  if (step.idle?.quiet) return `${label} · crew finished its turn`;
  return `${label} · no activity`;
}

/**
 * Hover text for the hint: what "idle" or "ready" means here. It says the captain was asked only
 * once a nudge was delivered (`idle.nudged`), never on eligibility alone (TON-350 L2).
 */
export function stepIdleTitle(step: Pick<FlowStep, "idle" | "ready">): string {
  const asked = step.idle?.nudged ? "; the captain has been asked to " : "";
  if (step.ready) {
    return "Everything before it is finished" + (asked ? `${asked}start or settle it` : "; nothing is linked to it yet");
  }
  if (!step.idle) return "";
  const why = step.idle.released ? "Its crew was released" : step.idle.quiet ? "Its crew finished its turn" : "No activity on this step";
  return why + (asked ? `${asked}update it` : "");
}

/** The one reference a job card shows under its title: crew thread, else issue, else PR. */
export function stepRef(step: Pick<FlowStep, "thread" | "issue" | "prs">): string {
  const pr = step.prs?.find((p) => p.number)?.number;
  return step.thread?.code || step.issue?.code || (pr ? `#${pr}` : "");
}

/**
 * The needs-you tone on Flows (owner rule: no saturated red text): the status glyph keeps its
 * blocked shape in foreground, like the Needs you rows' emphasis.
 */
export const NEEDS_YOU_QUIET = "text-foreground";

/** Class for a status glyph on Flows: needs-you is quiet, the rest keep their tone. */
export function quietGlyphClass(status: string): string | undefined {
  return status === "needs_you" ? NEEDS_YOU_QUIET : undefined;
}

/**
 * A flow with no dependencies between its steps (TON-182): nothing to draw as a graph, so it reads
 * as a checklist. One step, or any edge, keeps the graph.
 */
export function isChecklistFlow(steps: readonly Pick<FlowStep, "key" | "after">[]): boolean {
  if (steps.length < 2) return false;
  const known = new Set(steps.map((s) => s.key));
  return steps.every((s) => !s.after.some((a) => known.has(a)));
}

/** Short state word for a step (waiting and ready todo steps say so). */
export function stepStateLabel(step: Pick<FlowStep, "status" | "waiting" | "ready">): string {
  if (step.status === "todo" && step.waiting) return "Waiting";
  if (step.status === "todo" && step.ready) return "Ready";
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
/* Run layout: Actions-style stages by needs-depth                            */
/* -------------------------------------------------------------------------- */

/** A proposed placement drawn as a dashed card (a live drag, or a proposal waiting on the captain). */
export interface RunGhost {
  /** The step proposed to move. */
  key: string;
  stage: number;
  /** Slot among the stage's jobs (the moving job excluded). */
  index: number;
  title: string;
  /** A live drag preview rather than a sent proposal. */
  live?: boolean;
}

export type RunCellKind = "job" | "pass" | "ghost";

export interface RunCell {
  id: string;
  kind: RunCellKind;
  stage: number;
  /** Row position; half rows allowed so a fan of two sits either side of its source. */
  pos: number;
  step?: FlowStep;
  ghost?: RunGhost;
}

/** One `needs:` edge; long edges run through invisible pass cells in the stages they skip. */
export interface RunChain {
  id: string;
  from: string;
  to: string;
  ids: string[];
}

export interface RunLayout {
  stageCount: number;
  cells: Map<string, RunCell>;
  cols: RunCell[][];
  chains: RunChain[];
  rows: number;
}

/** Positions in order, at least one row apart, as close to `desired` as possible (half rows). */
function placeRows(desired: number[]): number[] {
  type Block = { lo: number; n: number; start: number };
  const blocks: Block[] = [];
  desired.forEach((d, i) => {
    let b: Block = { lo: i, n: 1, start: d };
    while (blocks.length > 0) {
      const prev = blocks[blocks.length - 1]!;
      if (prev.start + prev.n <= b.start + 1e-9) break;
      blocks.pop();
      const lo = prev.lo;
      const n = prev.n + b.n;
      let sum = 0;
      for (let j = lo; j < lo + n; j++) sum += desired[j]! - (j - lo);
      b = { lo, n, start: sum / n };
    }
    blocks.push(b);
  });
  const out: number[] = [];
  for (const b of blocks) {
    const start = Math.round(b.start * 2) / 2;
    for (let j = 0; j < b.n; j++) out.push(start + j);
  }
  for (let i = 1; i < out.length; i++) if (out[i]! < out[i - 1]! + 1) out[i] = out[i - 1]! + 1;
  return out;
}

/**
 * Lays a flow out like a GitHub Actions run: each job in the stage after its deepest `needs:`,
 * long edges routed through pass cells, and rows balanced forwards then backwards so fans and
 * joins stay symmetric. Stable: ties keep creation order.
 */
export function layoutRun(steps: readonly FlowStep[]): RunLayout {
  const ordered = topoSteps(steps);
  const known = new Set(steps.map((s) => s.key));
  const stage = new Map<string, number>();
  for (const s of ordered) {
    let d = 0;
    for (const a of s.after) if (known.has(a) && stage.has(a)) d = Math.max(d, stage.get(a)! + 1);
    stage.set(s.key, d);
  }
  const stageCount = Math.max(1, ...ordered.map((s) => stage.get(s.key)! + 1));
  const cells = new Map<string, RunCell>();
  const preds = new Map<string, string[]>();
  const succs = new Map<string, string[]>();
  const rank = new Map<string, number>();
  const add = (c: RunCell, r: number) => {
    cells.set(c.id, c);
    preds.set(c.id, []);
    succs.set(c.id, []);
    rank.set(c.id, r);
  };
  for (const s of ordered) add({ id: s.key, kind: "job", stage: stage.get(s.key)!, pos: 0, step: s }, s.position);
  const chains: RunChain[] = [];
  for (const s of ordered) {
    for (const a of s.after) {
      const from = stage.get(a);
      const to = stage.get(s.key)!;
      if (from === undefined || a === s.key || from >= to) continue;
      const ids = [a];
      for (let k = from + 1; k < to; k++) {
        const id = `~${a}>${s.key}@${k}`;
        add({ id, kind: "pass", stage: k, pos: 0 }, s.position - 0.5);
        ids.push(id);
      }
      ids.push(s.key);
      for (let i = 1; i < ids.length; i++) {
        succs.get(ids[i - 1]!)!.push(ids[i]!);
        preds.get(ids[i]!)!.push(ids[i - 1]!);
      }
      chains.push({ id: `${a}>${s.key}`, from: a, to: s.key, ids });
    }
  }
  const cols: RunCell[][] = Array.from({ length: stageCount }, () => []);
  for (const c of cells.values()) cols[c.stage]!.push(c);
  const mean = (ids: string[], fallback: number) =>
    ids.length ? ids.reduce((t, id) => t + cells.get(id)!.pos, 0) / ids.length : fallback;
  const arrange = (col: RunCell[], desired: Map<string, number>, resort: boolean) => {
    if (resort) col.sort((a, b) => desired.get(a.id)! - desired.get(b.id)! || rank.get(a.id)! - rank.get(b.id)!);
    const pos = placeRows(col.map((c) => desired.get(c.id)!));
    col.forEach((c, i) => (c.pos = pos[i]!));
  };
  cols[0]!.sort((a, b) => rank.get(a.id)! - rank.get(b.id)!);
  cols[0]!.forEach((c, i) => (c.pos = i));
  for (let k = 1; k < stageCount; k++) {
    arrange(cols[k]!, new Map(cols[k]!.map((c, i) => [c.id, mean(preds.get(c.id)!, i)] as const)), true);
  }
  for (let k = stageCount - 2; k >= 0; k--) {
    arrange(cols[k]!, new Map(cols[k]!.map((c) => [c.id, mean(succs.get(c.id)!, c.pos)] as const)), false);
  }
  let min = Infinity;
  let max = -Infinity;
  for (const c of cells.values()) {
    min = Math.min(min, c.pos);
    max = Math.max(max, c.pos);
  }
  for (const c of cells.values()) c.pos -= min;
  for (const col of cols) col.sort((a, b) => a.pos - b.pos);
  return { stageCount, cells, cols, chains, rows: max - min + 1 };
}

/** The layout with proposed placements inserted; jobs below a ghost make room for it. */
export function withRunGhosts(base: RunLayout, ghosts: readonly RunGhost[]): RunLayout {
  if (ghosts.length === 0) return base;
  const cells = new Map<string, RunCell>();
  for (const [id, c] of base.cells) cells.set(id, { ...c });
  const cols = base.cols.map((col) => col.map((c) => cells.get(c.id)!));
  for (const g of ghosts) {
    while (cols.length <= g.stage) cols.push([]);
    const col = cols[g.stage]!;
    const jobs = col.filter((c) => c.kind === "job" && c.id !== g.key);
    let pos: number;
    if (g.index < jobs.length) {
      pos = jobs[g.index]!.pos;
      for (const c of col) if (c.pos >= pos - 1e-9) c.pos += 1;
    } else if (col.length > 0) {
      pos = col[col.length - 1]!.pos + 1;
    } else {
      pos = cells.get(g.key)?.pos ?? 0;
    }
    const cell: RunCell = { id: `ghost:${g.key}`, kind: "ghost", stage: g.stage, pos, ghost: g };
    cells.set(cell.id, cell);
    col.push(cell);
    col.sort((a, b) => a.pos - b.pos);
  }
  let rows = 0;
  for (const c of cells.values()) rows = Math.max(rows, c.pos + 1);
  return { ...base, cells, cols, stageCount: Math.max(base.stageCount, cols.length), rows };
}

/**
 * Where moving `key` into `stage` puts it: the same `needs:` as the first job already there
 * (so it runs alongside), else every job of the stage before. Steps that depend on `key` are
 * dropped so the plan cannot loop. Null when the move changes nothing or cannot be expressed.
 */
export function stageMoveAfter(steps: readonly FlowStep[], layout: RunLayout, key: string, stage: number): string[] | null {
  const self = layout.cells.get(key);
  if (!self || self.stage === stage) return null;
  const downstream = new Set<string>([key]);
  let grew = true;
  while (grew) {
    grew = false;
    for (const s of steps) {
      if (!downstream.has(s.key) && s.after.some((a) => downstream.has(a))) {
        downstream.add(s.key);
        grew = true;
      }
    }
  }
  const jobsIn = (k: number) => (layout.cols[k] ?? []).filter((c) => c.kind === "job" && c.id !== key && c.step);
  const alongside = jobsIn(stage)[0]?.step;
  const after = (alongside ? alongside.after : stage > 0 ? jobsIn(stage - 1).map((c) => c.id) : []).filter((k) => !downstream.has(k));
  if (stage > 0 && after.length === 0) return null;
  return after;
}

/* -------------------------------------------------------------------------- */
/* PRs & order                                                               */
/* -------------------------------------------------------------------------- */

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
