import { describe, expect, test } from "bun:test";
import * as React from "react";
import { flushSync } from "react-dom";
import { createStore, useStore, type StoreApi } from "zustand";
import { mountHeadless, useHeadlessReactRoot } from "@galaxia/ui/lib/headless-react-root";
import { useStaleTurn } from "./use-stale-turn";

/*
 * TON-95: opening a captain crashed with "Maximum update depth exceeded". The stale-turn
 * effect re-ran on every stream event (`lastSeq`) and set state each time. A burst of
 * synchronous store commits (the WS replaying a busy captain's backlog on open, or a live
 * tool-call stream) then chained effect → update → commit past React's nested-update limit.
 * These tests drive a real React root with the same kind of burst.
 */

useHeadlessReactRoot();

interface StreamState {
  activeTurnId: string | null;
  lastSeq: number;
}

function Probe({
  store,
  serverSaysIdle,
  quietMs,
  onStale,
}: {
  store: StoreApi<StreamState>;
  serverSaysIdle: boolean;
  quietMs?: number;
  onStale: (stale: boolean) => void;
}): null {
  const activeTurnId = useStore(store, (s) => s.activeTurnId);
  const lastSeq = useStore(store, (s) => s.lastSeq);
  onStale(useStaleTurn({ activeTurnId, serverSaysIdle, lastSeq, quietMs }));
  return null;
}

function mount(serverSaysIdle: boolean, quietMs?: number) {
  const store = createStore<StreamState>(() => ({ activeTurnId: "turn-1", lastSeq: 1 }));
  let stale = false;
  const root = mountHeadless(
    <Probe
      store={store}
      serverSaysIdle={serverSaysIdle}
      quietMs={quietMs}
      onStale={(v) => {
        stale = v;
      }}
    />,
  );
  return { store, root, isStale: () => stale };
}

/** Like the WS flushing event batches: each one a synchronous store commit. */
function burst(store: StoreApi<StreamState>, events: number) {
  for (let i = 0; i < events; i += 1) {
    flushSync(() => store.setState((s) => ({ lastSeq: s.lastSeq + 1 })));
  }
}

const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));

describe("useStaleTurn (TON-95)", () => {
  for (const serverSaysIdle of [false, true]) {
    test(`a burst of stream events never loops (server says ${serverSaysIdle ? "idle" : "live"})`, () => {
      const { store, root } = mount(serverSaysIdle);
      try {
        expect(() => burst(store, 300)).not.toThrow();
      } finally {
        root.unmount();
      }
    });
  }

  test("a turn the server no longer runs goes stale once the stream is quiet", async () => {
    const { store, root, isStale } = mount(true, 30);
    try {
      burst(store, 5);
      expect(isStale()).toBe(false);
      await wait(80);
      expect(isStale()).toBe(true);
      // Any new event makes it fresh again at once, with no extra state update.
      burst(store, 1);
      expect(isStale()).toBe(false);
      await wait(80);
      expect(isStale()).toBe(true);
    } finally {
      root.unmount();
    }
  });

  test("never stale while the server confirms the turn is live", async () => {
    const { store, root, isStale } = mount(false, 30);
    try {
      burst(store, 3);
      await wait(80);
      expect(isStale()).toBe(false);
    } finally {
      root.unmount();
    }
  });

  test("a new turn is never stale on arrival", async () => {
    const { store, root, isStale } = mount(true, 30);
    try {
      await wait(80);
      expect(isStale()).toBe(true);
      flushSync(() => store.setState({ activeTurnId: "turn-2" }));
      expect(isStale()).toBe(false);
    } finally {
      root.unmount();
    }
  });
});
