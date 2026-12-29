import type * as React from "react";
import { cn, useSettingsLook } from "@ton618/ui";

/**
 * The title of a page. In Settings (TON-622) it is the page's only header: 22px, with the page's
 * actions on the right and no sentence below. In Admin and in panels a top bar carries the
 * breadcrumb, so there it is a quiet 16px heading with a muted caption (TON-171).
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
  const page = useSettingsLook() === "page";
  const Title = page ? "h1" : "h2";
  return (
    <div
      data-slot="settings-page-header"
      className={cn("flex flex-wrap justify-between gap-3", page ? "min-h-7 items-center" : "items-start")}
    >
      <div className="flex min-w-0 flex-col gap-1">
        <Title
          className={cn("font-medium text-foreground", page ? "text-[22px]/7 tracking-[-0.015em]" : "text-title-sm tracking-[-0.01em]")}
        >
          {title}
        </Title>
        {description && !page && (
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
