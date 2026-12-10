import * as React from "react";

/** Which captain dialog is open: create a new one, or edit an existing captain. */
export type CaptainDialogState =
  | { open: false }
  | { open: true; mode: "create" }
  | { open: true; mode: "edit"; captainId: string };

let state: CaptainDialogState = { open: false };
const listeners = new Set<() => void>();

function emit(next: CaptainDialogState) {
  state = next;
  for (const l of listeners) l();
}

export function openNewCaptainDialog(): void {
  emit({ open: true, mode: "create" });
}

export function openEditCaptainDialog(captainId: string): void {
  emit({ open: true, mode: "edit", captainId });
}

export function closeCaptainDialog(): void {
  emit({ open: false });
}

export function useCaptainDialogState(): CaptainDialogState {
  return React.useSyncExternalStore(
    (cb) => {
      listeners.add(cb);
      return () => listeners.delete(cb);
    },
    () => state,
    () => state,
  );
}
