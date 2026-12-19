import { describe, expect, test } from "bun:test";
import type { TraceSpan } from "@galaxia/core";
import {
  buildAreaPath,
  buildLinePath,
  buildSeriesPoints,
  evenFractions,
  nearestIndex,
  niceCeil,
  pickTickIndexes,
  thinTicks,
  timeFractions,
} from "./chart-geometry";
import { layoutWaterfall } from "./trace-layout";

describe("series → SVG path", () => {
  test("evenly spaced points scaled to the box", () => {
    const points = buildSeriesPoints([0, 5, 10], { width: 100, height: 40, yMax: 10 });
    expect(points).toEqual([
      { x: 0, y: 40 },
      { x: 50, y: 20 },
      { x: 100, y: 0 },
    ]);
    expect(buildLinePath(points)).toBe("M0,40L50,20L100,0");
  });

  test("area closes down to the baseline", () => {
    const points = buildSeriesPoints([2, 4], { width: 10, height: 10, yMax: 4 });
    expect(buildAreaPath(points, 10)).toBe("M0,5L10,0L10,10L0,10Z");
  });

  test("null breaks the line into subpaths; lone points become ticks", () => {
    const points = buildSeriesPoints([1, 1, null, 1], { width: 30, height: 10, yMax: 1 });
    expect(buildLinePath(points)).toBe("M0,0L10,0M28,0L32,0");
    expect(buildAreaPath(points, 10)).toBe("M0,0L10,0L10,10L0,10Z");
  });

  test("clamps out-of-range values and guards a zero max", () => {
    const points = buildSeriesPoints([-3, 50, Number.NaN], { width: 20, height: 10, yMax: 0 });
    expect(points.map((p) => p?.y)).toEqual([10, 0, 10]);
  });

  test("a single value sits in the middle", () => {
    expect(evenFractions(1)).toEqual([0.5]);
    expect(buildSeriesPoints([3], { width: 100, height: 10, yMax: 3 })).toEqual([{ x: 50, y: 0 }]);
  });

  test("custom x positions", () => {
    const points = buildSeriesPoints([1, 1], { width: 200, height: 10, yMax: 1, xs: [0.25, 0.75] });
    expect(points.map((p) => p?.x)).toEqual([50, 150]);
  });

  test("nice axis tops", () => {
    expect(niceCeil(0)).toBe(1);
    expect(niceCeil(7)).toBe(10);
    expect(niceCeil(17)).toBe(20);
    expect(niceCeil(23)).toBe(25);
    expect(niceCeil(0.37)).toBe(0.5);
    expect(niceCeil(100)).toBe(100);
  });

  test("tick indexes step evenly and include both ends", () => {
    expect(pickTickIndexes(24, 7)).toEqual([0, 4, 8, 12, 16, 20, 23]);
    expect(pickTickIndexes(24, 5)).toEqual([0, 6, 12, 18, 23]);
    expect(pickTickIndexes(30, 7)).toEqual([0, 5, 10, 15, 20, 25, 29]);
    // A last bucket within half a step replaces the previous tick.
    expect(pickTickIndexes(22, 4)).toEqual([0, 7, 14, 21]);
    expect(pickTickIndexes(23, 4)).toEqual([0, 8, 16, 22]);
    expect(pickTickIndexes(3, 5)).toEqual([0, 1, 2]);
    expect(pickTickIndexes(0, 5)).toEqual([]);
    for (const [n, m] of [[24, 7], [31, 6], [60, 7], [100, 5]] as const) {
      expect(pickTickIndexes(n, m).length).toBeLessThanOrEqual(m);
    }
  });

  test("thin ticks that would stack labels", () => {
    expect(thinTicks([0, 1, 2, 3], [0, 0.02, 0.5, 1], 0.1)).toEqual([0, 2, 3]);
    // The last tick replaces a close predecessor.
    expect(thinTicks([0, 1, 2], [0, 0.5, 0.55], 0.1)).toEqual([0, 2]);
    expect(thinTicks([0, 1], [0, 0.01], 0.1)).toEqual([0]);
  });

  test("nearest bucket for the crosshair", () => {
    expect(nearestIndex(0.49, evenFractions(3))).toBe(1);
    expect(nearestIndex(0.9, evenFractions(3))).toBe(2);
    expect(nearestIndex(0.5, [])).toBe(-1);
  });

  test("time placement flags gaps longer than 3× the usual step", () => {
    const t0 = 1_000_000;
    const times = [t0, t0 + 60_000, t0 + 120_000, t0 + 1_200_000, t0 + 1_260_000];
    const { xs, gapBefore } = timeFractions(times, t0, t0 + 1_260_000);
    expect(xs[0]).toBe(0);
    expect(xs[4]).toBe(1);
    expect(gapBefore).toEqual([false, false, false, true, false]);
  });
});

