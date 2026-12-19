import * as React from "react";
import { CheckCircle2, ChevronRight } from "lucide-react";
import type { IntegrationStatus } from "@galaxia/core";
import { cn, Skeleton } from "@galaxia/ui";
import { AppLink } from "../../navigation";
import { integrationStatusLabel } from "./integrations-model";

/** 40px rounded-square tile with a hairline border holding a monochrome mark. */
export function IntegrationIconTile({
  children,
  className,
}: {
  children: React.ReactNode;
  className?: string;
}): React.JSX.Element {
  return (
    <span
      aria-hidden="true"
      className={cn(
        "flex size-10 shrink-0 items-center justify-center rounded-[10px] border-[0.5px] border-border-2 bg-section text-foreground [&_svg]:size-5",
        className,
      )}
    >
      {children}
    </span>
  );
}

/**
 * Neutral status pill. Only "Connected" carries color, and only as a muted success icon and
 * text (no fill); every other state stays on the neutral palette.
 */
export function IntegrationStatusPill({
  status,
  className,
}: {
  status: IntegrationStatus | undefined;
  className?: string;
}): React.JSX.Element {
  const connected = status === "connected";
  return (
    <span
      className={cn(
        "inline-flex h-6 shrink-0 items-center gap-1 rounded-full border-[0.5px] px-2 text-micro font-medium whitespace-nowrap",
        connected
          ? "border-border-1 text-success"
          : status === "needs_reconnect"
            ? "border-border-2 bg-secondary text-foreground"
            : "border-border-1 text-muted-foreground-2",
        className,
      )}
    >
      {connected && <CheckCircle2 className="size-3" />}
      {integrationStatusLabel(status)}
    </span>
  );
}

export interface IntegrationRowProps {
  to: string;
  icon: React.ReactNode;
  title: string;
  description: string;
  status: IntegrationStatus | undefined;
  /** Short detail under the description (e.g. "@octocat · 2 accounts"). */
  detail?: string;
}

/** A full-width, linked row of the Integrations list. */
export function IntegrationRow({
  to,
  icon,
  title,
  description,
  status,
  detail,
}: IntegrationRowProps): React.JSX.Element {
  return (
    <AppLink
      to={to}
      data-slot="integration-row"
      className="flex min-h-16 items-center gap-3 px-4 py-3 transition-colors hover:bg-secondary focus-visible:bg-secondary focus-visible:outline-none"
    >
      <IntegrationIconTile>{icon}</IntegrationIconTile>
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="truncate text-label font-medium text-foreground">{title}</span>
        <span className="truncate text-caption text-muted-foreground-2">
          {description}
          {detail ? <span className="text-muted-foreground-3"> · {detail}</span> : null}
        </span>
      </div>
      <IntegrationStatusPill status={status} />
      <ChevronRight className="size-4 shrink-0 text-muted-foreground-3" />
    </AppLink>
  );
}

/** Same footprint as IntegrationRow while the statuses load. */
export function IntegrationRowSkeleton(): React.JSX.Element {
  return (
    <div className="flex min-h-16 items-center gap-3 px-4 py-3" aria-hidden="true">
      <Skeleton className="size-10 shrink-0 rounded-[10px]" />
      <div className="flex min-w-0 flex-1 flex-col gap-1.5">
        <Skeleton className="h-3.5 w-24 rounded-[3px]" />
        <Skeleton className="h-3 w-64 max-w-full rounded-[3px]" />
      </div>
      <Skeleton className="h-6 w-[92px] shrink-0 rounded-full" />
      <ChevronRight className="size-4 shrink-0 text-muted-foreground-3" />
    </div>
  );
}
