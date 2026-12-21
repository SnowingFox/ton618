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
        seen = useCrewReply("cap-1", "crew-reply-1").data;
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
    client.setQueryData(["crew-replies", "u-first", "cap-1", "crew-reply-1"], { threadId: "crew-7", via: "tell", text: "SECRET" });
    client.setQueryData(queryKeys.auth.me(), { kind: "user", userId: "u-second", workspaceId: "ws" });
    let seen: unknown = null;
    function Reader(): null {
      seen = useCrewReply("cap-1", "crew-reply-1").data;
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
      seen = useCrewReply("cap-1", "crew-reply-2").data;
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
});
