import type * as React from "react";

/**
 * Shared, restrained header for every settings pane (TON-171). The pane's top bar carries the
 * breadcrumb, so this is a quiet heading: 16px medium title, a muted caption, and small
 * ghost/outline actions on the right with a 6px gap.
 */
export function SettingsPageHeader({
  title,
  description,
  actions,
}: {
  title: React.ReactNode;
  description?: React.ReactNode;
  actions?: React.ReactNode;
}): React.JSX.Element {
  return (
    <div data-slot="settings-page-header" className="flex flex-wrap items-start justify-between gap-3">
      <div className="flex min-w-0 flex-col gap-1">
        <h2 className="text-title-sm font-medium tracking-[-0.01em] text-foreground">{title}</h2>
        {description && (
          <p className="text-caption text-muted-foreground-2">{description}</p>
        )}
      </div>
      {actions && <div className="flex shrink-0 items-center gap-1.5">{actions}</div>}
    </div>
  );
}

/** A neutral status dot (green online / grey otherwise / red error). */
export function StatusDot({
  tone,
  className = "",
}: {
  tone: "ok" | "off" | "error" | "busy";
  className?: string;
}): React.JSX.Element {
  const color =
    tone === "ok"
      ? "bg-success"
      : tone === "error"
        ? "bg-destructive"
        : tone === "busy"
          ? "animate-pulse bg-muted-foreground-2"
          : "bg-muted-foreground-3";
  return (
    <span
      aria-hidden="true"
      className={`inline-block size-1.5 shrink-0 rounded-full ${color} ${className}`}
    />
  );
}
