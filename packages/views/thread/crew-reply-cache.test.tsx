import { afterEach, describe, expect, test } from "bun:test";
import * as React from "react";
import { flushSync } from "react-dom";
import { mountHeadless, useHeadlessReactRoot } from "@ton618/ui/lib/headless-react-root";
import {
  CoreProvider,
  applyWorkspaceEventToQueryClient,
  createDefaultQueryClient,
  queryKeys,
  useCrewReply,
  useDeliveredCrewReplyIds,
  type PlatformAdapter,
} from "@ton618/core";

useHeadlessReactRoot();

// TON-349 review v2 H1: a crew reply's text read while the viewer could see the crew must not
// survive a sharing loss or the crew's deletion, mounted or after a remount, even when no issue
// or workstream in the cache names the crew.

const PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:1",
  wsBaseUrl: "ws://127.0.0.1:1",
  openExternal: () => undefined,
};
const origFetch = globalThis.fetch;
const wait = (ms: number) => new Promise((r) => setTimeout(r, ms));
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

describe("crew reply cache follows access (TON-349 H1)", () => {
  afterEach(() => {
    globalThis.fetch = origFetch;
  });

  for (const [label, event] of [
    ["an id-only sharing update", { type: "thread.updated", workspaceId: "ws", threadId: "crew-7" }],
    ["the crew's deletion", { type: "thread.deleted", workspaceId: "ws", threadId: "crew-7" }],
  ] as const) {
    test(`text read while allowed is gone after ${label}, and stays gone after a remount`, async () => {
      let allowed = true;
      globalThis.fetch = (async (input: RequestInfo | URL) => {
        const url = String(input);
        if (url.includes("/crew-replies/")) {
          return json(allowed ? { threadId: "crew-7", via: "tell", text: "SECRET reply" } : { threadId: "crew-7", via: "tell", private: true });
        }
        return json({});
      }) as typeof fetch;
      const client = createDefaultQueryClient();
      client.setQueryData(queryKeys.auth.me(), { kind: "user", userId: "u-viewer", workspaceId: "ws" });
      let seen: unknown = null;
      function Reader(): null {
        seen = useCrewReply("cap-1", "crew-7", "crew-reply-1").data;
        return null;
      }
      const mount = () =>
        mountHeadless(
          <CoreProvider platform={PLATFORM} queryClient={client} autoConnectWorkspaceEvents={false}>
            <Reader />
          </CoreProvider>,
        );
      let root = mount();
      try {
        await wait(40);
        expect(seen).toMatchObject({ text: "SECRET reply" });
        allowed = false;
        flushSync(() => applyWorkspaceEventToQueryClient(client, event as never));
        // The cache drops the text at once: the next render never shows it, even while the
        // re-read is in flight (the read is held below to observe that frame).
        // No cached query anywhere still holds the text (whatever its key).
        expect(JSON.stringify(client.getQueryCache().getAll().map((q) => q.state.data))).not.toContain("SECRET");
        await wait(0);
        expect(JSON.stringify(seen ?? null)).not.toContain("SECRET");
        await wait(40);
        expect(seen).toMatchObject({ private: true });
        root.unmount();
        root = mount();
        await wait(40);
        expect(JSON.stringify(seen ?? null)).not.toContain("SECRET");
      } finally {
        root.unmount();
      }
    });
  }

  test("a different viewer never reads another viewer's cached text (viewer in the key)", async () => {
    globalThis.fetch = (async (_input: RequestInfo | URL) => json({ threadId: "crew-7", via: "tell", private: true })) as unknown as typeof fetch;
    const client = createDefaultQueryClient();
    client.setQueryData(["crew-replies", "u-first", "cap-1", "crew-7", "crew-reply-1"], { threadId: "crew-7", via: "tell", text: "SECRET" });
    client.setQueryData(queryKeys.auth.me(), { kind: "user", userId: "u-second", workspaceId: "ws" });
    let seen: unknown = null;
    function Reader(): null {
      seen = useCrewReply("cap-1", "crew-7", "crew-reply-1").data;
      return null;
    }
    const root = mountHeadless(
      <CoreProvider platform={PLATFORM} queryClient={client} autoConnectWorkspaceEvents={false}>
        <Reader />
      </CoreProvider>,
    );
    try {
      await wait(40);
      expect(JSON.stringify(seen ?? null)).not.toContain("SECRET");
    } finally {
      root.unmount();
    }
  });

  test("a pending reply is re-read when a thread update arrives (M8)", async () => {
    let delivered = false;
    let reads = 0;
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      if (String(input).includes("/crew-replies/")) {
        reads += 1;
        return json(delivered ? { threadId: "crew-7", via: "tell", text: "Use 087." } : { threadId: "crew-7", via: "tell", pending: true });
      }
      return json({});
    }) as typeof fetch;
    const client = createDefaultQueryClient();
    client.setQueryData(queryKeys.auth.me(), { kind: "user", userId: "u-viewer", workspaceId: "ws" });
    let seen: unknown = null;
    function Reader(): null {
      seen = useCrewReply("cap-1", "crew-7", "crew-reply-2").data;
      return null;
    }
    const root = mountHeadless(
      <CoreProvider platform={PLATFORM} queryClient={client} autoConnectWorkspaceEvents={false}>
        <Reader />
      </CoreProvider>,
    );
    try {
      await wait(40);
      expect(seen).toMatchObject({ pending: true });
      delivered = true;
      applyWorkspaceEventToQueryClient(client, { type: "thread.updated", workspaceId: "ws", threadId: "crew-7", thread: { id: "crew-7", status: "running" } } as never);
      await wait(40);
      expect(reads).toBeGreaterThanOrEqual(2);
      expect(seen).toMatchObject({ text: "Use 087." });
    } finally {
      root.unmount();
    }
  });

  // Review v3 M11: ordinary snapshots during activity never reset replies; only a sharing change.
  test("unrelated status snapshots never reset replies; a real sharing change does", async () => {
    let reads = 0;
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      if (String(input).includes("/crew-replies/")) {
        reads += 1;
        return json({ threadId: "crew-7", via: "tell", status: "delivered", text: "Use 087." });
      }
      return json({});
    }) as unknown as typeof fetch;
    const client = createDefaultQueryClient();
    client.setQueryData(queryKeys.auth.me(), { kind: "user", userId: "u-viewer", workspaceId: "ws" });
    client.setQueryData(queryKeys.threads.detail("crew-7"), { thread: { id: "crew-7", visibility: "workspace", editorUserIds: [], captainId: "cap-1" }, turns: [], blocks: [], latestSeq: 0 });
    function Readers(): null {
      for (let i = 0; i < 5; i++) useCrewReply("cap-1", "crew-7", `r-${i}`); // eslint-disable-line react-hooks/rules-of-hooks
      return null;
    }
    const root = mountHeadless(
      <CoreProvider platform={PLATFORM} queryClient={client} autoConnectWorkspaceEvents={false}>
        <Readers />
      </CoreProvider>,
    );
    try {
      await wait(40);
      expect(reads).toBe(5);
      for (let i = 0; i < 5; i++) {
        applyWorkspaceEventToQueryClient(client, {
          type: "thread.updated", workspaceId: "ws", threadId: "crew-7",
          thread: { id: "crew-7", status: i % 2 ? "running" : "idle", visibility: "workspace", editorUserIds: [], captainId: "cap-1" },
        } as never);
      }
      await wait(60);
      expect(reads).toBe(5);
      // An editor removed: that is an access change -> the replies are re-read.
      applyWorkspaceEventToQueryClient(client, {
        type: "thread.updated", workspaceId: "ws", threadId: "crew-7",
        thread: { id: "crew-7", visibility: "private", editorUserIds: [], captainId: "cap-1" },
      } as never);
      await wait(60);
      expect(reads).toBe(10);
    } finally {
      root.unmount();
    }
  });

  // Review v3 M10 + M8: cancelled stops polling at once; a 503 never counts as delivered.
  test("a cancelled reply is final (no polling); loading and 503 reads are never delivered", async () => {
    let reads = 0;
    let mode: "cancelled" | "error" = "cancelled";
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      if (String(input).includes("/crew-replies/")) {
        reads += 1;
        return mode === "cancelled"
          ? json({ threadId: "crew-7", via: "tell", status: "cancelled" })
          : json({ code: "unavailable", error: "unavailable", message: "unavailable" }, 503);
      }
      return json({});
    }) as unknown as typeof fetch;
    const client = createDefaultQueryClient();
    client.setQueryData(queryKeys.auth.me(), { kind: "user", userId: "u-viewer", workspaceId: "ws" });
    let delivered: ReadonlySet<string> = new Set(["x"]);
    function Reader({ id }: { id: string }): null {
      delivered = useDeliveredCrewReplyIds("cap-1", [{ callId: id, crewId: "crew-7" }]);
      return null;
    }
    let root = mountHeadless(
      <CoreProvider platform={PLATFORM} queryClient={client} autoConnectWorkspaceEvents={false}>
        <Reader id="r-cancel" />
      </CoreProvider>,
    );
    try {
      expect(delivered.size).toBe(0); // loading: not delivered
      await wait(3_500);
      expect(reads).toBe(1); // cancelled: never polled again
      expect(delivered.size).toBe(0);
      root.unmount();
      mode = "error";
      reads = 0;
      root = mountHeadless(
        <CoreProvider platform={PLATFORM} queryClient={client} autoConnectWorkspaceEvents={false}>
          <Reader id="r-503" />
        </CoreProvider>,
      );
      await wait(80);
      expect(reads).toBe(1);
      expect(delivered.size).toBe(0); // a 503 is not an answer
    } finally {
      root.unmount();
    }
  });

  // Review v4 H1: a FIRST read still in flight when access changes must not deliver its old text.
  for (const [label, event] of [
    ["an id-only notice", { type: "thread.updated", workspaceId: "ws", threadId: "crew-7" }],
    ["the crew's deletion", { type: "thread.deleted", workspaceId: "ws", threadId: "crew-7" }],
    ["an editor removal", { type: "thread.updated", workspaceId: "ws", threadId: "crew-7", thread: { id: "crew-7", visibility: "private", editorUserIds: [] } }],
  ] as const) {
    test(`a first read in flight during ${label} never delivers its old text`, async () => {
      let allowed = true;
      let release: (() => void) | null = null;
      let reads = 0;
      globalThis.fetch = (async (input: RequestInfo | URL) => {
        if (!String(input).includes("/crew-replies/")) return json({});
        reads += 1;
        const answer = allowed
          ? { threadId: "crew-7", via: "tell", status: "delivered", text: "SECRET reply", attachments: [{ id: "a1", kind: "image", name: "s.png" }] }
          : { threadId: "crew-7", via: "tell", status: "private", private: true };
        if (reads === 1) await new Promise<void>((r) => (release = r)); // the first read is slow
        return json(answer);
      }) as unknown as typeof fetch;
      const client = createDefaultQueryClient();
      client.setQueryData(queryKeys.auth.me(), { kind: "user", userId: "u-viewer", workspaceId: "ws" });
      client.setQueryData(queryKeys.threads.detail("crew-7"), { thread: { id: "crew-7", visibility: "workspace", editorUserIds: ["u-viewer"], captainId: "cap-1" }, turns: [], blocks: [], latestSeq: 0 });
      let seen: unknown = null;
      function Reader(): null {
        seen = useCrewReply("cap-1", "crew-7", "crew-reply-late").data;
        return null;
      }
      const root = mountHeadless(
        <CoreProvider platform={PLATFORM} queryClient={client} autoConnectWorkspaceEvents={false}>
          <Reader />
        </CoreProvider>,
      );
      try {
        await wait(20);
        expect(reads).toBe(1);
        // Access changes while the first read is still waiting on the server.
        allowed = false;
        applyWorkspaceEventToQueryClient(client, event as never);
        release!();
        await wait(80);
        expect(JSON.stringify(seen ?? null)).not.toContain("SECRET");
        expect(JSON.stringify(client.getQueryCache().getAll().map((q) => q.state.data))).not.toContain("SECRET");
      } finally {
        root.unmount();
      }
    });
  }

  // Review v4 M11: a crew no cache holds still doesn't reload on every unchanged snapshot.
  test("an uncached crew's unchanged snapshots don't reload its replies", async () => {
    let reads = 0;
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      if (String(input).includes("/crew-replies/")) {
        reads += 1;
        return json({ threadId: "crew-9", via: "tell", status: "delivered", text: "ok" });
      }
      return json({});
    }) as unknown as typeof fetch;
    const client = createDefaultQueryClient();
    client.setQueryData(queryKeys.auth.me(), { kind: "user", userId: "u-viewer", workspaceId: "ws" });
    function Readers(): null {
      for (let i = 0; i < 4; i++) useCrewReply("cap-1", "crew-9", `u-${i}`); // eslint-disable-line react-hooks/rules-of-hooks
      return null;
    }
    const root = mountHeadless(
      <CoreProvider platform={PLATFORM} queryClient={client} autoConnectWorkspaceEvents={false}>
        <Readers />
      </CoreProvider>,
    );
    try {
      await wait(40);
      expect(reads).toBe(4);
      for (let i = 0; i < 5; i++) {
        applyWorkspaceEventToQueryClient(client, {
          type: "thread.updated", workspaceId: "ws", threadId: "crew-9",
          thread: { id: "crew-9", status: i % 2 ? "running" : "idle", visibility: "workspace", editorUserIds: [], captainId: "cap-1" },
        } as never);
      }
      await wait(60);
      expect(reads).toBe(4);
    } finally {
      root.unmount();
    }
  });
});
