import * as React from "react";
import { registerClientStateResetListener } from "@ton618/core";
import { foldersAbove } from "./tree-rows-model";

/**
 * Which folders of a tree are open. Files, the tree beside an open file and Drive come and go with
 * their tabs, so it is kept outside of them, for as long as the page is open.
 */
const views = new Map<string, ReadonlySet<string>>();
const listeners = new Set<() => void>();
const MAX_VIEWS = 60;
const scrolled = new Map<string, number>();

registerClientStateResetListener(() => {
  views.clear();
  scrolled.clear();
  for (const listener of listeners) listener();
});

function write(key: string, folders: ReadonlySet<string>) {
  views.delete(key);
  views.set(key, folders);
  while (views.size > MAX_VIEWS) views.delete(views.keys().next().value!);
  for (const listener of listeners) listener();
}

const subscribe = (listener: () => void) => {
  listeners.add(listener);
  return () => void listeners.delete(listener);
};

/** `first`: what is open before anybody touched the tree. */
export function useOpenFolders(key: string, first: ReadonlySet<string>) {
  const stored = React.useSyncExternalStore(subscribe, () => views.get(key), () => undefined);
  const open = stored ?? first;
  const latest = React.useRef(open);
  latest.current = open;
  const toggle = React.useCallback((path: string) => {
    const next = new Set(latest.current);
    if (!next.delete(path)) next.add(path);
    write(key, next);
  }, [key]);
  const add = React.useCallback((paths: readonly string[]) => {
    if (paths.every((p) => latest.current.has(p))) return;
    write(key, new Set([...latest.current, ...paths]));
  }, [key]);
  const closeAll = React.useCallback(() => write(key, new Set()), [key]);
  return { open, toggle, add, closeAll };
}

/** Opens the way to a file or folder once, when it is asked for; closing a folder afterwards holds. */
export function useWayTo(path: string | null | undefined, add: (paths: readonly string[]) => void): void {
  React.useEffect(() => {
    if (path) add(foldersAbove(path));
  }, [path, add]);
}

/** A list that was left comes back where it was. */
export function useScrollMemory(key: string, scroller: React.RefObject<HTMLElement | null>): void {
  React.useLayoutEffect(() => {
    const box = scroller.current;
    if (!box) return;
    box.scrollTop = scrolled.get(key) ?? 0;
    const note = () => void scrolled.set(key, box.scrollTop);
    box.addEventListener("scroll", note, { passive: true });
    return () => box.removeEventListener("scroll", note);
  }, [key, scroller]);
}
