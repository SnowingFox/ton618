import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { QueryClient, QueryObserver } from "@tanstack/react-query";
import type { WorkspaceEvent } from "../protocol/events";
import type { IssueStatus } from "../protocol/issues";
import type { Outcome, OutcomeDetail } from "../protocol/outcomes";
import { applyWorkspaceEventToQueryClient, queryKeys } from "./keys";

const READ_MS = 120;
const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
const statusOf = (o: Outcome | undefined) => o?.links.find((l) => l.kind === "issue")?.status;

/** Two open outcome pages and a list over a slow server, as another person's client has them. */
function openOutcomes({ cached }: { cached: boolean }) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: 60_000 } } });
  const reads: string[] = [];
  let cancelled = 0;
  let server: IssueStatus = "needs_you";
  /** Reads that stay open until released, by query name. */
  const held = new Map<string, Promise<void>>();
  const outcome = (id: string, issueId: string) => ({
    id, links: [{ kind: "thread", id: "i1", status: "running" }, { kind: "issue", id: issueId, code: "TON-1", title: "Storage", status: server }],
  }) as unknown as Outcome;
  const detail = (o: Outcome) => ({ outcome: o, readings: [], events: [] });
  const open = (name: string, queryKey: readonly unknown[], answer: () => unknown) => {
    if (cached) client.setQueryData(queryKey, answer());
    return new QueryObserver(client, {
      queryKey,
      queryFn: async ({ signal }) => {
        reads.push(name);
        signal.addEventListener("abort", () => { cancelled += 1; });
        const body = answer(); // what the server held when it was asked
        await (held.get(name) ?? wait(READ_MS));
        return body;
      },
    }).subscribe(() => undefined);
  };
  const stops = [
    open("detail", queryKeys.outcomes.detail("OC-1"), () => detail(outcome("o1", "i1"))),
    open("list", queryKeys.outcomes.list(), () => [outcome("o1", "i1"), outcome("o2", "other")]),
    open("unrelated", queryKeys.outcomes.detail("OC-2"), () => detail(outcome("o2", "other"))),
  ];
  return {
    client, reads,
    cancelled: () => cancelled,
    openClosedList() {
      stops.push(open("closed list", queryKeys.outcomes.list({ status: "closed" }), () => [outcome("o3", "other")]));
    },
    /** Hold a query's next read open; the returned call lets it settle. */
    hold(name: string) {
      let release!: () => void;
      held.set(name, new Promise<void>((resolve) => { release = resolve; }));
      return () => {
        held.delete(name);
        release();
      };
    },
    change(status: IssueStatus, withIssue = true) {
      server = status;
      const issue = withIssue ? { id: "i1", code: "TON-1", title: "Storage", status } : undefined;
      applyWorkspaceEventToQueryClient(client, { type: "issue.updated", issueId: "i1", issue } as WorkspaceEvent);
    },
    shown: () => [
      statusOf(client.getQueryData<OutcomeDetail>(queryKeys.outcomes.detail("OC-1"))?.outcome),
      statusOf(client.getQueryData<Outcome[]>(queryKeys.outcomes.list())?.[0]),
    ],
    close() {
      stops.forEach((stop) => stop());
      client.clear();
    },
  };
}

async function withOutcomes(cached: boolean, run: (app: ReturnType<typeof openOutcomes>) => Promise<void>) {
  const app = openOutcomes({ cached });
  try {
    await run(app);
  } finally {
    app.close();
  }
}

describe("Outcomes that link a changed issue (TON-361)", () => {
  it("shows the change at once, then reads each linking outcome query once", () =>
    withOutcomes(true, async (app) => {
      app.change("in_review");
      app.change("in_review"); // the person's own mutation and its event arrive together
      assert.deepEqual(app.shown(), ["in_review", "in_review"]);
      const [thread] = app.client.getQueryData<OutcomeDetail>(queryKeys.outcomes.detail("OC-1"))!.outcome.links;
      assert.equal(thread?.status, "running");
      await wait(900);
      assert.deepEqual(app.reads.sort(), ["detail", "list"]);
      applyWorkspaceEventToQueryClient(app.client, { type: "issue.deleted", issueId: "i1" } as WorkspaceEvent);
      applyWorkspaceEventToQueryClient(app.client, { type: "issue.updated", issueId: "nobody" } as WorkspaceEvent);
      await wait(900);
      assert.deepEqual(app.reads.sort(), ["detail", "detail", "list", "list"]);
    }));

  it("a burst of updates never cancels a read, and the last one is read", () =>
    withOutcomes(true, async (app) => {
      for (let n = 0; n < 25; n++) {
        app.change(n === 24 ? "done" : "in_review", false);
        await wait(20);
      }
      await wait(1200);
      assert.equal(app.cancelled(), 0);
      assert.ok(app.reads.length <= 6, `${app.reads.length} reads`);
      assert.deepEqual(app.shown(), ["done", "done"]);
      assert.ok(!app.reads.includes("unrelated"));
    }));

  it("a change during the first load is read once that load settles", () =>
    withOutcomes(false, async (app) => {
      await wait(READ_MS / 3);
      app.change("in_review");
      await wait(1000);
      assert.deepEqual(app.shown(), ["in_review", "in_review"]);
      assert.deepEqual(app.reads.sort(), ["detail", "detail", "list", "list", "unrelated"]);
      assert.equal(app.cancelled(), 0);
    }));

  it("a slow unrelated read holds nothing up", () =>
    withOutcomes(true, async (app) => {
      const release = app.hold("closed list");
      app.openClosedList();
      void app.client.refetchQueries({ queryKey: queryKeys.outcomes.list({ status: "closed" }) });
      app.change("in_review", false);
      await wait(900);
      assert.deepEqual(app.shown(), ["in_review", "in_review"]);
      release();
      await wait(600);
      assert.deepEqual(app.reads.sort(), ["closed list", "detail", "list"]);
      assert.equal(app.cancelled(), 0);
    }));

  it("a busy outcome gets one trailing read when its own read settles, and the others don't wait", () =>
    withOutcomes(true, async (app) => {
      const release = app.hold("detail");
      void app.client.refetchQueries({ queryKey: queryKeys.outcomes.detail("OC-1") });
      app.change("in_review", false);
      await wait(700);
      app.change("done", false);
      await wait(700);
      assert.deepEqual(app.shown(), ["needs_you", "done"]);
      release();
      await wait(READ_MS * 3);
      assert.deepEqual(app.shown(), ["done", "done"]);
      assert.deepEqual(app.reads.sort(), ["detail", "detail", "list", "list"]);
      assert.equal(app.cancelled(), 0);
    }));
});
