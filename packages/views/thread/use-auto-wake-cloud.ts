import * as React from "react";
import {
  isCloudThreadManuallySlept,
  useAuthMe,
  useCloudConfig,
  useCloudSandboxes,
  useThreadSandbox,
  useWakeThreadSandbox,
  type CloudConfig,
  type CloudSandbox,
  type ExecutionTarget,
  type Thread,
  type TurnRecord,
} from "@ton618/core";
import { idleSandboxOf, unsavedWork } from "./sandbox-not-pushed-line";

/** Short debounce on thread open so rapid sidebar navigation doesn't spin up skipped sandboxes. */
export const AUTO_WAKE_CLOUD_DEBOUNCE_MS = 200;

/** Module-level in-flight deduplication across StrictMode double-effects and sibling views. */
const inFlightAutoWakes = new Set<string>();

/**
 * Whether a person opened this thread. A tab in the background or a page that is loaded again did it by itself, and that wakes
 * nothing (TON-583).
 */
export function openedByAPerson(): boolean {
  if (typeof document === "undefined") return true;
  if (document.visibilityState === "hidden") return false;
  if (navigator.userActivation?.hasBeenActive) return true; // a click or key since the page was loaded
  const load = performance.getEntriesByType?.("navigation")[0] as PerformanceNavigationTiming | undefined;
  return !load || load.type === "navigate";
}

export interface AutoWakeCloudInput {
  threadId: string | undefined;
  isCloudThread: boolean;
  archived?: boolean;
  canEdit: boolean;
  accessReady?: boolean;
  cloudConfig: CloudConfig | undefined;
  sandboxLoaded: boolean;
  sandbox: CloudSandbox | null | undefined;
  isStreaming?: boolean;
  sandboxStatus?: TurnRecord["sandboxStatus"];
  /** Explicit override for deterministic testing; defaults to session manual-sleep state. */
  manuallySlept?: boolean;
}

/** True when a Cloud thread has no live awake/waking sandbox (missing, paused, killed, or failed). */
export function isCloudSandboxSleepingOrMissing(
  sandbox: Pick<CloudSandbox, "state" | "unavailable"> | null | undefined,
): boolean {
  if (!sandbox) return true;
  if (sandbox.unavailable) return false;
  return sandbox.state === "paused" || sandbox.state === "killed" || sandbox.state === "failed";
}

/**
 * Pure decision gate for auto-waking a Cloud thread or workstream on open (TON-250):
 * - Editors only (`canEdit && accessReady`)
 * - Cloud enabled & available (`cloudConfig.enabled && provider?.available !== false`)
 * - Active Cloud thread (not archived, not currently streaming/waking)
 * - Sandbox is sleeping/ended/missing (never double-wakes `running`/`creating`/`resuming`,
 *   and never fights an in-progress `pausing`/`killing`)
 * - Respects explicit manual user Pause/Kill (`manuallySlept`)
 */
export function shouldAutoWakeCloud(input: AutoWakeCloudInput): boolean {
  const tid = input.threadId?.trim();
  if (!tid || !input.isCloudThread || input.archived) return false;
  if (!input.canEdit || input.accessReady === false) return false;
  if (!input.cloudConfig?.enabled) return false;
  if (input.cloudConfig.provider?.available === false) return false;
  if (!input.sandboxLoaded) return false;
  if (input.isStreaming) return false;
  if (input.sandboxStatus?.stage && input.sandboxStatus.stage !== "failed") return false;
  const manuallySlept = input.manuallySlept ?? isCloudThreadManuallySlept(tid);
  if (manuallySlept) return false;
  return isCloudSandboxSleepingOrMissing(input.sandbox);
}

export interface UseAutoWakeCloudOptions extends AutoWakeCloudInput {
  debounceMs?: number;
}

/**
 * Automatically wakes a sleeping/ended/missing Cloud sandbox once per thread open for editors.
 * Debounced and idempotent: never wakes skipped threads during rapid switching, never loops if a
 * running sandbox later idles out while the tab stays open, and respects manual Pause/Kill.
 */
