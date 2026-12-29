import * as React from "react";
import { registerClientStateResetListener } from "@ton618/core";

/** Text of a captain's home file that is being edited. */
export interface HomeDraft {
  text: string;
  /** What the file held when the text was last the same; as long as both agree, nothing was typed. */
  base: string;
  saving?: boolean;
}

/** By captain and file, outside of the page: a look at another tab, or another captain, neither loses nor mixes them. */
const drafts = new Map<string, HomeDraft>();
const listeners = new Set<() => void>();
const keyOf = (botId: string, path: string) => `${botId}:${path}`;

function changed() {
  for (const listener of listeners) listener();
}
registerClientStateResetListener(() => { drafts.clear(); changed(); });

const subscribe = (listener: () => void) => {
  listeners.add(listener);
  return () => void listeners.delete(listener);
};

export function homeDraft(botId: string, path: string): HomeDraft | undefined {
  return drafts.get(keyOf(botId, path));
}

export function useHomeDraft(botId: string, path: string): HomeDraft | undefined {
  return React.useSyncExternalStore(subscribe, () => homeDraft(botId, path), () => undefined);
}

export function setHomeDraft(botId: string, path: string, draft: HomeDraft | null): void {
  if (draft) drafts.set(keyOf(botId, path), draft);
  else drafts.delete(keyOf(botId, path));
  changed();
}

/** The captain's home isn't this person's to see any more: neither is what was typed into its files. */
export function dropHomeDrafts(botId: string): void {
  for (const key of drafts.keys()) if (key.startsWith(`${botId}:`)) drafts.delete(key);
  changed();
}

/**
 * Saves the text as it is now. Only that text is done afterwards: what was typed since stays, and is
 * still to be saved. One save at a time, so an older text never arrives last.
 */
export async function saveHomeDraft(botId: string, path: string, save: (content: string) => Promise<unknown>): Promise<void> {
  const draft = homeDraft(botId, path);
  if (!draft || draft.saving) return;
  const sent = draft.text;
  setHomeDraft(botId, path, { ...draft, saving: true });
  try {
    await save(sent);
  } catch (err) {
    const now = homeDraft(botId, path);
    if (now) setHomeDraft(botId, path, { ...now, saving: false });
    throw err;
  }
  const now = homeDraft(botId, path);
  if (now) setHomeDraft(botId, path, now.text === sent ? null : { text: now.text, base: sent });
}
