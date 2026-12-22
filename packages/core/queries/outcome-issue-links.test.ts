import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { QueryClient, QueryObserver } from "@tanstack/react-query";
import type { WorkspaceEvent } from "../protocol/events";
import type { Issue } from "../protocol/issues";
import type { Outcome, OutcomeDetail } from "../protocol/outcomes";
import { applyWorkspaceEventToQueryClient, queryKeys } from "./keys";

const at = "2026-12-22T10:00:00Z";
const issue: Issue = {
  id: "i1", workspaceId: "ws", code: "TON-1", number: 1, title: "Storage", status: "in_review",
  priority: "normal", createdAt: at, updatedAt: at,
};

function outcome(id: string, issueId: string): Outcome {
  const links = [
    { kind: "thread", id: "i1", status: "running" },
    { kind: "issue", id: issueId, code: "TON-1", title: "Storage", status: "needs_you" },
  ];
  return { id, code: id, links, tasks: [], readings: [] } as unknown as Outcome;
}

const linkedStatus = (o: Outcome | undefined) => o?.links.find((l) => l.kind === "issue")?.status;

/** Two open outcome pages and a list, as another person's client has them. */
function openOutcomes() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: 60_000 } } });
  const fetches: string[] = [];
  const mount = (key: readonly unknown[], data: unknown, name: string) => {
    client.setQueryData(key, data);
    return new QueryObserver(client, {
      queryKey: key,
      queryFn: () => {
        fetches.push(name);
        return new Promise(() => undefined);
      },
    }).subscribe(() => undefined);
  };
  const detail = (o: Outcome) => ({ outcome: o, readings: [], events: [] });
  const stops = [
    mount(queryKeys.outcomes.detail("OC-1"), detail(outcome("o1", "i1")), "linked"),
    mount(queryKeys.outcomes.detail("OC-2"), detail(outcome("o2", "other")), "unrelated"),
    mount(queryKeys.outcomes.list(), [outcome("o1", "i1"), outcome("o2", "other")], "list"),
    mount(queryKeys.outcomes.list({ captainId: "c" }), [outcome("o2", "other")], "unrelated list"),
  ];
  return {
    client, fetches,
    status: (code: string) => linkedStatus(client.getQueryData<OutcomeDetail>(queryKeys.outcomes.detail(code))?.outcome),
    close() {
      stops.forEach((stop) => stop());
      client.clear();
    },
  };
}

describe("Outcomes that link a changed issue (TON-361)", () => {
  it("an issue update shows at once on the open outcome and refetches only the outcomes that link it", () => {
    const app = openOutcomes();
    try {
      applyWorkspaceEventToQueryClient(app.client, { type: "issue.updated", issueId: "i1", issue } as WorkspaceEvent);
      assert.equal(app.status("OC-1"), "in_review");
      assert.equal(app.status("OC-2"), "needs_you");
      const list = app.client.getQueryData<Outcome[]>(queryKeys.outcomes.list());
      assert.deepEqual(list?.map(linkedStatus), ["in_review", "needs_you"]);
      assert.equal(list?.[0]?.links[0]?.status, "running");
      assert.deepEqual(app.fetches.sort(), ["linked", "list"]);
    } finally {
      app.close();
    }
  });

  it("an update without the issue, and a delete, refetch them too", () => {
    for (const type of ["issue.updated", "issue.deleted"] as const) {
      const app = openOutcomes();
      try {
        applyWorkspaceEventToQueryClient(app.client, { type, issueId: "i1" } as WorkspaceEvent);
        assert.deepEqual(app.fetches.sort(), ["linked", "list"], type);
      } finally {
        app.close();
      }
    }
  });
});
