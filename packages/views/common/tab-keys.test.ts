import { describe, expect, test } from "bun:test";
import type * as React from "react";
import { handleTabActivationKey, handleTabArrowKey, isOwnKeyEvent, tabArrowTarget } from "./tab-keys";

/*
 * TON-47: a closable workspace tab is a focusable `role="tab"` with a nested Close button. The
 * tab's Enter/Space handler must ignore keys that bubble up from that button; otherwise its
 * preventDefault cancels the button press and the tab is selected instead of closed.
 */

/**
 * Press `key` with focus on `focused` inside a closable tab, the way a browser does: keydown
 * bubbles to the tab's handler, then (unless default was prevented) the focused button is
 * activated and its onClick closes the tab.
 */
function press(key: string, focused: "tab" | "close"): string[] {
  const tab = { id: "tab" } as unknown as EventTarget;
  const close = { id: "close" } as unknown as EventTarget;
  const calls: string[] = [];
  let prevented = false;
  handleTabActivationKey(
    {
      key,
      target: focused === "tab" ? tab : close,
      currentTarget: tab,
      preventDefault: () => {
        prevented = true;
      },
    },
    () => calls.push("select"),
  );
  const isButtonActivation = key === "Enter" || key === " ";
  if (focused === "close" && isButtonActivation && !prevented) calls.push("close");
  return calls;
}

describe("handleTabActivationKey", () => {
  test("Enter or Space on a tab's Close button closes the tab and does not select it", () => {
    expect(press("Enter", "close")).toEqual(["close"]);
    expect(press(" ", "close")).toEqual(["close"]);
  });

  test("Enter or Space on the tab itself selects it", () => {
    expect(press("Enter", "tab")).toEqual(["select"]);
    expect(press(" ", "tab")).toEqual(["select"]);
  });

  test("other keys on the tab neither select nor prevent default", () => {
    let prevented = false;
    let selected = false;
    const tab = {} as EventTarget;
    handleTabActivationKey(
      { key: "a", target: tab, currentTarget: tab, preventDefault: () => (prevented = true) },
      () => (selected = true),
    );
    expect(prevented).toBe(false);
    expect(selected).toBe(false);
  });

  test("isOwnKeyEvent is true only when the event fired on the handler's element", () => {
    const a = {} as EventTarget;
    const b = {} as EventTarget;
    expect(isOwnKeyEvent({ target: a, currentTarget: a })).toBe(true);
    expect(isOwnKeyEvent({ target: b, currentTarget: a })).toBe(false);
  });
});

describe("tablist arrow keys", () => {
  test("ArrowLeft/ArrowRight wrap and Home/End jump to the ends", () => {
    expect(tabArrowTarget("ArrowRight", 0, 3)).toBe(1);
    expect(tabArrowTarget("ArrowRight", 2, 3)).toBe(0);
    expect(tabArrowTarget("ArrowLeft", 0, 3)).toBe(2);
    expect(tabArrowTarget("ArrowLeft", 2, 3)).toBe(1);
    expect(tabArrowTarget("Home", 2, 3)).toBe(0);
    expect(tabArrowTarget("End", 0, 3)).toBe(2);
  });

  test("other keys and positions outside the list do nothing", () => {
    expect(tabArrowTarget("Enter", 0, 3)).toBeNull();
    expect(tabArrowTarget("ArrowDown", 0, 3)).toBeNull();
    expect(tabArrowTarget("ArrowRight", -1, 3)).toBeNull();
    expect(tabArrowTarget("ArrowRight", 0, 0)).toBeNull();
  });

  test("handleTabArrowKey moves focus to the neighbouring tab in its tablist", () => {
    const focused: string[] = [];
    const tab = (name: string) => ({ name, focus: () => focused.push(name) }) as Record<string, unknown>;
    const tabs = [tab("overview"), tab("issues"), tab("files")];
    const tablist = { querySelectorAll: () => tabs };
    for (const t of tabs) t.closest = () => tablist;

    let prevented = 0;
    const keydown = (key: string, on: number) =>
      handleTabArrowKey({
        key,
        currentTarget: tabs[on],
        preventDefault: () => prevented++,
      } as unknown as React.KeyboardEvent<HTMLElement>);

    keydown("ArrowRight", 0);
    keydown("ArrowLeft", 0);
    keydown("Home", 2);
    keydown("Enter", 1);
    expect(focused).toEqual(["issues", "files", "overview"]);
    expect(prevented).toBe(3);
  });
});
