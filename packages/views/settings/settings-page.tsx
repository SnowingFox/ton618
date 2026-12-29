import type * as React from "react";
import { cn } from "@ton618/ui";
import { SettingsPageHeader } from "./settings-page-header";

/** A page of Settings (TON-622): its title with the page's actions, then sections 40px apart. */
export function SettingsPage({
  title, actions, className, children,
}: {
  title: React.ReactNode;
  actions?: React.ReactNode;
  className?: string;
  children: React.ReactNode;
}): React.JSX.Element {
  return (
    <div data-slot="settings-page" className={cn("flex min-w-0 flex-col gap-6", className)}>
      <SettingsPageHeader title={title} actions={actions} />
      {/* The first card stands close to the title, a section with a title of its own keeps the full distance. */}
      <div className="flex min-w-0 flex-col gap-10 [&>[data-titled]:first-child]:mt-2">{children}</div>
    </div>
  );
}
