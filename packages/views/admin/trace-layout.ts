import type { TraceSpan } from "@galaxia/core";
import { formatLatency } from "./admin-format";

export interface WaterfallRow {
  span: TraceSpan;
  /** Nesting level under its parent span (roots are 0). */
  depth: number;
  /** Start relative to the trace start, in ms. */
  startMs: number;
  durationMs: number;
  /** Bar position on the time axis, 0..100. */
  offsetPct: number;
  widthPct: number;
  hasChildren: boolean;
}

export interface WaterfallTick {
  pct: number;
  label: string;
}

export interface WaterfallLayout {
  rows: WaterfallRow[];
  /** Epoch ms of the earliest span start. */
  startMs: number;
  /** Trace length in ms (at least 1). */
  totalMs: number;
  ticks: WaterfallTick[];
  errorCount: number;
}

function parseMs(iso: string): number {
  const t = Date.parse(iso);
  return Number.isNaN(t) ? 0 : t;
}

function round3(n: number): number {
  return Math.round(n * 1000) / 1000;
}

/** Evenly spaced time-axis ticks from 0 to the trace length. */
export function waterfallTicks(totalMs: number, count = 4): WaterfallTick[] {
  const ticks: WaterfallTick[] = [];
  for (let i = 0; i <= count; i++) {
    const pct = (i / count) * 100;
    ticks.push({ pct, label: i === 0 ? "0ms" : formatLatency((totalMs * i) / count) });
  }
  return ticks;
}

/**
 * Lay spans out as a waterfall: each child directly under its parent (depth-first), siblings
 * by start time, every bar placed as a share of the whole trace. Spans whose parent isn't in
 * the trace become roots; a malformed parent cycle can't loop or drop spans.
 */
export function layoutWaterfall(spans: readonly TraceSpan[]): WaterfallLayout {
  if (spans.length === 0) {
    return { rows: [], startMs: 0, totalMs: 1, ticks: waterfallTicks(1), errorCount: 0 };
  }

  const timed = spans.map((span) => {
    const start = parseMs(span.start);
    const end = Math.max(start, parseMs(span.end));
    return { span, start, end };
  });
  const traceStart = Math.min(...timed.map((t) => t.start));
  const traceEnd = Math.max(...timed.map((t) => t.end));
  const totalMs = Math.max(1, traceEnd - traceStart);

  const byId = new Map(timed.map((t) => [t.span.spanId, t]));
  const children = new Map<string, typeof timed>();
  const roots: typeof timed = [];
  for (const t of timed) {
    const parent = t.span.parentSpanId;
    if (parent && parent !== t.span.spanId && byId.has(parent)) {
      const list = children.get(parent) ?? [];
      list.push(t);
      children.set(parent, list);
    } else {
      roots.push(t);
    }
  }

  const bySpanStart = (a: (typeof timed)[number], b: (typeof timed)[number]) =>
    a.start - b.start || a.span.name.localeCompare(b.span.name) || a.span.spanId.localeCompare(b.span.spanId);

  const rows: WaterfallRow[] = [];
  const visited = new Set<string>();
  const visit = (t: (typeof timed)[number], depth: number) => {
    if (visited.has(t.span.spanId)) return;
    visited.add(t.span.spanId);
    const kids = (children.get(t.span.spanId) ?? []).slice().sort(bySpanStart);
    rows.push({
      span: t.span,
      depth,
      startMs: t.start - traceStart,
      durationMs: t.end - t.start,
      offsetPct: round3(((t.start - traceStart) / totalMs) * 100),
      widthPct: round3(((t.end - t.start) / totalMs) * 100),
      hasChildren: kids.length > 0,
    });
    for (const kid of kids) visit(kid, depth + 1);
  };

  for (const root of roots.slice().sort(bySpanStart)) visit(root, 0);
  // Spans caught in a parent cycle are unreachable from any root: show them flat at the end.
  for (const t of timed.slice().sort(bySpanStart)) visit(t, 0);

  return {
    rows,
    startMs: traceStart,
    totalMs,
    ticks: waterfallTicks(totalMs),
    errorCount: spans.filter((s) => s.status === "error").length,
  };
}
