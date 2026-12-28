import { afterEach, describe, expect, test } from "bun:test";
import { openedByAPerson } from "./use-auto-wake-cloud";

const saved = new Map<string, PropertyDescriptor | undefined>();
function put(name: "document" | "navigator" | "performance", value: unknown) {
  if (!saved.has(name)) saved.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
  Object.defineProperty(globalThis, name, { value, configurable: true, writable: true });
}
afterEach(() => {
  for (const [name, old] of saved) {
    if (old) Object.defineProperty(globalThis, name, old);
    else delete (globalThis as Record<string, unknown>)[name];
  }
  saved.clear();
});

function page({ hidden = false, clicked = false, load = "navigate" }) {
  put("document", { visibilityState: hidden ? "hidden" : "visible" });
  put("navigator", { userActivation: { hasBeenActive: clicked } });
  put("performance", { getEntriesByType: () => [{ type: load }] });
  return openedByAPerson();
}

describe("who opened a thread (TON-583)", () => {
  test("a person did: by its address, or by a click after the page was loaded again", () => {
    expect(page({})).toBe(true);
    expect(page({ load: "reload", clicked: true })).toBe(true);
  });

  test("the page did: loaded again, restored, or in the background", () => {
    expect(page({ load: "reload" })).toBe(false);
    expect(page({ load: "back_forward" })).toBe(false);
    expect(page({ hidden: true })).toBe(false);
    expect(page({ hidden: true, clicked: true })).toBe(false);
  });
});