function span(
  spanId: string,
  startMs: number,
  endMs: number,
  extra: Partial<TraceSpan> = {},
): TraceSpan {
  const base = Date.UTC(2026, 11, 10, 12, 0, 0);
  return {
    traceId: "t1",
    spanId,
    name: spanId,
    start: new Date(base + startMs).toISOString(),
    end: new Date(base + endMs).toISOString(),
    status: "ok",
    ...extra,
  };
}

describe("trace waterfall layout", () => {
  test("children follow their parent, siblings by start", () => {
    const layout = layoutWaterfall([
      span("model", 3_000, 9_000, { parentSpanId: "harness" }),
      span("turn", 0, 10_000),
      span("harness", 2_000, 10_000, { parentSpanId: "turn" }),
      span("wake", 0, 2_000, { parentSpanId: "turn" }),
    ]);
    expect(layout.totalMs).toBe(10_000);
    expect(layout.rows.map((r) => [r.span.spanId, r.depth])).toEqual([
      ["turn", 0],
      ["wake", 1],
      ["harness", 1],
      ["model", 2],
    ]);
    const harness = layout.rows[2]!;
    expect(harness).toMatchObject({ startMs: 2_000, durationMs: 8_000, offsetPct: 20, widthPct: 80, hasChildren: true });
    expect(layout.rows[1]).toMatchObject({ offsetPct: 0, widthPct: 20, hasChildren: false });
  });

  test("orphans become roots and errors are counted", () => {
    const layout = layoutWaterfall([
      span("a", 0, 1_000),
      span("b", 500, 1_500, { parentSpanId: "missing", status: "error" }),
    ]);
    expect(layout.rows.map((r) => [r.span.spanId, r.depth])).toEqual([
      ["a", 0],
      ["b", 0],
    ]);
    expect(layout.errorCount).toBe(1);
    expect(layout.rows[1]).toMatchObject({ offsetPct: 33.333, widthPct: 66.667 });
  });

  test("parent cycles neither loop nor drop spans", () => {
    const layout = layoutWaterfall([
      span("x", 0, 100, { parentSpanId: "y" }),
      span("y", 50, 100, { parentSpanId: "x" }),
    ]);
    expect(layout.rows.map((r) => r.span.spanId).sort()).toEqual(["x", "y"]);
  });

  test("end before start and empty traces stay sane", () => {
    const layout = layoutWaterfall([span("bad", 1_000, 500)]);
    expect(layout.rows[0]).toMatchObject({ durationMs: 0, widthPct: 0 });
    expect(layout.totalMs).toBe(1);
    const empty = layoutWaterfall([]);
    expect(empty.rows).toEqual([]);
    expect(empty.ticks).toHaveLength(5);
  });

  test("axis ticks span the trace", () => {
    const layout = layoutWaterfall([span("turn", 0, 8_000)]);
    expect(layout.ticks.map((t) => t.label)).toEqual(["0ms", "2.0s", "4.0s", "6.0s", "8.0s"]);
    expect(layout.ticks.map((t) => t.pct)).toEqual([0, 25, 50, 75, 100]);
  });
});
