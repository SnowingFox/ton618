import * as React from "react";
import { useProjectLocalWork, type Project } from "@ton618/core";
import { Skeleton, Switch, cn } from "@ton618/ui";
import { hasDeviceFolder, localWorkView, type LocalWorkView } from "./local-work-model";

export interface LocalWorkOffer {
  /** For the create call: true only when the person switched it on for this project, and it can come along. */
  carryLocal: true | undefined;
  loading: boolean;
  view: LocalWorkView | null;
  on: boolean;
  setOn: (on: boolean) => void;
}

/** What a new cloud thread or workstream could bring from the person's device (TON-372). Off until they switch it on. */
export function useLocalWorkOffer(project: Project | null | undefined, onCloud: boolean): LocalWorkOffer {
  const asked = onCloud && hasDeviceFolder(project) ? project?.id : undefined;
  const query = useProjectLocalWork(asked);
  // The choice belongs to the project it was made for.
  const [chosen, setChosen] = React.useState<string>();
  const view = asked ? localWorkView(query.data, query.isError) : null;
  const on = Boolean(asked && view?.canBring && chosen === asked);
  return { carryLocal: on || undefined, loading: Boolean(asked) && query.isPending, view, on, setOn: (next) => setChosen(next ? asked : undefined) };
}

/** One row with a switch, or one line that says why there is nothing to bring. It keeps its height while the device is asked. */
export function LocalWorkRow({ offer, className }: { offer: LocalWorkOffer; className?: string }): React.JSX.Element | null {
  const id = React.useId();
  const { view, loading } = offer;
  if (!loading && !view) return null;
  return (
    <div data-slot="local-work" className={cn("flex min-h-9 min-w-0 items-center gap-3 text-caption", className)}>
      {loading || !view ? (
        <div aria-hidden="true" className="flex min-w-0 flex-1 flex-col gap-1.5">
          <Skeleton className="h-3 w-44 rounded-[3px]" />
          <Skeleton className="h-2.5 w-60 max-w-full rounded-[3px]" />
        </div>
      ) : (
        <>
          <div className="flex min-w-0 flex-1 flex-col">
            <span id={id} className={view.canBring ? "text-foreground" : "text-muted-foreground-2"}>{view.title}</span>
            {view.detail && <span id={`${id}-detail`} className="break-words text-micro text-muted-foreground-2">{view.detail}</span>}
          </div>
          {view.canBring && (
            <Switch
              size="sm"
              checked={offer.on}
              onCheckedChange={offer.setOn}
              aria-labelledby={id}
              aria-describedby={view.detail ? `${id}-detail` : undefined}
            />
          )}
        </>
      )}
    </div>
  );
}
