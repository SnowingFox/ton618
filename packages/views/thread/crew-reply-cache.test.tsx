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

  // Review v5 M13: changes to OTHER threads never turn a pending reply into an answer, and a read
  // whose answers keep crossing changes is never made up: it stays waiting and is read again.
  test("a pending reply stays pending across unrelated access changes, then confirms delivery", async () => {
    let delivered = false;
    let reads = 0;
    let client!: ReturnType<typeof createDefaultQueryClient>;
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      if (!String(input).includes("/crew-replies/")) return json({});
      reads += 1;
      // An unrelated thread's id-only notice lands while this read waits on the server.
      if (!delivered) applyWorkspaceEventToQueryClient(client, { type: "thread.updated", workspaceId: "ws", threadId: `other-${reads}` } as never);
      await wait(5);
      return json(delivered ? { threadId: "crew-7", via: "tell", status: "delivered", text: "Use 087." } : { threadId: "crew-7", via: "tell", status: "pending", pending: true });
    }) as unknown as typeof fetch;
    client = createDefaultQueryClient();
    client.setQueryData(queryKeys.auth.me(), { kind: "user", userId: "u-viewer", workspaceId: "ws" });
    let answered: ReadonlySet<string> = new Set();
    let seen: unknown = null;
    function Reader(): null {
      answered = useDeliveredCrewReplyIds("cap-1", [{ callId: "r-wait", crewId: "crew-7" }]);
      seen = useCrewReply("cap-1", "crew-7", "r-wait").data;
      return null;
    }
    const root = mountHeadless(
      <CoreProvider platform={PLATFORM} queryClient={client} autoConnectWorkspaceEvents={false}>
        <Reader />
      </CoreProvider>,
    );
    try {
      await wait(150);
      expect(answered.size).toBe(0);
      expect(seen).toMatchObject({ status: "pending" });
      expect(JSON.stringify(seen)).not.toContain("private");
      // The crew takes the steer: its snapshot re-reads the reply, which is now delivered.
      delivered = true;
      const before = reads;
      applyWorkspaceEventToQueryClient(client, { type: "thread.updated", workspaceId: "ws", threadId: "crew-7", thread: { id: "crew-7", status: "running" } } as never);
      await wait(60);
      expect(reads).toBeGreaterThan(before);
      expect(answered.has("r-wait")).toBe(true);
      expect(seen).toMatchObject({ text: "Use 087." });
    } finally {
      root.unmount();
    }
  });

  test("a read that keeps crossing changes is never answered or private; it stays waiting and settles later", async () => {
    let settle = false;
    let reads = 0;
    let client!: ReturnType<typeof createDefaultQueryClient>;
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      if (!String(input).includes("/crew-replies/")) return json({});
      reads += 1;
      // A record with no crew id follows every change: here each answer crosses one.
      if (!settle) applyWorkspaceEventToQueryClient(client, { type: "thread.updated", workspaceId: "ws", threadId: `other-${reads}` } as never);
      return json(settle ? { threadId: "crew-7", via: "tell", status: "delivered", text: "Use 087." } : { threadId: "crew-7", via: "tell", status: "pending", pending: true });
    }) as unknown as typeof fetch;
    client = createDefaultQueryClient();
    client.setQueryData(queryKeys.auth.me(), { kind: "user", userId: "u-viewer", workspaceId: "ws" });
    let answered: ReadonlySet<string> = new Set(["x"]);
    let seen: unknown = "unset";
    let waiting: unknown = null;
    function Reader(): null {
      answered = useDeliveredCrewReplyIds("cap-1", [{ callId: "r-churn" }]);
      const q = useCrewReply("cap-1", undefined, "r-churn");
      seen = q.data;
      waiting = q.status;
      return null;
    }
    const root = mountHeadless(
      <CoreProvider platform={PLATFORM} queryClient={client} autoConnectWorkspaceEvents={false}>
        <Reader />
      </CoreProvider>,
    );
    try {
      await wait(900);
      expect(reads).toBe(4); // bounded, with backoff
      expect(answered.size).toBe(0);
      expect(JSON.stringify(seen ?? null)).not.toContain("private");
      // Still waiting (an unsettled read, not an answer), so its pending schedule reads it again
      // (timers are off in this headless test, so the next read is triggered by hand).
      expect(waiting).toBe("error");
      const q = client.getQueryCache().find({ queryKey: ["crew-replies", "u-viewer", "cap-1", "", "r-churn"] })!;
      expect(((q.options as { refetchInterval?: unknown }).refetchInterval as (q: unknown) => unknown)(q)).toBe(3_000);
      settle = true;
      await client.refetchQueries({ queryKey: ["crew-replies"] });
      await wait(20);
      expect(answered.has("r-churn")).toBe(true);
      expect(seen).toMatchObject({ text: "Use 087." });
    } finally {
      root.unmount();
    }
  });

  test("a failed read with no answer yet is re-read when its crew changes", async () => {
    let up = false;
    let reads = 0;
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      if (!String(input).includes("/crew-replies/")) return json({});
      reads += 1;
      return up ? json({ threadId: "crew-7", via: "tell", status: "delivered", text: "Use 087." }) : json({ code: "unavailable", error: "unavailable", message: "unavailable" }, 503);
    }) as unknown as typeof fetch;
    const client = createDefaultQueryClient();
    client.setQueryData(queryKeys.auth.me(), { kind: "user", userId: "u-viewer", workspaceId: "ws" });
    let answered: ReadonlySet<string> = new Set();
    function Reader(): null {
      answered = useDeliveredCrewReplyIds("cap-1", [{ callId: "r-503", crewId: "crew-7" }]);
      return null;
    }
    const root = mountHeadless(
      <CoreProvider platform={PLATFORM} queryClient={client} autoConnectWorkspaceEvents={false}>
        <Reader />
      </CoreProvider>,
    );
    try {
      await wait(60);
      expect(reads).toBe(1);
      expect(answered.size).toBe(0);
      up = true;
      applyWorkspaceEventToQueryClient(client, { type: "thread.updated", workspaceId: "ws", threadId: "crew-7", thread: { id: "crew-7", status: "running" } } as never);
      await wait(60);
      expect(reads).toBe(2);
      expect(answered.has("r-503")).toBe(true);
    } finally {
      root.unmount();
    }
  });

  // Review v5 M14: an id-only loss, then the same membership given back, re-reads an uncached
  // crew's reply (the snapshot after the notice is compared with nothing, not the old baseline).
  test("losing and regaining access to an uncached crew re-reads its reply", async () => {
    let allowed = true;
    let reads = 0;
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      if (!String(input).includes("/crew-replies/")) return json({});
      reads += 1;
      return json(allowed ? { threadId: "crew-9", via: "tell", status: "delivered", text: "Back again." } : { threadId: "crew-9", via: "tell", status: "private", private: true });
    }) as unknown as typeof fetch;
    const client = createDefaultQueryClient();
    client.setQueryData(queryKeys.auth.me(), { kind: "user", userId: "u-viewer", workspaceId: "ws" });
    let seen: unknown = null;
    function Reader(): null {
      seen = useCrewReply("cap-1", "crew-9", "r-back").data;
      return null;
    }
    const snapshot = { type: "thread.updated", workspaceId: "ws", threadId: "crew-9", thread: { id: "crew-9", status: "idle", visibility: "private", editorUserIds: ["u-viewer"], captainId: "cap-1" } };
    const root = mountHeadless(
      <CoreProvider platform={PLATFORM} queryClient={client} autoConnectWorkspaceEvents={false}>
        <Reader />
      </CoreProvider>,
    );
    try {
      await wait(40);
      expect(reads).toBe(1);
      applyWorkspaceEventToQueryClient(client, snapshot as never); // the baseline
      await wait(40);
      expect(reads).toBe(1);
      allowed = false;
      applyWorkspaceEventToQueryClient(client, { type: "thread.updated", workspaceId: "ws", threadId: "crew-9" } as never);
      await wait(40);
      expect(reads).toBe(2);
      expect(seen).toMatchObject({ private: true });
      // The same membership as before the loss comes back.
      allowed = true;
      applyWorkspaceEventToQueryClient(client, snapshot as never);
      await wait(40);
      expect(reads).toBe(3);
      expect(seen).toMatchObject({ text: "Back again." });
      // And unchanged snapshots after that are quiet again (M11).
      for (let i = 0; i < 3; i++) applyWorkspaceEventToQueryClient(client, snapshot as never);
      await wait(40);
      expect(reads).toBe(3);
    } finally {
      root.unmount();
    }
  });
});
