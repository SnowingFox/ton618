import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { QueryObserver } from "@tanstack/react-query";
import { createDefaultQueryClient } from "../platform/context";
import { queryKeys } from "./query-key-factory";

const { cloud } = queryKeys;
const tick = () => new Promise((resolve) => setTimeout(resolve, 5));
const failing = (status: number) => () => Promise.reject(Object.assign(new Error("no"), { status }));

function open(status: number) {
  const client = createDefaultQueryClient();
  let reads = 0;
  client.setQueryData(cloud.detail("sbx"), { sandbox: { id: "sbx", thread: { title: "Private" } } });
  client.setQueryData(cloud.events("sbx"), { events: [{ sandboxId: "sbx", actorName: "Ada" }] });
  client.setQueryData(cloud.lists(), { sandboxes: [{ id: "sbx", thread: { title: "Private" } }] });
  client.setQueryData(cloud.logs("sbx"), ["Private"]);
  client.setQueryData(cloud.detail("other"), { sandbox: { id: "other" } });
  const page = new QueryObserver(client, { queryKey: cloud.detail("sbx"), staleTime: Infinity, queryFn: () => (++reads, { sandbox: { id: "sbx" } }) });
  const close = page.subscribe(() => undefined);
  const refuse = (queryKey: readonly unknown[]) => client.fetchQuery({ queryKey, queryFn: failing(status), retry: false, staleTime: 0 }).catch(() => undefined);
  return { client, refuse, reads: () => reads, data: (key: readonly unknown[]) => client.getQueryData(key), close };
}

describe("a sandbox that the server refuses", () => {
  for (const status of [403, 404]) {
    it(`${status} for its events: all that names it goes, and its page is read again once`, async () => {
      const t = open(status);
      await t.refuse(cloud.events("sbx"));
      await tick();
      assert.deepEqual([t.data(cloud.events("sbx")), t.data(cloud.lists()), t.data(cloud.logs("sbx"))], [undefined, undefined, undefined]);
      assert.deepEqual([t.data(cloud.detail("sbx")), t.reads()], [{ sandbox: { id: "sbx" } }, 1]);
      assert.deepEqual(t.data(cloud.detail("other")), { sandbox: { id: "other" } });
      t.close();
    });
  }

  it("a failure that can pass takes nothing away", async () => {
    const t = open(503);
    await t.refuse(cloud.events("sbx"));
    await tick();
    assert.ok(t.data(cloud.events("sbx")) && t.data(cloud.lists()));
    assert.equal(t.reads(), 0);
    t.close();
  });
});
