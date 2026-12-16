import type * as React from "react";
import { ChevronLeft } from "lucide-react";
import { AppLink } from "../navigation";

/** Phone top bars (Settings, Admin) sit under the status bar and keep a 44px row (TON-171). */
export const COMPACT_BAR = "pt-[env(safe-area-inset-top)] max-sm:box-content";

/** The back link in a phone top bar: chevron + muted label, foreground on hover. */
export function CompactBack({ to, label }: { to: string; label: string }): React.JSX.Element {
  return (
    <AppLink
      to={to}
      className="-ml-1 inline-flex h-9 items-center gap-0.5 rounded-[4px] pr-2 pl-0.5 text-label text-muted-foreground-1 transition-colors duration-100 hover:text-foreground active:bg-secondary"
    >
      <ChevronLeft className="size-4" />
      <span>{label}</span>
    </AppLink>
  );
}
