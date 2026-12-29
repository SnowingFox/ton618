import * as React from "react";
import { useApi, usePlatform, useShellStore } from "@ton618/core";
import { isServerAssetSrc, parseDriveFileHref } from "@ton618/ui";
import { getWorkspacePanelStore } from "../workspace-panel/workspace-panel-store";

/** What a click on a link, a file or a Drive path in a turn opens. */
export function useTurnLinks({ threadId, onOpenFile, onOpenDiff }: {
  threadId: string;
  onOpenFile?: (path: string, opts?: { isDir?: boolean }) => void;
  onOpenDiff?: (filePath?: string) => void;
}) {
  const platform = usePlatform();
  const api = useApi();
  const handleOpenDrivePath = React.useCallback(
    (drivePath: string) => {
      getWorkspacePanelStore().openDocument(threadId, "drive", drivePath, {}, { isBot: true });
      useShellStore.getState().setBotWorkspacePanelOpen(threadId, true);
    },
    [threadId],
  );
  const handleUrlClick = React.useCallback(
    (url: string) => {
      const driveRef = parseDriveFileHref(url);
      // Open unversioned same-captain Drive links inside the Drive panel; preserve pinned
      // historical revisions (`?v=N`), download links, and other captains' links by opening
      // the exact URL directly so `?v=N` is never dropped.
      if (driveRef && driveRef.captainId === threadId && driveRef.version === undefined && !driveRef.download) {
        handleOpenDrivePath(driveRef.path);
        return;
      }
      const resolved = isServerAssetSrc(url) ? `${api.baseUrl.replace(/\/+$/, "")}${url}` : url;
      void platform.openExternal(resolved);
    },
    [api.baseUrl, platform, threadId, handleOpenDrivePath],
  );
  const handleFileClick = React.useCallback(
    (path: string, opts?: { isDir?: boolean }) => {
      if (parseDriveFileHref(path) !== null || isServerAssetSrc(path)) handleUrlClick(path);
      else if (onOpenFile) onOpenFile(path, opts);
      else onOpenDiff?.(path);
    },
    [handleUrlClick, onOpenFile, onOpenDiff],
  );
  return { handleOpenDrivePath, handleUrlClick, handleFileClick };
}
