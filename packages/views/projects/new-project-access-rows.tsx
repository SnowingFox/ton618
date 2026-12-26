import * as React from "react";
import { Monitor } from "lucide-react";
import { Button, DotGridLoader, Skeleton, cn } from "@ton618/ui";
import { GitFixButton } from "./git-fix-button";
import { ROW } from "./new-project-palette";
import type { FolderAccessView } from "./project-access-model";

/** Where a folder would run before it is added (TON-369), and what stands in the way of more. */
export function NewProjectAccessRows({
  view,
  address,
  checking,
  onRecheck,
  onLeaveOut,
  onLeave,
}: {
  view: FolderAccessView;
  /** The folder's remote, for the action on its Git host. */
  address?: string;
  checking: boolean;
  onRecheck: () => void;
  /** Goes on without the folder that is the reason. */
  onLeaveOut: (folder: string) => void;
  /** The action goes to another page of the app. */
  onLeave: () => void;
}): React.JSX.Element {
  return (
    <div data-slot="new-project-access">
      <div className={cn(ROW, "cursor-default")}>
        <Monitor className="size-4 shrink-0 text-muted-foreground-2" />
        <span className="min-w-0 flex-1 truncate text-foreground">Runs on</span>
        {view.runsOn === undefined ? (
          <Skeleton className="h-3 w-24" />
        ) : (
          <span className="max-w-[60%] shrink-0 truncate text-caption text-muted-foreground-2">{view.runsOn}</span>
        )}
      </div>
      {view.reason && (
        <div role="status" className="flex flex-col items-start gap-2 pt-0.5 pr-3 pb-2 pl-10">
          <p className="min-w-0 text-caption break-words text-muted-foreground-1">{view.reason}</p>
          <span className="flex flex-wrap items-center gap-1">
            {view.fix && <GitFixButton fix={view.fix} button={view.fixButton} address={address} keepPage onLeave={onLeave} />}
            {view.leaveOut && (
              <Button type="button" variant="outline" size="xs" onClick={() => onLeaveOut(view.leaveOut!)}>
                Leave it out
              </Button>
            )}
            {view.canRecheck && (
              <Button type="button" variant="ghost" size="xs" className={view.fix || view.leaveOut ? undefined : "-ml-2"} disabled={checking} onClick={onRecheck}>
                {checking && <DotGridLoader size={8} label="Checking" />}
                Check again
              </Button>
            )}
          </span>
        </div>
      )}
    </div>
  );
}
