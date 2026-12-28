import {
  isCloudSandboxTerminal,
  type CloudConfig,
  type CloudProviderInfo,
  type CloudSandbox,
  type ExecutionTarget,
  type NodeInfo,
} from "@ton618/core";
import { readSleepNews, type SleepNews } from "./sleep-news";

export const SHELL_TERMINAL_FONT_FAMILY =
  '"JetBrainsMono Nerd Font Mono", "Geist Mono", ui-monospace, SFMono-Regular, Menlo, monospace';
/** Crisp 12px monospace terminal typography (TON-250). */
export const SHELL_TERMINAL_FONT_SIZE = 12;
/**
 * JetBrainsMono Nerd Font Mono at 12px carries a 16px native cell height (1.33x em);
 * 1.05 yields crisp ~16-17px rows without bloated vertical spacing.
 */
export const SHELL_TERMINAL_LINE_HEIGHT = 1.05;

export interface ShellTerminalLike {
  cols: number;
  rows: number;
  clearTextureAtlas?: () => void;
  _core?: {
    _charSizeService?: {
      measure?: () => void;
    };
  };
}

export interface ShellFitAddonLike {
  fit: () => void;
}

export interface ShellContainerLike {
  clientWidth: number;
  clientHeight: number;
}

/**
 * Fit an xterm instance into a zero-padding container, optionally forcing a fresh font-metric
 * measurement after webfont loading (`document.fonts.ready` / `loadingdone`).
 */
export function fitShellTerminal(
  term: ShellTerminalLike | null | undefined,
  fitAddon: ShellFitAddonLike | null | undefined,
  container: ShellContainerLike | null | undefined,
  opts?: { reMeasure?: boolean },
): { cols: number; rows: number } | null {
  if (!term || !fitAddon || !container) return null;
  if (container.clientWidth <= 0 || container.clientHeight <= 0) return null;
  try {
    if (opts?.reMeasure) {
      term._core?._charSizeService?.measure?.();
      term.clearTextureAtlas?.();
    }
    fitAddon.fit();
  } catch {
    return null;
  }
  if (term.cols < 1 || term.rows < 1) return null;
  return { cols: term.cols, rows: term.rows };
}

export interface ShellTerminalTheme {
  background: string;
  foreground: string;
  cursor: string;
  cursorAccent: string;
  selectionBackground: string;
  selectionForeground?: string;
  black: string;
  red: string;
  green: string;
  yellow: string;
  blue: string;
  magenta: string;
  cyan: string;
  white: string;
  brightBlack: string;
  brightRed: string;
  brightGreen: string;
  brightYellow: string;
  brightBlue: string;
  brightMagenta: string;
  brightCyan: string;
  brightWhite: string;
}

/**
 * xterm.js color palette matched to ton618's Monochrome Paper (light) & Obsidian (dark)
 * design tokens (`packages/ui/styles/tokens.css`). Flat, restrained, high-contrast ANSI hues.
 */
export function buildShellTerminalTheme(dark: boolean): ShellTerminalTheme {
  if (dark) {
    return {
      background: "#111212",
      foreground: "#e8e8ec",
      cursor: "#e8e8ec",
      cursorAccent: "#111212",
      selectionBackground: "rgba(255, 255, 255, 0.18)",
      black: "#26262a",
      red: "#e06c65",
      green: "#4ac26b",
      yellow: "#d8a657",
      blue: "#63a4ff",
      magenta: "#b794f4",
      cyan: "#56b6c2",
      white: "#d4d4dc",
      brightBlack: "#6c6c75",
      brightRed: "#f08a84",
      brightGreen: "#6dd98b",
      brightYellow: "#e8be75",
      brightBlue: "#88bcff",
      brightMagenta: "#ceb4fa",
      brightCyan: "#76ccd6",
      brightWhite: "#ffffff",
    };
  }
  return {
    background: "#fbfbfc",
    foreground: "#202124",
    cursor: "#202124",
    cursorAccent: "#fbfbfc",
    selectionBackground: "rgba(32, 33, 36, 0.14)",
    black: "#202124",
    red: "#b83227",
    green: "#1a7f37",
    yellow: "#8a5a00",
    blue: "#0969da",
    magenta: "#794bc4",
    cyan: "#147280",
    white: "#656d76",
    brightBlack: "#57606a",
    brightRed: "#cf3b2e",
    brightGreen: "#229142",
    brightYellow: "#a06900",
    brightBlue: "#218bff",
    brightMagenta: "#8e63d6",
    brightCyan: "#1b8b9b",
    brightWhite: "#202124",
  };
}

