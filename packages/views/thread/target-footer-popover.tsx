import * as React from "react";
import {
  ChevronRight,
  ChevronUp,
  Cloud,
  Folder,
  GitBranch,
  Laptop,
  Server,
} from "lucide-react";
import {
  useTargetGit,
  useTargets,
  useUpdateThread,
  type ExecutionTarget,
  type Project,
  type PullRequestInfo,
  type Thread,
  type ThreadFolder,
  type TurnRecord,
} from "@ton618/core";
import { Pressable,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Skeleton,
  cn,
  copyText,
  toast,
} from "@ton618/ui";
import { projectCwdOnTarget } from "../projects/new-project-model";
import { useProjectPlaces } from "../projects/use-project-places";
import { extraFoldersOnTarget } from "../projects/project-folders-model";
import { compactPath } from "../common/format";
import { PullRequestBadge } from "../git/pr-badge";
import {
  CloudTargetFooter,
  ContinueInCloudPanel,
  DeviceRow,
  RuntimeHeader,
  StreamingNote,
} from "./cloud-footer";
import { useThreadReadOnly } from "./thread-read-only";
import { runtimeSwitchError } from "../cloud/cloud-model";

function baseName(path: string): string {
  const trimmed = path.replace(/\/+$/, "");
  const idx = trimmed.lastIndexOf("/");
  return idx >= 0 ? trimmed.slice(idx + 1) || trimmed : trimmed;
}

function TargetKindIcon({
  kind,
  className = "size-3.5",
}: {
  kind: ExecutionTarget["kind"];
  className?: string;
}): React.JSX.Element {
  switch (kind) {
    case "ssh":
      return <Server className={className} />;
    case "local":
    default:
      return <Laptop className={className} />;
  }
}

function targetKindLabel(kind: ExecutionTarget["kind"]): string {
  switch (kind) {
    case "ssh":
      return "SSH host";
    case "local":
    default:
      return "Local";
  }
}

export interface TargetFooterPopoverProps {
  target?: ExecutionTarget;
  thread?: Thread;
  /** Where the thread works, as every other view of it has it (TON-367). */
  folder?: ThreadFolder;
  project?: Project;
  branch?: string;
  /** PR matching this thread's active branch, if any. */
  branchPr?: PullRequestInfo;
  /** Thread detail / targets still loading: render a same-size skeleton, never nothing. */
  loading?: boolean;
  /** True while a turn is active (disables runtime switching mid-turn). */
  isStreaming?: boolean;
  /** Live turn sandbox stage while a cloud thread's sandbox starts (sandbox_status). */
  sandboxStatus?: TurnRecord["sandboxStatus"];
}

/** Same footprint as the real strip so switching threads never shifts the composer. */
export function TargetFooterSkeleton(): React.JSX.Element {
  return (
    <div
      data-slot="composer-target-footer-skeleton"
      aria-hidden="true"
      className="inline-flex h-6 items-center gap-1.5 px-1.5"
    >
      <Skeleton className="size-3.5 rounded-[3px]" />
      <Skeleton className="h-3 w-20 rounded-[3px]" />
      <Skeleton className="h-3 w-28 rounded-[3px]" />
      <Skeleton className="size-1.5 rounded-full" />
    </div>
  );
}

/**
 * Runtime & branch strip anchored below the composer (`💻 MacBook · main ● ^`, or for a thread in
 * the cloud `☁ Cloud · Running ^`, TON-204) with an upward popover: where it runs, the branch
 * and path, and the runtime actions: "Continue in cloud" (the owner's wording) and the user's
 * other devices. Cloud machines are operator-only now; a thread still pointing at one reads
 * "no longer available" and offers Continue in cloud.
 */
export function TargetFooterPopover(props: TargetFooterPopoverProps): React.JSX.Element | null {
  const { thread, loading = false } = props;
  if (loading || !thread) return <TargetFooterSkeleton />;
  if (thread.runOn === "cloud" || props.target?.kind === "cloud") {
    return (
      <CloudTargetFooter
        thread={thread}
        branch={props.branch}
        isStreaming={props.isStreaming}
        sandboxStatus={props.sandboxStatus}
      />
    );
  }
  return <DeviceTargetFooter {...props} thread={thread} />;
}

