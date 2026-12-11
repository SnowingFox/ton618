import type * as React from "react";
import { Cloud } from "lucide-react";
import type { MachineSize, MachineView } from "@ton618/core";
import { DurationRoll, Skeleton, cn } from "@ton618/ui";
import { formatRelativeTimeAgo } from "../common/format";
import { resolveDisplayStatus, sleepCountdownMs } from "./machine-model";
import { LineStrut, MachineStatusDot, MachineStatusLabel } from "./machine-status";
import { describeCheckpointCell } from "./sandbox-model";

/**
 * The live timer slot of a sandbox: idle → "Sleeps in 1m 30s"; running → "Agent running";
 * asleep → when it was last active. Fixed width, tabular digits, so ticking never shifts the row.
 */
export function MachineTimer({
  machine,
  now,
  className,
}: {
  machine: MachineView;
  now: number;
  className?: string;
}): React.JSX.Element {
  const sleepsIn = sleepCountdownMs(machine, now);
  const status = resolveDisplayStatus(machine);

  let content: React.ReactNode;
  if (sleepsIn !== undefined) {
    content = (
      <>
        <span>Sleeps in</span>
        <DurationRoll ms={sleepsIn} align="end" />
      </>
    );
  } else if (status === "active") {
    content = <span>Agent running</span>;
  } else if (machine.optimistic) {
    content = <span>Just now</span>;
  } else {
    content = <span>{formatRelativeTimeAgo(machine.lastActiveAt) || "—"}</span>;
  }

  return (
    <span
      data-slot="machine-timer"
      className={cn(
        "inline-flex w-[172px] shrink-0 items-center justify-end gap-1 text-right text-micro text-muted-foreground-2 tabular-nums",
        className,
      )}
    >
      {content}
    </span>
  );
}

/**
 * One per-thread sandbox on the Machines overview: the thread it runs (title), project, size,
 * status with the live sleep countdown, and its last checkpoint. The whole row opens the
 * read-only detail sheet; there are no actions here.
 */
export function SandboxRow({
  machine,
  size,
  projectName,
  now,
  selected,
  onOpen,
}: {
  machine: MachineView;
  size?: MachineSize;
  projectName?: string;
  now: number;
  selected?: boolean;
  onOpen: () => void;
}): React.JSX.Element {
  const title = machine.threadTitle?.trim() || machine.name;
  const sizeLabel = size?.label ?? machine.size.charAt(0).toUpperCase() + machine.size.slice(1);

  return (
    <button
      type="button"
      data-slot="sandbox-row"
      data-selected={selected ? "true" : undefined}
      onClick={onOpen}
      disabled={machine.optimistic}
      className={cn(
        "flex w-full cursor-pointer items-center gap-3 px-4 py-3 text-left transition-colors outline-none focus-visible:bg-row-hover disabled:cursor-default",
        selected ? "bg-row-hover" : "hover:bg-row-hover",
      )}
    >
      <span className="flex size-8 shrink-0 items-center justify-center rounded-md bg-secondary text-muted-foreground-1">
        <Cloud className="size-4" />
      </span>
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="flex min-w-0 items-center gap-2">
          <span className="truncate text-label font-medium text-foreground" title={title}>
            {title}
          </span>
          <MachineStatusLabel machine={machine} className="max-sm:hidden" />
          <MachineStatusDot machine={machine} className="sm:hidden" />
        </span>
        <span className="flex min-w-0 items-center gap-1.5 text-micro text-muted-foreground-2">
          {projectName && (
            <>
              <span className="max-w-[40%] truncate">{projectName}</span>
              <span aria-hidden="true">·</span>
            </>
          )}
          <span className="shrink-0">{sizeLabel}</span>
          <span aria-hidden="true">·</span>
          <span className="truncate tabular-nums">
            {describeCheckpointCell(machine.checkpoint, now)}
          </span>
          {machine.error && (
            <>
              <span aria-hidden="true">·</span>
              <span className="truncate text-destructive" title={machine.error}>
                {machine.error}
              </span>
            </>
          )}
        </span>
      </span>

      <MachineTimer machine={machine} now={now} className="max-md:hidden" />
    </button>
  );
}

/** Same footprint as `SandboxRow` (icon, two text lines, timer). */
export function SandboxRowSkeleton(): React.JSX.Element {
  return (
    <div
      data-slot="sandbox-row-skeleton"
      aria-hidden="true"
      className="flex items-center gap-3 px-4 py-3"
    >
      <Skeleton className="size-8 shrink-0 rounded-md" />
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <div className="flex min-w-0 items-center gap-2">
          <LineStrut className="text-label" />
          <Skeleton className="h-3.5 w-40 rounded-[3px]" />
          <Skeleton className="h-3 w-14 rounded-[3px] max-sm:hidden" />
        </div>
        <div className="flex min-w-0 items-center">
          <LineStrut className="text-micro" />
          <Skeleton className="h-3 w-56 rounded-[3px]" />
        </div>
      </div>
      <Skeleton className="h-3 w-24 rounded-[3px] max-md:hidden" />
    </div>
  );
}
