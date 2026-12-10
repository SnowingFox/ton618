import type * as React from "react";

/** Shared, restrained page header for every settings pane. */
export function SettingsPageHeader({
  title,
  description,
  actions,
}: {
  title: string;
  description?: React.ReactNode;
  actions?: React.ReactNode;
}): React.JSX.Element {
  return (
    <div className="flex flex-wrap items-start justify-between gap-3">
      <div className="flex min-w-0 flex-col gap-1">
        <h1 className="text-title font-semibold tracking-[-0.02em] text-foreground">
          {title}
        </h1>
        {description && (
          <p className="text-caption text-muted-foreground-2">{description}</p>
        )}
      </div>
      {actions && <div className="flex shrink-0 items-center gap-2">{actions}</div>}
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
