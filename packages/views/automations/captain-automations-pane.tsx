import * as React from "react";
import { CalendarClock, Plus } from "lucide-react";
import { useAutomations, type Automation } from "@ton618/core";
import {
  Button, CARD_CLASS, CardEmpty, SectionLabel, Skeleton, cn } from "@ton618/ui";
import { AppLink } from "../navigation";
import { automationStateLabel, formatUntil } from "./automation-model";
import { NewAutomationDialog } from "./new-automation-dialog";

function PaneRow({ a }: { a: Automation }): React.JSX.Element {
  return (
    <AppLink
      to={`/automations/${a.id}`}
      className="flex items-center gap-3 px-4 py-3 transition-colors duration-100 hover:bg-card-hover"
      data-slot="captain-automation-row"
    >
      <CalendarClock className="size-(--icon-sm) shrink-0 text-muted-foreground-2" aria-hidden />
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="truncate text-label font-medium text-foreground">{a.name}</span>
        <span className="truncate text-caption text-muted-foreground-2">{a.whenSummary || "On demand"}</span>
      </span>
      <span className="shrink-0 text-caption text-muted-foreground-2 tabular-nums">
        {a.enabled && a.nextRunAt ? formatUntil(a.nextRunAt) : automationStateLabel(a)}
      </span>
    </AppLink>
  );
}

/**
 * The Automations pane of captain settings (TON-170 owns the modal shell, header, scroll and
 * padding; this is the body): runs that report to this captain.
 */
export function CaptainAutomationsPane({ captainId, canEdit = true }: { captainId: string; canEdit?: boolean }): React.JSX.Element {
  const query = useAutomations({ captainId });
  const [creating, setCreating] = React.useState(false);
  const list = query.data ?? [];
  return (
    <section className="flex flex-col gap-2" data-slot="captain-automations-pane">
      <SectionLabel
        action={
          canEdit ? (
            <Button variant="ghost" type="button" className="inline-flex items-center gap-1" onClick={() => setCreating(true)} data-slot="captain-automation-new">
              <Plus className="size-(--icon-sm)" aria-hidden />
              New automation
            </Button>
          ) : undefined
        }
      >
        Automations
      </SectionLabel>
      <div className={cn(CARD_CLASS, "divide-y-[0.5px] divide-border-1 overflow-hidden")}>
        {query.isLoading ? (
          [0, 1].map((i) => (
            <div key={i} className="flex items-center gap-3 px-4 py-3" aria-hidden>
              <Skeleton className="size-3.5" />
              <div className="flex flex-1 flex-col gap-1.5">
                <Skeleton className="h-3.5 w-40" />
                <Skeleton className="h-3 w-56" />
              </div>
            </div>
          ))
        ) : list.length === 0 ? (
          <CardEmpty>No automations yet</CardEmpty>
        ) : (
          list.map((a) => <PaneRow key={a.id} a={a} />)
        )}
      </div>
      <p className="px-0.5 text-caption text-muted-foreground-3">Scheduled runs wake this captain with their instructions.</p>
      <NewAutomationDialog open={creating} onOpenChange={setCreating} captainId={captainId} />
    </section>
  );
}
