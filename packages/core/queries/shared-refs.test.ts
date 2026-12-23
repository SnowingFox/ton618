import assert from "node:assert/strict";
import { test } from "node:test";
import { QueryClient } from "@tanstack/react-query";
import { resetCrewReplies } from "./crew-replies";
import { parseSharedRef } from "./shared-refs";
import { SHARED_REFS_ROOT } from "./shared-refs-keys";

test("a reference is read exactly, anything else is none", () => {
  assert.deepEqual(parseSharedRef({ kind: "quote", ref: "cap-1:t-4/s-1" }), { kind: "quote", threadId: "cap-1", messageRef: "t-4/s-1" });
  assert.deepEqual(parseSharedRef({ kind: "drive", ref: "cap-1:drv-9:3" }), { kind: "drive", captainId: "cap-1", entryId: "drv-9", version: 3 });
  for (const [kind, ref] of [["quote", "cap-1"], ["quote", "../x:t"], ["drive", "cap-1:drv-9"], ["file", "cap-1:t-4"], ["quote", undefined]] as const) {
    assert.equal(parseSharedRef({ kind, ref }), null);
  }
});

test("a change of access drops what was read from that thread, and only that", async () => {
  const client = new QueryClient();
  const key = (thread: string) => [...SHARED_REFS_ROOT, "me", thread, "quote", "t-1"];
  for (const thread of ["cap-1", "cap-2"]) client.setQueryData(key(thread), "text");
  resetCrewReplies(client, "cap-1");
  assert.equal(client.getQueryData(key("cap-1")), undefined);
  assert.equal(client.getQueryData(key("cap-2")), "text");
  resetCrewReplies(client);
  assert.equal(client.getQueryData(key("cap-2")), undefined);
});
