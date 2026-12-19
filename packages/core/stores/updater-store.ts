import { create } from "zustand";
import type {
  ManualUpdateCheckResult,
  PlatformUpdaterBridge,
  UpdaterPreferences,
  UpdateStatus,
} from "../platform/types";

const DISMISSED_VERSION_KEY = "galaxia.updater.dismissedVersion";

function readDismissedVersion(): string | null {
  if (typeof window === "undefined") return null;
  try {
    return window.sessionStorage.getItem(DISMISSED_VERSION_KEY);
  } catch {
    return null;
  }
}

function writeDismissedVersion(version: string | null): void {
  if (typeof window === "undefined") return;
  try {
    if (version) {
      window.sessionStorage.setItem(DISMISSED_VERSION_KEY, version);
    } else {
      window.sessionStorage.removeItem(DISMISSED_VERSION_KEY);
    }
  } catch {
    // Ignore storage errors in restricted contexts.
  }
}

function versionOfStatus(status: UpdateStatus): string | null {
  if ("version" in status && typeof status.version === "string" && status.version) {
    return status.version;
  }
  return null;
}

export interface UpdaterStoreState {
  status: UpdateStatus;
  preferences: UpdaterPreferences;
  preferencesReady: boolean;
  dismissedVersion: string | null;
  userInitiatedCycle: boolean;
  lastCheckedAt: string | null;
  currentVersion: string | null;
  canInstall: boolean;
}

export interface UpdaterStoreActions {
  applyStatus: (status: UpdateStatus) => void;
  dismissNotification: () => void;
  clearUserInitiatedCycle: () => void;
  checkForUpdates: () => Promise<ManualUpdateCheckResult>;
  downloadUpdate: () => Promise<void>;
  installUpdate: () => Promise<void>;
  setAutomaticUpdates: (enabled: boolean) => Promise<UpdaterPreferences>;
  reset: () => void;
}

export type UpdaterStore = UpdaterStoreState & UpdaterStoreActions;

let activeBridge: PlatformUpdaterBridge | null = null;
let bindGeneration = 0;

export const DEFAULT_UPDATER_STATE: UpdaterStoreState = {
  status: { state: "idle" },
  preferences: { automaticUpdates: true },
  preferencesReady: false,
  dismissedVersion: readDismissedVersion(),
  userInitiatedCycle: false,
  lastCheckedAt: null,
  currentVersion: null,
  canInstall: false,
};

export const useUpdaterStore = create<UpdaterStore>()((set, get) => ({
  ...DEFAULT_UPDATER_STATE,

  applyStatus: (status) => {
    set((prev) => {
      const nextVersion = versionOfStatus(status);
      const isUserInitiated =
        "userInitiated" in status && status.userInitiated === true;
      const shouldClearDismissed =
        (status.state === "downloaded" &&
          prev.status.state !== "downloaded") ||
        (nextVersion !== null &&
          prev.dismissedVersion !== null &&
          prev.dismissedVersion !== nextVersion);

      if (shouldClearDismissed) {
        writeDismissedVersion(null);
      }

      const checkedAt =
        status.state === "not-available" && status.checkedAt
          ? status.checkedAt
          : status.state === "available" || status.state === "not-available"
            ? new Date().toISOString()
            : prev.lastCheckedAt;

      return {
        status,
        dismissedVersion: shouldClearDismissed ? null : prev.dismissedVersion,
        userInitiatedCycle:
          status.state === "idle"
            ? false
            : isUserInitiated || prev.userInitiatedCycle,
        lastCheckedAt: checkedAt,
      };
    });
  },

  dismissNotification: () => {
    const version = versionOfStatus(get().status);
    if (version) {
      writeDismissedVersion(version);
    }
    set({
      dismissedVersion: version ?? get().dismissedVersion,
      userInitiatedCycle: false,
    });
  },

  clearUserInitiatedCycle: () => set({ userInitiatedCycle: false }),

  checkForUpdates: async () => {
    const bridge = activeBridge;
    if (!bridge) {
      return { ok: false, error: "Update checking is unavailable in this environment." };
    }
    set({ userInitiatedCycle: true });
    try {
      const result = await bridge.checkForUpdates();
      if (result.ok) {
        set({ lastCheckedAt: new Date().toISOString() });
      }
      return result;
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err);
      get().applyStatus({ state: "error", message, userInitiated: true });
      return { ok: false, error: message };
    }
  },

  downloadUpdate: async () => {
    const bridge = activeBridge;
    if (!bridge?.downloadUpdate) return;
    await bridge.downloadUpdate();
  },

  installUpdate: async () => {
    const bridge = activeBridge;
    if (!bridge?.installUpdate) return;
    await bridge.installUpdate();
  },

  setAutomaticUpdates: async (enabled) => {
    const bridge = activeBridge;
    if (!bridge?.setAutomaticUpdates) {
      const fallback = { automaticUpdates: enabled };
      set({ preferences: fallback, preferencesReady: true });
      return fallback;
    }
    const saved = await bridge.setAutomaticUpdates(enabled);
    set({ preferences: saved, preferencesReady: true });
    return saved;
  },

  reset: () => {
    writeDismissedVersion(null);
    set({
      ...DEFAULT_UPDATER_STATE,
      dismissedVersion: null,
    });
  },
}));

/**
 * Bind a `PlatformUpdaterBridge` to `useUpdaterStore` (called once by `CoreProvider`).
 * Returns a cleanup callback that detaches listeners and ignores late async resolutions.
 */
export function bindUpdaterBridge(
  bridge: PlatformUpdaterBridge | null | undefined,
): () => void {
  const gen = ++bindGeneration;
  activeBridge = bridge ?? null;

  if (!bridge) {
    useUpdaterStore.setState({
      currentVersion: null,
      canInstall: false,
      preferencesReady: true,
    });
    return () => {
      if (bindGeneration === gen) {
        activeBridge = null;
      }
    };
  }

  useUpdaterStore.setState({
    currentVersion: bridge.currentVersion,
    canInstall: bridge.canInstall,
    preferencesReady: !bridge.getPreferences,
  });

  const unsub = bridge.onStatusChange((next) => {
    if (bindGeneration !== gen) return;
    useUpdaterStore.getState().applyStatus(next);
  });

  void bridge
    .getStatus()
    .then((initial) => {
      if (bindGeneration !== gen) return;
      if (initial.state !== "idle") {
        useUpdaterStore.getState().applyStatus(initial);
      }
    })
    .catch(() => {
      // Non-fatal: bridge events will still update status.
    });

  if (bridge.getPreferences) {
    void bridge
      .getPreferences()
      .then((preferences) => {
        if (bindGeneration !== gen) return;
        useUpdaterStore.setState({ preferences, preferencesReady: true });
      })
      .catch(() => {
        if (bindGeneration !== gen) return;
        useUpdaterStore.setState({ preferencesReady: true });
      });
  }

  return () => {
    unsub();
    if (bindGeneration === gen) {
      activeBridge = null;
    }
  };
}
