import * as React from "react";
import type { CloudSandbox } from "@ton618/core";
import { PropertyChip } from "@ton618/ui";
import { formatUntil } from "./cloud-model";

/** A running sandbox with a date (its work isn't saved, or it can't be paused): when it is deleted, and why it runs on. */
export function KeptChips({ sandbox: sb, now }: { sandbox: CloudSandbox; now: number }): React.JSX.Element | null {
  if (sb.display !== "running") return null;
  return (
    <>
      {sb.keepUntil && (
        <PropertyChip>
          <span className="text-muted-foreground-2">Deleted</span>
          <span className="tabular-nums" title={new Date(Date.parse(sb.keepUntil)).toLocaleString()}>
            {formatUntil(sb.keepUntil, now)}
          </span>
        </PropertyChip>
      )}
      {sb.pauseError && (
        <PropertyChip>
          <span title={sb.pauseError}>Can't be paused</span>
        </PropertyChip>
      )}
    </>
  );
}
