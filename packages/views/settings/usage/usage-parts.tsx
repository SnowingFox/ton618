import type * as React from "react";
import { cn } from "@ton618/ui";

/** A titled card, for Billing and the operator's pages. */
export function UsageCard({
  title,
  aside,
  className,
  children,
}: {
  title: React.ReactNode;
  aside?: React.ReactNode;
  className?: string;
  children: React.ReactNode;
}): React.JSX.Element {
  return (
    <section
      className={cn(
        "flex min-w-0 flex-col gap-3 rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card p-4 shadow-card",
        className,
      )}
    >
      <div className="flex min-h-5 items-center justify-between gap-3">
        <h3 className="text-label font-medium text-foreground">{title}</h3>
        {aside && (
          <div className="min-w-0 truncate text-caption text-muted-foreground-2 tabular-nums">
            {aside}
          </div>
        )}
      </div>
      {children}
    </section>
  );
}
