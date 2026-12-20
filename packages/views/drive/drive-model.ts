import type { DriveEntry } from "@ton618/core";

export type DriveFileCategory =
  | "folder"
  | "image"
  | "markdown"
  | "pdf"
  | "text"
  | "binary";

export interface DriveBreadcrumb {
  label: string;
  path: string;
}

const IMAGE_EXTS = new Set(["png", "jpg", "jpeg", "gif", "webp", "avif", "bmp", "ico", "svg"]);
const MARKDOWN_EXTS = new Set(["md", "markdown", "mdx"]);
const TEXT_EXTS = new Set([
  "txt",
  "log",
  "json",
  "jsonl",
  "csv",
  "tsv",
  "yaml",
  "yml",
  "toml",
  "xml",
  "html",
  "htm",
  "css",
  "js",
  "mjs",
  "cjs",
  "jsx",
  "ts",
  "tsx",
  "go",
  "py",
  "rs",
  "rb",
  "java",
  "kt",
  "swift",
  "c",
  "cc",
  "cpp",
  "h",
  "hpp",
  "sh",
  "bash",
  "zsh",
  "sql",
  "diff",
  "patch",
  "env",
  "ini",
  "conf",
]);

/** Max text bytes loaded into the inline preview pane before falling back to download. */
export const MAX_DRIVE_TEXT_PREVIEW_BYTES = 512 * 1024;

export function driveFileExt(nameOrPath: string): string {
  const clean = nameOrPath.trim().toLowerCase();
  const slash = clean.lastIndexOf("/");
  const base = slash >= 0 ? clean.slice(slash + 1) : clean;
  const dot = base.lastIndexOf(".");
  if (dot <= 0 || dot === base.length - 1) return "";
  return base.slice(dot + 1);
}

export function classifyDriveEntry(
  entry: Pick<DriveEntry, "kind" | "name" | "path" | "mimeType">,
): DriveFileCategory {
  if (entry.kind === "folder") return "folder";
  const ext = driveFileExt(entry.name || entry.path);
  const mime = (entry.mimeType || "").toLowerCase();
  if (IMAGE_EXTS.has(ext) || mime.startsWith("image/")) return "image";
  if (MARKDOWN_EXTS.has(ext) || mime === "text/markdown") return "markdown";
  if (ext === "pdf" || mime === "application/pdf") return "pdf";
  if (
    TEXT_EXTS.has(ext) ||
    mime.startsWith("text/") ||
    mime === "application/json" ||
    mime === "application/x-ndjson" ||
    mime === "application/yaml" ||
    mime === "application/toml" ||
    mime === "application/xml" ||
    mime === "application/sql"
  ) {
    return "text";
  }
  return "binary";
}

export function driveExtensionBadge(nameOrPath: string): string {
  const ext = driveFileExt(nameOrPath);
  if (!ext) return "FILE";
  return ext.slice(0, 5).toUpperCase();
}

export function driveCodeLanguage(nameOrPath: string): string {
  const ext = driveFileExt(nameOrPath);
  switch (ext) {
    case "ts":
    case "tsx":
      return "typescript";
    case "js":
    case "mjs":
    case "cjs":
    case "jsx":
      return "javascript";
    case "py":
      return "python";
    case "rs":
      return "rust";
    case "sh":
    case "bash":
    case "zsh":
      return "bash";
    case "yml":
      return "yaml";
    case "md":
    case "markdown":
    case "mdx":
      return "markdown";
    default:
      return ext || "text";
  }
}

