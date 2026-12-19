import { GalaxiaApiClient } from "../../api/client";
import type {
  ManualUpdateCheckResult,
  PlatformUpdaterBridge,
  UpdaterPreferences,
  UpdateStatus,
} from "../types";

const AUTO_UPDATE_STORAGE_KEY = "galaxia.updater.automaticUpdates";
const STARTUP_CHECK_DELAY_MS = 5_000;
const PERIODIC_CHECK_INTERVAL_MS = 60 * 60 * 1000; // 1 hour

function readAutoUpdatePref(): boolean {
  if (typeof window === "undefined") return true;
  try {
    const raw = window.localStorage.getItem(AUTO_UPDATE_STORAGE_KEY);
    if (raw === "false") return false;
    if (raw === "true") return true;
  } catch {
    // Storage restricted; default to enabled.
  }
  return true;
}

function writeAutoUpdatePref(enabled: boolean): void {
  if (typeof window === "undefined") return;
  try {
    window.localStorage.setItem(AUTO_UPDATE_STORAGE_KEY, String(enabled));
  } catch {
    // Ignore storage write errors.
  }
}

export function createWebUpdaterBridge(
  apiBaseUrl: string,
): PlatformUpdaterBridge {
  const client = new GalaxiaApiClient({ baseUrl: apiBaseUrl });
  const listeners = new Set<(status: UpdateStatus) => void>();

  let currentVersion = "0.1.0";
  let status: UpdateStatus = { state: "idle" };
  let automaticUpdates = readAutoUpdatePref();
  let startupElapsed = false;
  let startupTimer: ReturnType<typeof setTimeout> | null = null;
  let periodicTimer: ReturnType<typeof setInterval> | null = null;
  let inFlight: Promise<ManualUpdateCheckResult> | null = null;

  const emit = (next: UpdateStatus): void => {
    status = next;
    for (const listener of listeners) {
      try {
        listener(next);
      } catch {
        // Ignore individual subscriber failures.
      }
    }
  };

  const runCheck = (
    userInitiated: boolean,
  ): Promise<ManualUpdateCheckResult> => {
    if (inFlight) return inFlight;

    if (userInitiated) {
      emit({ state: "checking", userInitiated: true });
    }

    const promise = (async (): Promise<ManualUpdateCheckResult> => {
      try {
        const res = userInitiated
          ? await client.checkUpdates()
          : await client.getUpdates();

        if (res.currentVersion) {
          currentVersion = res.currentVersion;
        }

        if (res.error) {
          emit({
            state: "error",
            message: res.error,
            ...(userInitiated ? { userInitiated: true } : {}),
          });
          return { ok: false, error: res.error };
        }

        if (res.available) {
          emit({
            state: "available",
            version: res.latestVersion,
            releaseUrl: res.releaseUrl,
            releaseNotes: res.releaseNotes,
            publishedAt: res.publishedAt,
            manualOnly: true,
            ...(userInitiated ? { userInitiated: true } : {}),
          });
        } else {
          emit({
            state: "not-available",
            currentVersion: res.currentVersion || currentVersion,
            latestVersion: res.latestVersion || currentVersion,
            checkedAt: res.checkedAt,
            ...(userInitiated ? { userInitiated: true } : {}),
          });
        }

        return {
          ok: true,
          currentVersion: res.currentVersion || currentVersion,
          latestVersion: res.latestVersion || currentVersion,
          available: res.available,
          releaseUrl: res.releaseUrl,
          releaseNotes: res.releaseNotes,
          manualOnly: true,
        };
      } catch (err) {
        const message = err instanceof Error ? err.message : String(err);
        emit({
          state: "error",
          message,
          ...(userInitiated ? { userInitiated: true } : {}),
        });
        return { ok: false, error: message };
      }
    })().finally(() => {
      if (inFlight === promise) {
        inFlight = null;
      }
    });

    inFlight = promise;
    return promise;
  };

  const cancelTimers = (): void => {
    if (startupTimer !== null) {
      clearTimeout(startupTimer);
      startupTimer = null;
    }
    if (periodicTimer !== null) {
      clearInterval(periodicTimer);
      periodicTimer = null;
    }
  };

  const scheduleTimers = (): void => {
    if (!automaticUpdates || listeners.size === 0) return;
    if (startupTimer === null && !startupElapsed) {
      startupTimer = setTimeout(() => {
        startupTimer = null;
        startupElapsed = true;
        if (automaticUpdates && listeners.size > 0) {
          void runCheck(false);
        }
      }, STARTUP_CHECK_DELAY_MS);
    }
    if (periodicTimer === null) {
      periodicTimer = setInterval(() => {
        if (automaticUpdates && listeners.size > 0) {
          void runCheck(false);
        }
      }, PERIODIC_CHECK_INTERVAL_MS);
    }
  };

  const bridge: PlatformUpdaterBridge = {
    get currentVersion() {
      return currentVersion;
    },
    canInstall: false,

    getStatus: async (): Promise<UpdateStatus> => status,

    onStatusChange(listener: (next: UpdateStatus) => void): () => void {
      listeners.add(listener);
      if (automaticUpdates) {
        scheduleTimers();
      }
      return () => {
        listeners.delete(listener);
        if (listeners.size === 0) {
          cancelTimers();
        }
      };
    },

    checkForUpdates: () => runCheck(true),

    getPreferences: async (): Promise<UpdaterPreferences> => ({
      automaticUpdates,
    }),

    setAutomaticUpdates: async (
      enabled: boolean,
    ): Promise<UpdaterPreferences> => {
      const wasEnabled = automaticUpdates;
      automaticUpdates = enabled;
      writeAutoUpdatePref(enabled);
      if (!enabled) {
        cancelTimers();
      } else if (!wasEnabled) {
        if (startupElapsed && listeners.size > 0) {
          void runCheck(false);
        }
        scheduleTimers();
      }
      return { automaticUpdates };
    },
  };

  return bridge;
}
