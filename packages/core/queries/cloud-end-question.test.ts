import assert from "node:assert/strict";
import { describe, it } from "node:test";
import type { CloudSandbox } from "../protocol/cloud";
import { sandboxInAnswer } from "./sandboxes-in-answers";
import { queryKeys } from "./query-key-factory";

const sandbox = { id: "sbx_1", useCount: 2 } as CloudSandbox, other = { id: "sbx_2" } as CloudSandbox;
const { cloud } = queryKeys;

/** Every Cloud read, and an answer of it that shows the sandbox. `null`: it shows none, or none that End can be asked about. */
const READS: Record<keyof typeof cloud, readonly [readonly unknown[], unknown] | null> = {
  memory: [cloud.memory(), { sandboxes: [other, sandbox] }],
  detail: [cloud.detail("sbx_1"), { sandbox, events: [] }],
  adminSandbox: [cloud.adminSandbox("sbx_1"), { sandbox, events: [] }],
  thread: [cloud.thread("th-1"), sandbox],
  list: [cloud.list({ limit: 5 }), { sandboxes: [other, sandbox] }],
  lists: [cloud.lists(), { pages: [{ sandboxes: [other] }, { sandboxes: [sandbox] }], pageParams: [] }],
  adminSandboxes: [cloud.adminSandboxes(), { sandboxes: [sandbox] }],
  all: null, config: null, events: null, metrics: null, logs: null, endQuestion: null, sandboxUsage: null, threadChanges: null, snapshots: null, snapshotLog: null, admin: null,
  threadUsage: null, // no use count for some readers
  kept: null, // asks its own question
  hidden: null, usageChecked: null, // notes about answers
  sharedWork: null, // a refused deletion, not a sandbox
};

describe("the answers that an End question is compared with (TON-430)", () => {
  it("finds the sandbox in every Cloud read that shows it, and a new read has to say which kind it is", () => {
    assert.deepEqual(Object.keys(READS).sort(), Object.keys(cloud).sort());
    for (const [name, read] of Object.entries(READS)) {
      if (!read) continue;
      assert.equal(sandboxInAnswer(read[0], read[1], "sbx_1"), sandbox, name);
      assert.equal(sandboxInAnswer(read[0], read[1], "sbx_9"), undefined, name);
      assert.equal(sandboxInAnswer(read[0], undefined, "sbx_1"), undefined, name);
    }
    assert.equal(sandboxInAnswer(cloud.thread("th-1"), null, "sbx_1"), undefined);
    assert.equal(sandboxInAnswer(["threads", "thread", "th-1"], sandbox, "sbx_1"), undefined);
  });
});