export function formatDriveBytes(bytes: number | undefined | null): string {
  if (!bytes || !Number.isFinite(bytes) || bytes <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let value = bytes;
  let idx = 0;
  while (value >= 1024 && idx < units.length - 1) {
    value /= 1024;
    idx += 1;
  }
  if (idx === 0) return `${Math.round(value)} B`;
  const decimals = value >= 100 || Math.abs(value - Math.round(value)) < 0.05 ? 0 : 1;
  return `${value.toFixed(decimals)} ${units[idx]}`;
}

export function driveQuotaRatio(usedBytes: number, quotaBytes: number): number {
  if (!quotaBytes || quotaBytes <= 0 || !usedBytes || usedBytes <= 0) return 0;
  return Math.max(0, Math.min(1, usedBytes / quotaBytes));
}

/** Drive tab footer hides the quota bar until workspace usage passes 50% (UI-REVIEW B). */
export const DRIVE_QUOTA_BAR_THRESHOLD = 0.5;

export function shouldShowDriveQuotaBar(
  workspaceUsedBytes: number,
  quotaBytes: number,
  usedBytes = 0,
): boolean {
  if (!quotaBytes || quotaBytes <= 0) return false;
  return driveQuotaRatio(Math.max(workspaceUsedBytes, usedBytes), quotaBytes) > DRIVE_QUOTA_BAR_THRESHOLD;
}

/** One quiet Drive footer line: "143 KB used · 2 GB limit" (or "143 KB used" when uncapped). */
export function formatDriveFooterSummary(usedBytes: number, quotaBytes: number): string {
  const used = formatDriveBytes(usedBytes);
  if (!quotaBytes || quotaBytes <= 0) return `${used} used`;
  return `${used} used · ${formatDriveBytes(quotaBytes)} limit`;
}

/** Separate folders from files while preserving order (folders render as compact rows above the file grid). */
export function partitionDriveEntries(
  entries: readonly DriveEntry[],
): { folders: DriveEntry[]; files: DriveEntry[] } {
  const folders: DriveEntry[] = [];
  const files: DriveEntry[] = [];
  for (const entry of entries) {
    if (entry.kind === "folder") folders.push(entry);
    else files.push(entry);
  }
  return { folders, files };
}

/** Compact item-count label for a Drive folder row ("0 items", "1 item", "3 items"). */
export function formatDriveFolderCount(count?: number): string {
  if (typeof count !== "number" || !Number.isFinite(count) || count < 0) return "";
  const n = Math.floor(count);
  return `${n} ${n === 1 ? "item" : "items"}`;
}

/** Top-level folder where owner chat pastes/uploads land (`owner/YYYY-MM-DD/<name>`, TON-239). */
export const OWNER_UPLOADS_DIR = "owner";
export const OWNER_UPLOADS_LABEL = "Owner uploads";
export const VIRTUAL_OWNER_UPLOADS_ID = "__virtual_owner_uploads__";

export function isOwnerUploadsEntry(
  entry: Pick<DriveEntry, "kind" | "path">,
): boolean {
  return entry.kind === "folder" && entry.path === OWNER_UPLOADS_DIR;
}

export function isVirtualOwnerUploadsEntry(
  entry: Pick<DriveEntry, "id">,
): boolean {
  return entry.id === VIRTUAL_OWNER_UPLOADS_ID;
}

export function driveEntryDisplayName(
  entry: Pick<DriveEntry, "kind" | "path" | "name">,
): string {
  if (isOwnerUploadsEntry(entry)) return OWNER_UPLOADS_LABEL;
  return entry.name;
}

/**
 * Ensure the root Drive view always surfaces an "Owner uploads" (`owner/`) folder first, using the
 * real server folder when present or a lightweight virtual placeholder before the first paste.
 */
export function withOwnerUploadsFolder(
  entries: readonly DriveEntry[],
  captainId: string,
): DriveEntry[] {
  const existingIdx = entries.findIndex(isOwnerUploadsEntry);
  if (existingIdx === 0) return [...entries];
  if (existingIdx > 0) {
    const ownerEntry = entries[existingIdx]!;
    return [
      ownerEntry,
      ...entries.slice(0, existingIdx),
      ...entries.slice(existingIdx + 1),
    ];
  }
  const placeholder: DriveEntry = {
    id: VIRTUAL_OWNER_UPLOADS_ID,
    workspaceId: "",
    scope: "captain",
    captainId,
    path: OWNER_UPLOADS_DIR,
    parentPath: "",
    name: OWNER_UPLOADS_DIR,
    kind: "folder",
    sizeBytes: 0,
    version: 0,
    itemCount: 0,
    createdAt: "",
    updatedAt: "",
  };
  return [placeholder, ...entries];
}

export function buildDriveBreadcrumbs(dirPath: string): DriveBreadcrumb[] {
  const crumbs: DriveBreadcrumb[] = [{ label: "Drive", path: "" }];
  const clean = dirPath.replace(/\\/g, "/").replace(/^\/+|\/+$/g, "");
  if (!clean) return crumbs;
  const parts = clean.split("/").filter(Boolean);
  let acc = "";
  for (let i = 0; i < parts.length; i += 1) {
    const part = parts[i]!;
    acc = acc ? `${acc}/${part}` : part;
    const label = i === 0 && part === OWNER_UPLOADS_DIR ? OWNER_UPLOADS_LABEL : part;
    crumbs.push({ label, path: acc });
  }
  return crumbs;
}

export function driveParentPath(filePath: string): string {
  const clean = filePath.replace(/\\/g, "/").replace(/^\/+|\/+$/g, "");
  const idx = clean.lastIndexOf("/");
  return idx < 0 ? "" : clean.slice(0, idx);
}

export function driveMarkdownSnippet(
  entry: Pick<DriveEntry, "kind" | "name" | "path" | "mimeType">,
  url: string,
): string {
  const safeName = (entry.name || "file").replace(/[\[\]]/g, "\\$&");
  return classifyDriveEntry(entry) === "image"
    ? `![${safeName}](${url})`
    : `[${safeName}](${url})`;
}

export function partitionOverviewDrive(
  recent: readonly DriveEntry[],
  maxThumbs = 4,
  maxRows = 3,
): { images: DriveEntry[]; rows: DriveEntry[] } {
  const files = recent.filter((e) => e.kind === "file");
  const images = files.filter((e) => classifyDriveEntry(e) === "image").slice(0, maxThumbs);
  const rows = files.slice(0, maxRows);
  return { images, rows };
}