export function useAutoWakeCloud({
  threadId,
  isCloudThread,
  archived = false,
  canEdit,
  accessReady = true,
  cloudConfig,
  sandboxLoaded,
  sandbox,
  isStreaming = false,
  sandboxStatus,
  manuallySlept,
  debounceMs = AUTO_WAKE_CLOUD_DEBOUNCE_MS,
}: UseAutoWakeCloudOptions): void {
  const wakeSandbox = useWakeThreadSandbox();
  const wakeMutateRef = React.useRef(wakeSandbox.mutateAsync);
  wakeMutateRef.current = wakeSandbox.mutateAsync;

  // Tracks the threadId whose initial open observation has already been settled for this mount.
  const handledOpenThreadRef = React.useRef<string | null>(null);
  const normalizedThreadId = threadId?.trim() || undefined;

  // Who opened it is decided when the visit begins, and a page that goes into the background meanwhile wakes nothing.
  const byAPersonRef = React.useRef<boolean | null>(null);
  byAPersonRef.current ??= openedByAPerson();
  const visitedRef = React.useRef(normalizedThreadId);
  React.useEffect(() => {
    if (visitedRef.current && visitedRef.current !== normalizedThreadId) byAPersonRef.current = openedByAPerson();
    visitedRef.current = normalizedThreadId;
    // Reset per-open guard whenever the user switches to a different thread.
    if (handledOpenThreadRef.current && handledOpenThreadRef.current !== normalizedThreadId) {
      handledOpenThreadRef.current = null;
    }
  }, [normalizedThreadId]);
  React.useEffect(() => {
    if (typeof document === "undefined") return;
    const onHide = () => {
      if (document.visibilityState === "hidden") byAPersonRef.current = false;
    };
    document.addEventListener?.("visibilitychange", onHide);
    return () => document.removeEventListener?.("visibilitychange", onHide);
  }, []);

  const readyToDecide = Boolean(
    normalizedThreadId &&
      isCloudThread &&
      accessReady &&
      cloudConfig !== undefined &&
      sandboxLoaded,
  );

  const shouldWake = shouldAutoWakeCloud({
    threadId: normalizedThreadId,
    isCloudThread,
    archived,
    canEdit,
    accessReady,
    cloudConfig,
    sandboxLoaded,
    sandbox,
    isStreaming,
    sandboxStatus,
    manuallySlept,
  });

  React.useEffect(() => {
    if (!readyToDecide || !normalizedThreadId) return;
    if (handledOpenThreadRef.current === normalizedThreadId) return;

    if (!shouldWake || !byAPersonRef.current) {
      // Initial observation settled without needing a wake (already running/waking, viewer,
      // Cloud off, manually slept, or opened by the page itself): lock this visit so a later idle timeout while the tab
      // sits open never wakes the sandbox back up in a loop.
      handledOpenThreadRef.current = normalizedThreadId;
      return;
    }

    const targetId = normalizedThreadId;
    const timer = setTimeout(() => {
      if (handledOpenThreadRef.current === targetId) return;
      handledOpenThreadRef.current = targetId;
      const sleptNow = manuallySlept ?? isCloudThreadManuallySlept(targetId);
      if (!byAPersonRef.current || sleptNow || inFlightAutoWakes.has(targetId)) return;
      inFlightAutoWakes.add(targetId);
      void wakeMutateRef
        .current({ threadId: targetId, source: "auto" })
        .catch(() => {
          // Quiet on background auto-wake failure (e.g. capacity/credits); explicit actions surface errors.
        })
        .finally(() => {
          inFlightAutoWakes.delete(targetId);
        });
    }, Math.max(0, debounceMs));

    return () => {
      clearTimeout(timer);
    };
  }, [readyToDecide, normalizedThreadId, shouldWake, manuallySlept, debounceMs]);
}

/**
 * Cloud sandbox queries + automatic wake on open for ThreadPageContent (covers both Cloud threads
 * and Cloud workstreams; side threads resolve to their parent sandbox owner).
 */
export function useThreadCloudSandbox(params: {
  thread: Thread | undefined;
  target: ExecutionTarget | undefined;
  canEdit: boolean;
  isStreaming: boolean;
  sandboxStatus?: TurnRecord["sandboxStatus"];
  /** The thread ran in the cloud before: after a move its old sandbox can still have unpushed work. */
  usedCloud?: boolean;
}) {
  const { thread, target, canEdit, isStreaming, sandboxStatus, usedCloud = false } = params;
  const onCloud = thread?.runOn === "cloud" || target?.kind === "cloud";
  const sandboxOwnerId = thread?.parentThreadId || thread?.id;
  const authMe = useAuthMe();
  const accessReady = !thread?.createdByUserId || Boolean(authMe.data);
  const threadSandboxQuery = useThreadSandbox(onCloud || usedCloud ? sandboxOwnerId : undefined);
  const lastSandboxQuery = useCloudSandboxes(
    { threadId: sandboxOwnerId, limit: 5 },
    {
      enabled:
        onCloud && Boolean(sandboxOwnerId) && threadSandboxQuery.data !== undefined && !threadSandboxQuery.data?.used,
    },
  );
  const live = threadSandboxQuery.data;
  const idleSandbox = onCloud
    ? idleSandboxOf(live, lastSandboxQuery.data?.sandboxes)
    : live && ["warn", "quiet"].includes(unsavedWork(live) ?? "")
      ? live
      : null;
  const cloudConfigQuery = useCloudConfig({ enabled: onCloud });

  useAutoWakeCloud({
    threadId: sandboxOwnerId,
    isCloudThread: onCloud,
    archived: thread?.archived,
    canEdit,
    accessReady,
    cloudConfig: cloudConfigQuery.data,
    sandboxLoaded:
      !threadSandboxQuery.isLoading &&
      !threadSandboxQuery.isFetching &&
      threadSandboxQuery.data !== undefined,
    sandbox: threadSandboxQuery.data,
    isStreaming,
    sandboxStatus,
  });

  return {
    onCloud,
    sandboxOwnerId,
    idleSandbox,
    cloudConfig: cloudConfigQuery.data,
  };
}
