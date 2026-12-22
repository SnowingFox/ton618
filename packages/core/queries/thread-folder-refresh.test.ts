import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { QueryClient } from "@tanstack/react-query";
import type { WorkspaceEvent } from "../protocol/events";
import { applyWorkspaceEventToQueryClient, queryKeys } from "./keys";
import { threadFolderKey } from "./thread-folder-refresh";

const here = threadFolderKey({ id: "t1", targetId: "laptop", projectId: "p1", cwd: "/d" });
const other = threadFolderKey({ id: "t2", targetId: "studio", projectId: "p1", cwd: "/d" });

/** Which of the two open threads' folders are asked for again after `event`. */
function askedAgain(event: WorkspaceEvent): string[] {
  const client = new QueryClient();
  for (const key of [here, other, queryKeys.threads.git("t1")]) client.setQueryData(key, { effectiveCwd: "" });
  applyWorkspaceEventToQueryClient(client, event);
  const stale = (key: readonly unknown[]) => client.getQueryState(key)?.isInvalidated === true;
  return [...(stale(here) ? ["t1"] : []), ...(stale(other) ? ["t2"] : [])];
}

describe("where a thread works is asked again when the answer can change (TON-367)", () => {
  it("a device that comes back", () => {
    assert.deepEqual(askedAgain({ type: "node.status", nodeId: "n1", status: "online" }), ["t1", "t2"]);
    assert.deepEqual(askedAgain({ type: "node.status", nodeId: "n1", status: "offline" }), []);
  });
  it("a changed device, only for its own threads", () => {
    assert.deepEqual(askedAgain({ type: "target.status", targetId: "laptop", status: "online" }), ["t1"]);
  });
  it("a project connected on another machine", () => {
    assert.deepEqual(askedAgain({ type: "projects.updated" }), ["t1", "t2"]);
  });
  it("a clone that finished, not one that is running", () => {
    const checkout = (phase: "cloning" | "ready"): WorkspaceEvent => ({
      type: "thread.checkout", threadId: "t1", checkout: { phase, updatedAt: "2026-12-22T10:00:00Z" },
    });
    assert.deepEqual(askedAgain(checkout("ready")), ["t1"]);
    assert.deepEqual(askedAgain(checkout("cloning")), []);
  });
});
