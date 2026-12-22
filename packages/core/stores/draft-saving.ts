import { create } from "zustand";
import { createJSONStorage, type PersistStorage, type StorageValue } from "zustand/middleware";
import { personStorage } from "../platform/person-storage";
import { MAX_STORED_DRAFT_CHARS, NO_PASTED, storable, type PastedPart } from "./pasted-parts";

interface Drafts {
  draftsByThread: Record<string, string>;
  pastedByThread: Record<string, readonly PastedPart[]>;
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

/** The drafts at the last save. */
let before = NOTHING;

function note(refused: readonly string[], parts: readonly PastedPart[]): void {
  const ids = (list: readonly PastedPart[]) => new Set(list.map((part) => part.id));
  useDraftSaving.setState({
    refused: new Set(refused),
    stored: ids(parts.filter((part) => !part.lost)),
    lost: ids(parts.filter((part) => part.lost)),
  });
}

/**
 * Saves the drafts. When the browser refuses, only the drafts that were changed can lose their place, and
 * with it what was saved of them before: no other tab may offer half of one. All others stay as they are
 * saved now.
 */
function save<S extends Drafts>(name: string, value: StorageValue<S>): void {
  const { draftsByThread, pastedByThread } = value.state;
  const { refused, stored } = useDraftSaving.getState();
  const last = before;
  before = { draftsByThread, pastedByThread };

  const keys = Object.keys(draftsByThread);
  const draftOf = (key: string) => ({ text: draftsByThread[key]!, pasted: pastedByThread[key] ?? NO_PASTED });
  const write = (which: readonly string[], drafts: ReturnType<typeof storable>): boolean => {
    const state = {
      ...value.state,
      draftsByThread: Object.fromEntries(which.map((key, i) => [key, drafts[i]!.text])),
      pastedByThread: Object.fromEntries(which.flatMap((key, i) => (drafts[i]!.pasted.length > 0 ? [[key, drafts[i]!.pasted]] : []))),
    };
    if (!personStorage.setItem(name, JSON.stringify({ ...value, state }))) return false;
    note(keys.filter((key) => !which.includes(key)), drafts.flatMap((draft) => draft.pasted));
    return true;
  };

  if (write(keys, storable(keys.map(draftOf), MAX_STORED_DRAFT_CHARS, stored))) return;
  const changed = keys.filter(
    (key) => draftsByThread[key] !== last.draftsByThread[key] || pastedByThread[key] !== last.pastedByThread[key],
  );
  const others = keys.filter((key) => !changed.includes(key) && !refused.has(key));
  const asSaved = storable(others.map(draftOf), 0, stored);
  if (write([...others, ...changed], storable([...asSaved, ...changed.map(draftOf)], MAX_STORED_DRAFT_CHARS, stored))) return;
  if (write(others, asSaved)) return;
  if (draftsByThread === last.draftsByThread) return; // something else was changed, and what is saved is still right
  personStorage.removeItem(name);
  note(keys, []);
}

/** Storage for a store that holds drafts. */
export function createDraftStorage<S extends Drafts>(): PersistStorage<S> {
  const json = createJSONStorage<S>(() => personStorage)!;
  return {
    ...json,
    getItem: (name) => {
      const saved = json.getItem(name) as StorageValue<S> | null;
      before = { ...NOTHING, ...saved?.state };
      note([], Object.values(before.pastedByThread).flat());
      return saved;
    },
    setItem: save,
  };
}