/**
 * Capability gate for `+ > Shell` (TON-224): visible only for cloud threads when Cloud is enabled
 * and the active provider advertises `Capabilities.PTY` (`provider.pty === true`). Prefers the
 * live sandbox's actual provider capabilities (matching failover behavior) and falls back to the
 * workspace primary provider before allocation or after a sandbox ends.
 */
export function canOpenCloudShell(input: {
  isCloud: boolean;
  cloudConfig?: CloudConfig | null;
  sandboxProvider?: CloudProviderInfo | null;
  liveSandbox?: Pick<CloudSandbox, "state"> | null;
}): boolean {
  if (!input.isCloud) return false;
  if (input.cloudConfig && !input.cloudConfig.enabled) return false;
  const liveActive =
    input.liveSandbox === undefined
      ? Boolean(input.sandboxProvider)
      : Boolean(input.liveSandbox) && !isCloudSandboxTerminal(input.liveSandbox!.state);
  const provider = (liveActive ? input.sandboxProvider : null) ?? input.cloudConfig?.provider;
  return provider?.pty === true;
}

/**
 * Capability gate for `+ > Shell` on non-cloud (device / local) threads (TON-246):
 * visible only when:
 *   - the thread runs on a local/device target (not Cloud, not SSH/Docker, not a retired machine);
 *   - the caller can edit the thread (server enforces `can_edit` + personal device owner);
 *   - the target's node is visible to the caller, currently online, and advertises `"pty"` in its
 *     node capabilities (ton618-daemon v0.2.6+ or embedded local node).
 */
export function canOpenDeviceShell(input: {
  isCloud: boolean;
  canEdit: boolean;
  target?: Pick<ExecutionTarget, "id" | "kind" | "nodeId" | "machineId"> | null;
  nodes?: readonly Pick<NodeInfo, "id" | "status" | "capabilities">[] | null;
}): boolean {
  if (input.isCloud) return false;
  if (!input.canEdit) return false;
  const tgt = input.target;
  if (!tgt || tgt.machineId) return false;
  if (tgt.kind && tgt.kind !== "local") return false;
  const nodeId = tgt.nodeId?.trim();
  if (!nodeId || !input.nodes?.length) return false;
  const node = input.nodes.find((n) => n.id === nodeId);
  if (!node || node.status !== "online") return false;
  return Array.isArray(node.capabilities) && node.capabilities.includes("pty");
}

/** Browser WebSocket.close() only permits code 1000 or 3000–4999 (WHATWG spec; 1001 throws InvalidAccessError). */
export const SHELL_WS_CLOSE_DETACH = 1000;

export function isValidBrowserWsCloseCode(code: number): boolean {
  return Number.isInteger(code) && (code === 1000 || (code >= 3000 && code <= 4999));
}

export function closeShellSocket(
  ws: Pick<WebSocket, "readyState" | "close"> | null | undefined,
  code = SHELL_WS_CLOSE_DETACH,
  reason?: string,
): void {
  if (!ws) return;
  const OPEN = typeof WebSocket !== "undefined" ? WebSocket.OPEN : 1;
  const CONNECTING = typeof WebSocket !== "undefined" ? WebSocket.CONNECTING : 0;
  if (ws.readyState !== OPEN && ws.readyState !== CONNECTING) return;
  const safeCode = isValidBrowserWsCloseCode(code) ? code : 1000;
  try {
    if (reason !== undefined) ws.close(safeCode, reason);
    else ws.close(safeCode);
  } catch {
    try {
      ws.close();
    } catch {
      // Ignore already-closing sockets.
    }
  }
}

/** A frame without data. Nothing happens when the connection is gone: its end is handled where it is seen. */
export function sendShellFrame(ws: Pick<WebSocket, "readyState" | "send"> | null | undefined, type: "ping" | "here" | "terminate"): void {
  if (ws?.readyState !== WebSocket.OPEN) return;
  try {
    ws.send(JSON.stringify({ type }));
  } catch {
    // It has just ended.
  }
}

/** Max raw input bytes per WebSocket frame (well under the server's 256 KiB WS frame limit). */
export const SHELL_INPUT_CHUNK_BYTES = 32 * 1024;

