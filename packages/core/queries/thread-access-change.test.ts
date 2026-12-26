import assert from "node:assert/strict";
import { test } from "node:test";
import { QueryClient, QueryObserver } from "@tanstack/react-query";
import { createDefaultQueryClient } from "../platform/context";
import { queryKeys } from "./query-key-factory";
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

// Sums name people and costs, but no thread: whichever is lost, all of them go (TON-536).
const tick = () => new Promise((resolve) => setTimeout(resolve, 5));
const losses: Record<string, (client: QueryClient) => unknown> = {
  "an id-only notice": (client) => send(client, { type: "thread.updated" }),
  "a first refusal": (client) => client.fetchQuery({ queryKey: queryKeys.threads.detail("crew-7"), queryFn: () => Promise.reject(Object.assign(new Error("no"), { status: 403 })), retry: false }).catch(() => undefined),
};
for (const [what, lose] of Object.entries(losses)) {
  test(`${what} drops the sums of usage: those on screen, those before, and those on their way`, async () => {
    const client = createDefaultQueryClient();
    const month = queryKeys.usage.query({ range: "30d", limit: 1 }), day = queryKeys.usage.query({ range: "24h", limit: 1 }), spend = queryKeys.billing.summary({});
    const old = { byMember: [{ label: "Noa" }], turns: [{ threadId: "crew-8" }] };
    let answer: () => Promise<unknown> = () => Promise.resolve(old);
    const page = new QueryObserver<unknown>(client, { queryKey: month, queryFn: () => answer(), retry: false, placeholderData: (before: unknown) => before });
    const seen: unknown[] = [];
    const close = page.subscribe(({ data }) => seen.push(data));
    await tick();
    assert.equal(page.getCurrentResult().data, old);
    client.setQueryData(spend, { splits: { member: [{ label: "Noa" }] } });
    client.setQueryData(queryKeys.billing.account(), { plan: "free" });
    // Another range is on its way, and the one before stands in for it.
    let late = (_: unknown) => {};
    answer = () => new Promise((resolve) => { late = resolve; });
    page.setOptions({ ...page.options, queryKey: day });
    assert.equal(page.getCurrentResult().data, old);
    const first = late;
    answer = () => Promise.reject(new Error("down"));
    seen.length = 0;
    await lose(client);
    first(old);
    await tick();
    assert.deepEqual([client.getQueryData(month), client.getQueryData(day), client.getQueryData(spend)], [undefined, undefined, undefined]);
    assert.deepEqual(client.getQueryData(queryKeys.billing.account()), { plan: "free" });
    // The new read failed: nothing comes back.
    assert.deepEqual([page.getCurrentResult().status, page.getCurrentResult().data, seen.at(-1)], ["error", undefined, undefined]);
    close();
  });
}
