import * as React from "react";
import { isCaptainRefusal, useDriveFolders } from "@ton618/core";
import type { FolderListing } from "../files/tree-rows-model";
import { OWNER_UPLOADS_DIR, withOwnerUploadsFolder } from "./drive-model";

/** What the open folders of a Drive hold, and the read of its top. */
export function useDriveListings(captainId: string, open: ReadonlySet<string>, enabled = true) {
  const paths = React.useMemo(() => ["", ...open], [open]);
  const reads = useDriveFolders(captainId, paths, { enabled });
  const listings = new Map<string, FolderListing>();
  paths.forEach((path, i) => {
    const { data, error, refetch } = reads[i]!;
    // Nothing was put into "Owner uploads" yet: the server has no such folder.
    const missing = path === OWNER_UPLOADS_DIR && (error as { status?: number } | null)?.status === 404 && !isCaptainRefusal(error);
    const entries = missing ? [] : error ? undefined : path || !data ? data?.entries : withOwnerUploadsFolder(data.entries, captainId);
    listings.set(path, { entries, error, retry: () => void refetch() });
  });
  return { listings, root: reads[0]! };
}

