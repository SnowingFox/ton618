import type { CheckoutFix, Thread, ThreadCheckoutStatus } from "@ton618/core";

/** What the thread shows for its project checkout, or null when there is nothing to say. */
export interface CheckoutStatusView {
  phase: "cloning" | "preparing" | "error";
  /** "Cloning acme/web…", "Preparing environment…", "Couldn't clone acme/web: permission denied". */
  label: string;
  /** Quiet detail after the label ("Receiving objects", "on MacBook"). */
  detail?: string;
  /** 0-100 when git reports one; undefined = indeterminate bar. */
  percent?: number;
  fix?: { kind: CheckoutFix; label: string };
}

const FIX_LABELS: Record<CheckoutFix, string> = {
  retry: "Retry",
  connect_github: "Connect GitHub",
  add_repo_access: "Add repository access",
  use_cloud: "Use a cloud machine",
};

/** A ready checkout older than this is no news: the line stays hidden. */
export const CHECKOUT_STALE_MS = 30 * 60_000;

/**
 * The status line for a thread's checkout (pure; unit-tested). Ready, missing or stale states
 * return null. "Use a cloud machine" is dropped when the thread already runs on one.
 */
export function checkoutStatusView(
  status: ThreadCheckoutStatus | undefined | null,
  opts: { isCloud?: boolean; now?: number } = {},
): CheckoutStatusView | null {
  if (!status || status.phase === "ready") return null;
  const repo = status.repo?.trim() || "the repository";
  if (status.phase === "error") {
    let fix = status.fix;
    if (fix === "use_cloud" && opts.isCloud) fix = "retry";
    return {
      phase: "error",
      label: status.error?.trim() || `Couldn't clone ${repo}`,
      fix: { kind: fix ?? "retry", label: FIX_LABELS[fix ?? "retry"] },
    };
  }
  // A live phase that stopped updating long ago (server restarted mid-clone) is stale.
  const updated = status.updatedAt ? Date.parse(status.updatedAt) : NaN;
  if (Number.isFinite(updated) && (opts.now ?? Date.now()) - updated > CHECKOUT_STALE_MS) {
    return null;
  }
  if (status.phase === "cloning") {
    const pct =
      typeof status.percent === "number" && Number.isFinite(status.percent)
        ? Math.max(0, Math.min(100, Math.round(status.percent)))
        : undefined;
    return {
      phase: "cloning",
      label: `Cloning ${repo}…`,
      detail: status.step || undefined,
      percent: pct,
    };
  }
  return {
    phase: "preparing",
    label: "Preparing environment…",
    detail: status.step || undefined,
  };
}

/** True while the thread's repository is being cloned or prepared (sends are queued). */
export function isCheckoutPreparing(thread: Pick<Thread, "checkoutStatus"> | undefined): boolean {
  const p = thread?.checkoutStatus?.phase;
  return p === "cloning" || p === "preparing";
}

/** Copy for a message queued while the repository isn't ready yet. */
export function queuedForCheckoutHint(repo: string | undefined): string {
  return `Queued, starts when ${repo?.trim() || "the repository"} is ready`;
}
