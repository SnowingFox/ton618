import { describe, expect, test } from "bun:test";
import type { Flow, FlowStep, FlowStepStatus } from "@ton618/core";
import {
  flowCountParts,
  flowDoneLabel,
  flowRunStatus,
  layoutStages,
  orderFlows,
  stepStateLabel,
  topoSteps,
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

describe("layoutStages (Actions needs: depth)", () => {
  test("fork into three and join", () => {
    const steps = [st("repro"), st("fix", ["repro"]), st("cookies", ["repro"]), st("private", ["repro"]), st("land", ["fix", "cookies", "private"])];
    const { stages, rows, edges } = layoutStages(steps);
    expect(stages.map((s) => s.map((j) => j.step.key))).toEqual([["repro"], ["fix", "cookies", "private"], ["land"]]);
    expect(rows).toBe(3);
    expect(edges.length).toBe(6);
  });

  test("a job sits after its deepest predecessor", () => {
    // a → b → c, and a → c directly: c is in stage 2, not 1.
    const { stages } = layoutStages([st("a"), st("b", ["a"]), st("c", ["a", "b"])]);
    expect(stages.map((s) => s.map((j) => j.step.key))).toEqual([["a"], ["b"], ["c"]]);
  });
});

describe("status", () => {
  test("run status is the most urgent step, done when complete", () => {
    expect(flowRunStatus(flow({ steps: [st("a", [], "done"), st("b", [], "in_progress"), st("c", [], "needs_you")] }))).toBe("needs_you");
    expect(flowRunStatus(flow({ steps: [st("a", [], "done"), st("b", [], "in_review")] }))).toBe("in_review");
    expect(flowRunStatus(flow({ complete: true, steps: [st("a", [], "done")] }))).toBe("done");
    expect(flowRunStatus(flow({ state: "cancelled" }))).toBe("cancelled");
  });

  test("waiting todo steps say so", () => {
    expect(stepStateLabel({ status: "todo", waiting: true })).toBe("Waiting");
    expect(stepStateLabel({ status: "in_review" })).toBe("In review");
  });

  test("counts drop zeros, done counts cancelled", () => {
    const f = flow({ progress: { total: 7, done: 2, cancelled: 1, inProgress: 2, needsYou: 1, inReview: 0, todo: 1 } });
    expect(flowCountParts(f)).toEqual(["1 needs you", "2 in progress"]);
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
