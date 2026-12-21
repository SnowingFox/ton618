import { afterAll, afterEach, beforeAll } from "bun:test";
import * as React from "react";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import {
  CoreProvider,
  createDefaultQueryClient,
  queryKeys,
  type CaptainAvatar,
  type CaptainCard,
  type PlatformAdapter,
} from "@ton618/core";
import { NavigationProvider, type NavigationAdapter } from "../navigation";

/*
 * Mounts captain hooks for real in Bun without a browser: a seeded query cache, a stubbed
 * fetch that records PATCH bodies, and just enough DOM globals for a root that renders
 * null. Every global it sets, the React act flag included, is restored afterwards.
 */

export const CAPTAIN_ID = "8ae5e3ba-ef25-4fc3-857b-3402ff03a6bd";

const g = globalThis as Record<string, unknown>;
export const DOM_KEYS = [
  "window", "document", "Node", "Element", "HTMLElement", "HTMLIFrameElement", "IS_REACT_ACT_ENVIRONMENT",
] as const;

class FakeNode {
  addEventListener() {}
  removeEventListener() {}
}

const PLATFORM = {
  isDesktop: false,
  os: "mac",
  apiBaseUrl: "http://captain-hooks.test",
  wsBaseUrl: "ws://captain-hooks.test",
  openExternal() {},
  notify() {},
} as unknown as PlatformAdapter;

const NAV: NavigationAdapter = {
  pathname: "/",
  searchParams: new URLSearchParams(),
  hash: "",
  push() {},
  replace() {},
  back() {},
  forward() {},
};

export function captainCard(avatar: CaptainAvatar | undefined): CaptainCard {
  return {
    id: CAPTAIN_ID,
    title: "ton618",
    captainDescription: "Ships the fleet",
    status: "idle",
    harness: "claude-code",
    isCaptain: true,
    captainAvatar: avatar,
    archived: false,
    pinned: false,
    lastActivityAt: "2026-12-21T12:00:00Z",
    createdAt: "2026-12-01T12:00:00Z",
    updatedAt: "2026-12-21T12:00:00Z",
    crewCount: 0,
    openCrewCount: 0,
    needsYou: false,
  } as unknown as CaptainCard;
}

const json = (body: unknown) =>
  new Response(JSON.stringify(body), { status: 200, headers: { "content-type": "application/json" } });

/** Install the DOM shim and teardown for this test file; returns the PATCH log. */
export function useCaptainHookFixture() {
  const saved = new Map<string, unknown>();
  const realFetch = globalThis.fetch;
  const state = {
    patches: [] as Record<string, unknown>[],
    roots: [] as Root[],
    clients: [] as ReturnType<typeof createDefaultQueryClient>[],
  };

  beforeAll(() => {
    for (const key of DOM_KEYS) saved.set(key, g[key]);
    g.IS_REACT_ACT_ENVIRONMENT = true;
    g.window = globalThis;
    g.Node = FakeNode;
    g.Element = FakeNode;
    g.HTMLElement = FakeNode;
    g.HTMLIFrameElement = class {};
    g.document = Object.assign(new FakeNode(), { nodeType: 9 });
  });

  afterEach(async () => {
    for (const root of state.roots) await act(async () => root.unmount());
    for (const client of state.clients) client.clear();
    state.roots = [];
    state.clients = [];
    state.patches = [];
    globalThis.fetch = realFetch;
  });

  afterAll(async () => {
    // TanStack batches notifications on a timer; let them land before `window` goes away.
    await new Promise((resolve) => setTimeout(resolve, 50));
    for (const key of DOM_KEYS) {
      const value = saved.get(key);
      if (value === undefined) delete g[key];
      else g[key] = value;
    }
  });

  /**
   * Render `useHook` under the app providers. With `deferred`, the captain list request
   * stays pending until `beforeLoad` has run, like a slow network.
   */
  async function mount<T>(
    useHook: () => T,
    avatar: CaptainAvatar | undefined,
    { deferred = false, beforeLoad }: { deferred?: boolean; beforeLoad?: (value: T) => void } = {},
  ) {
    let releaseList = () => {};
    const listArrived = new Promise<void>((resolve) => {
      releaseList = resolve;
    });
    globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input instanceof Request ? input.url : input);
      if (init?.method === "PATCH" && url.includes(`/api/captains/${CAPTAIN_ID}`)) {
        state.patches.push(JSON.parse(String(init.body)) as Record<string, unknown>);
        return json(captainCard(avatar));
      }
      if (/\/api\/captains(\?|$)/.test(url)) {
        await listArrived;
        return json([captainCard(avatar)]);
      }
      return json([]);
    }) as typeof fetch;

    const client = createDefaultQueryClient();
    state.clients.push(client);
    client.setDefaultOptions({ queries: { retry: false, staleTime: Infinity, refetchInterval: false } });
    for (const key of [queryKeys.projects.all, queryKeys.targets.all, queryKeys.machines.all, queryKeys.models.all]) {
      client.setQueryData(key, []);
    }
    if (!deferred) client.setQueryData(queryKeys.captains.all, [captainCard(avatar)]);

    const box: { value?: T } = {};
    function Probe() {
      box.value = useHook();
      return null;
    }
    const container = Object.assign(new FakeNode(), {
      nodeType: 1,
      nodeName: "DIV",
      tagName: "DIV",
      namespaceURI: "http://www.w3.org/1999/xhtml",
      ownerDocument: g.document,
      childNodes: [],
    });
    const root = createRoot(container as unknown as Element);
    state.roots.push(root);
    await act(async () => {
      root.render(
        <CoreProvider platform={PLATFORM} queryClient={client} autoConnectWorkspaceEvents={false}>
          <NavigationProvider adapter={NAV}>
            <Probe />
          </NavigationProvider>
        </CoreProvider>,
      );
    });
    if (deferred) {
      if (beforeLoad) await act(async () => beforeLoad(box.value!));
      // Release the held list and stay inside act until the query has stored it and React
      // has re-rendered, so the late update never lands outside act.
      await act(async () => {
        releaseList();
        for (let i = 0; i < 50 && !client.getQueryData(queryKeys.captains.all); i++) {
          await new Promise((resolve) => setTimeout(resolve, 2));
        }
        await new Promise((resolve) => setTimeout(resolve, 5));
      });
    }
    return box as { value: T };
  }

  /** Let a fired mutation reach the stubbed fetch, then return the PATCH bodies so far. */
  async function flush() {
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 0));
    });
    return state.patches;
  }

  return { state, mount, flush };
}
