import * as React from "react";
import {
  Check,
  ChevronLeft,
  ChevronRight,
  ChevronUp,
  Cloud,
  Container,
  Copy,
  FileDiff,
  Folder,
  FolderGit2,
  FolderTree,
  GitBranch,
  Laptop,
  Server,
  Sun,
} from "lucide-react";
import {
  useMachine,
  useSetThreadWorktree,
  useTargetGit,
  useWakeMachine,
  type ExecutionTarget,
  type Project,
  type PullRequestInfo,
  type Thread,
} from "@ton618/core";
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
  Skeleton,
  cn,
  copyText,
  toast,
} from "@ton618/ui";
import { compactPath } from "../common/format";
import { BranchPicker, type BranchPickerSelection } from "../git/branch-picker";
import { PullRequestBadge } from "../git/pr-badge";
import {
  isMachineAsleep,
  machineStatusMeta,
  resolveDisplayStatus,
} from "../machines/machine-model";
import { useNavigation } from "../navigation";
import type { DiffChangeStats } from "./thread-metrics";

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
    case "docker":
      return <Container className={className} />;
    case "local":
    default:
      return <Laptop className={className} />;
  }
}

function targetKindLabel(kind: ExecutionTarget["kind"]): string {
  switch (kind) {
    case "ssh":
      return "SSH Devbox";
    case "docker":
      return "Docker";
    case "local":
    default:
      return "Local";
  }
}

