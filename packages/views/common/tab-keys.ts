import type * as React from "react";

/** The parts of a React keyboard event that tab key handling reads. */
export interface TabKeyEvent {
  key: string;
  target: EventTarget | null;
  currentTarget: EventTarget | null;
  preventDefault: () => void;
}

/**
 * True when the key event fired on the element whose handler is running, not one that bubbled
 * up from a child (such as a tab's nested Close button).
 */
export function isOwnKeyEvent(e: Pick<TabKeyEvent, "target" | "currentTarget">): boolean {
  return e.target === e.currentTarget;
}

/**
 * Enter/Space on a focusable `role="tab"` element selects it. Keys pressed on a nested control
 * (the tab's Close button) are left alone so the browser activates that button: without this
 * check the tab's preventDefault would cancel the button press and select the tab instead.
 */
export function handleTabActivationKey(e: TabKeyEvent, activate: () => void): void {
  if (!isOwnKeyEvent(e)) return;
  if (e.key !== "Enter" && e.key !== " ") return;
  e.preventDefault();
  activate();
}

/**
 * Where a tablist arrow key moves from tab `index` of `count`: ArrowLeft/ArrowRight wrap,
 * Home/End jump to the ends. Null for any other key (or an index outside the list).
 */
export function tabArrowTarget(key: string, index: number, count: number): number | null {
  if (count <= 0 || index < 0 || index >= count) return null;
  switch (key) {
    case "ArrowRight":
      return (index + 1) % count;
    case "ArrowLeft":
      return (index - 1 + count) % count;
    case "Home":
      return 0;
    case "End":
      return count - 1;
    default:
      return null;
  }
}

/**
 * Roving focus for a `role="tablist"`: ArrowLeft/ArrowRight/Home/End on a `role="tab"` move
 * focus to the neighbouring tab. Selection still follows Enter/Space/click (manual activation).
 */
export function handleTabArrowKey(e: React.KeyboardEvent<HTMLElement>): void {
  const tablist = e.currentTarget.closest('[role="tablist"]');
  if (!tablist) return;
  const tabs = Array.from(tablist.querySelectorAll<HTMLElement>('[role="tab"]'));
  const next = tabArrowTarget(e.key, tabs.indexOf(e.currentTarget), tabs.length);
  if (next === null) return;
  e.preventDefault();
  tabs[next]?.focus();
}
