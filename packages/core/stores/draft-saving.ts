import { create } from "zustand";
import { personStorage } from "../platform/person-storage";

/** Drafts of this tab that the browser refused to save, e.g. because its storage is full (TON-220). */
export const useUnsavedDrafts = create<{ keys: ReadonlySet<string> }>()(() => ({ keys: new Set() }));

interface SavedDrafts {
  state: { draftsByThread: Record<string, string>; pastedByThread: Record<string, unknown> };
}

const omit = <T>(map: Record<string, T>, keys: readonly string[]): Record<string, T> =>
  Object.fromEntries(Object.entries(map).filter(([key]) => !keys.includes(key)));

/**
 * Saves the drafts. One that is refused is left out, and with it what was saved of it before: no other
 * tab may offer half of it. The others stay saved. The draft written last is the last one.
 */
export function saveDrafts(name: string, value: SavedDrafts): void {
  const drafts = Object.keys(value.state.draftsByThread);
  const before = drafts.filter((key) => useUnsavedDrafts.getState().keys.has(key));
  const refused = [[], before, [...before, ...drafts.slice(-1)]].find((without) => {
    const { draftsByThread, pastedByThread } = value.state;
    const state = { ...value.state, draftsByThread: omit(draftsByThread, without), pastedByThread: omit(pastedByThread, without) };
    return personStorage.setItem(name, JSON.stringify({ ...value, state }));
  });
  if (!refused) personStorage.removeItem(name);
  useUnsavedDrafts.setState({ keys: new Set(refused ?? drafts) });
}
