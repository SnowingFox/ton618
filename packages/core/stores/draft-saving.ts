import { create } from "zustand";
import { createJSONStorage, type PersistStorage, type StorageValue } from "zustand/middleware";
import type { TurnAttachment } from "../protocol/targets";
import { personStorage } from "../platform/person-storage";
import { MAX_STORED_DRAFT_CHARS, NO_PASTED, storable, type PastedPart } from "./pasted-parts";

interface Drafts {
  draftsByThread: Record<string, string>;
  pastedByThread: Record<string, readonly PastedPart[]>;
  mentionsByThread?: Record<string, TurnAttachment[]>;
}

interface DraftSaving {
  /** Drafts of this tab that the browser refused to save: its storage is full or switched off. */
  refused: ReadonlySet<string>;
  /** Cards whose text is stored. */
  stored: ReadonlySet<string>;
  /** Cards for whose text there is no room: a reload does not find it. */
  lost: ReadonlySet<string>;
}

const NOTHING: Drafts = { draftsByThread: {}, pastedByThread: {} };

/** What became of the drafts when they were saved last (TON-220). */
export const useDraftSaving = create<DraftSaving>()(() => ({ refused: new Set(), stored: new Set(), lost: new Set() }));

/** The drafts of this tab at the last save. */
let before = NOTHING;

const partsOf = (drafts: Drafts) => Object.values(drafts.pastedByThread).flat();
const isLost = (part: PastedPart) => Boolean(part.lost);

function note(refused: readonly string[], parts: readonly PastedPart[]): void {
  const ids = (list: readonly PastedPart[]) => new Set(list.map((part) => part.id));
  useDraftSaving.setState({
    refused: new Set(refused),
    stored: ids(parts.filter((part) => !isLost(part))),
    lost: ids(parts.filter(isLost)),
  });
}

function pick({ draftsByThread, pastedByThread, mentionsByThread }: Drafts, keep: (key: string) => boolean): Drafts {
  const only = <T>(map: Record<string, T>) => Object.fromEntries(Object.entries(map).filter(([key]) => keep(key)));
  return { draftsByThread: only(draftsByThread), pastedByThread: only(pastedByThread), mentionsByThread: only(mentionsByThread ?? {}) };
}

/** The drafts with as much pasted text as may be stored. What is `stored` already stays. */
function fitted({ draftsByThread, pastedByThread, mentionsByThread }: Drafts, stored: ReadonlySet<string>): Drafts {
  const keys = Object.keys(draftsByThread);
  const drafts = storable(
    keys.map((key) => ({ text: draftsByThread[key]!, pasted: pastedByThread[key] ?? NO_PASTED })),
    MAX_STORED_DRAFT_CHARS,
    stored,
  );
  return {
    mentionsByThread,
    draftsByThread: Object.fromEntries(keys.map((key, i) => [key, drafts[i]!.text])),
    pastedByThread: Object.fromEntries(keys.flatMap((key, i) => (drafts[i]!.pasted.length > 0 ? [[key, drafts[i]!.pasted]] : []))),
  };
}

/**
 * Saves the drafts. A save that the browser refuses removes nothing that was saved before, except the
 * older copy of the very draft that was changed: no other tab may offer half of it. So it goes on from
 * what is saved now, with the changed draft or else without it. The other settings in the record, such as
 * the model, are never the reason that a draft is not saved.
 */
function save<S extends Drafts>(name: string, value: StorageValue<S>): void {
  const now: Drafts = value.state;
  const last = before;
  before = now;
  const { refused, stored } = useDraftSaving.getState();
  const isChanged = (key: string) =>
    now.draftsByThread[key] !== last.draftsByThread[key] || now.pastedByThread[key] !== last.pastedByThread[key] ||
    JSON.stringify(now.mentionsByThread?.[key]) !== JSON.stringify(last.mentionsByThread?.[key]);

  /** `own`: the drafts that are written as this tab has them. */
  const write = (settings: S, drafts: Drafts, own: (key: string) => boolean): string | null => {
    const text = JSON.stringify({ ...value, state: { ...settings, ...drafts } });
    if (!personStorage.setItem(name, text)) return text;
    const missing = (key: string) => refused.has(key) || isChanged(key) || !(key in drafts.draftsByThread);
    note(Object.keys(now.draftsByThread).filter((key) => !own(key) && missing(key)), partsOf(drafts));
    return null;
  };

  const tried = write(value.state, fitted(now, stored), () => true);
  if (tried === null) return;
  const text = personStorage.getItem(name);
  // Where nothing is saved, this tab reads back what it just tried.
  const saved = text && text !== tried ? (JSON.parse(text) as StorageValue<S>).state : null;
  const others = pick({ ...NOTHING, ...saved }, (key) => !isChanged(key));
  const changed = pick(now, isChanged);
  const kept = new Set([...stored, ...partsOf(others).filter((part) => !isLost(part)).map((part) => part.id)]);
  const both = fitted(
    {
      draftsByThread: { ...others.draftsByThread, ...changed.draftsByThread },
      pastedByThread: { ...others.pastedByThread, ...changed.pastedByThread },
      mentionsByThread: { ...others.mentionsByThread, ...changed.mentionsByThread },
    },
    kept,
  );
  const settings = saved ? [value.state, saved] : [value.state];
  if (settings.some((s) => write(s, both, isChanged) === null)) return;
  if (settings.some((s) => write(s, others, () => false) === null)) return;
  // Nothing can be written at all: what is saved stays as it is.
  useDraftSaving.setState({ refused: new Set(Object.keys(now.draftsByThread).filter((key) => refused.has(key) || isChanged(key))) });
}

/** Storage for a store that holds drafts. */
export function createDraftStorage<S extends Drafts>(): PersistStorage<S> {
  const json = createJSONStorage<S>(() => personStorage)!;
  return {
    ...json,
    getItem: (name) => {
      const saved = json.getItem(name) as StorageValue<S> | null;
      before = { ...NOTHING, ...saved?.state };
      note([], partsOf(before));
      return saved;
    },
    setItem: save,
  };
}
