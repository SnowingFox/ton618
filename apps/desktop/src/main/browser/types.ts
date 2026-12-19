/**
 * Shared types for the desktop browser (main process). Kept free of Electron imports.
 */

/** Wire shape of one tab (matches @galaxia/core BrowserTab and Go protocol.BrowserTab). */
export interface BrowserTabInfo {
  tabId: string;
  threadId?: string;
  url: string;
  title: string;
  loading: boolean;
  canGoBack?: boolean;
  canGoForward?: boolean;
  createdAt: string;
}

/** Error codes the server maps to HTTP statuses (see server/internal/api/handlers_browser.go). */
export type BrowserErrorCode =
  | "tab_not_found"
  | "ref_not_found"
  | "invalid_args"
  | "unknown_command"
  | "eval_error"
  | "wait_timeout"
  | "navigation_failed"
  | "browser_error";

export class BrowserCommandError extends Error {
  constructor(
    readonly code: BrowserErrorCode,
    message: string,
  ) {
    super(message);
    this.name = "BrowserCommandError";
  }
}

export function toBrowserError(err: unknown): { code: BrowserErrorCode; message: string } {
  if (err instanceof BrowserCommandError) return { code: err.code, message: err.message };
  if (err instanceof Error && (err as Error & { code?: unknown }).code === "invalid_args") {
    return { code: "invalid_args", message: err.message };
  }
  const message = err instanceof Error ? err.message : String(err);
  return { code: "browser_error", message };
}

export interface ConsoleEntry {
  level: string;
  text: string;
  source?: string;
  line?: number;
  ts: string;
}
