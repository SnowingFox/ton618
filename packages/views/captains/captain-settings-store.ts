import * as React from "react";

/** Panes of the Captain settings modal, in display order. */
export const CAPTAIN_SETTINGS_PANES = ["general", "instructions", "sharing", "lark", "environment"] as const;
export type CaptainSettingsPane = (typeof CAPTAIN_SETTINGS_PANES)[number];

export function isCaptainSettingsPane(v: unknown): v is CaptainSettingsPane {
  return typeof v === "string" && (CAPTAIN_SETTINGS_PANES as readonly string[]).includes(v);
}

export type CaptainSettingsState =
  | { open: false }
  | { open: true; captainId: string; pane: CaptainSettingsPane };

let state: CaptainSettingsState = { open: false };
const listeners = new Set<() => void>();

function emit(next: CaptainSettingsState) {
  state = next;
  for (const l of listeners) l();
}

/** Open a captain's settings, on `pane` (default General). */
export function openCaptainSettings(captainId: string, pane: CaptainSettingsPane = "general"): void {
  emit({ open: true, captainId, pane });
}

export function setCaptainSettingsPane(pane: CaptainSettingsPane): void {
  if (state.open) emit({ ...state, pane });
}

export function closeCaptainSettings(): void {
  emit({ open: false });
}

export function useCaptainSettingsState(): CaptainSettingsState {
  return React.useSyncExternalStore(
    (cb) => {
      listeners.add(cb);
      return () => listeners.delete(cb);
    },
    () => state,
    () => state,
  );
}
