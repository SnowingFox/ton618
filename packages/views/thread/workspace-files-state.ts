/**
 * Classifies why the workspace Files panel has nothing to list, so the panel can say
 * "machine is asleep" / "workspace not ready" instead of a raw error string.
 */
import type { MachineDisplayStatus } from "@ton618/core";
import { isMachineAsleep } from "../machines/machine-model";

export type WorkspaceFilesUnavailable =
  /** The cloud machine is asleep (or the server says so); it can be woken. */
  | { kind: "asleep" }
  /** The cloud machine is starting or waking up. */
  | { kind: "waking" }
  /** A non-cloud host is offline or not connected; nothing to wake from here. */
  | { kind: "offline" }
  /** The working directory does not exist on the target yet. */
  | { kind: "missing" }
  /** Anything else; carries the raw message for a muted detail line. */
  | { kind: "error"; message: string };

const WAKING_STATUSES: ReadonlySet<MachineDisplayStatus> = new Set([
  "starting",
  "waking",
]);

interface ErrorLike {
  message?: string;
  status?: number;
  code?: string;
}

function errorFields(error: unknown): ErrorLike {
  if (!error || typeof error !== "object") {
    return typeof error === "string" ? { message: error } : {};
  }
  const e = error as ErrorLike;
  return {
    message: typeof e.message === "string" ? e.message : undefined,
    status: typeof e.status === "number" ? e.status : undefined,
    code: typeof e.code === "string" ? e.code : undefined,
  };
}

/** `machine_asleep` (409) from the target file/git endpoints. */
export function isMachineAsleepError(error: unknown): boolean {
  const { code, message } = errorFields(error);
  if (code === "machine_asleep" || code === "sandbox_not_running") return true;
  return /machine is asleep/i.test(message ?? "");
}

/** Node offline / daemon disconnected / 502-504. */
export function isNodeUnavailableError(error: unknown): boolean {
  const { code, status, message } = errorFields(error);
  if (code === "node_unavailable" || code === "node_offline") return true;
  if (status === 502 || status === 503 || status === 504) return true;
  return /node is offline|device is offline|not connected|daemon disconnected|node unavailable/i.test(
    message ?? "",
  );
}

/** The cwd (or the file) is not there: "no such file", "does not exist", 404. */
export function isMissingPathError(error: unknown): boolean {
  const { status, message } = errorFields(error);
  if (status === 404) return true;
  return /no such file or directory|does not exist|not a directory|cannot cd|can't cd/i.test(
    message ?? "",
  );
}

export interface ResolveWorkspaceFilesStateInput {
  /** Display status of the cloud machine behind the thread's target, if any. */
  machineStatus?: MachineDisplayStatus;
  /** The thread's target is a cloud machine. */
  isCloud: boolean;
  /** A wake request is in flight. */
  wakePending?: boolean;
  /** The files query error, if it failed. */
  error?: unknown;
}

/**
 * Decide what the Files panel should show instead of a listing. `null` means "nothing is
 * wrong, render the list (or its skeleton / empty state)". The machine state wins over a
 * stale error so a sleeping machine never flashes a raw 409.
 */
export function resolveWorkspaceFilesState({
  machineStatus,
  isCloud,
  wakePending = false,
  error,
}: ResolveWorkspaceFilesStateInput): WorkspaceFilesUnavailable | null {
  if (isCloud) {
    if (wakePending || (machineStatus && WAKING_STATUSES.has(machineStatus))) {
      return { kind: "waking" };
    }
    if (machineStatus && isMachineAsleep(machineStatus)) return { kind: "asleep" };
  }
  if (!error) return null;
  if (isMachineAsleepError(error)) return { kind: "asleep" };
  if (isNodeUnavailableError(error)) {
    if (!isCloud) return { kind: "offline" };
    // An awake machine whose daemon has not connected yet is still coming up.
    return machineStatus === "active" || machineStatus === "idle"
      ? { kind: "waking" }
      : { kind: "asleep" };
  }
  if (isMissingPathError(error)) return { kind: "missing" };
  const message = errorFields(error).message?.trim();
  return { kind: "error", message: message || "Couldn't list files." };
}

export interface ResolveFilesCwdInput {
  thread?: { worktreePath?: string | null; cwd?: string | null; targetId?: string | null };
  project?: {
    name?: string | null;
    cwd?: string | null;
    targetId?: string | null;
    machineCheckoutPath?: string | null;
  };
  target?: { id?: string; machineId?: string | null; defaultCwd?: string | null };
}

/**
 * The folder the Files panel browses. The thread's own worktree / cwd wins; then the
 * project's folder when the project lives on the thread's target. On a cloud machine the
 * project's checkout sits next to the machine's default folder (`/workspace/<project>`), so a
 * captain on a shared machine browses its project instead of the bare `/workspace`. Other
 * targets fall back to their default folder.
 */
export function resolveFilesCwd({
  thread,
  project,
  target,
}: ResolveFilesCwdInput): string | undefined {
  const own = thread?.worktreePath?.trim() || thread?.cwd?.trim();
  if (own) return own;
  const projectCwd = project?.cwd?.trim();
  const sameTarget =
    !project?.targetId || !thread?.targetId || project.targetId === thread.targetId;
  if (projectCwd && sameTarget) return projectCwd;
  // The server's checkout path for the project on a cloud machine (it clones there).
  const checkout = project?.machineCheckoutPath?.trim();
  if (target?.machineId && checkout) return checkout;
  return target?.defaultCwd?.trim() || undefined;
}

/**
 * `path` relative to `folder` when it is inside. A link clicked before the folder was known opened
 * its tab with the whole path; the file views only read paths inside the folder.
 */
export function pathInFolder(path: string, folder: string | undefined): string {
  const root = folder?.trim().replace(/\/+$/, "");
  return root && path.startsWith(`${root}/`) ? path.slice(root.length + 1) : path;
}
