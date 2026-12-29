/**
 * Tabs that show one thing out of a list (TON-623): a file of the thread's folder, the changes of
 * one, a file in the captain's Drive or in its home, and a page of the built-in browser. The rest
 * of the id is the path as its list names it, so one thing is one tab.
 */
export type FileTabId = `file:${string}`;
export type DiffTabId = `diff:${string}`;
export type DriveFileTabId = `drive:${string}`;
export type HomeFileTabId = `home:${string}`;
export type BrowserTabId = `browser:${string}`;

export type DocumentTabId = FileTabId | DiffTabId | DriveFileTabId | HomeFileTabId;
export type DocumentKind = "file" | "diff" | "drive" | "home";

export interface DocumentRef {
  kind: DocumentKind;
  path: string;
}

const DOCUMENT_RE = /^(file|diff|drive|home):([\s\S]+)$/;
const BROWSER_PREFIX = "browser:";

/** A path as the lists write it. An absolute one keeps its first slash: it is outside the folder. */
export function cleanDocumentPath(path: string): string {
  return path.trim().replace(/\\/g, "/").replace(/^(?:\.\/+)+/, "").replace(/\/+$/, "");
}

/** The tab of a document, or null when no path is left of what was asked for. */
export function documentTabId(kind: DocumentKind, path: string): DocumentTabId | null {
  const clean = kind === "drive" ? cleanDocumentPath(path).replace(/^\/+/, "") : cleanDocumentPath(path);
  return clean ? `${kind}:${clean}` : null;
}

export function parseDocumentTabId(tab: string): DocumentRef | null {
  const match = DOCUMENT_RE.exec(tab);
  return match ? { kind: match[1] as DocumentKind, path: match[2]! } : null;
}

export function isDocumentTabId(tab: string): tab is DocumentTabId {
  return DOCUMENT_RE.test(tab);
}

export function browserPageTabId(hostTabId: string): BrowserTabId {
  return `${BROWSER_PREFIX}${hostTabId}`;
}

export function isBrowserPageTabId(tab: string): tab is BrowserTabId {
  return tab.startsWith(BROWSER_PREFIX) && tab.length > BROWSER_PREFIX.length;
}

/** The id the browser host knows the page by, or null for any other tab. */
export function parseBrowserPageTabId(tab: string): string | null {
  return isBrowserPageTabId(tab) ? tab.slice(BROWSER_PREFIX.length) : null;
}

export function documentName(path: string): string {
  return path.split("/").pop() || path;
}

/** The kind of a document in words, for its tab, its row among the recent ones and the search. */
export const DOCUMENT_PLACE: Record<DocumentKind, string> = {
  file: "File",
  diff: "Changes",
  drive: "Drive",
  home: "Captain Home",
};
