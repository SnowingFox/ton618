import assert from "node:assert/strict";
import { describe, test } from "node:test";
import { QueryClient } from "@tanstack/react-query";
import { applyWorkspaceEventToQueryClient, queryKeys } from "./keys";

describe("Workstream access changes", () => {
  for (const type of ["thread.updated", "thread.deleted"] as const) {
    test(type + " clears private tracking data, including direct links and events", () => {
      const client = new QueryClient();
      const issue = { id: "tracker", code: "ISS-1", workstreamId: "room" };
      const room = { id: "room", issue };
      const entries = [
        [queryKeys.workstreams.all, [room]],
        [queryKeys.workstreams.detail(room.id), room],
        [queryKeys.issues.list({ q: "release" }), [issue]],
        [queryKeys.issues.detail(issue.id), { issue }],
        [queryKeys.issues.detail(issue.code), { issue }],
        [queryKeys.issues.events(issue.id), [{ issueId: issue.id }]],
        [queryKeys.issues.detail("parent"), { issue: { id: "parent" }, subIssues: [issue] }],
      ] as const;
      for (const [key, data] of entries) client.setQueryData(key, data);
      applyWorkspaceEventToQueryClient(client, { type, threadId: "unrelated" });
      assert.deepEqual(client.getQueryData(queryKeys.workstreams.all), [room]);
      applyWorkspaceEventToQueryClient(client, { type, threadId: room.id });
      for (const [key] of entries) assert.equal(client.getQueryData(key), undefined);
    });
  }

  for (const type of ["thread.updated", "thread.deleted"] as const) {
    test(type + " clears the tracker's activity when only the workstream's card names it", () => {
      const client = new QueryClient();
      const activity = queryKeys.issues.events("tracker");
      client.setQueryData(queryKeys.workstreams.all, [{ id: "room", issue: { id: "tracker", code: "ISS-1" } }]);
      client.setQueryData(activity, [{ issueId: "tracker" }]);
      applyWorkspaceEventToQueryClient(client, { type, threadId: "room" });
      assert.equal(client.getQueryData(activity), undefined);
    });
  }
});
