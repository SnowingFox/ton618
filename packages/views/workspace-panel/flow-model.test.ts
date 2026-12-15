import { describe, expect, test } from "bun:test";
import type { Flow, FlowStep, FlowStepStatus } from "@ton618/core";
import {
  applyFlowOrder,
  flowPRs,
  layoutGraph,
  stepColumn,
  flowDoneLabel,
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

describe("layoutGraph (canvas)", () => {
  const g = { nodeW: 10, nodeH: 4, stageGap: 6, laneGap: 2, pad: 1 };
  test("fork and join: stages by longest chain, join centred", () => {
    const steps = [st("a"), st("b", ["a"]), st("c", ["a"]), st("d", ["b", "c"])];
    const l = layoutGraph(steps, g);
    expect(l.stages).toBe(3);
    expect(l.byKey.get("d")!.stage).toBe(2);
    expect(l.byKey.get("b")!.y).not.toBe(l.byKey.get("c")!.y);
    // the single first and last jobs sit between the two parallel ones
    expect(l.byKey.get("a")!.y).toBe(l.byKey.get("d")!.y);
    expect(l.width).toBe(1 * 2 + 3 * (10 + 6) - 6);
  });
  test("finished stages collapse to the given width", () => {
    const steps = [st("a", [], "done"), st("b", ["a"]), st("c", ["b"])];
    const l = layoutGraph(steps, g, { collapsedW: 3 });
    expect(l.byKey.get("a")!.w).toBe(3);
    expect(l.byKey.get("b")!.x).toBe(1 + 3 + 6);
    expect(l.width).toBe(1 * 2 + 3 + 10 + 10 + 2 * 6);
  });
  test("a long edge runs through a dummy slot in each skipped stage", () => {
    const steps = [st("a"), st("b", ["a"]), st("c", ["b"]), st("d", ["a", "c"])];
    const l = layoutGraph(steps, g);
    const long = l.edges.find((e) => e.from.step.key === "a" && e.to.step.key === "d")!;
    expect(long.via).toHaveLength(2);
  });
});

describe("board + PRs", () => {
  test("stepColumn maps issue statuses to board columns", () => {
    expect(stepColumn({ status: "todo" })).toBe("up_next");
    expect(stepColumn({ status: "in_progress" })).toBe("working");
    expect(stepColumn({ status: "in_review" })).toBe("in_review");
    expect(stepColumn({ status: "needs_you" })).toBe("needs_you");
    expect(stepColumn({ status: "cancelled" })).toBe("done");
  });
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