/** Split raw terminal input bytes into bounded frames so large pastes never trip WS frame limits. */
export function chunkShellInputBytes(
  bytes: Uint8Array,
  maxBytes = SHELL_INPUT_CHUNK_BYTES,
): Uint8Array[] {
  if (bytes.byteLength === 0) return [];
  const limit = Math.max(1, Math.floor(maxBytes));
  if (bytes.byteLength <= limit) return [bytes];
  const chunks: Uint8Array[] = [];
  for (let offset = 0; offset < bytes.byteLength; offset += limit) {
    chunks.push(bytes.subarray(offset, Math.min(offset + limit, bytes.byteLength)));
  }
  return chunks;
}

/** Encode UTF-8 terminal input into bounded byte frames (<= 32 KiB each). */
export function encodeShellInputChunks(
  data: string,
  maxBytes = SHELL_INPUT_CHUNK_BYTES,
): Uint8Array[] {
  if (!data) return [];
  return chunkShellInputBytes(new TextEncoder().encode(data), maxBytes);
}

export type ShellSandboxRecovery =
  | { action: "retry_same" }
  | { action: "rebind"; sandboxId: string }
  | { action: "wake_needed"; errorCode: "sandbox_ended" | "sandbox_sleeping"; message: string };

/**
 * Decide how a Shell tab should recover after disconnect/reconnect based on the thread's
 * current live sandbox record, so evicted or replaced sandboxes never keep being retried.
 */
export function resolveShellSandboxRecovery(
  currentSandboxId: string | null,
  liveSandbox: Pick<CloudSandbox, "id" | "state"> | null,
): ShellSandboxRecovery {
  if (!liveSandbox) {
    return {
      action: "wake_needed",
      errorCode: "sandbox_ended",
      message: "Machine ended",
    };
  }
  if (isCloudSandboxTerminal(liveSandbox.state) || liveSandbox.state === "killing") {
    return {
      action: "wake_needed",
      errorCode: "sandbox_ended",
      message: "Machine ended",
    };
  }
  if (liveSandbox.state === "paused" || liveSandbox.state === "pausing") {
    return {
      action: "wake_needed",
      errorCode: "sandbox_sleeping",
      message: "Machine is sleeping",
    };
  }
  if (!currentSandboxId || liveSandbox.id !== currentSandboxId) {
    return {
      action: "rebind",
      sandboxId: liveSandbox.id,
    };
  }
  return { action: "retry_same" };
}

/** What the tab shows when a wake was refused: "no_terminal" is an answer, everything else a failure. */
export function shellWakeErrorCode(err: unknown): "no_terminal" | "wake_failed" {
  return (err as { code?: unknown } | null)?.code === "no_terminal" ? "no_terminal" : "wake_failed";
}

/** Whether the bottom status bar should offer a Wake machine action for this shell error state. */
export function shouldOfferShellWake(errorCode: string | null): boolean {
  return (
    errorCode === "sandbox_ended" ||
    errorCode === "sandbox_sleeping" ||
    errorCode === "connection_closed" ||
    errorCode === "wake_failed"
  );
}

/**
 * Tab label for a Shell tab (UI-REVIEW A1): always "Shell", "Shell 2", "Shell 3", ...
 * Working directory lives only in the tab tooltip (`deriveShellTabTooltip`).
 */
export function deriveShellTabLabel(instance = 1): string {
  return instance > 1 ? `Shell ${instance}` : "Shell";
}

/**
 * Tab tooltip for a Shell tab (UI-REVIEW A1): shows the live working directory / OSC path
 * when connected (e.g. "Shell · /workspace"), falling back to the plain tab label while waking.
 */
export function deriveShellTabTooltip(
  rawTitle: string | null | undefined,
  cwd: string | undefined,
  connected: boolean,
  instance = 1,
): string {
  const label = deriveShellTabLabel(instance);
  if (!connected) return label;
  const trimmed = rawTitle?.trim() ?? "";
  if (trimmed) {
    // Standard bash/zsh OSC title: "user@host: /path/to/dir" or "user@host:/path/to/dir"
    const hostSep = trimmed.match(/^[^:\s]+@[^:\s]+:\s*(.+)$/);
    if (hostSep && hostSep[1]) {
      return `${label} · ${hostSep[1].trim()}`;
    }
    return `${label} · ${trimmed}`;
  }
  const cleanCwd = cwd?.trim();
  return cleanCwd ? `${label} · ${cleanCwd}` : label;
}

