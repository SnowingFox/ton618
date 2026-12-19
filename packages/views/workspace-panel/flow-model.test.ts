import { describe, expect, test } from "bun:test";
import type { Flow, FlowStep, FlowStepStatus } from "@galaxia/core";
import {
  applyFlowOrder,
  flowPRs,
  layoutRun,
  stageMoveAfter,
  withRunGhosts,
  flowDoneLabel,
  orderFlows,
  stepStateLabel,
  topoSteps,
  isChecklistFlow,
} from "./flow-model";

let pos = 0;
function st(key: string, after: string[] = [], status: FlowStepStatus = "todo", extra: Partial<FlowStep> = {}): FlowStep {
  pos += 1;
  return { id: key, key, title: key, position: pos, status, after, updatedAt: "2026-12-14T10:00:00Z", ...extra };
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
    progress: { total: 0, done: 0, inProgress: 0, needsYou: 0, todo: 0 },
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

describe("status", () => {
  test("waiting todo steps say so", () => {
    expect(stepStateLabel({ status: "todo", waiting: true })).toBe("Waiting");
    expect(stepStateLabel({ status: "in_review" })).toBe("In review");
  });

  test("done counts cancelled", () => {
    const f = flow({ progress: { total: 7, done: 2, cancelled: 1, inProgress: 2, needsYou: 1, inReview: 0, todo: 1 } });
    expect(flowDoneLabel(f)).toBe("3/7");
  });

  test("orderFlows: needs-you first, then newest number; finished apart", () => {
    const a = flow({ id: "a", number: 1 });
    const b = flow({ id: "b", number: 2, progress: { total: 1, done: 0, inProgress: 0, needsYou: 1, todo: 0 } });
    const d = flow({ id: "d", number: 4 });
    const c = flow({ id: "c", number: 3, state: "done", closedAt: "2026-12-14T08:00:00Z" });
    const { active, finished } = orderFlows([a, b, c, d]);
    expect(active.map((f) => f.id)).toEqual(["b", "d", "a"]);
    expect(finished.map((f) => f.id)).toEqual(["c"]);
  });
});

describe("layoutRun (Actions stages)", () => {
  test("fork into three and join: the join sits level with the fork source", () => {
    const steps = [st("repro"), st("fix", ["repro"]), st("cookies", ["repro"]), st("private", ["repro"]), st("land", ["fix", "cookies", "private"])];
    const l = layoutRun(steps);
    expect(l.stageCount).toBe(3);
    expect(l.cols[1]!.map((c) => c.id)).toEqual(["fix", "cookies", "private"]);
    expect(l.cells.get("repro")!.pos).toBe(l.cells.get("cookies")!.pos);
    expect(l.cells.get("land")!.pos).toBe(l.cells.get("cookies")!.pos);
    expect(l.rows).toBe(3);
  });
  test("a long edge runs through a pass cell in each skipped stage", () => {
    const l = layoutRun([st("a"), st("b", ["a"]), st("c", ["b"]), st("d", ["a", "c"])]);
    const chain = l.chains.find((c) => c.id === "a>d")!;
    expect(chain.ids.filter((id) => l.cells.get(id)!.kind === "pass")).toHaveLength(2);
  });
  test("a ghost makes room in its stage", () => {
    const steps = [st("a"), st("b", ["a"]), st("c", ["a"])];
    const base = layoutRun(steps);
    const g = withRunGhosts(base, [{ key: "a", stage: 1, index: 0, title: "a" }]);
    expect(g.cells.get("ghost:a")!.stage).toBe(1);
    expect(g.rows).toBe(base.rows + 1);
  });
  test("stageMoveAfter: alongside the first job there, never after its own dependants", () => {
    const steps = [st("a"), st("b", ["a"]), st("c", ["b"]), st("x", ["a"])];
    const l = layoutRun(steps);
    expect(stageMoveAfter(steps, l, "x", 2)).toEqual(["b"]);
    expect(stageMoveAfter(steps, l, "x", 1)).toBeNull();
    expect(stageMoveAfter(steps, l, "b", 0)).toEqual([]);
    // moving "a" after its own dependants would loop
    expect(stageMoveAfter(steps, l, "a", 2)).toBeNull();
  });
});

describe("PRs + order", () => {
  test("flowPRs de-duplicates by URL and keeps every step", () => {
    const url = "https://github.com/acme/web/pull/73";
    const f = flow({
      steps: [
        st("a", [], "in_review", { prs: [{ url, number: 73 }] }),
        st("b", ["a"], "todo", { prs: [{ url, number: 73 }, { url: "https://github.com/acme/web/pull/74", number: 74 }] }),
      ],
    });
    const prs = flowPRs(f);
    expect(prs.map((p) => p.number)).toEqual([73, 74]);
    expect(prs[0]!.steps).toEqual(["a", "b"]);
    expect(prs[0]!.fullRepo).toBe("acme/web");
  });
  test("applyFlowOrder: new flows first, then the saved order", () => {
    const fs = [flow({ code: "FL-1" }), flow({ code: "FL-2" }), flow({ code: "FL-3" })];
    expect(applyFlowOrder(fs, ["FL-3", "FL-1", "FL-9"]).map((f) => f.code)).toEqual(["FL-2", "FL-3", "FL-1"]);
    expect(applyFlowOrder(fs, undefined).map((f) => f.code)).toEqual(["FL-1", "FL-2", "FL-3"]);
  });
});

describe("checklist flows (TON-182)", () => {
  const st = (key: string, after: string[] = []) => ({ key, after });
  test("steps with no dependencies read as a checklist", () => {
    expect(isChecklistFlow([st("a"), st("b"), st("c")])).toBe(true);
  });
  test("any edge (or a single step) keeps the graph", () => {
    expect(isChecklistFlow([st("a"), st("b", ["a"])])).toBe(false);
    expect(isChecklistFlow([st("a")])).toBe(false);
  });
  test("an edge to a step that no longer exists doesn't count", () => {
    expect(isChecklistFlow([st("a", ["gone"]), st("b")])).toBe(true);
  });
});