function DeviceTargetFooter({
  target,
  thread,
  folder,
  project,
  branch,
  branchPr,
  isStreaming = false,
}: TargetFooterPopoverProps & { thread: Thread }): React.JSX.Element | null {
  const [open, setOpen] = React.useState(false);
  const [openedView, setView] = React.useState<"summary" | "runtime">("summary");
  // Moving a project's thread waits for the project: it may be one that stays on its device (TON-369).
  const places = useProjectPlaces(thread.projectId);
  const stays = places.problemAt("cloud");
  const mayMove = !stays;
  const view = mayMove ? openedView : "summary";
  const updateThread = useUpdateThread();
  // TON-116: viewers see where the thread runs, but cannot move it.
  const readOnly = useThreadReadOnly();
  const runtimeViewOpen = open && view === "runtime";
  const targetsQuery = useTargets({ enabled: runtimeViewOpen });
  // A thread left on a cloud machine (operator-only since TON-204).
  const legacyMachine = Boolean(target?.machineId);

  // Same cwd (and so the same cached query) as the thread page's git status. Never leak a
  // project's path onto a different machine: the path is the project's location on this
  // thread's machine (TON-161), else its own path when it has no machine at all.
  const projectCwdForTarget =
    (thread.targetId ? projectCwdOnTarget(project, thread.targetId) : "") ||
    (project?.cwd && (!project.targetId || !thread.targetId || project.targetId === thread.targetId)
      ? project.cwd
      : undefined);
  // The server names a project's folder (TON-367); without its answer there is no folder to show.
  const effectiveCwd =
    (folder?.byServer
      ? folder.cwd
      : thread.worktreePath || thread.cwd || projectCwdForTarget || target?.defaultCwd) || "";
  const targetReachable = !legacyMachine;
  const gitQuery = useTargetGit(thread.targetId, effectiveCwd, {
    threadId: thread.id,
    enabled: Boolean(thread.targetId && effectiveCwd) && targetReachable,
  });
  // A plain folder has no branches or worktrees: never show "main" / "Worktree" for it.
  const isFolder = gitQuery.data?.isRepo === false;

  // Until git status is known (for the branch), hold the strip's space with a skeleton.
  const gitPending =
    (folder?.isLoading || gitQuery.isLoading) && !gitQuery.data && !branch && !thread.branch;
  if (gitPending) return <TargetFooterSkeleton />;
  if (!target && !thread.branch && !thread.cwd) {
    return (
      <span
        data-slot="composer-target-footer-empty"
        aria-hidden="true"
        className="inline-block h-6 shrink-0"
      />
    );
  }

  const effectiveBranch = isFolder
    ? undefined
    : branch || gitQuery.data?.branch || thread.branch || project?.defaultBranch;
  const isWorktree = !isFolder && Boolean(thread.worktreePath);
  const folderName = effectiveCwd ? baseName(effectiveCwd) : "";
  // The project's other folders on this machine (TON-194): extra roots besides the cwd.
  const extraFolders = legacyMachine ? [] : extraFoldersOnTarget(project, thread.targetId);
  const targetKind: ExecutionTarget["kind"] = target?.kind ?? "local";
  const targetName = legacyMachine ? "Cloud machine" : (target?.name ?? "Local Machine");
  const dirty = Boolean(gitQuery.data?.dirty);

  const statusDotClass = legacyMachine
    ? "bg-muted-foreground-3"
    : target?.status === "online" || !target
      ? "bg-success"
      : target.status === "error"
        ? "bg-destructive/70"
        : "bg-muted-foreground-3";
  const statusLabel = legacyMachine ? "no longer available" : (target?.status ?? "online");
  const otherDevices = (targetsQuery.data ?? []).filter(
    (t) => !t.machineId && (t.kind === "local" || t.kind === "ssh"),
  );

  const handleCopyPath = async () => {
    if (!effectiveCwd) return;
    if (await copyText(effectiveCwd)) toast.success("Copied working directory");
  };

  const handleSwitchToTarget = (nextTarget: ExecutionTarget) => {
    if (isStreaming || updateThread.isPending) return;
    if (target?.id === nextTarget.id) {
      setOpen(false);
      return;
    }
    updateThread.mutate(
      { id: thread.id, patch: { targetId: nextTarget.id } },
      {
        onSuccess: () => {
          toast.success(`Continuing on ${nextTarget.name}`);
          setOpen(false);
          setView("summary");
        },
        onError: (err) => {
          const r = runtimeSwitchError(err);
          if (r.quiet) toast.message(r.message);
          else toast.error(r.message);
        },
      },
    );
  };

  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        if (!next) setView("summary");
      }}
    >
      <PopoverTrigger
        render={
          <Pressable
            type="button"
            data-slot="composer-target-footer"
            className="inline-flex h-6 max-w-full cursor-pointer items-center gap-1.5 rounded-md px-1.5 text-[12.5px] text-muted-foreground-2 outline-none transition-colors hover:bg-secondary/70 hover:text-foreground focus-visible:bg-secondary/70 focus-visible:text-foreground focus-visible:ring-0"
          />
        }
      >
        {legacyMachine ? (
          <Cloud strokeWidth={1.6} className="size-3.5 shrink-0 text-muted-foreground-2" />
        ) : (
          <TargetKindIcon kind={targetKind} className="size-3.5 shrink-0 stroke-[1.6] text-muted-foreground-2" />
        )}
        <span className="max-w-[140px] truncate font-medium text-foreground/90">{targetName}</span>
        {isFolder && folderName && (
          <>
            <span className="text-muted-foreground-3" aria-hidden="true">
              ·
            </span>
            <span
              data-slot="footer-folder"
              className="inline-flex max-w-[160px] items-center gap-1 truncate text-muted-foreground-1"
            >
              <Folder strokeWidth={1.6} className="size-3 shrink-0 text-muted-foreground-3" />
              <span className="truncate">Folder · {folderName}</span>
            </span>
          </>
        )}
        {(isWorktree || effectiveBranch) && (
          <>
            <span className="text-muted-foreground-3" aria-hidden="true">
              ·
            </span>
            {isWorktree && <span className="shrink-0 text-muted-foreground-1">Worktree</span>}
            {effectiveBranch && (
              <span className="inline-flex max-w-[160px] items-center gap-0.5 truncate font-mono text-micro text-muted-foreground-1">
                <GitBranch strokeWidth={1.6} className="size-3 shrink-0 text-muted-foreground-3" />
                <span className="truncate">{effectiveBranch}</span>
              </span>
            )}
          </>
        )}
        <span className={cn("size-1.5 shrink-0 rounded-full", statusDotClass)} aria-label={statusLabel} />
        <ChevronUp
          strokeWidth={1.6}
          className={cn(
            "size-3 shrink-0 text-muted-foreground-3 transition-transform duration-150 motion-reduce:transition-none",
            open && "rotate-180",
          )}
        />
      </PopoverTrigger>

      <PopoverContent
        side="top"
        align="start"
        sideOffset={8}
        className={cn(
          "gap-0 overflow-hidden p-0 flat-overlay transition-[width] duration-150 ease-out motion-reduce:transition-none",
          view === "runtime" ? "w-80" : "w-[260px]",
        )}
      >
        {view === "runtime" ? (
          <div className="flex flex-col">
            <RuntimeHeader title="Continue in cloud" onBack={() => setView("summary")} />
            {isStreaming && <StreamingNote />}
            <ContinueInCloudPanel
              thread={thread}
              targetName={legacyMachine ? undefined : target?.name}
              branch={effectiveBranch}
              dirty={!legacyMachine && dirty}
              isStreaming={isStreaming}
              onDone={() => {
                setOpen(false);
                setView("summary");
              }}
            />
            <div className="flex flex-col gap-0.5 border-t-[0.5px] border-border-1 p-1.5">
              <div className="px-2.5 pt-0.5 pb-0.5 text-[11px] text-muted-foreground-3">Or another device</div>
              {targetsQuery.isLoading ? (
                <div className="flex flex-col gap-1 px-2.5 py-1.5">
                  <Skeleton className="h-7 w-full rounded-md" />
                </div>
              ) : (
                otherDevices.map((t) => (
                  <DeviceRow
                    key={t.id}
                    target={t}
                    current={!legacyMachine && target?.id === t.id}
                    disabled={isStreaming || updateThread.isPending || Boolean(places.problemAt(t))}
                    onClick={() => handleSwitchToTarget(t)}
                  />
                ))
              )}
            </div>
          </div>
        ) : (
          <>
            <div className="flex flex-col gap-0.5 border-b-[0.5px] border-border-1 px-3.5 py-3">
              <div className="flex items-center justify-between gap-2">
                <span className="truncate text-[13px] leading-snug font-medium text-foreground">{targetName}</span>
                <span className={cn("size-2 shrink-0 rounded-full", statusDotClass)} title={statusLabel} />
              </div>
              {legacyMachine ? (
                <p data-slot="footer-legacy-machine" className="text-[12px] leading-4 text-muted-foreground-2">
                  This thread ran on a cloud machine that's no longer available.
                </p>
              ) : (
                <div className="flex flex-wrap items-center gap-1.5 text-[12px] leading-4 text-muted-foreground-2">
                  <span>
                    {isFolder ? "Folder" : isWorktree ? "Worktree" : targetKindLabel(targetKind)}
                  </span>
                  {effectiveBranch && (
                    <>
                      <span aria-hidden="true" className="text-muted-foreground-3">·</span>
                      <span className="inline-flex items-center gap-1 font-mono text-[11.5px] text-muted-foreground-1">
                        <GitBranch strokeWidth={1.6} className="size-3" />
                        <span>{effectiveBranch}</span>
                      </span>
                    </>
                  )}
                  {branchPr && (
                    <>
                      <span aria-hidden="true" className="text-muted-foreground-3">·</span>
                      <PullRequestBadge pr={branchPr} />
                    </>
                  )}
                </div>
              )}
              {effectiveCwd && !legacyMachine && (
                <Pressable
                  type="button"
                  onClick={handleCopyPath}
                  title={`Copy ${effectiveCwd}`}
                  className="mt-1 w-fit max-w-full cursor-pointer truncate text-left font-mono text-[11px] text-muted-foreground-3 transition-colors hover:text-muted-foreground-1"
                >
                  {compactPath(effectiveCwd)}
                </Pressable>
              )}
              {extraFolders.length > 0 && (
                <div data-slot="footer-extra-folders" className="mt-1.5 flex flex-col gap-0.5 border-t-[0.5px] border-border-1 pt-1.5">
                  <span className="text-[11px] text-muted-foreground-2">
                    Also in this project · {extraFolders.length} {extraFolders.length === 1 ? "folder" : "folders"}
                  </span>
                  {extraFolders.map((f) => (
                    <div key={f.name + (f.path ?? "")} className="flex min-w-0 items-center gap-1.5 text-[11px]">
                      <span className="shrink-0 text-muted-foreground-1">{f.name}</span>
                      <span className="min-w-0 truncate font-mono text-muted-foreground-3">
                        {f.path ? compactPath(f.path) : "Not on this machine"}
                      </span>
                    </div>
                  ))}
                </div>
              )}
            </div>

            {!readOnly && stays && places.state !== "loading" && (
              <p data-slot="footer-stays" className="px-3.5 py-2.5 text-micro text-muted-foreground-2">
                {stays}.
              </p>
            )}
            {!readOnly && places.state === "loading" && (
              <div className="p-1.5">
                <div className="flex h-8 items-center px-2.5">
                  <Skeleton className="h-3 w-32 rounded-[3px]" />
                </div>
              </div>
            )}
            {!readOnly && mayMove && (
              <div className="flex flex-col gap-0.5 p-1.5">
                <Pressable
                  type="button"
                  data-slot="footer-switch-runtime"
                  onClick={() => setView("runtime")}
                  className="flex h-8 w-full cursor-pointer items-center gap-2.5 rounded-md px-2.5 text-left text-[13px] font-normal text-foreground outline-none transition-colors duration-100 hover:bg-row-hover focus-visible:bg-row-hover"
                >
                  <Cloud strokeWidth={1.6} className="size-[15px] shrink-0 text-muted-foreground-2" />
                  <span className="min-w-0 flex-1 truncate">Continue in cloud</span>
                  <ChevronRight strokeWidth={1.6} className="size-3.5 shrink-0 text-muted-foreground-3" />
                </Pressable>
              </div>
            )}
          </>
        )}
      </PopoverContent>
    </Popover>
  );
}
