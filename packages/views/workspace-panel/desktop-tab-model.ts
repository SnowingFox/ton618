import type { CloudConfig, CloudProviderInfo, CloudSandbox } from "@ton618/core";
import { MACHINE_STATE_COPY } from "./machine-state";

/**
 * Pure view model for the Cloud Machine Desktop tab (TON-225): connection state machine,
 * capability gating, error wording, reconnect backoff, and pane geometry clamping.
 */

export type DesktopPhase =
  | "waking"
  | "restoring"
  | "starting"
  | "connecting"
  | "live"
  | "reconnecting"
  | "disconnected"
  | "error";

export interface DesktopStatusMeta {
  label: string;
  /** Render the pixel DotGridLoader instead of a static dot. */
  loader: boolean;
  /** Dot colour class when `loader` is false. */
  dotClass: string;
}

export function desktopStatusMeta(phase: DesktopPhase, viewOnly: boolean): DesktopStatusMeta {
  switch (phase) {
    case "waking":
      return { label: MACHINE_STATE_COPY.waking, loader: true, dotClass: "bg-muted-foreground-2" };
    case "restoring":
      return { label: MACHINE_STATE_COPY.restoring, loader: true, dotClass: "bg-muted-foreground-2" };
    case "starting":
    case "connecting":
      return {
        label: MACHINE_STATE_COPY.connectingDesktop,
        loader: true,
        dotClass: "bg-muted-foreground-2",
      };
    case "reconnecting":
      return { label: "Reconnecting", loader: true, dotClass: "bg-warning-fg/70" };
    case "live":
      return viewOnly
        ? { label: "View only", loader: false, dotClass: "bg-muted-foreground-2" }
        : { label: "Live", loader: false, dotClass: "bg-success/80" };
    case "disconnected":
      return { label: "Disconnected", loader: false, dotClass: "bg-muted-foreground-3" };
    case "error":
      return { label: "Unavailable", loader: false, dotClass: "bg-muted-foreground-3" };
  }
}

export interface DesktopErrorView {
  title: string;
  detail?: string;
  canRetry: boolean;
}

/** Map server/network failures to calm, restrained copy without raw stack traces or "sandbox" jargon. */
export function classifyDesktopError(err: unknown): DesktopErrorView {
  const e = err as { status?: number; code?: string; message?: string } | null;
  const code = e?.code ?? "";
  const status = e?.status ?? 0;
  const raw = typeof e?.message === "string" ? e.message.trim() : "";

  if (code === "desktop_unsupported" || status === 501) {
    return {
      title: "Desktop is not available on this provider",
      detail: raw || "This cloud machine doesn't support remote desktop.",
      canRetry: false,
    };
  }
  if (code === "desktop_not_running" && status === 403) {
    return {
      title: "Desktop isn't running yet",
      detail: "Ask someone who can edit this thread to start the desktop first.",
      canRetry: true,
    };
  }
  if (status === 403 || code === "forbidden") {
    return {
      title: "View-only access",
      detail: raw || "Only people who can edit this thread can start or control its desktop.",
      canRetry: false,
    };
  }
  if (code === "out_of_credits" || status === 402) {
    return {
      title: "Out of cloud credits",
      detail: raw || "Add credits to wake this machine.",
      canRetry: false,
    };
  }
  if (code === "limit_reached" || status === 429) {
    return {
      title: "Running machine limit reached",
      detail: raw || "Stop another running machine, then try again.",
      canRetry: true,
    };
  }
  if (code === "cloud_unavailable" || status === 503) {
    return {
      title: "Cloud isn't available right now",
      detail: raw || undefined,
      canRetry: true,
    };
  }
  if (code === "files_not_restored") {
    return { title: "Couldn't restore files", detail: raw || undefined, canRetry: true };
  }
  if (code === "sandbox_not_running" || status === 409) {
    return {
      title: "Machine isn't running",
      detail: "Wake the machine to reconnect to its desktop.",
      canRetry: true,
    };
  }
  return {
    title: "Couldn't connect to desktop",
    detail: raw || "The remote desktop did not answer. Try reconnecting.",
    canRetry: true,
  };
}

/** The server is still putting the project's files into the machine: ask again (TON-362). */
export function isFilesRestoringError(err: unknown): boolean {
  return (err as { code?: string } | null)?.code === "files_restoring";
}

/**
 * Runs start until the project's files are in the machine: the desktop never opens on an empty
 * folder. The server holds each request for a while, so asking again costs little.
 */
