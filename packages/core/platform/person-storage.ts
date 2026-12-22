import type { StateStorage } from "zustand/middleware";
import { getCoreStorageAdapter } from "./storage";
import type { StorageAdapter } from "./types";

/**
 * What a person wrote in this browser (drafts, unsent messages, answers) lies under their user id
 * (TON-394). A tab reads and writes only the area of the person the server last named to it, so a tab
 * that has not noticed a change of account can't put its text in front of somebody else. Until the
 * server has named someone, nothing is read and nothing is written.
 */
const AREA_PREFIX = "ton618.person:";
/** Set once the values from before TON-394 were settled. Only tabs of the old version write them since. */
const SETTLED_KEY = "ton618.person-areas";
/** Where those values were: without a person, so they don't say whose they are. */
const OLD_KEYS = ["ton618.composer", "ton618.thread-interactions", "ton618.side-chats"];
const OLD_PREFIXES = ["needs-you:", "needs-you-submission:"];

export interface PersonStore {
  /** Empty the store in memory. */
  reset: () => void;
  /** Fill it from the area that just opened, and save there what was written before. */
  load: () => void;
}

const stores = new Set<PersonStore>();
let area: string | null = null;

const areaOf = (userId: string) => `${AREA_PREFIX}${encodeURIComponent(userId)}:`;
const isOldKey = (key: string) => OLD_KEYS.includes(key) || OLD_PREFIXES.some((prefix) => key.startsWith(prefix));

/** A store kept in `personStorage` follows the person: emptied when they leave, loaded when they come. */
export function registerPersonStore(store: PersonStore): void {
  stores.add(store);
}

/** Storage of the person this tab is signed in as. */
export const personStorage: StorageAdapter & StateStorage = {
  getItem: (key) => (area === null ? null : getCoreStorageAdapter().getItem(area + key)),
  setItem: (key, value) => {
    if (area !== null) getCoreStorageAdapter().setItem(area + key, value);
  },
  removeItem: (key) => {
    if (area !== null) getCoreStorageAdapter().removeItem(area + key);
  },
  keys: () => {
    const open = area;
    if (open === null) return [];
    return getCoreStorageAdapter().keys().filter((key) => key.startsWith(open)).map((key) => key.slice(open.length));
  },
};

/**
 * The server named this person: they find what they wrote here, and what anybody else wrote is removed.
 * Values from before TON-394 become theirs, once, if they were also the last person in this browser.
 */
export function openPersonStorage(userId: string, lastUserId: string | null): void {
  const next = areaOf(userId);
  if (area === next) return;
  if (area !== null) closePersonStorage(null);
  const storage = getCoreStorageAdapter();
  const takeOver = userId === lastUserId && storage.getItem(SETTLED_KEY) === null;
  for (const key of storage.keys()) {
    const old = isOldKey(key);
    if (!old && (!key.startsWith(AREA_PREFIX) || key.startsWith(next))) continue;
    const value = storage.getItem(key);
    storage.removeItem(key); // first: a large draft may not fit twice
    if (old && takeOver && value !== null) storage.setItem(next + key, value);
  }
  storage.setItem(SETTLED_KEY, "1");
  area = next;
  for (const store of stores) store.load();
}

/** Nobody is signed in here any more. What `leaving` wrote is removed from the browser. */
export function closePersonStorage(leaving: string | null): void {
  area = null;
  for (const store of stores) store.reset();
  if (leaving === null) return;
  const storage = getCoreStorageAdapter();
  for (const key of storage.keys()) {
    if (key.startsWith(areaOf(leaving)) || isOldKey(key)) storage.removeItem(key);
  }
}
