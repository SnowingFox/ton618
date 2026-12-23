import { describe, expect, test } from "bun:test";
import * as React from "react";
import { flushSync } from "react-dom";
import { mountHeadless, useHeadlessReactRoot } from "../lib/headless-react-root";
import { useStreamedText, type StreamedText } from "./use-streamed-text";

/*
 * TON-95: a streaming agent message re-runs this hook's effect on every text delta. It used
 * to set state from the effect whenever pacing was off (reduced motion, or a finished stream),
 * so a burst of synchronous stream commits chained effect → update → commit until React threw
 * "Maximum update depth exceeded" and the captain view hit the error boundary.
 */

useHeadlessReactRoot();

const textOf = ({ parts }: Pick<StreamedText, "parts">) => parts.map((part) => part.text).join("");

interface TextState {
  content: string;
  streaming: boolean;
}

/** A tiny external store, updated the way the WS updates the stream store. */
interface TextStore {
  get: () => TextState;
  set: (next: Partial<TextState> | ((prev: TextState) => Partial<TextState>)) => void;
  subscribe: (listener: () => void) => () => void;
}

function createTextStore(initial: TextState): TextStore {
  let state = initial;
  const listeners = new Set<() => void>();
  return {
    get: () => state,
    set: (next) => {
      state = { ...state, ...(typeof next === "function" ? next(state) : next) };
      for (const listener of listeners) listener();
    },
    subscribe: (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
  };
}

function Probe({ store, onText }: { store: TextStore; onText: (t: string) => void }): null {
  const state = React.useSyncExternalStore(store.subscribe, store.get, store.get);
  onText(textOf(useStreamedText(state.content, state.streaming)));
  return null;
}

function withReducedMotion<T>(reduce: boolean, run: () => T): T {
  const g = globalThis as { matchMedia?: unknown };
  const saved = g.matchMedia;
  g.matchMedia = (query: string) => ({
    matches: reduce && query.includes("reduce"),
    media: query,
    addEventListener() {},
    removeEventListener() {},
  });
  try {
    return run();
  } finally {
    if (saved === undefined) delete g.matchMedia;
    else g.matchMedia = saved;
  }
}

function mount(initial: TextState) {
  const store = createTextStore(initial);
  let text = "";
  const root = mountHeadless(
    <Probe
      store={store}
      onText={(t) => {
        text = t;
      }}
    />,
  );
  return { store, root, text: () => text };
}

/** Like the WS flushing text deltas: each one a synchronous store commit. */
function burst(store: TextStore, deltas: number) {
  for (let i = 0; i < deltas; i += 1) {
    flushSync(() => store.set((s) => ({ content: `${s.content}x` })));
  }
}

describe("useStreamedText (TON-95)", () => {
  test("a burst of deltas with reduced motion never loops and shows everything", () => {
    withReducedMotion(true, () => {
      const { store, root, text } = mount({ content: "", streaming: true });
      try {
        expect(() => burst(store, 300)).not.toThrow();
        expect(text()).toBe("x".repeat(300));
      } finally {
        root.unmount();
      }
    });
  });

  test("a burst of deltas while pacing never loops", () => {
    withReducedMotion(false, () => {
      const { store, root } = mount({ content: "", streaming: true });
      try {
        expect(() => burst(store, 300)).not.toThrow();
      } finally {
        root.unmount();
      }
    });
  });

  test("at the end of the stream the rest is laid out at once, in pieces of whole words", () => {
    withReducedMotion(false, () => {
      const store = createTextStore({ content: "", streaming: true });
      const words = Array.from({ length: 40 }, (_, i) => `word${i}`).join(" ");
      let last: StreamedText = { parts: [], open: false, label: false, pieces: [] };
      function Pieces(): null {
        const state = React.useSyncExternalStore(store.subscribe, store.get, store.get);
        last = useStreamedText(state.content, state.streaming, { fresh: true });
        return null;
      }
      const root = mountHeadless(<Pieces />);
      try {
        flushSync(() => store.set({ content: `${words} **bo` }));
        flushSync(() => store.set({ streaming: false }));
        const text = textOf(last);
        expect(text).toBe(`${words} **bo`);
        expect(last.open).toBe(false);
        expect(last.pieces.length).toBeGreaterThan(4);
        expect(last.pieces.every(({ start }) => start === 0 || text[start] === " " || text[start - 1] === " ")).toBe(true);
      } finally {
        root.unmount();
      }
    });
  });

  test("text replaced by a shorter one is never sliced past its end", () => {
    withReducedMotion(false, () => {
      const { store, root, text } = mount({ content: "hello world", streaming: false });
      try {
        flushSync(() => store.set({ content: "hi", streaming: true }));
        expect(text()).toBe("hi");
      } finally {
        root.unmount();
      }
    });
  });

  test("text shown in full is not hidden again when pacing resumes", () => {
    withReducedMotion(false, () => {
      const { store, root, text } = mount({ content: "", streaming: false });
      try {
        flushSync(() => store.set({ content: "already here" }));
        flushSync(() => store.set({ streaming: true }));
        expect(text()).toBe("already here");
      } finally {
        root.unmount();
      }
    });
  });
});
