import * as React from "react";
import { SetupState, type SetupStateKind } from "@ton618/ui";

export type ConnectionStatusTone =
  | "connected"
  | "found"
  | "disconnected"
  | "muted"
  | "busy"
  | "error";

const TONE_TO_STATE: Record<ConnectionStatusTone, SetupStateKind> = {
  connected: "connected",
  found: "found",
  disconnected: "off",
  muted: "signed_out",
  busy: "detecting",
  error: "error",
};

/**
 * A connection's state, in the shared setup-state language (TON-146 R2): dot + short label,
 * no tinted pill. Kept as a wrapper so every caller moved at once.
 */
export function ConnectionStatusPill({
  tone,
  label,
  className,
}: {
  tone: ConnectionStatusTone;
  label: string;
  /** Kept for callers; sizing comes from SetupState. */
  className?: string;
}): React.JSX.Element {
  void className;
  return (
    <SetupState
      state={TONE_TO_STATE[tone]}
      label={label}
      size="micro"
      className="shrink-0"
    />
  );
}
