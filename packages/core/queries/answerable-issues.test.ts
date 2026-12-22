import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { QueryClient } from "@tanstack/react-query";
import type { WorkspaceEvent } from "../protocol/events";
import type { Issue } from "../protocol/issues";
import { applyWorkspaceEventToQueryClient, queryKeys } from "./keys";

const answerable = queryKeys.issues.list({ captainId: "cap", answerable: true, limit: 250 });
const plain = queryKeys.issues.list({ captainId: "cap" });

function setup() {
  const client = new QueryClient();
  client.setQueryData<Issue[]>(answerable, []);
  client.setQueryData<Issue[]>(plain, []);
  const stale = (key: readonly unknown[]) => client.getQueryState(key)?.isInvalidated;
  const sharing = (editorUserIds: string[], title = "Atlas") =>
    applyWorkspaceEventToQueryClient(client, { type: "thread.updated", threadId: "cap", thread: { id: "cap", title, editorUserIds } } as unknown as WorkspaceEvent);
  return { client, stale, sharing };
}

describe("the list of requests someone may answer (TON-387)", () => {
  it("is read again when a thread's sharing changes, and only then", () => {
    const { client, stale, sharing } = setup();
    sharing(["bea"]);
    sharing(["bea"], "Atlas renamed");
    assert.equal(stale(answerable), false);
    sharing(["bea", "carl"]);
    assert.equal(stale(answerable), true);
    assert.equal(stale(plain), false);
    client.clear();
  });

  it("never guesses that a new issue can be answered", () => {
    const { client, stale } = setup();
    const issue = { id: "i1", captainId: "cap", status: "needs_you" } as Issue;
    applyWorkspaceEventToQueryClient(client, { type: "issue.created", issueId: "i1", issue } as WorkspaceEvent);
    assert.deepEqual(client.getQueryData(answerable), []);
    assert.equal(stale(answerable), true);
    assert.equal(client.getQueryData<Issue[]>(plain)?.length, 1);
    client.clear();
  });
});
