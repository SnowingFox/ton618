import * as React from "react";
import { Play, RefreshCw } from "lucide-react";
import {
  hasNoFolder,
  useMachines,
  useTargetFiles,
  useTargetGit,
  useTargets,
  useWakeMachine,
  type ExecutionTarget,
  type GitFileStatus,
  type MachineDisplayStatus,
  type MachineView,
  type ThreadFolder,
} from "@ton618/core";
import {
  Button,
  DotGridLoader,
  EmptyState,
  FileTypeIcon,
  TextShimmer,
  toast,
} from "@ton618/ui";
import { isMachineAsleep, resolveDisplayStatus } from "../machines/machine-model";
import {
  isMissingPathError,
  resolveWorkspaceFilesState,
  type WorkspaceFilesUnavailable,
} from "./workspace-files-state";

/** File-type logo for a file name (file tree, Files tab, editor tabs, @ menu). */
export function fileIconForName(
  name: string,
  sizeClass = "size-3.5",
): React.JSX.Element {
  return <FileTypeIcon name={name} className={sizeClass} />;
}

export function gitStatusMeta(status: GitFileStatus | string | undefined): {
  letter: string;
  label: string;
  textClass: string;
} | null {
  switch (status) {
    case "added":
      return { letter: "A", label: "Added", textClass: "text-diff-add/85" };
    case "deleted":
      return { letter: "D", label: "Deleted", textClass: "text-diff-del/85" };
    case "renamed":
      return { letter: "R", label: "Renamed", textClass: "text-primary-ink/85" };
    case "untracked":
      return { letter: "U", label: "Untracked", textClass: "text-diff-add/75" };
    case "conflicted":
      return { letter: "!", label: "Conflicted", textClass: "text-destructive" };
    case "modified":
      return {
        letter: "M",
        label: "Modified",
        textClass: "text-warning-fg/85",
      };
    default:
      return null;
  }
}

export interface WorkspaceMachineInfo {
  /** The target is a cloud machine (its files need the machine awake). */
  isCloud: boolean;
  machine?: MachineView;
  machineStatus?: MachineDisplayStatus;
  /** The target's node is connected (`undefined` while targets load). */
  targetOnline?: boolean;
  /** Wake the machine (no-op when there is none); `pending` while the request is in flight. */
  wake: () => void;
  wakePending: boolean;
}

function findTargetMachine(
  targetId: string | undefined,
  targets: readonly ExecutionTarget[] | undefined,
  machines: readonly MachineView[] | undefined,
): { target?: ExecutionTarget; machine?: MachineView } {
  if (!targetId) return {};
  const target = targets?.find((t) => t.id === targetId);
  const machine = target?.machineId
    ? machines?.find((m) => m.id === target.machineId)
    : machines?.find((m) => m.targetId === targetId);
  return { target, machine };
}

/** Files can be requested: not a cloud machine, or one that is awake. */
export function canQueryTargetFiles(machine: WorkspaceMachineInfo): boolean {
  if (!machine.isCloud) return true;
  const status = machine.machineStatus;
  if (!status) return true;
  return !isMachineAsleep(status) && status !== "starting" && status !== "waking";
}

/**
 * Resolve the cloud machine behind a target (thread → target.machineId → machine) and expose
 * a wake action. Both lists are shared, already-cached queries.
 */
export function useWorkspaceMachine(
  targetId: string | undefined,
): WorkspaceMachineInfo {
  const targetsQuery = useTargets({ enabled: Boolean(targetId) });
  const machinesQuery = useMachines(undefined, { enabled: Boolean(targetId) });
  const wakeMachine = useWakeMachine();
  const { target, machine } = findTargetMachine(
    targetId,
    targetsQuery.data,
    machinesQuery.data,
  );
  const isCloud = Boolean(target?.machineId || machine);
  const machineId = machine?.id;
  const wake = React.useCallback(() => {
    if (!machineId) return;
    wakeMachine.mutate(machineId, {
      onError: (err) => toast.error(err.message || "Couldn't wake the machine"),
    });
  }, [machineId, wakeMachine]);
  return {
    isCloud,
    machine,
    machineStatus: machine ? resolveDisplayStatus(machine) : undefined,
    targetOnline: target ? target.status === "online" : undefined,
    wake,
    wakePending: wakeMachine.isPending,
  };
}

/**
 * Files state for a thread's folder: waits for the folder itself, gates the request on the
 * machine being awake, refetches a failed listing once the machine / host comes back, and
 * classifies what to show instead.
 */