export interface TargetFooterPopoverProps {
  target?: ExecutionTarget;
  thread?: Thread;
  project?: Project;
  branch?: string;
  /** PR matching this thread's active branch, if any. */
  branchPr?: PullRequestInfo;
  diffStats: DiffChangeStats;
  onOpenDiff: () => void;
  /** Thread detail / targets still loading: render a same-size skeleton, never nothing. */
  loading?: boolean;
  /** True while a turn is active (disables in-place checkout; worktrees remain available). */
  isStreaming?: boolean;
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
 * Environment & branch strip anchored below the composer
 * (`💻 Local Machine · main ● ^`) with a clean upward popover showing
 * target details, branch/worktree, working directory, and quick actions.
 */
export function TargetFooterPopover({
  target,
  thread,
  project,
  branch,
  branchPr,
  diffStats,
  onOpenDiff,
  loading = false,
  isStreaming = false,
}: TargetFooterPopoverProps): React.JSX.Element | null {
  const nav = useNavigation();
  const [open, setOpen] = React.useState(false);
  const [view, setView] = React.useState<"summary" | "branches">("summary");
  const [copiedPath, setCopiedPath] = React.useState(false);
  const setThreadWorktree = useSetThreadWorktree();
  const wakeMachine = useWakeMachine();
  // Cloud machine targets show the machine (name + Sleeping/Waking/Active), not the target.
  const machineQuery = useMachine(target?.machineId);
  const machine = machineQuery.data;
  const machinePending = Boolean(target?.machineId) && machineQuery.isLoading;

  // Same cwd (and so the same cached query) as the thread page's git status.
  const effectiveCwd =
    thread?.worktreePath || thread?.cwd || project?.cwd || target?.defaultCwd || "";
  // A sleeping machine has no node to answer git; the thread's own branch stands in.
  const targetReachable = !target?.machineId || target.status === "online";
  const gitQuery = useTargetGit(thread?.targetId, effectiveCwd, {
    enabled: Boolean(thread?.targetId && effectiveCwd) && targetReachable,
  });
  // A plain folder has no branches or worktrees: never show "main" / "Worktree" for it.
  const isFolder = gitQuery.data?.isRepo === false;

  // Until the thread, its target and (for the branch) git status are known, hold the
  // strip's space with a skeleton instead of popping in a beat later.
  const gitPending = gitQuery.isLoading && !gitQuery.data && !branch && !thread?.branch;
  if (loading || !thread || gitPending || machinePending) return <TargetFooterSkeleton />;
  if (!target && !thread.branch && !thread.cwd) return null;

  const effectiveBranch = isFolder
    ? undefined
    : branch || gitQuery.data?.branch || thread?.branch || project?.defaultBranch;
  const isWorktree = !isFolder && Boolean(thread?.worktreePath);
  const folderName = effectiveCwd ? baseName(effectiveCwd) : "";
  const targetName = machine?.name ?? target?.name ?? "Local Machine";
  const targetKind: ExecutionTarget["kind"] = target?.kind ?? "local";
  const machineMeta = machine ? machineStatusMeta(machine) : undefined;
  const machineAsleep = machine ? isMachineAsleep(resolveDisplayStatus(machine)) : false;
  const statusDotClass = machineMeta
    ? machineMeta.dotClass
    : target?.status === "online" || !target
      ? "bg-success"
      : target.status === "error"
        ? "bg-destructive"
        : "bg-muted-foreground-3";
  const statusLabel = machineMeta?.label ?? target?.status ?? "online";
  const kindIcon = (className: string) =>
    machine ? (
      <Cloud className={className} />
    ) : (
      <TargetKindIcon kind={targetKind} className={className} />
    );

  const handleCopyPath = async () => {
    if (!effectiveCwd) return;
    if (await copyText(effectiveCwd)) {
      setCopiedPath(true);
      toast.success("Copied working directory");
      window.setTimeout(() => setCopiedPath(false), 1500);
    }
  };

  const handleSelectBranch = (sel: BranchPickerSelection) => {
    if (!thread) return;
    setThreadWorktree.mutate(
      {
        id: thread.id,
        input: {
          branch: sel.branch,
          base: sel.base,
          newBranch: sel.newBranch,
          mode: sel.mode,
        },
      },
      {
        onSuccess: (res) => {
          toast.success(
            res.thread.worktreePath
              ? `Switched to worktree (${res.thread.branch || sel.branch})`
              : `Switched to ${res.thread.branch || sel.branch}`,
          );
          setOpen(false);
          setView("summary");
        },
        onError: (err) => toast.error(err.message),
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
          <button
            type="button"
            data-slot="composer-target-footer"
            className="inline-flex h-6 max-w-full cursor-pointer items-center gap-1.5 rounded-md px-1.5 text-[12px] text-muted-foreground-2 outline-none transition-colors hover:bg-secondary/70 hover:text-foreground focus-visible:bg-secondary/70 focus-visible:text-foreground"
          />
        }
      >
        {kindIcon("size-3.5 shrink-0 text-muted-foreground-2")}
        <span className="max-w-[140px] truncate font-medium text-foreground/85">
          {targetName}
        </span>
        {machineMeta && (
          <span data-slot="footer-machine-status" className="shrink-0 text-muted-foreground-1">
            {machineMeta.label}
          </span>
        )}
        {isFolder && folderName && (
          <>
            <span className="text-muted-foreground-3" aria-hidden="true">
              ·
            </span>
            <span
              data-slot="footer-folder"
              className="inline-flex max-w-[160px] items-center gap-1 truncate text-muted-foreground-1"
            >
              <Folder className="size-3 shrink-0 text-muted-foreground-3" />
              <span className="truncate">Folder · {folderName}</span>
            </span>
          </>
        )}
        {(isWorktree || effectiveBranch) && (
          <>
            <span className="text-muted-foreground-3" aria-hidden="true">
              ·
            </span>
            {isWorktree && (
              <span className="shrink-0 text-muted-foreground-1">Worktree</span>
            )}
            {effectiveBranch && (
              <span className="inline-flex max-w-[160px] items-center gap-0.5 truncate font-mono text-[11.5px] text-muted-foreground-1">
                <GitBranch className="size-3 shrink-0 text-muted-foreground-3" />
                <span className="truncate">{effectiveBranch}</span>
              </span>
            )}
          </>
        )}
        <span
          className={cn("size-1.5 shrink-0 rounded-full", statusDotClass)}
          aria-label={statusLabel}
        />
        <ChevronUp
          className={cn(
            "size-3 shrink-0 text-muted-foreground-3 transition-transform duration-150",
            open && "rotate-180",
          )}
        />
      </PopoverTrigger>

      <PopoverContent
        side="top"
        align="start"
        sideOffset={8}
        className={cn(
          "gap-0 overflow-hidden p-0 transition-[width] duration-150",
          view === "branches" ? "w-80" : "w-72",
        )}
      >
        {view === "branches" && !isFolder ? (
          <div className="flex flex-col">
            <div className="flex items-center gap-1.5 border-b-[0.5px] border-border-1 px-2 py-2">
              <button
                type="button"
                onClick={() => setView("summary")}
                className="inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
                aria-label="Back"
              >
                <ChevronLeft className="size-3.5" />
              </button>
              <span className="text-[12.5px] font-semibold text-foreground">
                Branch &amp; Worktrees
              </span>
            </div>
            <BranchPicker
              targetId={thread.targetId}
              cwd={project?.cwd || effectiveCwd}
              currentBranch={effectiveBranch}
              currentWorktreePath={thread.worktreePath}
              disableCheckout={isStreaming}
              busy={setThreadWorktree.isPending}
              context="thread"
              onSelect={handleSelectBranch}
            />
          </div>
        ) : (
        <>
        {/* Target summary header */}
        <div className="flex flex-col gap-1 border-b border-border-1 px-3.5 py-3">
          <div className="flex items-center justify-between gap-2">
            <span className="truncate text-label font-semibold text-foreground">
              {targetName}
            </span>
            <span
              className={cn("size-2 shrink-0 rounded-full", statusDotClass)}
              title={statusLabel}
            />
          </div>
          <div className="flex flex-wrap items-center gap-1.5 text-caption text-muted-foreground-2">
            <span>
              {machineMeta
                ? `Cloud machine · ${machineMeta.label}`
                : isFolder
                  ? "Folder (not a git repository)"
                  : isWorktree
                    ? "Worktree"
                    : targetKindLabel(targetKind)}
            </span>
            {effectiveBranch && (
              <>
                <span aria-hidden="true">·</span>
                <span className="inline-flex items-center gap-1 font-mono text-[11.5px] text-muted-foreground-1">
                  <GitBranch className="size-3" />
                  <span>{effectiveBranch}</span>
                </span>
              </>
            )}
            {branchPr && (
              <>
                <span aria-hidden="true">·</span>
                <PullRequestBadge pr={branchPr} />
              </>
            )}
          </div>
          {effectiveCwd && (
            <p
              title={effectiveCwd}
              className="mt-0.5 truncate font-mono text-[11px] text-muted-foreground-3"
            >
              {compactPath(effectiveCwd)}
            </p>
          )}
        </div>

        {/* Action rows */}
        <div className="flex flex-col p-1.5">
          {machine && machineAsleep && (
            <button
              type="button"
              data-slot="footer-wake-machine"
              disabled={wakeMachine.isPending}
              onClick={() =>
                wakeMachine.mutate(machine.id, {
                  onSuccess: () => toast.success(`Waking ${machine.name}`),
                  onError: (err) => toast.error(err.message),
                })
              }
              className="flex w-full cursor-pointer items-center gap-2.5 rounded-md px-2.5 py-2 text-left text-caption text-foreground outline-none transition-colors hover:bg-secondary focus-visible:bg-secondary disabled:opacity-50"
            >
              <Sun className="size-3.5 shrink-0 text-muted-foreground-2" />
              <span className="min-w-0 flex-1 truncate">Wake machine</span>
            </button>
          )}
          {!isFolder && (
            <button
              type="button"
              data-slot="footer-switch-worktree"
              onClick={() => setView("branches")}
              className="flex w-full cursor-pointer items-center gap-2.5 rounded-md px-2.5 py-2 text-left text-caption text-foreground outline-none transition-colors hover:bg-secondary focus-visible:bg-secondary"
            >
              <FolderTree className="size-3.5 shrink-0 text-muted-foreground-2" />
              <span className="min-w-0 flex-1 truncate">
                Switch or create worktree
              </span>
              <ChevronRight className="size-3.5 shrink-0 text-muted-foreground-3" />
            </button>
          )}
          {project && (
            <button
              type="button"
              onClick={() => {
                setOpen(false);
                nav.push(`/projects/${project.id}`);
              }}
              className="flex w-full cursor-pointer items-center gap-2.5 rounded-md px-2.5 py-2 text-left text-caption text-foreground outline-none transition-colors hover:bg-secondary focus-visible:bg-secondary"
            >
              <FolderGit2 className="size-3.5 shrink-0 text-muted-foreground-2" />
              <span className="min-w-0 flex-1 truncate">
                Open {project.name}
              </span>
            </button>
          )}

          <button
            type="button"
            onClick={() => {
              setOpen(false);
              onOpenDiff();
            }}
            className="flex w-full cursor-pointer items-center gap-2.5 rounded-md px-2.5 py-2 text-left text-caption text-foreground outline-none transition-colors hover:bg-secondary focus-visible:bg-secondary"
          >
            <FileDiff className="size-3.5 shrink-0 text-muted-foreground-2" />
            <span className="min-w-0 flex-1 truncate">Review changes</span>
            {diffStats.hasChanges && (
              <span className="inline-flex shrink-0 items-center gap-1 font-mono text-[11px] tabular-nums">
                {diffStats.additions > 0 && (
                  <span className="text-diff-add">+{diffStats.additions}</span>
                )}
                {diffStats.deletions > 0 && (
                  <span className="text-diff-del">-{diffStats.deletions}</span>
                )}
              </span>
            )}
          </button>

          {effectiveCwd && (
            <button
              type="button"
              onClick={handleCopyPath}
              className="flex w-full cursor-pointer items-center gap-2.5 rounded-md px-2.5 py-2 text-left text-caption text-foreground outline-none transition-colors hover:bg-secondary focus-visible:bg-secondary"
            >
              {copiedPath ? (
                <Check className="size-3.5 shrink-0 text-success" />
              ) : (
                <Copy className="size-3.5 shrink-0 text-muted-foreground-2" />
              )}
              <span className="min-w-0 flex-1 truncate">
                Copy working directory
              </span>
            </button>
          )}

          <button
            type="button"
            onClick={() => {
              setOpen(false);
              nav.push(machine ? `/machines/${machine.id}` : "/machines");
            }}
            className="flex w-full cursor-pointer items-center gap-2.5 rounded-md px-2.5 py-2 text-left text-caption text-foreground outline-none transition-colors hover:bg-secondary focus-visible:bg-secondary"
          >
            <Server className="size-3.5 shrink-0 text-muted-foreground-2" />
            <span className="min-w-0 flex-1 truncate">
              {machine ? "Machine details" : "Manage machines"}
            </span>
          </button>
        </div>
        </>
        )}
      </PopoverContent>
    </Popover>
  );
}
