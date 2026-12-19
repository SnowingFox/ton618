/**
 * The browser that runs inside the galaxia desktop app. Agents drive it with
 * `galaxia browser ...` (CLI -> /api/browser -> server -> desktop main over WebSocket);
 * the thread view shows a thread's tabs as `browser` workspace tabs.
 */

/** One desktop browser tab (Go: protocol.BrowserTab). */
export interface BrowserTab {
  /** Short id (`t3k9x2a`) used by `galaxia browser --tab <id>`. */
  tabId: string;
  /** Thread the tab belongs to; user tabs opened outside a thread have none. */
  threadId?: string;
  url: string;
  title: string;
  loading: boolean;
  canGoBack?: boolean;
  canGoForward?: boolean;
  createdAt: string;
}

/** Desktop app currently registered as the browser host. */
export interface BrowserHostInfo {
  id: string;
  name?: string;
  platform?: string;
  version?: string;
  connectedAt: string;
}

/** `GET /api/browser/status`: always answers, even with no desktop app connected. */
export interface BrowserHostStatus {
  connected: boolean;
  host?: BrowserHostInfo;
  tabs: BrowserTab[];
}

/** Commands accepted by `POST /api/browser/tabs/{id}/exec`. */
export type BrowserCommand =
  | "goto"
  | "back"
  | "forward"
  | "reload"
  | "snapshot"
  | "click"
  | "fill"
  | "type"
  | "press"
  | "scroll"
  | "read"
  | "eval"
  | "wait"
  | "console"
  | "screenshot"
  | "close";

export interface OpenBrowserTabInput {
  threadId?: string;
  url?: string;
  /** Do not make it the shown tab (UI only). */
  background?: boolean;
}

export interface BrowserNavResult extends BrowserTab {
  /** Set when the navigation failed (DNS, refused, ...); the tab still exists. */
  loadError?: string;
}

export interface BrowserSnapshotResult {
  tabId: string;
  url: string;
  title: string;
  /** Indented accessibility tree; interactive elements carry `[ref=eN]`. */
  snapshot: string;
  refCount: number;
  truncatedLines?: number;
}

export interface BrowserClickResult {
  tabId: string;
  ref: string;
  role?: string;
  name?: string;
  url: string;
  title: string;
  navigated: boolean;
}

export interface BrowserReadResult {
  tabId: string;
  url: string;
  title: string;
  text: string;
  length: number;
  truncated: boolean;
}

export interface BrowserEvalResult {
  tabId: string;
  type: string;
  value?: unknown;
}

export interface BrowserScrollResult {
  tabId: string;
  scrollX: number;
  scrollY: number;
  scrollHeight: number;
  viewportHeight: number;
}

export interface BrowserWaitResult {
  tabId: string;
  matched: string;
  elapsedMs: number;
}

export interface BrowserConsoleEntry {
  level: "debug" | "info" | "warning" | "error" | string;
  text: string;
  source?: string;
  line?: number;
  ts: string;
}

export interface BrowserConsoleResult {
  tabId: string;
  entries: BrowserConsoleEntry[];
}

export interface BrowserScreenshotResult {
  tabId: string;
  url: string;
  title: string;
  format: "png";
  /** Base64 PNG. */
  data: string;
  width: number;
  height: number;
}
