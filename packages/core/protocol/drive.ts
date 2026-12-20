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
  /** Direct child entry count (set on folders by Drive listing endpoints). */
  itemCount?: number;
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

const DRIVE_CONTROL_CHAR_RE = /[\x00-\x1f\x7f]/;

/**
 * Validate a Drive `captainId` as a single safe URL path segment (rejecting empty values,
 * dot segments `.` / `..`, slashes, backslashes, query/fragment delimiters, and control chars).
 */
export function validateDriveCaptainId(captainId: string): string {
  const trimmed = captainId.trim();
  if (
    !trimmed ||
    trimmed === "." ||
    trimmed === ".." ||
    trimmed.includes("/") ||
    trimmed.includes("\\") ||
    trimmed.includes("?") ||
    trimmed.includes("#") ||
    DRIVE_CONTROL_CHAR_RE.test(trimmed)
  ) {
    throw new Error(`Invalid Drive captainId: "${captainId}"`);
  }
  return trimmed;
}

/**
 * Validate and split a Drive relative path into safe segments.
 * Rejects empty segments, `.`, `..`, backslashes, NUL bytes, and control characters so
 * client-constructed Drive URLs can never traverse outside `/api/drive/<captainId>/files/`.
 */
export function validateDrivePathSegments(
  filePath: string,
  options?: { allowEmpty?: boolean },
): string[] {
  const raw = filePath.trim();
  if (raw.includes("\0") || raw.includes("\\") || DRIVE_CONTROL_CHAR_RE.test(raw)) {
    throw new Error(`Invalid Drive path: "${filePath}"`);
  }
  const stripped = raw.replace(/^\/+|\/+$/g, "");
  if (!stripped) {
    if (options?.allowEmpty) return [];
    throw new Error(`Invalid Drive path: "${filePath}"`);
  }
  const rawSegments = stripped.split("/");
  const segments: string[] = [];
  for (const rawSeg of rawSegments) {
    const seg = rawSeg.trim();
    if (!seg || seg === "." || seg === "..") {
      throw new Error(`Invalid Drive path segment "${rawSeg}" in "${filePath}"`);
    }
    segments.push(seg);
  }
  return segments;
}

/** Build the canonical `/api/drive/<captainId>/files/<path>` URL (optionally pinned to a version, digest, or download). */
export function buildDriveFilePath(
  captainId: string,
  filePath: string,
  options?: { version?: number; sha?: string; download?: boolean },
): string {
  const safeCaptainId = validateDriveCaptainId(captainId);
  const segs = validateDrivePathSegments(filePath).map((s) => encodeURIComponent(s));
  const base = `/api/drive/${encodeURIComponent(safeCaptainId)}/files/${segs.join("/")}`;
  const params = new URLSearchParams();
  if (options?.version && options.version > 0) {
    params.set("v", String(options.version));
  }
  if (options?.sha?.trim()) {
    params.set("sha", options.sha.trim().toLowerCase());
  }
  if (options?.download) {
    params.set("download", "1");
  }
  const qs = params.toString();
  return qs ? `${base}?${qs}` : base;
}
