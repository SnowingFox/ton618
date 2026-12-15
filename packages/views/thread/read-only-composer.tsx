import * as React from "react";
import { Eye } from "lucide-react";

export interface ReadOnlyComposerProps {
  /** Who to ask for edit access (the thread owner's name); omitted when unknown. */
  ownerName?: string;
  /** The thread is a captain (bot) rather than a plain thread. */
  isCaptain?: boolean;
}

/**
 * The composer of a thread the caller can view but not change (TON-116): one quiet line in the
 * composer's place, no input, no send/steer/cancel, no model or permission pickers. Same card
 * surface and hairline as the composer so the dock keeps its look.
 */
export function ReadOnlyComposer({ ownerName, isCaptain }: ReadOnlyComposerProps): React.JSX.Element {
  const owner = ownerName?.trim();
  return (
    <div
      data-slot="read-only-composer"
      role="status"
      className="flex h-11 items-center gap-2 rounded-[var(--radius-card)] border-[0.5px] border-border-2 bg-[var(--composer-surface,var(--card))] px-3.5 text-caption max-sm:rounded-2xl"
    >
      <Eye className="size-3.5 shrink-0 text-muted-foreground-2" aria-hidden="true" />
      <span className="shrink-0 text-foreground">View only</span>
      <span className="min-w-0 truncate text-muted-foreground-3">
        {owner ? `Ask ${owner} for edit access` : `Ask the ${isCaptain ? "captain's" : "thread's"} owner for edit access`}
      </span>
    </div>
  );
}
