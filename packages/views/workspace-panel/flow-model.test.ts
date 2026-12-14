import { describe, expect, test } from "bun:test";
import type { Flow, FlowStep, FlowStepStatus } from "@ton618/core";
import {
  flowCountParts,
  flowDoneLabel,
  flowSegments,
  layoutFlowLanes,
  orderFlows,
  topoSteps,
  windowFlowRows,
} from "./flow-model";

let pos = 0;
function st(key: string, after: string[] = [], status: FlowStepStatus = "waiting"): FlowStep {
  pos += 1;
  return { id: key, key, title: key, position: pos, status, after, updatedAt: "2026-12-14T10:00:00Z" };
}

function flow(partial: Partial<Flow>): Flow {
  return {
    id: partial.id ?? "f",
    captainId: "c",
    code: partial.code ?? "FL-1",
    number: partial.number ?? 1,
    title: "t",
    request: { turnIndex: -1 },
    state: "active",
    progress: { total: 0, done: 0, working: 0, needsYou: 0, blocked: 0 },
    steps: [],
    createdAt: "2026-12-14T10:00:00Z",
    updatedAt: "2026-12-14T10:00:00Z",
    lastActivityAt: "2026-12-14T10:00:00Z",
    ...partial,
  };
}

describe("topoSteps", () => {
  test("predecessors first, ties by position", () => {
    const steps = [st("land", ["b", "c"]), st("c", ["a"]), st("b", ["a"]), st("a")];
    expect(topoSteps(steps).map((s) => s.key)).toEqual(["a", "c", "b", "land"]);
  });
});

describe("layoutFlowLanes", () => {
  test("a chain stays in one lane", () => {
    const { rows, lanes } = layoutFlowLanes([st("a"), st("b", ["a"]), st("c", ["b"])]);
    expect(lanes).toBe(1);
    expect(rows.map((r) => r.lane)).toEqual([0, 0, 0]);
    expect(rows[0]!.incoming).toEqual([]);
    expect(rows[1]!.incoming).toEqual([0]);
    expect(rows[2]!.outgoing).toEqual([]);
  });

  test("fork into three and join back", () => {
    const steps = [st("repro"), st("fix", ["repro"]), st("cookies", ["repro"]), st("private", ["repro"]), st("land", ["fix", "cookies", "private"])];
    const { rows, lanes } = layoutFlowLanes(steps);
    const by = Object.fromEntries(rows.map((r) => [r.step.key, r]));
    expect(lanes).toBe(3);
    expect(by.repro!.forkTo).toEqual([1, 2]);
    expect(by.fix!.lane).toBe(0);
    expect(by.cookies!.lane).toBe(1);
    expect(by.private!.lane).toBe(2);
    // While fix runs, the two other branches pass by.
    expect(by.fix!.through).toEqual([1, 2]);
    expect(by.land!.lane).toBe(0);
    expect(by.land!.joinFrom).toEqual([1, 2]);
    expect(by.land!.outgoing).toEqual([]);
  });

  test("diamond reuses the rail headed to the same successor", () => {
    // a → b, a → c, b → d, c → d
    const { rows, lanes } = layoutFlowLanes([st("a"), st("b", ["a"]), st("c", ["a"]), st("d", ["b", "c"])]);
    expect(lanes).toBe(2);
    const d = rows.find((r) => r.step.key === "d")!;
    expect(d.joinFrom).toEqual([1]);
  });

  test("independent roots get their own lanes", () => {
    const { rows } = layoutFlowLanes([st("a"), st("b"), st("c", ["a", "b"])]);
    expect(rows.map((r) => r.lane)).toEqual([0, 1, 0]);
    expect(rows[1]!.through).toEqual([0]);
    expect(rows[2]!.joinFrom).toEqual([1]);
  });

  test("wide fan-out counts every lane", () => {
    const kids = ["a", "b", "c", "d", "e", "f"].map((k) => st(k, ["root"]));
    const { lanes, rows } = layoutFlowLanes([st("root"), ...kids, st("ship", kids.map((k) => k.key))]);
    expect(lanes).toBe(6);
    expect(rows[0]!.forkTo).toEqual([1, 2, 3, 4, 5]);
    expect(rows.at(-1)!.joinFrom).toEqual([1, 2, 3, 4, 5]);
  });
});

describe("windowFlowRows", () => {
  test("short flows are not windowed", () => {
    const rows = [st("a"), st("b")].map((step) => ({ step }));
    expect(windowFlowRows(rows).every((s) => s.kind === "row")).toBe(true);
  });

  test("long chains keep ends and live work, fold the rest", () => {
    const statuses: FlowStepStatus[] = ["done", "done", "done", "done", "done", "working", "ready", "waiting", "waiting", "waiting", "waiting"];
    const rows = statuses.map((s, i) => ({ step: st(`s${i}`, [], s) }));
    const slots = windowFlowRows(rows, 8);
    const shown = slots.flatMap((s) => (s.kind === "row" ? [s.row.step.key] : [`+${s.hidden}`]));
    expect(shown).toEqual(["s0", "+3", "s4", "s5", "s6", "+3", "s10"]);
  });
});

describe("rollups", () => {
  test("counts drop zeros", () => {
    const f = flow({ progress: { total: 7, done: 2, working: 2, needsYou: 1, blocked: 0, review: 1 } });
    expect(flowCountParts(f)).toEqual(["2 working", "1 in review", "1 needs you"]);
    expect(flowDoneLabel(f)).toBe("2/7");
  });

  test("segments fill done → live → pending", () => {
    const f = flow({ steps: [st("w", [], "waiting"), st("d", [], "done"), st("k", [], "working")] });
    expect(flowSegments(f).map((s) => s.status)).toEqual(["done", "working", "waiting"]);
  });

  test("orderFlows: needs-you first, then newest number (activity never reorders); finished apart", () => {
    const a = flow({ id: "a", number: 1, lastActivityAt: "2026-12-14T12:00:00Z" });
    const b = flow({ id: "b", number: 2, lastActivityAt: "2026-12-14T09:00:00Z", progress: { total: 1, done: 0, working: 0, needsYou: 1, blocked: 0 } });
    const d = flow({ id: "d", number: 4, lastActivityAt: "2026-12-14T08:00:00Z" });
    const c = flow({ id: "c", number: 3, state: "done", closedAt: "2026-12-14T08:00:00Z" });
    const { active, finished } = orderFlows([a, b, c, d]);
    expect(active.map((f) => f.id)).toEqual(["b", "d", "a"]);
    expect(finished.map((f) => f.id)).toEqual(["c"]);
  });
});
