import * as React from "react";
import { Skeleton } from "@ton618/ui";
import { driveQuotaRatio, formatDriveBytes, formatDriveFooterSummary, shouldShowDriveQuotaBar } from "./drive-model";
import type { DriveUploadState } from "./use-drive-uploads";

/** One quiet line: the upload that runs, else what is used. The bar shows from half of the limit on. */
export function DriveQuotaFooter({ loading, loaded, upload, usedBytes, workspaceUsedBytes, quotaBytes }: {
  loading: boolean;
  loaded: boolean;
  upload?: DriveUploadState | null;
  usedBytes: number;
  workspaceUsedBytes: number;
  quotaBytes: number;
}): React.JSX.Element {
  const quota = shouldShowDriveQuotaBar(workspaceUsedBytes, quotaBytes, usedBytes) ? Math.round(driveQuotaRatio(Math.max(workspaceUsedBytes, usedBytes), quotaBytes) * 100) : null;
  const bar = upload ? upload.percent : quota;
  const total = quotaBytes > 0 && workspaceUsedBytes > usedBytes ? `Workspace total: ${formatDriveBytes(workspaceUsedBytes)} / ${formatDriveBytes(quotaBytes)}` : undefined;
  return (
    <div data-slot="drive-quota-footer" className="flex h-8 shrink-0 items-center gap-2.5 border-t-[0.5px] border-border-1 px-4 text-[11.5px] text-muted-foreground-3 tabular-nums">
      {upload ? (
        <span role="status" className="flex min-w-0 max-w-[70%] gap-1.5 text-muted-foreground-1">
          <span className="truncate">Uploading {upload.name}</span>
          {upload.waiting > 0 && <span className="shrink-0 text-muted-foreground-3">+{upload.waiting}</span>}
        </span>
      ) : loading ? <Skeleton className="h-2.5 w-36 rounded-[3px]" /> : loaded && <span className="shrink-0" title={total}>{formatDriveFooterSummary(usedBytes, quotaBytes)}</span>}
      {bar !== null && (loaded || upload) && (
        <span data-slot={upload ? "drive-upload-bar" : "drive-quota-bar"} className="h-1 flex-1 overflow-hidden rounded-full bg-secondary">
          <span className="block h-full rounded-full bg-foreground/35 transition-[width] duration-200 ease-out motion-reduce:transition-none" style={{ width: `${bar}%` }} />
        </span>
      )}
    </div>
  );
}
