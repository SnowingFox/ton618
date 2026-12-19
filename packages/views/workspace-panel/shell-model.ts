import type { CloudConfig } from "@ton618/core";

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
 * and the provider advertises `Capabilities.PTY` (`provider.pty === true`).
 */
export function canOpenCloudShell(input: {
  isCloud: boolean;
  cloudConfig?: CloudConfig | null;
}): boolean {
  if (!input.isCloud) return false;
  if (!input.cloudConfig?.enabled) return false;
  return input.cloudConfig.provider?.pty === true;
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
    }
  | { type: "exit"; exitCode?: number; status?: string; message?: string }
  | { type: "error"; code?: string; message?: string }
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
        };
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
