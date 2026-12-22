import { describe, expect, test } from "bun:test";
import { CoreProvider, createDefaultQueryClient, queryKeys } from "@ton618/core";
import { mountHeadless, useHeadlessReactRoot } from "@ton618/ui/lib/headless-react-root";

// TON-360: CoreProvider watches the sign-in query. It set the same state on every event of that
// query (each render of a component that reads it sends one). React keeps such an update until the
// component renders again, which this one almost never does: 485,000 of them, 30 MB, after 20
// minutes of a streaming captain.

useHeadlessReactRoot();

interface Update { next: Update }
interface Hook { next: Hook | null; queue: { pending: Update | null } | null }
interface Fiber { memoizedState: unknown; child: Fiber | null; sibling: Fiber | null; alternate: Fiber | null }

/** The longest list of state updates React still holds, over every component of the tree. */
function longestPendingUpdates(root: unknown): number {
  let longest = 0;
  const visit = (fiber: Fiber | null): void => {
    for (let f = fiber; f; f = f.sibling) {
      for (const side of [f, f.alternate]) {
        for (let hook = side?.memoizedState as Hook | null; hook && typeof hook === "object" && "queue" in hook; hook = hook.next) {
          const last = hook.queue?.pending;
          let n = 0;
          for (let u = last; u; u = u.next === last ? null : u.next) n += 1;
          longest = Math.max(longest, n);
        }
      }
      visit(f.child);
    }
  };
  visit((root as { _internalRoot: { current: Fiber } })._internalRoot.current);
  return longest;
}

class FakeSocket {
  static opened = 0;
  static closed = 0;
  onopen: (() => void) | null = null;
  constructor() { FakeSocket.opened += 1; }
  send(): void {}
  close(): void { FakeSocket.closed += 1; }
}

const settle = async () => {
  for (let i = 0; i < 5; i++) await new Promise((resolve) => setTimeout(resolve, 0));
};

describe("CoreProvider's session watch (TON-360)", () => {
  test("events of the sign-in query leave nothing behind, and sign-out still closes the socket", async () => {
    const realSocket = globalThis.WebSocket;
    globalThis.WebSocket = FakeSocket as unknown as typeof WebSocket;
    const queryClient = createDefaultQueryClient();
    const me = { userId: "u", kind: "user", role: "owner", name: "Me" };
    queryClient.setQueryData(queryKeys.auth.me(), me);
    const platform = { isDesktop: false, os: "macos", apiBaseUrl: "http://fixture.invalid", wsBaseUrl: "ws://fixture.invalid", openExternal: () => undefined };
    const root = mountHeadless(
      <CoreProvider platform={platform as never} queryClient={queryClient}>{null}</CoreProvider>,
    );
    try {
      await settle();
      expect(FakeSocket.opened).toBe(1);
      // React re-renders once or twice for the first same-value updates and only then starts to
      // keep them, so let those renders pass before the long run.
      for (let i = 0; i < 5; i++) {
        queryClient.setQueryData(queryKeys.auth.me(), { ...me, name: `First ${i}` });
        await settle();
      }
      for (let i = 0; i < 500; i++) queryClient.setQueryData(queryKeys.auth.me(), { ...me, name: `Me ${i}` });
      await settle();
      expect(longestPendingUpdates(root)).toBeLessThan(10);
      expect(FakeSocket.opened).toBe(1);

      // The watch still works: the session goes away, then comes back.
      queryClient.removeQueries({ queryKey: queryKeys.auth.me() });
      await settle();
      expect(FakeSocket.closed).toBe(1);
      queryClient.setQueryData(queryKeys.auth.me(), me);
      await settle();
      expect(FakeSocket.opened).toBe(2);
    } finally {
      root.unmount();
      await settle();
      queryClient.clear();
      globalThis.WebSocket = realSocket;
    }
  });
});