export async function startOnceFilesAreThere<T>(
  start: () => Promise<T>,
  onRestoring: () => void,
  cancelled: () => boolean,
): Promise<T> {
  for (;;) {
    try {
      return await start();
    } catch (e) {
      if (!isFilesRestoringError(e) || cancelled()) throw e;
      onRestoring();
    }
  }
}

/** The one line shown until the desktop is up; null once there is something else to show. */
export function desktopConnectingLabel(phase: DesktopPhase): string | null {
  if (phase === "waking") return MACHINE_STATE_COPY.waking;
  if (phase === "restoring") return MACHINE_STATE_COPY.restoring;
  return phase === "starting" || phase === "connecting" ? MACHINE_STATE_COPY.connectingDesktop : null;
}

/** The machine this tab points at is gone (a 409/404 other than a failed restore): wake another. */
export function isStaleMachineError(err: unknown): boolean {
  const e = err as { status?: number; code?: string } | null;
  if (e?.code === "files_not_restored") return false;
  return e?.status === 409 || e?.status === 404 || e?.code === "sandbox_not_running";
}

export const DESKTOP_MAX_AUTO_RECONNECTS = 3;

/** Exponential reconnect delay (1s, 2s, 4s). */
export function desktopReconnectDelayMs(attempt: number): number {
  const n = Math.max(0, Math.min(attempt, 5));
  return Math.min(8_000, 1_000 * Math.pow(2, n));
}

/**
 * Whether `+` menu > Desktop should appear for a thread.
 * Provider-gated: hidden unless the thread runs in Cloud and the active service/provider supports
 * both `desktop` and `ports`. Read-only viewers only see it when a machine is already running.
 */
export function isDesktopMenuAvailable(input: {
  isCloud: boolean;
  cloudConfig?: CloudConfig | null;
  sandboxProvider?: CloudProviderInfo | null;
  liveSandbox?: Pick<CloudSandbox, "state"> | null;
  canEdit?: boolean;
}): boolean {
  if (!input.isCloud) return false;
  const provider = input.sandboxProvider ?? input.cloudConfig?.provider;
  if (!provider || !provider.desktop) return false;
  if (provider.ports === false) return false;
  if (input.canEdit === false && input.liveSandbox?.state !== "running") return false;
  return true;
}

export interface DesktopGeometry {
  width: number;
  height: number;
}

export const DESKTOP_MIN_WIDTH = 320;
export const DESKTOP_MAX_WIDTH = 3840;
export const DESKTOP_MIN_HEIGHT = 320;
export const DESKTOP_MAX_HEIGHT = 2160;
export const DESKTOP_RESIZE_DEBOUNCE_MS = 250;
export const DESKTOP_RESIZE_THRESHOLD_PX = 4;

/**
 * Clamp pane dimensions into even pixel bounds supported by Xtigervnc + `ton618-desktop resize`,
 * allowing narrow mobile panes (390px) to fill edge-to-edge without letterboxing.
 */
export function clampDesktopGeometry(width: number, height: number): DesktopGeometry | null {
  if (!Number.isFinite(width) || !Number.isFinite(height) || width <= 0 || height <= 0) {
    return null;
  }
  const w = Math.min(DESKTOP_MAX_WIDTH, Math.max(DESKTOP_MIN_WIDTH, Math.floor(width))) & ~1;
  const h = Math.min(DESKTOP_MAX_HEIGHT, Math.max(DESKTOP_MIN_HEIGHT, Math.floor(height))) & ~1;
  return { width: w, height: h };
}

/** Whether a pane resize delta is large enough to request a remote framebuffer resize. */
export function shouldResizeDesktop(
  prev: DesktopGeometry | null,
  next: DesktopGeometry,
): boolean {
  if (!prev) return true;
  return (
    Math.abs(prev.width - next.width) >= DESKTOP_RESIZE_THRESHOLD_PX ||
    Math.abs(prev.height - next.height) >= DESKTOP_RESIZE_THRESHOLD_PX
  );
}

/**
 * Record inbound RFB ServerCutText (`clipboard` event) in component state only.
 * Untrusted remote sandboxes must never automatically overwrite the user's host clipboard;
 * host copy happens only when the user explicitly clicks Copy in the Clipboard popover.
 */
export function handleInboundRemoteClipboard(
  text: string | null | undefined,
  setRemoteClipboard: (value: string) => void,
): void {
  setRemoteClipboard(text ?? "");
}
