import type * as React from "react";
import { ChevronRight } from "lucide-react";
import { AppLink } from "../navigation";

/** A row that is a link to a page below this one. */
export function SettingsLinkRow({ to, title, description }: {
  to: string;
  title: React.ReactNode;
  description?: React.ReactNode;
}): React.JSX.Element {
  return (
    <AppLink
      to={to}
      data-slot="settings-link-row"
      className="flex min-h-16 items-center justify-between gap-6 px-4 py-3 text-label outline-none transition-colors duration-100 hover:bg-card-hover focus-visible:bg-card-hover motion-reduce:transition-none"
    >
      <span className="flex min-w-0 flex-col gap-0.5">
        <span className="font-medium text-foreground">{title}</span>
        {description && <span className="text-muted-foreground-2">{description}</span>}
      </span>
      <ChevronRight className="size-4 shrink-0 text-muted-foreground-3" strokeWidth={1.75} />
    </AppLink>
  );
}
