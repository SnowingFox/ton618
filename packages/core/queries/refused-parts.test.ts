import assert from "node:assert/strict";
import { afterEach, describe, test } from "node:test";
import type { QueryClient } from "@tanstack/react-query";
import { createDefaultQueryClient } from "../platform/context";
import type { ThreadDetail } from "../protocol/targets";
import { useThreadStreamStore } from "../stores/thread-stream-store";
import { queryKeys } from "./keys";

// A page that missed the notice asks for a part of a thread, and the server refuses the thread itself (TON-540).

const error = (status: number, code: string) => Object.assign(new Error("refused"), { status, code });
const OUTPUT = queryKeys.threads.output("th", "step");
const PULLS = queryKeys.bots.prs("th");
let client: QueryClient;
afterEach(() => client.clear());

/** What is left of the thread after `key` was refused. */
async function after(key: readonly unknown[], refusal: Error) {
  client = createDefaultQueryClient();
  const detail = { thread: { id: "th", title: "SECRET" }, turns: [], blocks: [], latestSeq: 1 } as unknown as ThreadDetail;
  client.setQueryData(queryKeys.threads.detail("th"), detail);
  client.setQueryData(PULLS, { botId: "th", pullRequests: [{ title: "SECRET" }], stale: true });
  client.setQueryData(queryKeys.threads.detail("other"), { thread: { id: "other", title: "OTHER" } });
  useThreadStreamStore.getState().hydrate("th", detail);
  await client.fetchQuery({ queryKey: key, queryFn: () => Promise.reject(refusal), staleTime: 0, retry: false }).catch(() => undefined);
  const cached = JSON.stringify(client.getQueryCache().getAll().map((q) => q.state.data ?? null));
  assert.match(cached, /OTHER/);
  return { cached: /SECRET/.test(cached), stream: "th" in useThreadStreamStore.getState().threads };
}

describe("a refused part of a thread", () => {
  for (const [what, key] of [["a step's output", OUTPUT], ["a captain's pull requests", PULLS]] as const) {
    test(`${what}: nothing of the thread stays`, async () => {
      assert.deepEqual(await after(key, error(404, "not_found")), { cached: false, stream: false });
    });
    test(`${what}: a server that is away changes nothing`, async () => {
      assert.deepEqual(await after(key, error(503, "database_away")), { cached: true, stream: true });
    });
  }
  test("a crew page whose captain is private keeps its lists: nothing of the captain was there", async () => {
    client = createDefaultQueryClient();
    const list = queryKeys.threads.list();
    client.setQueryData(list, [{ id: "crew", captainId: "private" }]);
    const refused = { queryKey: queryKeys.bots.prs("private"), queryFn: () => Promise.reject(error(404, "not_found")), retry: false };
    await client.fetchQuery(refused).catch(() => undefined);
    assert.equal(client.getQueryState(list)?.isInvalidated, false);
  });
  test("a chat that is only kept in memory goes too", async () => {
    client = createDefaultQueryClient();
    client.setQueryData(queryKeys.threads.detail("kept"), { thread: { id: "kept", title: "SECRET" } });
    const refused = { queryKey: queryKeys.bots.prs("kept"), queryFn: () => Promise.reject(error(404, "not_found")), retry: false };
    await client.fetchQuery(refused).catch(() => undefined);
    assert.equal(client.getQueryData(queryKeys.threads.detail("kept")), undefined);
  });
  test("a step that is gone is only that step", async () => {
    assert.deepEqual(await after(OUTPUT, error(404, "step_not_found")), { cached: true, stream: true });
  });
});
