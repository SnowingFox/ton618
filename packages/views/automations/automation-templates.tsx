import type * as React from "react";
import { CalendarClock } from "lucide-react";
import { AppLink } from "../navigation";
import type { AutomationTemplate } from "./automations-list-model";

export function TemplateRow({ t }: { t: AutomationTemplate }): React.JSX.Element {
  return (
    <AppLink
      to={`/automations/new?template=${t.id}`}
      title={t.description}
      className="flex h-11 min-w-0 items-center gap-2.5 rounded-[6px] px-3 transition-colors duration-100 hover:bg-secondary"
      data-slot="automation-template"
      data-template={t.id}
    >
      <CalendarClock aria-hidden className="size-4 shrink-0 text-muted-foreground-2" strokeWidth={1.75} />
      <span className="min-w-0 truncate text-body font-medium text-foreground">{t.name}</span>
    </AppLink>
  );
}
