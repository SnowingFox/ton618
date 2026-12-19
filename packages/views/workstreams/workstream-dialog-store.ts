import * as React from "react";

/** The New Workstream dialog (TON-228): open or closed. */
let open = false;
const listeners = new Set<() => void>();

function emit(next: boolean) {
  open = next;
  for (const l of listeners) l();
}

export function openNewWorkstreamDialog(): void {
  emit(true);
}

export function closeNewWorkstreamDialog(): void {
  emit(false);
}

export function useNewWorkstreamDialogOpen(): boolean {
  return React.useSyncExternalStore(
    (cb) => {
      listeners.add(cb);
      return () => listeners.delete(cb);
    },
    () => open,
    () => open,
  );
}
