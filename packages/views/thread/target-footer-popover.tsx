import * as React from "react";
import {
  ArrowLeftRight,
  Check,
  ChevronLeft,
  ChevronRight,
  ChevronUp,
  Cloud,
  Copy,
  FileDiff,
  Folder,
  FolderGit2,
  GitBranch,
  Laptop,
  Plus,
  Server,
  Sun,
} from "lucide-react";
import {
  useCreateMachine,
  useMachine,
  useMachines,
  useMachinesConfig,
  useTargetGit,
  useTargets,
  useUpdateThread,
  useWakeMachine,
  type ExecutionTarget,
  type MachineView,
  type Project,
  type PullRequestInfo,
  type Thread,
} from "@ton618/core";
import {
  DotGridLoader,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Skeleton,
  cn,
  copyText,
  toast,
} from "@ton618/ui";
import { compactPath } from "../common/format";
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
    case "local":
    default:
      return <Laptop className={className} />;
  }
}

function targetKindLabel(kind: ExecutionTarget["kind"]): string {
  switch (kind) {
    case "ssh":
      return "SSH Devbox";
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
  /** True while a turn is active (disables runtime switching mid-turn). */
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
 * Runtime & branch strip anchored below the composer
 * (`💻 Local Machine · main ● ^` or `☁️ api-backend Active ● ^`) with an upward popover
 * for Capy-style cloud runtime switching, machine controls, diff review, and workspace info.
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
  const [view, setView] = React.useState<"summary" | "runtime">("summary");
  const [copiedPath, setCopiedPath] = React.useState(false);

  const wakeMachine = useWakeMachine();
  const updateThread = useUpdateThread();
  const createMachine = useCreateMachine();

  const runtimeViewOpen = open && view === "runtime";
  const machinesQuery = useMachines(undefined, { enabled: runtimeViewOpen });
  const machinesConfigQuery = useMachinesConfig({ enabled: runtimeViewOpen });
  const targetsQuery = useTargets({ enabled: runtimeViewOpen });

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

  const cloudMachines = (machinesQuery.data ?? []).filter((m) => !m.optimistic);
  const sizes = machinesConfigQuery.data?.sizes ?? [];
  const cloudEnabled = machinesConfigQuery.data?.enabled !== false;
  const localAndSshTargets = (targetsQuery.data ?? []).filter(
    (t) => !t.machineId && (t.kind === "local" || t.kind === "ssh"),
  );
  const switching = updateThread.isPending || createMachine.isPending;

  const handleCopyPath = async () => {
    if (!effectiveCwd) return;
    if (await copyText(effectiveCwd)) {
      setCopiedPath(true);
      toast.success("Copied working directory");
      window.setTimeout(() => setCopiedPath(false), 1500);
    }
  };

  const handleSwitchToMachine = (nextMachine: MachineView) => {
    if (isStreaming || switching) return;
    if (machine?.id === nextMachine.id) {
      setOpen(false);
      return;
    }
    updateThread.mutate(
      { id: thread.id, patch: { machineId: nextMachine.id } },
      {
        onSuccess: () => {
          toast.success(`Switched runtime to ${nextMachine.name}`);
          setOpen(false);
          setView("summary");
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  const handleSwitchToTarget = (nextTarget: ExecutionTarget) => {
    if (isStreaming || switching) return;
    if (!machine && target?.id === nextTarget.id) {
      setOpen(false);
      return;
    }
    updateThread.mutate(
      { id: thread.id, patch: { targetId: nextTarget.id } },
      {
        onSuccess: () => {
          toast.success(`Switched runtime to ${nextTarget.name}`);
          setOpen(false);
          setView("summary");
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  const handleContinueOnNewCloud = () => {
    if (isStreaming || switching) return;
    const defaultSize =
      sizes.find((s) => !s.locked)?.id ?? "small";
    const baseNameSeed = project?.name || thread.title || "cloud";
    const slug = baseNameSeed
      .toLowerCase()
      .replace(/[^a-z0-9]+/g, "-")
      .replace(/^-+|-+$/g, "")
      .slice(0, 18);
    const machineName = slug ? `${slug}-cloud` : undefined;
    createMachine.mutate(
      {
        name: machineName,
        projectId: thread.projectId || undefined,
        size: defaultSize,
        start: true,
      },
      {
        onSuccess: (created) => {
          updateThread.mutate(
            { id: thread.id, patch: { machineId: created.id } },
            {
              onSuccess: () => {
                toast.success(`Continuing on cloud (${created.name})`);
                setOpen(false);
                setView("summary");
              },
              onError: (err) => toast.error(err.message),
            },
          );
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
          view === "runtime" ? "w-80" : "w-72",
        )}
      >
        {view === "runtime" ? (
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
                {machine ? "Switch runtime" : "Continue on cloud"}
              </span>
            </div>

            {isStreaming && (
              <div className="border-b-[0.5px] border-border-1 bg-secondary/40 px-3 py-2 text-[11.5px] text-muted-foreground-1">
                Wait for the current turn to finish before switching runtime.
              </div>
            )}

            <div className="flex max-h-80 flex-col gap-2 overflow-y-auto p-1.5">
              {cloudEnabled && (
                <div className="flex flex-col gap-0.5">
                  <div className="px-2.5 pt-1 pb-0.5 text-[10.5px] font-medium tracking-[0.02em] text-muted-foreground-3 uppercase">
                    Cloud machines
                  </div>
                  <button
                    type="button"
                    data-slot="footer-new-cloud-machine"
                    disabled={isStreaming || switching}
                    onClick={handleContinueOnNewCloud}
                    className="flex w-full cursor-pointer items-center gap-2.5 rounded-md bg-secondary/45 px-2.5 py-2 text-left text-caption text-foreground outline-none transition-colors hover:bg-secondary focus-visible:bg-secondary disabled:cursor-not-allowed disabled:opacity-50"
                  >
                    {createMachine.isPending ? (
                      <DotGridLoader shape="sine_3x3" size={14} className="shrink-0 text-foreground" />
                    ) : (
                      <span className="inline-flex size-5 shrink-0 items-center justify-center rounded-md border-[0.5px] border-border-1 bg-card text-foreground">
                        <Plus className="size-3" />
                      </span>
                    )}
                    <div className="flex min-w-0 flex-1 flex-col">
                      <span className={cn("truncate font-medium", createMachine.isPending && "ton-shimmer")}>
                        {createMachine.isPending ? "Starting cloud machine…" : "New cloud machine"}
                      </span>
                      <span className="truncate text-[11px] text-muted-foreground-2">
                        Isolated Linux runtime · sleeps when idle
                      </span>
                    </div>
                  </button>

                  {machinesQuery.isLoading ? (
                    <div className="flex flex-col gap-1 px-2.5 py-1.5">
                      <Skeleton className="h-8 w-full rounded-md" />
                    </div>
                  ) : (
                    cloudMachines.map((m) => {
                      const meta = machineStatusMeta(m);
                      const isCurrent = machine?.id === m.id;
                      const sizeObj = sizes.find((s) => s.id === m.size);
                      return (
                        <button
                          key={m.id}
                          type="button"
                          disabled={isStreaming || switching}
                          onClick={() => handleSwitchToMachine(m)}
                          className="flex w-full cursor-pointer items-center gap-2.5 rounded-md px-2.5 py-2 text-left text-caption text-foreground outline-none transition-colors hover:bg-secondary focus-visible:bg-secondary disabled:cursor-not-allowed disabled:opacity-50"
                        >
                          <Cloud className="size-3.5 shrink-0 text-muted-foreground-2" />
                          <div className="flex min-w-0 flex-1 flex-col">
                            <span className="truncate font-medium text-foreground">
                              {m.name}
                            </span>
                            <span className="flex items-center gap-1.5 text-[11px] text-muted-foreground-2">
                              <span className={cn("size-1.5 shrink-0 rounded-full", meta.dotClass)} />
                              <span>{meta.label}</span>
                              {sizeObj && (
                                <>
                                  <span aria-hidden="true">·</span>
                                  <span>{sizeObj.label}</span>
                                </>
                              )}
                            </span>
                          </div>
                          {isCurrent && (
                            <Check className="size-3.5 shrink-0 text-foreground" />
                          )}
                        </button>
                      );
                    })
                  )}
                </div>
              )}

              <div className="flex flex-col gap-0.5 border-t-[0.5px] border-border-1 pt-1.5">
                <div className="px-2.5 pt-0.5 pb-0.5 text-[10.5px] font-medium tracking-[0.02em] text-muted-foreground-3 uppercase">
                  Local &amp; SSH
                </div>
                {targetsQuery.isLoading ? (
                  <div className="flex flex-col gap-1 px-2.5 py-1.5">
                    <Skeleton className="h-7 w-full rounded-md" />
                  </div>
                ) : (
                  localAndSshTargets.map((t) => {
                    const isCurrent = !machine && target?.id === t.id;
                    return (
                      <button
                        key={t.id}
                        type="button"
                        disabled={isStreaming || switching}
                        onClick={() => handleSwitchToTarget(t)}
                        className="flex w-full cursor-pointer items-center gap-2.5 rounded-md px-2.5 py-2 text-left text-caption text-foreground outline-none transition-colors hover:bg-secondary focus-visible:bg-secondary disabled:cursor-not-allowed disabled:opacity-50"
                      >
                        <TargetKindIcon
                          kind={t.kind}
                          className="size-3.5 shrink-0 text-muted-foreground-2"
                        />
                        <div className="flex min-w-0 flex-1 flex-col">
                          <span className="truncate font-medium text-foreground">
                            {t.name}
                          </span>
                          <span className="truncate text-[11px] text-muted-foreground-2">
                            {t.kind === "ssh"
                              ? t.ssh?.hostAlias || t.ssh?.host || "SSH devbox"
                              : "This computer"}
                          </span>
                        </div>
                        <span
                          className={cn(
                            "size-1.5 shrink-0 rounded-full",
                            t.status === "online" ? "bg-success" : "bg-muted-foreground-3",
                          )}
                        />
                        {isCurrent && (
                          <Check className="size-3.5 shrink-0 text-foreground" />
                        )}
                      </button>
                    );
                  })
                )}
              </div>
            </div>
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

              <button
                type="button"
                data-slot="footer-switch-runtime"
                onClick={() => setView("runtime")}
                className="flex w-full cursor-pointer items-center gap-2.5 rounded-md px-2.5 py-2 text-left text-caption text-foreground outline-none transition-colors hover:bg-secondary focus-visible:bg-secondary"
              >
                {machine ? (
                  <ArrowLeftRight className="size-3.5 shrink-0 text-muted-foreground-2" />
                ) : (
                  <Cloud className="size-3.5 shrink-0 text-muted-foreground-2" />
                )}
                <span className="min-w-0 flex-1 truncate">
                  {machine ? "Switch runtime" : "Continue on cloud"}
                </span>
                <ChevronRight className="size-3.5 shrink-0 text-muted-foreground-3" />
              </button>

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
