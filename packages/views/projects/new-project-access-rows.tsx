import * as React from "react";
import { Globe, Lock, Monitor } from "lucide-react";
import { Button, DotGridLoader, Skeleton, cn } from "@ton618/ui";
import { GitFixButton } from "./git-fix-button";
import { ROW } from "./new-project-palette";
import type { FolderAccessView } from "./project-access-model";

/** "Access" and "Runs on" of a folder before it is added (TON-369), and why it is only the person's. */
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
  const AccessIcon = view.onlyYou ? Lock : Globe;
  return (
    <div data-slot="new-project-access">
      {[
        { label: "Access", value: view.access, Icon: AccessIcon, width: "w-28" },
        { label: "Runs on", value: view.runsOn, Icon: Monitor, width: "w-24" },
      ].map(({ label, value, Icon, width }) => (
        <div key={label} className={cn(ROW, "cursor-default")}>
          <Icon className="size-4 shrink-0 text-muted-foreground-2" />
          <span className="min-w-0 flex-1 truncate text-foreground">{label}</span>
          {value === undefined ? (
            <Skeleton className={cn("h-3", width)} />
          ) : (
            <span className="max-w-[60%] shrink-0 truncate text-caption text-muted-foreground-2">{value}</span>
          )}
        </div>
      ))}
      {view.reason && (
        <div role="status" className="flex flex-col items-start gap-2 pt-0.5 pr-3 pb-2 pl-10">
          <p className="min-w-0 text-caption break-words text-muted-foreground-1">{view.reason}</p>
          <span className="flex flex-wrap items-center gap-1">
            {view.fix && <GitFixButton fix={view.fix} address={address} keepPage onLeave={onLeave} />}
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
