// Captain Drive (TON-222): shared, versioned, content-addressed artifacts owned by a captain
// (or workstream) and stored on the configured storage provider.

export type DriveEntryKind = "file" | "folder";
export type DriveScope = "captain" | "org" | "personal" | "project";

export interface DriveEntry {
  id: string;
  workspaceId: string;
  scope: DriveScope;
  captainId: string;
  path: string;
  parentPath: string;
  name: string;
  kind: DriveEntryKind;
  sha256?: string;
  sizeBytes: number;
  mimeType?: string;
  version: number;
  authorKind?: string;
  authorId?: string;
  authorName?: string;
  threadId?: string;
  url?: string;
  createdAt: string;
  updatedAt: string;
}

export interface DriveEntryVersion {
  id: string;
  entryId: string;
  workspaceId: string;
  captainId: string;
  version: number;
  sha256: string;
  sizeBytes: number;
  mimeType: string;
  authorKind?: string;
  authorId?: string;
  authorName?: string;
  threadId?: string;
  note?: string;
  url?: string;
  createdAt: string;
}

export interface DriveSummary {
  captainId: string;
  fileCount: number;
  folderCount: number;
  usedBytes: number;
  workspaceUsedBytes: number;
  quotaBytes: number;
  maxFileBytes: number;
  recent: DriveEntry[];
}

export interface DriveListParams {
  path?: string;
  recursive?: boolean;
  q?: string;
  limit?: number;
}

export interface DriveListResponse {
  captainId: string;
  path: string;
  entries: DriveEntry[];
  usedBytes: number;
  workspaceUsedBytes: number;
  quotaBytes: number;
  maxFileBytes: number;
}

export interface DriveStatResponse {
  entry: DriveEntry;
  versions: DriveEntryVersion[];
}

export interface DriveVersionsResponse {
  captainId: string;
  path: string;
  versions: DriveEntryVersion[];
}

export interface DriveUploadResponse {
  entry: DriveEntry;
  unchanged?: boolean;
}

export interface DriveDeleteResponse {
  deleted: number;
}

export interface UploadDriveFileInput {
  captainId: string;
  file: Blob | File;
  /** Target path inside the captain's Drive (e.g. "renders/home.png" or "renders/"). */
  path?: string;
  name?: string;
  mimeType?: string;
  note?: string;
  onProgress?: (fraction: number) => void;
  signal?: AbortSignal;
}

export interface MoveDriveEntryInput {
  captainId: string;
  from: string;
  to: string;
  overwrite?: boolean;
}

export interface RestoreDriveVersionInput {
  captainId: string;
  path: string;
  version: number;
}

export interface DeleteDriveEntryInput {
  captainId: string;
  path: string;
  recursive?: boolean;
}

/** Build the canonical `/api/drive/<captainId>/files/<path>` URL (optionally pinned to a version or download). */
export function buildDriveFilePath(
  captainId: string,
  filePath: string,
  options?: { version?: number; download?: boolean },
): string {
  const segs = filePath
    .replace(/\\/g, "/")
    .split("/")
    .filter((s) => s.length > 0)
    .map((s) => encodeURIComponent(s));
  const base = `/api/drive/${encodeURIComponent(captainId)}/files/${segs.join("/")}`;
  const params = new URLSearchParams();
  if (options?.version && options.version > 0) {
    params.set("v", String(options.version));
  }
  if (options?.download) {
    params.set("download", "1");
  }
  const qs = params.toString();
  return qs ? `${base}?${qs}` : base;
}
