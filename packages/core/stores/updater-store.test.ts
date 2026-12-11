import assert from "node:assert/strict";
import { afterEach, describe, it } from "node:test";
import type {
  ManualUpdateCheckResult,
  PlatformUpdaterBridge,
  UpdateStatus,
} from "../platform/types";
import { bindUpdaterBridge, useUpdaterStore } from "./updater-store";

function createMockBridge(overrides: Partial<PlatformUpdaterBridge> = {}) {
  const listeners = new Set<(status: UpdateStatus) => void>();
  let currentStatus: UpdateStatus = { state: "idle" };
  let automaticUpdates = true;

  const bridge: PlatformUpdaterBridge = {
    currentVersion: "0.1.0",
    canInstall: true,
    getStatus: async () => currentStatus,
    onStatusChange: (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    checkForUpdates: async (): Promise<ManualUpdateCheckResult> => ({
      ok: true,
      currentVersion: "0.1.0",
      latestVersion: "0.1.0",
      available: false,
    }),
    getPreferences: async () => ({ automaticUpdates }),
    setAutomaticUpdates: async (enabled) => {
      automaticUpdates = enabled;
      return { automaticUpdates };
    },
    ...overrides,
  };

  return {
    bridge,
    emit(status: UpdateStatus) {
      currentStatus = status;
      for (const l of listeners) l(status);
    },
  };
}

describe("useUpdaterStore", () => {
  afterEach(() => {
    bindUpdaterBridge(null);
    useUpdaterStore.getState().reset();
  });

  it("syncs live status and preferences from the bound platform bridge", async () => {
    const mock = createMockBridge();
    const unbind = bindUpdaterBridge(mock.bridge);

    await Promise.resolve();
    assert.equal(useUpdaterStore.getState().currentVersion, "0.1.0");
    assert.equal(useUpdaterStore.getState().canInstall, true);
    assert.equal(useUpdaterStore.getState().preferencesReady, true);
    assert.equal(useUpdaterStore.getState().preferences.automaticUpdates, true);

    mock.emit({ state: "downloading", version: "0.2.0", percent: 42 });
    assert.deepEqual(useUpdaterStore.getState().status, {
      state: "downloading",
      version: "0.2.0",
      percent: 42,
    });

    await useUpdaterStore.getState().setAutomaticUpdates(false);
    assert.equal(useUpdaterStore.getState().preferences.automaticUpdates, false);

    unbind();
  });

  it("remembers dismissed version and resurfaces on downloaded or newer version", () => {
    const mock = createMockBridge();
    const unbind = bindUpdaterBridge(mock.bridge);

    mock.emit({ state: "available", version: "0.2.0", manualOnly: true });
    useUpdaterStore.getState().dismissNotification();
    assert.equal(useUpdaterStore.getState().dismissedVersion, "0.2.0");

    // Same version re-emitted stays dismissed.
    mock.emit({ state: "available", version: "0.2.0", manualOnly: true });
    assert.equal(useUpdaterStore.getState().dismissedVersion, "0.2.0");

    // Transitioning to downloaded resurfaces so the user sees Restart now.
    mock.emit({ state: "downloaded", version: "0.2.0" });
    assert.equal(useUpdaterStore.getState().dismissedVersion, null);

    // Dismissing downloaded 0.2.0 then seeing 0.3.0 resurfaces too.
    useUpdaterStore.getState().dismissNotification();
    assert.equal(useUpdaterStore.getState().dismissedVersion, "0.2.0");
    mock.emit({ state: "available", version: "0.3.0" });
    assert.equal(useUpdaterStore.getState().dismissedVersion, null);

    unbind();
  });
});
