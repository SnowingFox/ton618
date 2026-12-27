import { describe, it } from "node:test";
import assert from "node:assert/strict";
import { QueryClient, QueryObserver } from "@tanstack/react-query";
import type { ExecutionTarget } from "../protocol/targets";
import { applyWorkspaceEventToQueryClient, queryKeys } from "./keys";
import { readComputersAfterReconnect } from "./target-status";

const MAC = { id: "tgt-mac", nodeId: "mac", kind: "local", status: "online" } as ExecutionTarget;
const BOX = { id: "box", nodeId: "ssh-box", kind: "ssh", status: "online" } as ExecutionTarget;
const statuses = (client: QueryClient) => client.getQueryData<ExecutionTarget[]>(queryKeys.targets.all)?.map((t) => t.status);
const node = (client: QueryClient, nodeId: string, status: "online" | "offline" | "connecting") =>
  applyWorkspaceEventToQueryClient(client, { type: "node.status", nodeId, status });

describe("a computer that goes away or comes back", () => {
  it("changes in the list at once, and the list is read again without the folders and branches", () => {
    const client = new QueryClient();
    const branches = queryKeys.targets.branches("tgt-mac", "/w");
    client.setQueryData(queryKeys.targets.all, [MAC, BOX]);
    client.setQueryData(branches, { branches: [] });
    node(client, "mac", "offline");
    assert.deepEqual(statuses(client), ["offline", "online"]);
    assert.equal(client.getQueryState(queryKeys.targets.all)?.isInvalidated, true);
    assert.equal(client.getQueryState(branches)?.isInvalidated, false);
    node(client, "mac", "online");
    assert.deepEqual(statuses(client), ["online", "online"]);
    client.clear();
  });

  it("changes only the computer that reports through this node", () => {
    const client = new QueryClient();
    const own = { ...MAC, id: "local-target" }, machine = { ...MAC, machineId: "m" };
    client.setQueryData(queryKeys.targets.all, [own, machine, BOX]);
    node(client, "mac", "offline");
    node(client, "ssh-box", "offline");
    assert.deepEqual(statuses(client), ["online", "online", "online"]);
    client.clear();
  });

  it("coming online doesn't hide that the last check failed", () => {
    const client = new QueryClient();
    client.setQueryData(queryKeys.targets.all, [{ ...MAC, status: "error" }]);
    node(client, "mac", "online");
    assert.deepEqual(statuses(client), ["error"]);
    client.clear();
  });

  it("replaces a first read that is still under way", async () => {
    const client = new QueryClient();
    let answerOld = (_: ExecutionTarget[]): void => undefined;
    const old = new Promise<ExecutionTarget[]>((resolve) => (answerOld = resolve));
    let reads = 0;
    const observer = new QueryObserver(client, { queryKey: queryKeys.targets.all, queryFn: () => (++reads === 1 ? old : Promise.resolve([{ ...MAC, status: "offline" as const }])) });
    const stop = observer.subscribe(() => undefined);
    node(client, "mac", "offline");
    answerOld([MAC]);
    await new Promise((resolve) => setTimeout(resolve, 20));
    assert.equal(reads, 2);
    assert.deepEqual(statuses(client), ["offline"]);
    stop();
    client.clear();
  });

  it("is asked about again after a lost connection, with the local work", () => {
    const client = new QueryClient();
    const work = queryKeys.projectLocalWork("p", "tgt-mac", "/w", ""), branches = queryKeys.targets.branches("tgt-mac", "/w");
    for (const key of [queryKeys.targets.all, work, branches]) client.setQueryData(key, []);
    readComputersAfterReconnect(client);
    assert.deepEqual([queryKeys.targets.all, work, branches].map((key) => client.getQueryState(key)?.isInvalidated), [true, true, false]);
    client.clear();
  });

  it("takes its local work with it, and nobody else's", () => {
    const client = new QueryClient();
    const mine = queryKeys.projectLocalWork("p", "tgt-mac", "/w", ""), other = queryKeys.projectLocalWork("q", "tgt-other", "/w", "");
    for (const key of [mine, other]) client.setQueryData(key, { online: true, source: "s" });
    node(client, "mac", "offline");
    assert.deepEqual(client.getQueryData(mine), { online: false, source: "s" });
    assert.equal(client.getQueryState(mine)?.isInvalidated, true);
    assert.deepEqual(client.getQueryData(other), { online: true, source: "s" });
    assert.equal(client.getQueryState(other)?.isInvalidated, false);
    client.clear();
  });
});
