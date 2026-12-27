import assert from "node:assert/strict";
import { test } from "node:test";
import { QueryClient } from "@tanstack/react-query";
import { SHARED_REFS_ROOT } from "./shared-refs-keys";
import { applyWorkspaceEventToQueryClient } from "./workspace-event-patcher";

// What a message shows from another thread follows the viewer's access to that thread (TON-349 H1, M11, M14, TON-428).

const key = (thread: string) => [...SHARED_REFS_ROOT, "me", thread, "quote", "t-1"];
const fill = (client: QueryClient) => { for (const t of ["crew-7", "crew-8"]) client.setQueryData(key(t), "text"); };
const kept = (client: QueryClient) => ["crew-7", "crew-8"].filter((t) => client.getQueryData(key(t)) !== undefined);
const send = (client: QueryClient, event: object) => applyWorkspaceEventToQueryClient(client, { workspaceId: "ws", threadId: "crew-7", ...event } as never);
const snapshot = (over: object = {}) => ({ type: "thread.updated", thread: { id: "crew-7", status: "idle", visibility: "workspace", editorUserIds: [], captainId: "cap-1", ...over } });

for (const type of ["thread.updated", "thread.deleted"]) {
  test(`${type} without the thread drops what was read from it at once, and only that`, () => {
    const client = new QueryClient();
    fill(client);
    send(client, { type });
    assert.deepEqual(kept(client), ["crew-8"]);
  });
}

test("ordinary snapshots drop nothing, a change of its sharing does", () => {
  const client = new QueryClient();
  fill(client);
  for (const status of ["idle", "running", "idle"]) send(client, snapshot({ status }));
  assert.deepEqual(kept(client), ["crew-7", "crew-8"]);
  send(client, snapshot({ visibility: "private" }));
  assert.deepEqual(kept(client), ["crew-8"]);
});

test("access that was lost and given back reads it again, once", () => {
  const client = new QueryClient();
  send(client, snapshot());
  send(client, { type: "thread.updated" });
  fill(client);
  send(client, snapshot());
  assert.deepEqual(kept(client), ["crew-8"]);
  fill(client);
  send(client, snapshot());
  assert.deepEqual(kept(client), ["crew-7", "crew-8"]);
});
