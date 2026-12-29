import * as React from "react";
import { registerClientStateResetListener, useWorkspaceStore } from "@ton618/core";
import { extendableList } from "../common/extendable-list";
import type { SetupStep } from "./setup-progress";

/** What is known about an item. */
export interface SetupItemState {
  /** Whether this person has it at all. */
  offered: boolean;
  done: boolean;
  /** For this state, instead of the item's own: "Reconnect …" once a sign-in has expired. */
  label?: string;
  action?: string;
}

/** A step that another package puts on the "Finish setting up" card. */
export interface SetupItem {
  /** Its own, not one of the card's steps: github, device, subscription, thread. */
  id: string;
  /** Its place among the card's steps: github is 10, device 20, subscription 30 and thread 40. Left out, it is the last. */
  order?: number;
  label: string;
  /** The button, when it is the next step. */
  action: string;
  /**
   * While it is offered and not done, the card is there and can't be closed, also for somebody who closed it before: they
   * see only the required items. It stands before every other step.
   */
  required?: boolean;
  /**
   * A hook. undefined = not known (still loading, or the request failed): the last answer counts, and without one the item
   * isn't shown. Return "not done" only when you know it.
   */
  useState: () => SetupItemState | undefined;
  /** A hook that returns what the button does. */
  useRun: () => () => void;
}

/** The items that other packages added to the card, with `setupItems.add({ … })`. */
export const setupItems = extendableList<SetupItem>([]);

/** The last answers, also for a card that is mounted later: for each item, one per person and workspace. */
let lastAnswers = new WeakMap<SetupItem, Map<string, SetupItemState>>();
registerClientStateResetListener((scope) => {
  if (scope === "auth") lastAnswers = new WeakMap();
});

function keepAnswer(item: SetupItem, reader: string, state: SetupItemState): void {
  const answers = lastAnswers.get(item) ?? new Map<string, SetupItemState>();
  lastAnswers.set(item, answers.set(reader, state));
}

/** The added items that this person has. */
export function useSetupItems(): readonly SetupStep[] {
  const [items] = React.useState(setupItems.all); // kept: each brings a hook
  const reader = useWorkspaceStore((s) => JSON.stringify([s.lastUserId, s.activeWorkspaceId]));
  const answers = items.map((item) => ({ item, state: item.useState() }));
  React.useEffect(() => {
    for (const { item, state } of answers) if (state) keepAnswer(item, reader, state);
  });
  return answers.flatMap(({ item, state }): SetupStep[] => {
    const known = state ?? lastAnswers.get(item)?.get(reader);
    if (!known?.offered) return [];
    const { id, order, required } = item;
    return [{ id, order, required, label: known.label ?? item.label, action: known.action ?? item.action, done: known.done }];
  });
}

/** What the button of an added item does; undefined for the card's own steps. */
export function useSetupItemRuns(): (id: string) => (() => void) | undefined {
  const [items] = React.useState(setupItems.all); // kept: each brings a hook
  const runs = new Map<string, () => void>();
  for (const item of items) runs.set(item.id, item.useRun());
  return (id) => runs.get(id);
}
