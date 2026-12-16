import * as React from "react";

/** Panes of the Captain settings modal, in display order. */
export const CAPTAIN_SETTINGS_PANES = [
  "general",
  "instructions",
  "sharing",
  "integrations",
  "automations",
  "environment",
] as const;
export type CaptainSettingsPane = (typeof CAPTAIN_SETTINGS_PANES)[number];

/** Pane ids that older links and callers still use ("lark" became a section of Integrations). */
export type LegacyCaptainSettingsPane = "lark";

export function isCaptainSettingsPane(v: unknown): v is CaptainSettingsPane {
  return typeof v === "string" && (CAPTAIN_SETTINGS_PANES as readonly string[]).includes(v);
}

/** Maps legacy pane ids onto the current panes (`lark` → `integrations`); unknown → general. */
export function normalizeCaptainSettingsPane(
  v: CaptainSettingsPane | LegacyCaptainSettingsPane | string | undefined,
): CaptainSettingsPane {
  if (v === "lark") return "integrations";
  return isCaptainSettingsPane(v) ? v : "general";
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
export function openCaptainSettings(
  captainId: string,
  pane: CaptainSettingsPane | LegacyCaptainSettingsPane = "general",
): void {
  emit({ open: true, captainId, pane: normalizeCaptainSettingsPane(pane) });
}

export function setCaptainSettingsPane(pane: CaptainSettingsPane | LegacyCaptainSettingsPane): void {
  if (state.open) emit({ ...state, pane: normalizeCaptainSettingsPane(pane) });
}

/** Current state, for tests and non-React callers. */
export function getCaptainSettingsState(): CaptainSettingsState {
  return state;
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
