import { afterEach, beforeEach, expect, test } from "bun:test";
import { CoreProvider, createDefaultQueryClient, useThreadByCode, useThreadStreamStore, type PlatformAdapter } from "@ton618/core";
import { createMemorySnapshotCache } from "../../core/platform/snapshot-cache";
import { mountHeadless, useHeadlessReactRoot } from "@ton618/ui/lib/headless-react-root";

useHeadlessReactRoot();

// TON-360: updates and a loss of access name a thread by its id. What a page keeps under the short
// code would never be dropped, so finding the id keeps nothing else.

const PLATFORM = { isDesktop: false, os: "web", apiBaseUrl: "http://fixture.invalid", wsBaseUrl: "ws://fixture.invalid", openExternal: () => undefined } as unknown as PlatformAdapter;
const real = globalThis.fetch;
let asked: string[] = [];
let refused = false;
beforeEach(() => {
  asked = [];
  refused = false;
  useThreadStreamStore.getState().reset();
  globalThis.fetch = (async (input: RequestInfo | URL) => {
    asked.push(new URL(String(input)).pathname);
    if (refused) return Response.json({ code: "not_found", message: "thread TH-12 not found" }, { status: 404 });
    return Response.json({
      thread: { id: "room", code: "TH-12", title: "SECRET title", isCaptain: true, captainKind: "workstream", targetId: "t", cwd: "/r", status: "idle" },
      turns: [{ id: "turn", threadId: "room", turnIndex: 0, userMessage: "SECRET prompt", status: "completed" }],
      blocks: [], latestSeq: 1, totalTurns: 1,
    });
  }) as typeof fetch;
});
afterEach(() => {
  globalThis.fetch = real;
  useThreadStreamStore.getState().reset();
});

test("a short code gives the thread's address and keeps nothing of its text", async () => {
  const client = createDefaultQueryClient();
  let found: ReturnType<typeof useThreadByCode>["data"];
  function Finder(): null {
    found = useThreadByCode("TH-12").data;
    return null;
  }
  const root = mountHeadless(
    <CoreProvider platform={PLATFORM} queryClient={client} autoConnectWorkspaceEvents={false}>
      <Finder />
    </CoreProvider>,
  );
  for (let i = 0; i < 50 && !found; i++) await new Promise((resolve) => setTimeout(resolve, 5));
  expect(found).toEqual({ id: "room", isCaptain: true, captainKind: "workstream" });
  expect(asked).toContain("/api/threads/TH-12");
  expect(JSON.stringify(client.getQueryCache().getAll().map((q) => q.state.data))).not.toContain("SECRET");
  expect(useThreadStreamStore.getState().threads).toEqual({});
  root.unmount();
  client.clear();
});

for (const answer of ["found", "refused"] as const) {
  test(`the copy an older version saved under the code goes when the thread is ${answer}`, async () => {
    refused = answer === "refused";
    const snapshotCache = createMemorySnapshotCache();
    await snapshotCache.put("s", "TH-12", { thread: { id: "room", title: "SECRET title" }, turns: [], blocks: [], latestSeq: 1 } as never, 1);
    const client = createDefaultQueryClient();
    let state: ReturnType<typeof useThreadByCode> | undefined;
    function Finder(): null {
      state = useThreadByCode("TH-12");
      return null;
    }
    const root = mountHeadless(
      <CoreProvider platform={{ ...PLATFORM, snapshotCache }} queryClient={client} autoConnectWorkspaceEvents={false}>
        <Finder />
      </CoreProvider>,
    );
    for (let i = 0; i < 100 && (!state || state.isPending); i++) await new Promise((resolve) => setTimeout(resolve, 5));
    expect(state?.isError).toBe(refused);
    expect(await snapshotCache.get("s", "TH-12")).toBeNull();
    root.unmount();
    client.clear();
  });
}
