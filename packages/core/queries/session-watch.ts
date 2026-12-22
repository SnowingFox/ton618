import { useEffect, useRef } from "react";
import { addApiRequestListener } from "../api/request-listeners";
import { useCore } from "../platform/context";
import { ACTIVE_WORKSPACE_STORAGE_KEY, useWorkspaceStore } from "../stores/workspace-store";
import { queryKeys } from "./keys";
import { syncAuthIdentityToClientState } from "./session-isolation";

/**
 * Notices that this browser's session ended somewhere else (TON-383): another tab signed out, it was
 * revoked in Settings, it expired. Hints only start a check; the one thing that counts is a 401 from
 * /api/auth/me. A server that is away or restarting answers nothing or 5xx, and signs nobody out.
 */
export type SessionCheck = "active" | "ended" | "unknown";

/** A 401 elsewhere may be about one endpoint: with a fresh answer, the next check waits this long. */
export const SESSION_HINT_COOLDOWN_MS = 10_000;
const RETRY_FIRST_MS = 2_000;
const RETRY_MAX_MS = 15_000;
const CHECK_TIMEOUT_MS = 10_000;

export interface SessionWatch {
  /** Something about the session changed: check at once. */
  checkNow: () => void;
  /** Something looks off: check, at most once per cooldown. */
  checkSoon: () => void;
  stop: () => void;
}

export function createSessionWatch({ check, onEnded }: { check: () => Promise<SessionCheck>; onEnded: () => void }): SessionWatch {
  let stopped = false;
  let running = false;
  let again = false;
  let hinted = false;
  let answeredAt = -Infinity;
  let retryMs = RETRY_FIRST_MS;
  let timer: ReturnType<typeof setTimeout> | undefined;

  const later = (ms: number) => {
    clearTimeout(timer);
    timer = setTimeout(checkNow, ms);
  };
  const run = async () => {
    running = true;
    clearTimeout(timer);
    timer = undefined;
    const result = await check().catch((): SessionCheck => "unknown");
    running = false;
    if (stopped) return;
    if (result === "ended") {
      stopped = true;
      onEnded();
      return;
    }
    if (result === "active") {
      answeredAt = Date.now();
      retryMs = RETRY_FIRST_MS;
      // The session may have ended after this answer was given.
      if (again) checkNow();
      else if (hinted) later(SESSION_HINT_COOLDOWN_MS);
      return;
    }
    later(retryMs);
    retryMs = Math.min(retryMs * 2, RETRY_MAX_MS);
  };
  function checkNow(): void {
    if (stopped) return;
    if (running) {
      again = true;
      return;
    }
    again = false;
    hinted = false;
    void run();
  }
  return {
    checkNow,
    checkSoon: () => {
      if (running) hinted = true;
      if (stopped || running || timer !== undefined) return;
      const wait = answeredAt + SESSION_HINT_COOLDOWN_MS - Date.now();
      if (wait <= 0) checkNow();
      else later(wait);
    },
    stop: () => {
      stopped = true;
      clearTimeout(timer);
    },
  };
}

/** Watches the session while `enabled` and calls `onEnded` once when the server confirms it is over. */
export function useSessionWatch(enabled: boolean, onEnded: () => void): void {
  const { api, queryClient, workspaceWs } = useCore();
  const ended = useRef(onEnded);
  ended.current = onEnded;

  useEffect(() => {
    if (!enabled) return;
    const watch = createSessionWatch({
      onEnded: () => ended.current(),
      check: async () => {
        const revision = useWorkspaceStore.getState().scopeRevision;
        // An answer to a question asked before a sign-in or a workspace switch says nothing now.
        const outdated = () => useWorkspaceStore.getState().scopeRevision !== revision;
        try {
          const me = await api.authMe(AbortSignal.timeout(CHECK_TIMEOUT_MS));
          if (outdated()) return "unknown";
          // Someone else may have signed in meanwhile: their identity replaces the old data.
          syncAuthIdentityToClientState(me, queryClient, workspaceWs);
          queryClient.setQueryData(queryKeys.auth.me(), me);
          return "active";
        } catch (error) {
          return !outdated() && (error as { status?: number } | null)?.status === 401 ? "ended" : "unknown";
        }
      },
    });
    const offRequests = addApiRequestListener((event) => {
      if (event.status === 401 && !event.path.startsWith("/api/auth/me")) watch.checkSoon();
    });
    // The server closes a session's sockets when it ends.
    const offSocket = workspaceWs.onStatusChange((status) => {
      if (status === "reconnecting") watch.checkNow();
    });
    // A sign-out clears this key, a sign-in writes it: other tabs of the browser get the event.
    const onStorage = (event: StorageEvent) => {
      if (event.key === ACTIVE_WORKSPACE_STORAGE_KEY) watch.checkNow();
    };
    const onVisible = () => {
      if (document.visibilityState === "visible") watch.checkSoon();
    };
    window.addEventListener?.("storage", onStorage);
    document.addEventListener?.("visibilitychange", onVisible);
    return () => {
      watch.stop();
      offRequests();
      offSocket();
      window.removeEventListener?.("storage", onStorage);
      document.removeEventListener?.("visibilitychange", onVisible);
    };
  }, [enabled, api, queryClient, workspaceWs]);
}
