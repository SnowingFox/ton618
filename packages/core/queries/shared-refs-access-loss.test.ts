import assert from "node:assert/strict";
import { afterEach, describe, test } from "node:test";
import { QueryObserver, type QueryClient } from "@tanstack/react-query";
import { createDefaultQueryClient } from "../platform/context";
import { queryKeys } from "./keys";
import { invalidateSharedContextWorkspaceEvent } from "./memory-keys";
import { SHARED_REFS_ROOT } from "./shared-refs-keys";

// A card reads its source once and then stays on screen. When the notice of a lost access never arrived (the
// computer slept), the first refused read of that source, wherever it happens, has to close the cards too.

const refusal = (message: string, status = 404) => Object.assign(new Error(message), { status, code: status === 403 ? "forbidden" : "not_found" });
const quote = (source: string, ref = "t-1") => [...SHARED_REFS_ROOT, "me", source, "quote", ref];
const file = (source: string, ref = "drv-1:1") => [...SHARED_REFS_ROOT, "me", source, "drive", ref];
const later = () => new Promise((resolve) => setTimeout(resolve, 5));

let client: QueryClient;
const stops: (() => void)[] = [];
afterEach(() => {
  stops.splice(0).forEach((stop) => stop());
  client.clear();
});

/** Cards on screen, each read once; `reads` counts what they ask for after that. */
function cards(keys: readonly (readonly unknown[])[]) {
  client = createDefaultQueryClient();
  const reads: string[] = [];
  const observers = keys.map((queryKey) => {
    client.setQueryData(queryKey, `SECRET ${queryKey.join("/")}`);
    const queryFn = async () => `again ${reads.push(queryKey.join("/"))}`;
    const observer = new QueryObserver(client, { queryKey, queryFn, staleTime: Infinity, gcTime: 0, retry: false });
    stops.push(observer.subscribe(() => undefined));
    return observer;
  });
  const states = () => observers.map((o) => (o.getCurrentResult().data === undefined ? o.getCurrentResult().status : "shown"));
  return { reads, states };
}
const refuse = async (queryKey: readonly unknown[], error: unknown) => {
  await client.fetchQuery({ queryKey, queryFn: () => Promise.reject(error), staleTime: 0, retry: false }).catch(() => undefined);
  await later();
};

describe("cards of a source that is refused", () => {
  for (const status of [403, 404]) {
    test(`${status} on the thread, opened for the first time: its cards close, others stay, nothing is asked again`, async () => {
      const { reads, states } = cards([quote("cap"), quote("cap", "t-2/s-1"), file("cap"), quote("other"), file("other")]);
      await refuse(queryKeys.threads.detail("cap"), refusal("thread not found", status));
      assert.deepEqual(states(), ["error", "error", "error", "shown", "shown"]);
      assert.deepEqual(reads, []);
    });

    test(`${status} on the captain's Drive closes its cards`, async () => {
      const { reads, states } = cards([file("cap"), file("other")]);
      await refuse(queryKeys.drive.summary("cap"), refusal("captain not found", status));
      assert.deepEqual([states(), reads], [["error", "shown"], []]);
    });
  }

  test("a thread that was on screen before closes them too", async () => {
    const { states } = cards([quote("cap")]);
    client.setQueryData(queryKeys.threads.detail("cap"), { thread: { id: "cap" } });
    await refuse(queryKeys.threads.detail("cap"), refusal("thread not found"));
    assert.deepEqual(states(), ["error"]);
  });

  test("one refused card closes the others of its source and what is kept of its Drive", async () => {
    for (const [key, message] of [[file("cap", "drv-9:1"), "captain not found"], [quote("cap", "t-9"), "thread not found"]] as const) {
      const { reads, states } = cards([file("cap"), quote("cap"), file("other")]);
      client.setQueryData(queryKeys.drive.entries("cap", {}), "SECRET list");
      await refuse(key, refusal(message));
      assert.deepEqual([states(), reads], [["error", "error", "shown"], []]);
      assert.equal(client.getQueryData(queryKeys.drive.entries("cap", {})), undefined);
    }
  });

  test("a file or a message that is gone says nothing about its neighbours", async () => {
    for (const [key, message] of [[file("cap", "drv-9:1"), "drive entry not found"], [quote("cap", "t-9"), "message not found"]] as const) {
      const { states } = cards([file("cap"), quote("cap")]);
      client.setQueryData(queryKeys.drive.entries("cap", {}), "list");
      await refuse(key, refusal(message));
      assert.deepEqual(states(), ["shown", "shown"]);
      assert.equal(client.getQueryData(queryKeys.drive.entries("cap", {})), "list");
    }
  });

  test("an answer that was on its way never arrives", async () => {
    for (const [slowKey, refusedKey, message] of [
      [file("cap"), queryKeys.drive.summary("cap"), "captain not found"],
      [quote("cap"), queryKeys.threads.detail("cap"), "thread not found"],
    ] as const) {
      client = createDefaultQueryClient();
      let answer: (text: string) => void = () => undefined;
      const slow = new QueryObserver(client, { queryKey: slowKey, queryFn: () => new Promise((resolve) => (answer = resolve)), retry: false });
      stops.push(slow.subscribe(() => undefined));
      await refuse(refusedKey, refusal(message));
      answer("SECRET late");
      await later();
      assert.deepEqual([slow.getCurrentResult().data, slow.getCurrentResult().status], [undefined, "error"]);
    }
  });

  test("cards that are refused again and again ask once each", async () => {
    client = createDefaultQueryClient();
    let asked = 0;
    for (const queryKey of [file("cap"), file("cap", "drv-2:1"), quote("cap")]) {
      const queryFn = async () => {
        asked += 1;
        await later();
        throw refusal(queryKey[3] === "quote" ? "thread not found" : "captain not found");
      };
      stops.push(new QueryObserver(client, { queryKey, queryFn, staleTime: 0, gcTime: 0, retry: false }).subscribe(() => undefined));
    }
    await new Promise((resolve) => setTimeout(resolve, 60));
    assert.equal(asked, 3);
  });
});

test("a change in a Drive reads its cards again, so a moved file shows its new place", async () => {
  const { reads } = cards([file("cap"), quote("cap"), file("other")]);
  invalidateSharedContextWorkspaceEvent(client, { type: "drive.updated", threadId: "cap" });
  await later();
  assert.deepEqual(reads, [file("cap").join("/")]);
});
