import { describe, expect, test } from "bun:test";
import * as React from "react";
import { mountHeadless, useHeadlessReactRoot } from "./headless-react-root";

const listeners = new Set<() => void>();
let value = 0;
let renders = 0;
const change = () => {
  value += 1;
  for (const listener of [...listeners]) listener();
};

function Subscribed(): null {
  React.useSyncExternalStore(
    (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    () => value,
  );
  renders += 1;
  return null;
}

describe("a test file that leaves its root mounted", () => {
  useHeadlessReactRoot();

  test("its component follows the store", async () => {
    mountHeadless(<Subscribed />);
    change();
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(renders).toBe(2);
  });
});

// Without `window`, a render that this change starts would throw here.
test("the next file changes the store and nothing of it renders", () => {
  expect(listeners.size).toBe(0);
  expect(change).not.toThrow();
  expect(renders).toBe(2);
});
