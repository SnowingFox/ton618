import * as React from "react";
import { useDriveStat, useRestoreDriveVersion } from "@ton618/core";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle, Skeleton, toast } from "@ton618/ui";
import { DriveVersionList } from "./drive-version-list";

/** Puts an older version back as the newest one, and says so. */
export function useRestoreVersion(captainId: string, path: string, onRestored?: () => void) {
  const restore = useRestoreDriveVersion();
  return {
    restoring: restore.isPending,
    restore: (version: number) => restore.mutate({ captainId, path, version }, {
      onSuccess: (entry) => { onRestored?.(); toast.success(`Restored v${version} as v${entry.version}`); },
      onError: (err) => toast.error(err.message || "Couldn't restore this version"),
    }),
  };
}

/** The versions of a file, from its row in the tree. */
export function DriveVersionsDialog({ captainId, path, canEdit, onClose }: { captainId: string; path: string; canEdit: boolean; onClose: () => void }): React.JSX.Element {
  const stat = useDriveStat(captainId, path);
  const { restore, restoring } = useRestoreVersion(captainId, path);
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="sm:max-w-[400px]">
        <DialogHeader>
          <DialogTitle className="truncate">{path.split("/").pop()}</DialogTitle>
          <DialogDescription className="sr-only">Versions of this file.</DialogDescription>
        </DialogHeader>
        {stat.isLoading ? (
          <div className="flex flex-col gap-2" aria-hidden="true"><Skeleton className="h-14 w-full" /><Skeleton className="h-14 w-full" /></div>
        ) : stat.error || !stat.data ? (
          <p className="text-caption text-muted-foreground-2">Couldn't load the versions. {stat.error?.message}</p>
        ) : (
          <DriveVersionList captainId={captainId} entry={stat.data.entry} versions={stat.data.versions} activeVersion={null} canEdit={canEdit} onRestoreVersion={restore} restoring={restoring} />
        )}
      </DialogContent>
    </Dialog>
  );
}
