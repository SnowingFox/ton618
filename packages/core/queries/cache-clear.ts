import { useEffect } from "react";
import type { Ton618ApiClient } from "../api/client";
import { useApi } from "../platform/context";
import { newId } from "../platform/new-id";
import { getCoreStorageAdapter } from "../platform/storage";

/**
 * Private images and attachments stay in the browser's HTTP cache for a year; a session that ends
 * empties it (TON-93). Nobody waits for that, so it is remembered until the server confirms it: a
 * refused or interrupted clear is tried again, also by the next page of this browser (TON-383).
 */
const PENDING_KEY = "ton618.cacheClearPending";
const RETRY_FIRST_MS = 2_000;
const RETRY_MAX_MS = 60_000;

type CacheClearApi = Pick<Ton618ApiClient, "clearBrowserCache">;

let sending: string | null = null;
let retryMs = RETRY_FIRST_MS;
let timer: ReturnType<typeof setTimeout> | undefined;

/** Sends the clear that is still pending, if any. */
export function retryCacheClear(api: CacheClearApi): void {
  const storage = getCoreStorageAdapter();
  const pending = storage.getItem(PENDING_KEY);
  if (!pending || pending === sending) return;
  sending = pending;
  clearTimeout(timer);
  void api.clearBrowserCache().then((done) => {
    if (sending === pending) sending = null;
    // Another session may have ended meanwhile: its clear stays pending.
    if (done && storage.getItem(PENDING_KEY) === pending) storage.removeItem(PENDING_KEY);
    if (done) {
      retryMs = RETRY_FIRST_MS;
      return;
    }
    clearTimeout(timer);
    timer = setTimeout(() => retryCacheClear(api), retryMs);
    retryMs = Math.min(retryMs * 2, RETRY_MAX_MS);
  });
}

/** A session ended in this browser: empty its cache, now or as soon as the server can. */
export function requestCacheClear(api: CacheClearApi): void {
  getCoreStorageAdapter().setItem(PENDING_KEY, newId());
  retryCacheClear(api);
}

/** Tries a clear left over from before when the page opens and when the network returns. */
export function useCacheClearRetry(): void {
  const api = useApi();
  useEffect(() => {
    const retry = () => retryCacheClear(api);
    retry();
    window.addEventListener?.("online", retry);
    return () => window.removeEventListener?.("online", retry);
  }, [api]);
}
