import * as React from "react";
import { useProjectLocalWork, type Project } from "@ton618/core";
import { Skeleton, Switch, cn } from "@ton618/ui";
import { hasDeviceFolder, localWorkView, type LocalWorkView } from "./local-work-model";

export interface LocalWorkOffer {
  /** For the create call: empty unless the person switched it on for exactly this work, and it can come along. */
  input: { carryLocal?: true; localWorkSource?: string };
  loading: boolean;
  view: LocalWorkView | null;
  on: boolean;
  setOn: (on: boolean) => void;
}

/** What a new cloud thread or workstream could bring from the person's device (TON-372). Off until they switch it on. */
export function useLocalWorkOffer(project: Project | null | undefined, onCloud: boolean): LocalWorkOffer {
  const asked = onCloud && project && hasDeviceFolder(project) ? project : undefined;
  const query = useProjectLocalWork(asked);
  // The choice belongs to the work it was made for: another project, folder, device or Git address is another source.
  const [chosen, setChosen] = React.useState<string>();
  const view = asked ? localWorkView(query.data, query.isError) : null;
  const source = asked && view?.canBring ? query.data?.source : undefined;
  // Any change ends it, also when the person comes back to the same work later: they choose again.
  if (chosen !== undefined && chosen !== source) setChosen(undefined);
  const on = Boolean(source && chosen === source);
  const input = React.useMemo(() => (on ? { carryLocal: true as const, localWorkSource: source } : {}), [on, source]);
  return { input, loading: Boolean(asked) && query.isPending, view, on, setOn: (next) => setChosen(next ? source : undefined) };
}

// A title and two small lines: the row is as high before the answer as after it, whatever the answer is.
const LINES = "h-[calc(1lh+2rem)] justify-center";

/** One row with a switch, or why there is nothing to bring. */
export function LocalWorkRow({ offer, className }: { offer: LocalWorkOffer; className?: string }): React.JSX.Element | null {
  const id = React.useId();
  const { view, loading } = offer;
  if (!loading && !view) return null;
  return (
    <div data-slot="local-work" className={cn("flex min-w-0 items-center gap-3 text-caption", className)}>
      {loading || !view ? (
        <div aria-hidden="true" className={cn("flex min-w-0 flex-1 flex-col gap-1.5", LINES)}>
          <Skeleton className="h-3 w-44 rounded-[3px]" />
          <Skeleton className="h-2.5 w-60 max-w-full rounded-[3px]" />
        </div>
      ) : (
        <>
          <div className={cn("flex min-w-0 flex-1 flex-col", LINES)}>
            <span id={id} title={view.title} className={cn("truncate", view.canBring ? "text-foreground" : "text-muted-foreground-2")}>{view.title}</span>
            {view.detail && (
              <span id={`${id}-detail`} title={view.detail} className={cn("text-micro leading-4 text-muted-foreground-2", view.stays ? "truncate" : "line-clamp-2 break-words")}>
                {view.detail}
              </span>
            )}
            {view.stays && <span id={`${id}-stays`} title={view.stays} className="truncate text-micro leading-4 text-muted-foreground-2">{view.stays}</span>}
          </div>
          {(view.canBring || view.locked) && (
            <Switch
              size="sm"
              checked={offer.on}
              disabled={view.locked}
              onCheckedChange={offer.setOn}
              aria-labelledby={id}
              aria-describedby={[view.detail && `${id}-detail`, view.stays && `${id}-stays`].filter(Boolean).join(" ") || undefined}
            />
          )}
        </>
      )}
    </div>
  );
}
