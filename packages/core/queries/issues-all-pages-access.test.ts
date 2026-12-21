import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { QueryClient } from "@tanstack/react-query";
import type { Issue, IssueListAll } from "../protocol/issues";
import { queryKeys } from "./query-key-factory";
import { resetThreadIssueAccess } from "./workstream-access";

// TON-338: the panel Issues tab caches the complete issue list under ["issues","all-pages"].
// Losing access to a private captain must reset it like the bare-array lists, so a revoked
// captain's issues never linger in the panel.
describe("complete issue list and access revocation", () => {
  it("resets issue caches when a cached complete list holds the revoked captain's issue", () => {
    const client = new QueryClient();
    const issue = { id: "i1", code: "TON-1", number: 1, title: "x", status: "todo", priority: "normal", captainId: "cap-private", createdAt: "", updatedAt: "" } as Issue;
    const key = queryKeys.issues.allPages({ captainId: "cap-private" });
    client.setQueryData<IssueListAll>(key, { issues: [issue], truncated: false });
    resetThreadIssueAccess(client, "cap-private");
    assert.equal(client.getQueryData(key), undefined);
  });

  it("leaves unrelated caches alone", () => {
    const client = new QueryClient();
    const issue = { id: "i2", code: "TON-2", number: 2, title: "y", status: "todo", priority: "normal", captainId: "cap-other", createdAt: "", updatedAt: "" } as Issue;
    const key = queryKeys.issues.allPages({ captainId: "cap-other" });
    client.setQueryData<IssueListAll>(key, { issues: [issue], truncated: false });
    resetThreadIssueAccess(client, "cap-private");
    assert.ok(client.getQueryData(key));
  });
});
