/** An entry of a list to which another package can add. */
export interface ListEntry {
  id: string;
  /**
   * Its place, the smallest first; entries with the same one stand in the order in which they were added. Left out, it is
   * the place of the entry it replaces, or the last one.
   */
  order?: number;
  /** The id of the entry whose place it takes. An entry with the same id is replaced as well. */
  replaces?: string;
}

export interface ListView<T extends ListEntry> {
  /** In their order, without those that were replaced. */
  all(): readonly T[];
  find(id: string): T | undefined;
  /** What the entry `id` took the place of, if anything. */
  replacedBy(id: string): readonly T[];
}

export interface ExtendableList<T extends ListEntry> extends ListView<T> {
  /** Everything that was added, also what was replaced. */
  every(): readonly T[];
  /** The list without the entries that are hidden. What a hidden one had replaced is back in its place. */
  without(hidden: (entry: T) => boolean): ListView<T>;
  /** Adds or replaces an entry. Call it before the app renders. Returns the way back, for tests: it takes out only this entry. */
  add(entry: T): () => void;
}

interface Slot<T> {
  entry: T;
  order: number;
  replaced: readonly T[];
}

function arrange<T extends ListEntry>(entries: readonly T[]): Slot<T>[] {
  let slots: Slot<T>[] = [];
  for (const entry of entries) {
    const gone = slots.filter((slot) => slot.entry.id === entry.id || slot.entry.id === entry.replaces);
    const added: Slot<T> = {
      entry,
      order: entry.order ?? gone[0]?.order ?? Number.POSITIVE_INFINITY,
      replaced: gone.flatMap((slot) => [slot.entry, ...slot.replaced]),
    };
    const inPlace = entry.order === undefined && gone.length > 0;
    slots = slots.flatMap((slot) => (!gone.includes(slot) ? [slot] : inPlace && slot === gone[0] ? [added] : []));
    if (!inPlace) slots.push(added);
    slots.sort((a, b) => (a.order === b.order ? 0 : a.order - b.order)); // stable
  }
  return slots;
}

function view<T extends ListEntry>(slots: readonly Slot<T>[]): ListView<T> {
  const entries = slots.map((slot) => slot.entry);
  return {
    all: () => entries,
    find: (id) => entries.find((entry) => entry.id === id),
    replacedBy: (id) => slots.find((slot) => slot.entry.id === id)?.replaced ?? [],
  };
}

export function extendableList<T extends ListEntry>(own: readonly T[]): ExtendableList<T> {
  let added: readonly { entry: T }[] = own.map((entry) => ({ entry }));
  const every = () => added.map(({ entry }) => entry);
  let now = view(arrange(every()));
  const set = (next: typeof added) => {
    added = next;
    now = view(arrange(every()));
  };
  return {
    all: () => now.all(),
    find: (id) => now.find(id),
    replacedBy: (id) => now.replacedBy(id),
    every,
    without: (hidden) => {
      // Only what stands in the list can be hidden: one that was replaced has no say, until it is back.
      for (let rest = every(); ; ) {
        const slots = arrange(rest);
        const gone = new Set(slots.map((slot) => slot.entry).filter(hidden));
        if (gone.size === 0) return view(slots);
        rest = rest.filter((entry) => !gone.has(entry));
      }
    },
    add: (entry) => {
      const mine = { entry };
      set([...added, mine]);
      return () => set(added.filter((other) => other !== mine));
    },
  };
}
