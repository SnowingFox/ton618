import { describe, expect, test } from "bun:test";
import { WorkstreamMemberQueue } from "./workstream-member-queue";

type PendingSave = {
  userIds: string[];
  resolve: () => void;
  reject: (err: Error) => void;
};

describe("WorkstreamMemberQueue (TON-307 rapid checkbox toggles)", () => {
  test("preserves all rapid toggles made while the first mutation is in flight without overlapping PUTs", () => {
    const pending: PendingSave[] = [];
    const errors: Error[] = [];

    const queue = new WorkstreamMemberQueue([], {
      save: (userIds, callbacks) => {
        pending.push({
          userIds,
          resolve: callbacks.onSuccess,
          reject: callbacks.onError,
        });
      },
      onError: (err) => errors.push(err),
    });

    // Rapid clicks before the first HTTP request finishes: Alice, Bob, Carol.
    queue.toggle("alice");
    expect(queue.getActiveEditorIds()).toEqual(["alice"]);
    expect(pending.length).toBe(1);
    expect(pending[0]!.userIds).toEqual(["alice"]);

    queue.toggle("bob");
    queue.toggle("carol");
    expect(queue.getActiveEditorIds()).toEqual(["alice", "bob", "carol"]);
    // Still only 1 in-flight mutation — no concurrent out-of-order PUTs.
    expect(pending.length).toBe(1);

    // First request resolves -> queue immediately flushes the merged latest intent.
    pending[0]!.resolve();
    expect(pending.length).toBe(2);
    expect(pending[1]!.userIds).toEqual(["alice", "bob", "carol"]);
    expect(queue.getActiveEditorIds()).toEqual(["alice", "bob", "carol"]);

    pending[1]!.resolve();
    expect(pending.length).toBe(2);
    expect(queue.getActiveEditorIds()).toEqual(["alice", "bob", "carol"]);
    expect(errors).toEqual([]);
  });

  test("handles rapid add-then-uncheck and rapid removals cleanly", () => {
    const pending: PendingSave[] = [];
    const queue = new WorkstreamMemberQueue(["u1", "u2"], {
      save: (userIds, callbacks) => {
        pending.push({
          userIds,
          resolve: callbacks.onSuccess,
          reject: callbacks.onError,
        });
      },
      onError: () => undefined,
    });

    // Rapidly remove both u1 and u2.
    queue.remove("u1");
    queue.remove("u2");
    expect(queue.getActiveEditorIds()).toEqual([]);
    expect(pending.length).toBe(1);
    expect(pending[0]!.userIds).toEqual(["u2"]);

    pending[0]!.resolve();
    expect(pending.length).toBe(2);
    expect(pending[1]!.userIds).toEqual([]);
    pending[1]!.resolve();

    // Add u3 then immediately uncheck u3 while save #3 is in flight.
    queue.toggle("u3");
    queue.toggle("u3");
    expect(queue.getActiveEditorIds()).toEqual([]);
    expect(pending[2]!.userIds).toEqual(["u3"]);
    pending[2]!.resolve();
    expect(pending[3]!.userIds).toEqual([]);
    pending[3]!.resolve();
  });

  test("reverts to server state on error and ignores stale callbacks after workstream reset", () => {
    const pending: PendingSave[] = [];
    const errors: string[] = [];
    const queue = new WorkstreamMemberQueue(["alice"], {
      save: (userIds, callbacks) => {
        pending.push({
          userIds,
          resolve: callbacks.onSuccess,
          reject: callbacks.onError,
        });
      },
      onError: (err) => errors.push(err.message),
    });

    queue.toggle("bob");
    expect(queue.getActiveEditorIds()).toEqual(["alice", "bob"]);
    pending[0]!.reject(new Error("forbidden"));
    expect(errors).toEqual(["forbidden"]);
    expect(queue.getActiveEditorIds()).toEqual(["alice"]);

    // Switching workstreams mid-flight invalidates the previous workstream's callback.
    queue.toggle("carol");
    queue.reset(["dave"]);
    pending[1]!.resolve();
    expect(queue.getActiveEditorIds()).toEqual(["dave"]);
  });
});
