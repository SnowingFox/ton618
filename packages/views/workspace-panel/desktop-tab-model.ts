import type { CloudConfig, CloudProviderInfo, CloudSandbox } from "@ton618/core";

/**
 * Pure view model for the Cloud Sandbox Desktop tab (TON-225): connection state machine,
 * capability gating, error wording, reconnect backoff, and draggable toolbar clamping.
 */

export type DesktopPhase =
  | "waking"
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
      return { label: "Waking sandbox", loader: true, dotClass: "bg-muted-foreground-2" };
    case "starting":
      return { label: "Starting desktop", loader: true, dotClass: "bg-muted-foreground-2" };
    case "connecting":
      return { label: "Connecting to desktop", loader: true, dotClass: "bg-muted-foreground-2" };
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

/** Map server/network failures to calm, restrained copy without raw stack traces. */
export function classifyDesktopError(err: unknown): DesktopErrorView {
  const e = err as { status?: number; code?: string; message?: string } | null;
  const code = e?.code ?? "";
  const status = e?.status ?? 0;
  const raw = typeof e?.message === "string" ? e.message.trim() : "";

  if (code === "desktop_unsupported" || status === 501) {
    return {
      title: "Desktop is not available on this provider",
      detail: raw || "The sandbox provider doesn't support Desktop WebSocket streaming.",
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
      detail: raw || "Add credits to wake this sandbox.",
      canRetry: false,
    };
  }
  if (code === "limit_reached" || status === 429) {
    return {
      title: "Running sandbox limit reached",
      detail: raw || "End another running sandbox, then try again.",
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
  if (code === "sandbox_not_running" || status === 409) {
    return {
      title: "Sandbox isn't running",
      detail: "Wake the sandbox to reconnect to its desktop.",
      canRetry: true,
    };
  }
  return {
    title: "Couldn't connect to desktop",
    detail: raw || "The remote desktop did not answer. Try reconnecting.",
    canRetry: true,
  };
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
 * both `desktop` and `ports`. Read-only viewers only see it when a sandbox is already running.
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

export interface ToolbarOffset {
  /** Horizontal offset from top-right anchor (<= 0 moves left). */
  x: number;
  /** Vertical offset from top-right anchor (>= 0 moves down). */
  y: number;
}

/** Clamp a top-right-anchored floating pill inside its container with margin. */
export function clampToolbarOffset(
  offset: ToolbarOffset,
  containerWidth: number,
  containerHeight: number,
  pillWidth: number,
  pillHeight: number,
  margin = 12,
): ToolbarOffset {
  const minX = Math.min(0, -(Math.max(0, containerWidth - pillWidth - margin * 2)));
  const maxY = Math.max(0, containerHeight - pillHeight - margin * 2);
  return {
    x: Math.round(Math.max(minX, Math.min(0, offset.x))),
    y: Math.round(Math.max(0, Math.min(maxY, offset.y))),
  };
}
