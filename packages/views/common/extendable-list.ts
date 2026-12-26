/** An entry of a list to which another package can add. */
export interface ListEntry {
  id: string;
  /** Its place, the smallest first. Left out, it is the place of the entry it replaces, or the last one. */
  order?: number;
  /** The id of the entry whose place it takes. An entry with the same id is replaced as well. */
  replaces?: string;
}

export interface ExtendableList<T extends ListEntry> {
  /** In their order, without those that were replaced. */
  all(): readonly T[];
  find(id: string): T | undefined;
  /** What the entry `id` took the place of, if anything. */
  replacedBy(id: string): readonly T[];
  /** Adds or replaces an entry. Call it before the app renders. Returns the way back, for tests. */
  add(entry: T): () => void;
}

interface Slot<T> {
  entry: T;
  order: number;
  replaced: readonly T[];
}

export function extendableList<T extends ListEntry>(own: readonly T[]): ExtendableList<T> {
  let slots: readonly Slot<T>[] = [];
  let entries: readonly T[] = [];
  const set = (next: readonly Slot<T>[]) => {
    // Stable: the same place means the order of adding.
    slots = [...next].sort((a, b) => (a.order === b.order ? 0 : a.order - b.order));
    entries = slots.map((slot) => slot.entry);
  };
  const add = (entry: T) => {
    const before = slots;
    const gone = slots.filter((slot) => slot.entry.id === entry.id || slot.entry.id === entry.replaces);
    const added: Slot<T> = {
      entry,
      order: entry.order ?? gone[0]?.order ?? Number.POSITIVE_INFINITY,
      replaced: gone.flatMap((slot) => [slot.entry, ...slot.replaced]),
    };
    set(gone.length ? slots.flatMap((slot) => (slot === gone[0] ? [added] : gone.includes(slot) ? [] : [slot])) : [...slots, added]);
    return () => set(before);
  };
  own.forEach(add);
  return {
    all: () => entries,
    find: (id) => entries.find((entry) => entry.id === id),
    replacedBy: (id) => slots.find((slot) => slot.entry.id === id)?.replaced ?? [],
    add,
  };
}