export function useWorkspaceFilesState(
  targetId: string | undefined,
  folder: ThreadFolder,
  options: { limit: number; staleTime: number; query?: string },
) {
  const cwd = folder.cwd;
  const machine = useWorkspaceMachine(targetId);
  const queryable = canQueryTargetFiles(machine);
  const filesQuery = useTargetFiles(targetId, cwd, options.query, {
    threadId: folder.threadId,
    limit: options.limit,
    staleTime: options.staleTime,
    enabled: Boolean(targetId && cwd) && queryable,
  });
  // Shares its cache entry with the tree's git decorations, so this adds no request. A
  // missing cwd never fails the listing itself (local targets list nothing, and the server
  // may fall back to the target's default folder), but git reports it reliably.
  const gitQuery = useTargetGit(targetId, cwd, {
    threadId: folder.threadId,
    enabled: Boolean(targetId && cwd) && queryable,
  });
  const gitMissing = Boolean(gitQuery.error && isMissingPathError(gitQuery.error));
  const unavailable = resolveWorkspaceFilesState({
    isCloud: machine.isCloud,
    machineStatus: machine.machineStatus,
    wakePending: machine.wakePending,
    error: folder.error ?? filesQuery.error ?? (gitMissing ? gitQuery.error : undefined),
  });
  // An empty listing could still turn out to be a missing folder; wait for git to tell.
  const isLoading =
    folder.isLoading ||
    filesQuery.isLoading ||
    (filesQuery.data?.length === 0 && gitQuery.isLoading);

  // A listing that failed while the machine slept or the host was away is retried as soon
  // as it is back (the machine/target events update those lists live).
  const hasError = Boolean(filesQuery.error);
  const gitHasError = Boolean(gitQuery.error);
  const { refetch } = filesQuery;
  const { refetch: refetchGit } = gitQuery;
  const backKey = `${queryable}:${machine.targetOnline ?? ""}:${machine.machineStatus ?? ""}`;
  const prevBackKey = React.useRef(backKey);
  React.useEffect(() => {
    if (prevBackKey.current === backKey) return;
    prevBackKey.current = backKey;
    if (!queryable || machine.targetOnline === false) return;
    if (hasError) void refetch();
    if (gitHasError) void refetchGit();
  }, [backKey, hasError, gitHasError, queryable, machine.targetOnline, refetch, refetchGit]);

  // Without a folder the listing must not run: the server would list the device's default folder.
  const refresh = refreshInFolder(folder, refetch);
  const retry = () => {
    refresh();
    if (cwd && gitHasError) void refetchGit();
  };

  return {
    filesQuery,
    gitQuery,
    machine,
    unavailable,
    queryable,
    noFolder: !targetId || hasNoFolder(folder),
    isLoading,
    refresh,
    retry,
  };
}

/** Refresh a view of `folder`: `refetch` when the folder is known, else ask where it is again. */
export function refreshInFolder(folder: ThreadFolder, refetch: () => unknown): () => void {
  return () => {
    if (folder.cwd) void refetch();
    else if (folder.byServer) folder.retry();
  };
}

/** The thread has no folder on its device: nothing to list, and never another folder instead. */
export function NoFolderState({
  folder,
  size,
}: {
  folder: ThreadFolder;
  size?: "default" | "sm";
}): React.JSX.Element {
  return (
    <EmptyState
      size={size}
      illustration="folder-empty"
      title="No working directory"
      description={
        folder.byServer
          ? "This project has no folder on this device yet."
          : "This thread isn't attached to a folder yet. Pick a project when you start a thread."
      }
    />
  );
}

export interface WorkspaceFilesStateViewProps {
  state: WorkspaceFilesUnavailable;
  /** The cloud machine to wake, when there is one. */
  machine?: WorkspaceMachineInfo;
  /** What is missing from the view: its files, or its changes. */
  subject?: "Files" | "Changes";
  onRetry?: () => void;
  size?: "default" | "sm";
  className?: string;
}

/** The illustrated state shown in place of the file list / viewer. */
export function WorkspaceFilesStateView({
  state,
  machine,
  subject = "Files",
  onRetry,
  size = "default",
  className,
}: WorkspaceFilesStateViewProps): React.JSX.Element {
  const retryButton = onRetry ? (
    <Button type="button" variant="outline" size="xs" onClick={onRetry}>
      <RefreshCw className="size-3" />
      Retry
    </Button>
  ) : null;

  switch (state.kind) {
    case "waking":
      return (
        <EmptyState
          size={size}
          className={className}
          illustration="machine-waking"
          title={
            <span className="inline-flex items-center gap-1.5">
              <DotGridLoader size={11} label="Waking machine" />
              <TextShimmer tone="primary">Waking…</TextShimmer>
            </span>
          }
          description={`${subject} appear once the machine is up.`}
        />
      );
    case "asleep":
      return (
        <EmptyState
          size={size}
          className={className}
          illustration="machine-asleep"
          title="Machine is asleep"
          description={`${subject} appear once it wakes. Send a message or wake it now.`}
          action={
            machine?.machine ? (
              <Button
                type="button"
                variant="outline"
                size="xs"
                disabled={machine.wakePending}
                onClick={machine.wake}
              >
                <Play className="size-2.5 fill-current" />
                Wake machine
              </Button>
            ) : (
              retryButton
            )
          }
        />
      );
    case "offline":
      return (
        <EmptyState
          size={size}
          className={className}
          illustration="machine-offline"
          title="Your device is offline"
          description={`${subject} appear when the device reconnects.`}
          action={retryButton}
        />
      );
    case "missing":
      return (
        <EmptyState
          size={size}
          className={className}
          illustration="folder-pending"
          title="Workspace not ready"
          description="The project checkout is created when the first turn starts."
          action={retryButton}
        />
      );
    case "error":
      return (
        <EmptyState
          size={size}
          className={className}
          illustration="error"
          title={`Couldn't load ${subject.toLowerCase()}`}
          detail={state.message}
          action={retryButton}
        />
      );
  }
}
