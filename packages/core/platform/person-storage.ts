import type { StateStorage } from "zustand/middleware";
import { getCoreStorageAdapter } from "./storage";
import type { StorageAdapter } from "./types";

/**
 * What a person wrote in this browser (drafts, unsent messages, answers) lies under their user id
 * (TON-394). A tab reads and writes only the area of the person the server last named to it, so a tab
 * that has not noticed a change of account can't put its text in front of somebody else. While the
 * server names nobody, nothing is read and nothing is written.
 *
 * No page removes what somebody else wrote: it may know less than the page of that person. An area goes
 * when its person signs out, or when nobody has used it for 30 days.
 */
const AREA_PREFIX = "ton618.person:";
/** When an area was last used, in epoch ms. One key per person. */
const USED_PREFIX = "ton618.person-used:";
const DAY_MS = 24 * 60 * 60 * 1000;
const KEPT_MS = 30 * DAY_MS;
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
let person: { id: string; area: string } | null = null;

const areaOf = (id: string) => `${AREA_PREFIX}${id}:`;
const isOldKey = (key: string) => OLD_KEYS.includes(key) || OLD_PREFIXES.some((prefix) => key.startsWith(prefix));

/** A store kept in `personStorage` follows the person: emptied when they leave, loaded when they come. */
export function registerPersonStore(store: PersonStore): void {
  stores.add(store);
}

function noteUse(id: string): void {
  const storage = getCoreStorageAdapter();
  if (Date.now() - Number(storage.getItem(USED_PREFIX + id)) >= DAY_MS) storage.setItem(USED_PREFIX + id, String(Date.now()));
}

/** Storage of the person this tab is signed in as. */
export const personStorage: StorageAdapter & StateStorage = {
  getItem: (key) => (person ? getCoreStorageAdapter().getItem(person.area + key) : null),
  setItem: (key, value) => {
    if (!person) return true; // nobody to save it for, and nothing was refused
    noteUse(person.id);
    return getCoreStorageAdapter().setItem(person.area + key, value);
  },
  removeItem: (key) => {
    if (person) getCoreStorageAdapter().removeItem(person.area + key);
  },
  keys: () => {
    const area = person?.area;
    if (!area) return [];
    return getCoreStorageAdapter().keys().filter((key) => key.startsWith(area)).map((key) => key.slice(area.length));
  },
};

/**
 * The server named this person: they find what they wrote here. Values from before TON-394 become
 * theirs, once, if they were also the last person in this browser.
 */
export function openPersonStorage(userId: string, lastUserId: string | null): void {
  const id = encodeURIComponent(userId);
  if (person?.id === id) return;
  if (person) closePersonStorage();
  dropUnusedAreas(); // before this visit counts as use
  person = { id, area: areaOf(id) };
  noteUse(id);
  settleOldValues(person.area, userId === lastUserId);
  for (const store of stores) store.load();
}

function settleOldValues(area: string, samePerson: boolean): void {
  const storage = getCoreStorageAdapter();
  const takeOver = samePerson && storage.getItem(SETTLED_KEY) === null;
  for (const key of storage.keys().filter(isOldKey)) {
    const value = storage.getItem(key);
    storage.removeItem(key); // first: a large draft may not fit twice
    if (takeOver && value !== null) storage.setItem(area + key, value);
  }
  storage.setItem(SETTLED_KEY, "1");
}

function dropUnusedAreas(): void {
  const storage = getCoreStorageAdapter();
  const keys = storage.keys();
  for (const usedKey of keys.filter((key) => key.startsWith(USED_PREFIX))) {
    if (Date.now() - Number(storage.getItem(usedKey)) < KEPT_MS) continue;
    const area = areaOf(usedKey.slice(USED_PREFIX.length));
    for (const key of keys) if (key === usedKey || key.startsWith(area)) storage.removeItem(key);
  }
}

/** Nobody is known to be signed in in this tab any more. What was saved stays, for its person only. */
export function closePersonStorage(): void {
  person = null;
  for (const store of stores) store.reset();
}

/** This person asked to sign out: what they wrote here goes. By now somebody else may be signed in. */
export function forgetPersonStorage(userId: string): void {
  const id = encodeURIComponent(userId);
  if (person?.id === id) closePersonStorage();
  const storage = getCoreStorageAdapter();
  for (const key of storage.keys()) {
    const theirs = key.startsWith(areaOf(id)) || key === USED_PREFIX + id;
    if (theirs || (!person && isOldKey(key))) storage.removeItem(key);
  }
}