export interface ShellKeyEventLike {
  type?: string;
  key: string;
  metaKey: boolean;
  ctrlKey: boolean;
  shiftKey: boolean;
  altKey?: boolean;
}

export type ShellKeyAction = "copy" | "paste" | "pass";

/**
 * Decide whether a terminal keyboard event should copy selection, trigger paste, or pass straight
 * through to xterm.js (so Ctrl+C without selection sends SIGINT `^C` as expected).
 */
export function classifyShellKeyEvent(
  ev: ShellKeyEventLike,
  hasSelection: boolean,
): ShellKeyAction {
  if (ev.type && ev.type !== "keydown") return "pass";
  if (ev.altKey) return "pass";
  const lower = ev.key.toLowerCase();
  // Copy: Cmd+C (macOS) or Ctrl+Shift+C (Linux/Windows) when text is selected.
  if (lower === "c" && hasSelection) {
    if ((ev.metaKey && !ev.ctrlKey && !ev.shiftKey) || (ev.ctrlKey && ev.shiftKey && !ev.metaKey)) {
      return "copy";
    }
  }
  // Paste: Ctrl+Shift+V (Linux/Windows). Note: Cmd+V fires the browser's native paste event on
  // xterm's hidden textarea, which xterm handles natively (including bracketed paste) without
  // needing clipboard-read permission prompts.
  if (lower === "v" && ev.ctrlKey && ev.shiftKey && !ev.metaKey) {
    return "paste";
  }
  return "pass";
}

export type ShellServerFrame =
  | { type: "status"; stage?: string; message?: string }
  | {
      type: "ready";
      pid?: number;
      cols?: number;
      rows?: number;
      cwd?: string;
      readOnly?: boolean;
      reattached?: boolean;
      /** What the shell wrote lately comes again, also what the page has. */
      replays?: boolean;
      /** The shell goes on after its sandbox slept. */
      keepsShell?: boolean;
      /** One line for the person, e.g. that the earlier shell has ended. */
      message?: string;
    }
  | { type: "sleeps"; news: SleepNews | null }
  | { type: "exit"; exitCode?: number; status?: string; message?: string }
  | { type: "error"; code?: string; message?: string; /** The last input went nowhere. */ unsent?: boolean }
  | { type: "pong" };

export function parseShellServerFrame(raw: string): ShellServerFrame | null {
  try {
    const parsed = JSON.parse(raw) as Record<string, unknown>;
    if (!parsed || typeof parsed !== "object" || typeof parsed.type !== "string") {
      return null;
    }
    switch (parsed.type) {
      case "status":
        return {
          type: "status",
          stage: typeof parsed.stage === "string" ? parsed.stage : undefined,
          message: typeof parsed.message === "string" ? parsed.message : undefined,
        };
      case "ready":
        return {
          type: "ready",
          pid: typeof parsed.pid === "number" ? parsed.pid : undefined,
          cols: typeof parsed.cols === "number" ? parsed.cols : undefined,
          rows: typeof parsed.rows === "number" ? parsed.rows : undefined,
          cwd: typeof parsed.cwd === "string" ? parsed.cwd : undefined,
          readOnly: parsed.readOnly === true,
          reattached: parsed.reattached === true,
          replays: parsed.replays === true,
          keepsShell: parsed.keepsShell === true,
          message: typeof parsed.message === "string" ? parsed.message : undefined,
        };
      case "sleeps":
        return { type: "sleeps", news: readSleepNews(parsed) };
      case "exit":
        return {
          type: "exit",
          exitCode: typeof parsed.exitCode === "number" ? parsed.exitCode : 0,
          status: typeof parsed.status === "string" ? parsed.status : undefined,
          message: typeof parsed.message === "string" ? parsed.message : undefined,
        };
      case "error":
        return {
          type: "error",
          code: typeof parsed.code === "string" ? parsed.code : undefined,
          message: typeof parsed.message === "string" ? parsed.message : undefined,
          ...(parsed.unsent === true ? { unsent: true } : {}),
        };
      case "pong":
        return { type: "pong" };
      default:
        return null;
    }
  } catch {
    return null;
  }
}
