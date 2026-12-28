import * as React from "react";
import { FileCode2, RefreshCw } from "lucide-react";
import { ADMIN_ONLY_HINT, useSyncEnvironmentRepo } from "@ton618/core";
import { Button, cn } from "@ton618/ui";
import { projectNotices } from "./project-notices";

/** Above an environment whose repository has a setup file: what the file owns, and a button to read it again. */
export function SetupFileBanner({ environmentId, isAdmin }: { environmentId: string; isAdmin: boolean }): React.JSX.Element {
  const sync = useSyncEnvironmentRepo();
  return (
    <div className="flex flex-wrap items-center gap-3 rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card px-4 py-3 shadow-card">
      <FileCode2 className="size-4 shrink-0 text-muted-foreground-2" />
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="text-label font-medium text-foreground">
          Synced from <code className="font-mono">.ton618/setup.json</code>
        </span>
        <span className="text-caption text-muted-foreground-2">
          Scripts, startup tasks and commands from this file are read-only here. Edit the file on the default branch, then sync.
          {!isAdmin && <span className="text-muted-foreground-3"> {ADMIN_ONLY_HINT}.</span>}
        </span>
      </div>
      <Button
        size="sm"
        variant="outline"
        hidden={!isAdmin}
        disabled={!isAdmin || sync.isPending}
        onClick={() => {
          const notice = projectNotices();
          sync.mutate(environmentId, { onSuccess: (next) => notice.success(`Synced version ${next.currentVersion}`), onError: notice.failed });
        }}
      >
        <RefreshCw className={cn("size-3.5", sync.isPending && "animate-spin")} />
        <span>Sync from repo</span>
      </Button>
    </div>
  );
}
