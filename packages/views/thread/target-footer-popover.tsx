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
  useMachineMetrics,
  useMachines,
  useMachinesConfig,
  useTargetGit,
  useTargets,
  useUpdateThread,
  useWakeMachine,
  type ExecutionTarget,
  type MachineMetricSample,
  type MachineSize,
  type MachineView,
  type Project,
  type PullRequestInfo,
  type Thread,
  type TurnRecord,
} from "@ton618/core";
import {
  DotGridLoader,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Skeleton,
  TextShimmer,
  cn,
  copyText,
  toast,
} from "@ton618/ui";
import {
  buildAreaPath,
  buildLinePath,
  buildSeriesPoints,
  evenFractions,
  nearestIndex,
} from "../admin/chart-geometry";
import { compactPath } from "../common/format";
import { PullRequestBadge } from "../git/pr-badge";
import {
  isMachineAsleep,
  isMachineAwake,
  machineStatusMeta,
  percentOf,
  resolveDisplayStatus,
} from "../machines/machine-model";
import { useNow } from "../machines/use-live-ui";
import { useNavigation } from "../navigation";
import {
  combineMachineSamples,
  formatGiBOf,
  formatMachineFullSpec,
  formatMachineRowSpec,
  formatSampleTime,
  resolveCloudFooterTrigger,
  resolveCloudPopoverStatus,
} from "./target-footer-model";
import type { DiffChangeStats } from "./thread-metrics";

const GIB = 1024 ** 3;
const SPARK_W = 240;
const SPARK_H = 34;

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

/**
 * Compact interactive SVG sparkline for live machine CPU / Memory telemetry.
 * Single series uses ton618's graphite ink (`--chart-1`) with a subtle area wash
 * and a snapping hover crosshair that updates the header value cleanly in place.
 */
function MiniMetricSparkline({
  label,
  currentText,
  values,
  times,
  yMax,
  formatValue,
}: {
  label: string;
  currentText: string;
  values: readonly number[];
  times: readonly string[];
  yMax: number;
  formatValue: (value: number) => string;
}): React.JSX.Element {
  const [hoverIdx, setHoverIdx] = React.useState<number | null>(null);
  const boxRef = React.useRef<HTMLDivElement>(null);

  const xs = React.useMemo(
    () => (values.length === 1 ? [0.96] : evenFractions(values.length)),
    [values.length],
  );

  const { points, linePath, areaPath } = React.useMemo(() => {
    const pts = buildSeriesPoints(values, {
      width: SPARK_W,
      height: SPARK_H,
      yMax: yMax > 0 ? yMax : 1,
      xs,
    });
    return {
      points: pts,
      linePath: buildLinePath(pts, 4),
      areaPath: buildAreaPath(pts, SPARK_H),
    };
  }, [values, yMax, xs]);

  const activeIdx =
    hoverIdx !== null && hoverIdx >= 0 && hoverIdx < values.length
      ? hoverIdx
      : null;
  const activePoint = activeIdx !== null ? points[activeIdx] : null;
  const latestPoint = points.length > 0 ? points[points.length - 1] : null;
  const displayPoint = activePoint ?? latestPoint;

  const headerValue =
    activeIdx !== null ? formatValue(values[activeIdx]!) : currentText;
  const hoverTime =
    activeIdx !== null && times[activeIdx] ? formatSampleTime(times[activeIdx]!) : "";

  const handleMouseMove = (e: React.MouseEvent<HTMLDivElement>) => {
    if (values.length === 0 || !boxRef.current) return;
    const rect = boxRef.current.getBoundingClientRect();
    if (rect.width <= 0) return;
    const frac = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width));
    setHoverIdx(nearestIndex(frac, xs));
  };

  return (
    <div className="flex flex-col gap-1">
      <div className="flex items-baseline justify-between gap-2 text-[11.5px]">
        <span className="font-medium text-foreground/85">{label}</span>
        <span className="inline-flex items-baseline gap-1.5 text-muted-foreground-1 tabular-nums">
          {hoverTime && (
            <span className="text-[10.5px] text-muted-foreground-3">{hoverTime}</span>
          )}
          <span>{headerValue}</span>
        </span>
      </div>
      <div
        ref={boxRef}
        onMouseMove={handleMouseMove}
        onMouseLeave={() => setHoverIdx(null)}
        className="relative h-[34px] w-full cursor-crosshair select-none rounded-[4px] bg-secondary/35"
      >
        <svg
          viewBox={`0 0 ${SPARK_W} ${SPARK_H}`}
          preserveAspectRatio="none"
          aria-label={`${label}: ${currentText}`}
          className="block size-full overflow-visible"
        >
          {/* Subtle midline & baseline */}
          <line
            x1={0}
            y1={SPARK_H / 2}
            x2={SPARK_W}
            y2={SPARK_H / 2}
            stroke="var(--border-1)"
            strokeWidth={1}
            strokeDasharray="2 3"
            vectorEffect="non-scaling-stroke"
          />
          <line
            x1={0}
            y1={SPARK_H - 0.5}
            x2={SPARK_W}
            y2={SPARK_H - 0.5}
            stroke="var(--border-2)"
            strokeWidth={1}
            vectorEffect="non-scaling-stroke"
          />
          {areaPath && (
            <path d={areaPath} fill="var(--chart-1)" fillOpacity={0.08} />
          )}
          {linePath && (
            <path
              d={linePath}
              fill="none"
              stroke="var(--chart-1)"
              strokeWidth={1.75}
              strokeLinecap="round"
              strokeLinejoin="round"
              vectorEffect="non-scaling-stroke"
            />
          )}
        </svg>

        {activePoint && (
          <div
            aria-hidden="true"
            className="pointer-events-none absolute inset-y-0 w-px bg-border-3"
            style={{ left: `${(activePoint.x / SPARK_W) * 100}%` }}
          />
        )}
        {displayPoint && (
          <div
            aria-hidden="true"
            className="pointer-events-none absolute size-[6px] -translate-x-1/2 -translate-y-1/2 rounded-full ring-[1.5px] ring-popover"
            style={{
              left: `${(displayPoint.x / SPARK_W) * 100}%`,
              top: `${(displayPoint.y / SPARK_H) * 100}%`,
              background: "var(--chart-1)",
            }}
          />
        )}
      </div>
    </div>
  );
}

function CloudMetricsPanel({
  samples,
  size,
  loading,
}: {
  samples: readonly MachineMetricSample[];
  size?: MachineSize;
  loading: boolean;
}): React.JSX.Element {
  const latest = samples.length > 0 ? samples[samples.length - 1] : undefined;

  if (!latest) {
    if (loading) {
      return (
        <div
          data-slot="footer-machine-metrics-skeleton"
          aria-hidden="true"
          className="flex flex-col gap-2.5 border-b border-border-1 px-3.5 py-2.5"
        >
          <div className="flex flex-col gap-1">
            <div className="flex justify-between">
              <Skeleton className="h-3 w-8 rounded-[3px]" />
              <Skeleton className="h-3 w-9 rounded-[3px]" />
            </div>
            <Skeleton className="h-[34px] w-full rounded-[4px]" />
          </div>
          <div className="flex flex-col gap-1">
            <div className="flex justify-between">
              <Skeleton className="h-3 w-12 rounded-[3px]" />
              <Skeleton className="h-3 w-20 rounded-[3px]" />
            </div>
            <Skeleton className="h-[34px] w-full rounded-[4px]" />
          </div>
          <div className="flex flex-col gap-1.5">
            <div className="flex justify-between">
              <Skeleton className="h-3 w-8 rounded-[3px]" />
              <Skeleton className="h-3 w-16 rounded-[3px]" />
            </div>
            <Skeleton className="h-1.5 w-full rounded-full" />
          </div>
        </div>
      );
    }
    return (
      <div
        data-slot="footer-machine-metrics-empty"
        className="flex items-center gap-2 border-b border-border-1 px-3.5 py-2.5 text-[11.5px] text-muted-foreground-2"
      >
        <DotGridLoader size={9} label="Collecting metrics" className="shrink-0 text-muted-foreground-2" />
        <span>Collecting live resource metrics…</span>
      </div>
    );
  }

  const memLimit =
    latest.memLimitBytes > 0
      ? latest.memLimitBytes
      : size
        ? size.memoryGb * GIB
        : 0;
  const diskTotal =
    latest.diskTotalBytes > 0
      ? latest.diskTotalBytes
      : size
        ? size.diskGb * GIB
        : 0;

  const cpuValues = samples.map((s) => Math.max(0, Math.min(100, s.cpuPercent)));
  const memValues = samples.map((s) => Math.max(0, s.memUsedBytes));
  const times = samples.map((s) => s.time);

  const memYMax =
    memLimit > 0
      ? memLimit
      : Math.max(...memValues, 1);
  const diskPct = percentOf(latest.diskUsedBytes, diskTotal);

  return (
    <div
      data-slot="footer-machine-metrics"
      className="flex flex-col gap-2.5 border-b border-border-1 px-3.5 py-2.5"
    >
      <MiniMetricSparkline
        label="CPU"
        currentText={`${Math.round(latest.cpuPercent)}%`}
        values={cpuValues}
        times={times}
        yMax={100}
        formatValue={(v) => `${Math.round(v)}%`}
      />
      <MiniMetricSparkline
        label="Memory"
        currentText={formatGiBOf(latest.memUsedBytes, memLimit)}
        values={memValues}
        times={times}
        yMax={memYMax}
        formatValue={(v) => formatGiBOf(v, memLimit)}
      />
      <div className="flex flex-col gap-1.5">
        <div className="flex items-baseline justify-between gap-2 text-[11.5px]">
          <span className="font-medium text-foreground/85">Disk</span>
          <span className="text-muted-foreground-1 tabular-nums">
            {formatGiBOf(latest.diskUsedBytes, diskTotal)}
          </span>
        </div>
        <div
          role="meter"
          aria-label="Disk usage"
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={Math.round(diskPct)}
          className="h-1.5 overflow-hidden rounded-full bg-secondary"
        >
          <div
            className={cn(
              "h-full rounded-full transition-[width] duration-300 ease-out",
              diskPct >= 90
                ? "bg-destructive/80"
                : diskPct >= 75
                  ? "bg-warning"
                  : "bg-foreground/75",
            )}
            style={{ width: `${Math.max(diskPct > 0 ? 2 : 0, diskPct)}%` }}
          />
        </div>
      </div>
    </div>
  );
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
  /** Live turn wake/setup stage when a cloud machine is preparing for a turn. */
  machineStatus?: TurnRecord["machineStatus"];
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
 * (`💻 Local Machine · main ● ^` or `☁️ Cloud · Awake ● ^`) with an upward popover
 * for Capy-style cloud runtime specs, live status/metrics, switching, and workspace info.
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
  machineStatus,
}: TargetFooterPopoverProps): React.JSX.Element | null {
  const nav = useNavigation();
  const [open, setOpen] = React.useState(false);
  const [view, setView] = React.useState<"summary" | "runtime">("summary");
  const [copiedPath, setCopiedPath] = React.useState(false);

  const wakeMachine = useWakeMachine();
  const updateThread = useUpdateThread();
  const createMachine = useCreateMachine();

  const runtimeViewOpen = open && view === "runtime";

  // Cloud machine targets show "Cloud" + live status, hardware specs, and live metrics.
  const machineQuery = useMachine(target?.machineId, {
    refetchInterval: open && Boolean(target?.machineId) ? 5_000 : false,
  });
  const machine = machineQuery.data;
  const machinePending = Boolean(target?.machineId) && machineQuery.isLoading;

  const displayStatus = machine ? resolveDisplayStatus(machine) : undefined;
  const machineAwake = displayStatus ? isMachineAwake(displayStatus) : false;

  const machinesQuery = useMachines(undefined, { enabled: runtimeViewOpen });
  const machinesConfigQuery = useMachinesConfig({
    enabled: Boolean(target?.machineId) || runtimeViewOpen,
  });
  const targetsQuery = useTargets({ enabled: runtimeViewOpen });
  const metricsQuery = useMachineMetrics(machine?.id, "1h", {
    enabled:
      open &&
      view === "summary" &&
      Boolean(machine) &&
      (machineAwake || Boolean(machine?.latestMetrics)),
    refetchInterval: open && view === "summary" && machineAwake ? 5_000 : false,
  });

  // Live 1s clock while the cloud popover is open so sleep / keep-awake timers tick smoothly.
  const now = useNow(1000, open && Boolean(machine));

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
  const targetKind: ExecutionTarget["kind"] = target?.kind ?? "local";
  const targetName = target?.name ?? "Local Machine";

  const sizes = machinesConfigQuery.data?.sizes ?? [];
  const currentSize = machine ? sizes.find((s) => s.id === machine.size) : undefined;
  const cloudTrigger = machine
    ? resolveCloudFooterTrigger(machine, machineStatus)
    : undefined;
  const cloudPopoverStatus = machine
    ? resolveCloudPopoverStatus(machine, now, {
        isStreaming,
        turnMachineStatus: machineStatus,
      })
    : undefined;
  const canWakeMachine = Boolean(
    displayStatus && (isMachineAsleep(displayStatus) || displayStatus === "error"),
  );
  const metricSamples = machine
    ? combineMachineSamples(metricsQuery.data?.samples, machine.latestMetrics)
    : [];

  const statusDotClass = cloudTrigger
    ? cloudTrigger.dotClass
    : target?.status === "online" || !target
      ? "bg-success"
      : target.status === "error"
        ? "bg-destructive"
        : "bg-muted-foreground-3";
  const statusLabel = cloudTrigger?.label ?? target?.status ?? "online";
  const kindIcon = (className: string) =>
    machine ? (
      <Cloud className={className} />
    ) : (
      <TargetKindIcon kind={targetKind} className={className} />
    );

  const cloudMachines = (machinesQuery.data ?? []).filter((m) => !m.optimistic);
  const cloudEnabled = machinesConfigQuery.data?.enabled !== false;
  const defaultNewSize =
    sizes.find((s) => s.id === "large" && !s.locked) ??
    sizes.find((s) => !s.locked);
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
    const defaultSize = defaultNewSize?.id ?? "small";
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
          {machine ? "Cloud" : targetName}
        </span>
        {cloudTrigger && (
          <>
            <span className="text-muted-foreground-3" aria-hidden="true">
              ·
            </span>
            {cloudTrigger.shimmer ? (
              <TextShimmer
                data-slot="footer-machine-status"
                tone="secondary"
                className="max-w-[170px] truncate"
              >
                {cloudTrigger.label}
              </TextShimmer>
            ) : (
              <span
                data-slot="footer-machine-status"
                className="max-w-[170px] shrink-0 truncate text-muted-foreground-1"
              >
                {cloudTrigger.label}
              </span>
            )}
          </>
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
          view === "runtime" ? "w-80" : machine ? "w-[304px]" : "w-72",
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
                      <span className="truncate text-[11px] text-muted-foreground-2 tabular-nums">
                        {defaultNewSize
                          ? `${formatMachineRowSpec(defaultNewSize)} · sleeps when idle`
                          : "Isolated Linux runtime · sleeps when idle"}
                      </span>
                    </div>
                  </button>

                  {machinesQuery.isLoading ? (
                    <div className="flex flex-col gap-1 px-2.5 py-1.5">
                      <Skeleton className="h-9 w-full rounded-md" />
                    </div>
                  ) : (
                    cloudMachines.map((m) => {
                      const meta = machineStatusMeta(m);
                      const isCurrent = machine?.id === m.id;
                      const sizeObj = sizes.find((s) => s.id === m.size);
                      const rowDisplay = resolveDisplayStatus(m);
                      const rowStatusLabel = isMachineAwake(rowDisplay) ? "Awake" : meta.label;
                      return (
                        <button
                          key={m.id}
                          type="button"
                          disabled={isStreaming || switching}
                          onClick={() => handleSwitchToMachine(m)}
                          className="flex w-full cursor-pointer items-center gap-2.5 rounded-md px-2.5 py-2 text-left text-caption text-foreground outline-none transition-colors hover:bg-secondary focus-visible:bg-secondary disabled:cursor-not-allowed disabled:opacity-50"
                        >
                          <Cloud className="size-3.5 shrink-0 text-muted-foreground-2" />
                          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                            <div className="flex items-center justify-between gap-2">
                              <span className="truncate font-medium text-foreground">
                                {m.name}
                              </span>
                              <span className="inline-flex shrink-0 items-center gap-1 text-[11px] text-muted-foreground-2">
                                <span className={cn("size-1.5 shrink-0 rounded-full", meta.dotClass)} />
                                <span>{rowStatusLabel}</span>
                              </span>
                            </div>
                            <span className="truncate text-[11px] text-muted-foreground-2 tabular-nums">
                              {formatMachineRowSpec(sizeObj, m.size)}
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
            {machine && cloudPopoverStatus ? (
              <div
                data-slot="footer-cloud-header"
                className="flex flex-col gap-1 border-b border-border-1 px-3.5 py-3"
              >
                <div className="flex items-center justify-between gap-2">
                  <div className="flex min-w-0 items-baseline gap-1.5">
                    <span className="truncate text-[13.5px] font-semibold text-foreground">
                      {currentSize?.label ??
                        (machine.size.charAt(0).toUpperCase() + machine.size.slice(1))}
                    </span>
                    <span
                      title={machine.name}
                      className="truncate text-[11px] text-muted-foreground-3"
                    >
                      {machine.name}
                    </span>
                  </div>
                  <span className="inline-flex shrink-0 items-center gap-1.5 text-[11.5px] font-medium text-foreground/85">
                    <span
                      className={cn("size-1.5 shrink-0 rounded-full", cloudPopoverStatus.dotClass)}
                    />
                    <span>{cloudPopoverStatus.badgeLabel}</span>
                  </span>
                </div>

                {currentSize ? (
                  <div
                    data-slot="footer-cloud-specs"
                    className="text-[11.5px] text-muted-foreground-2 tabular-nums"
                  >
                    {formatMachineFullSpec(currentSize)}
                  </div>
                ) : machinesConfigQuery.isLoading ? (
                  <Skeleton className="h-3.5 w-36 rounded-[3px]" />
                ) : null}

                <div
                  data-slot="footer-cloud-live-status"
                  className="mt-0.5 flex items-center gap-1.5 text-[11.5px]"
                >
                  {cloudPopoverStatus.detailShimmer ? (
                    <>
                      <DotGridLoader
                        size={9}
                        label={cloudPopoverStatus.detailLine}
                        className="shrink-0 text-muted-foreground-1"
                      />
                      <TextShimmer tone="secondary" className="min-w-0 truncate">
                        {cloudPopoverStatus.detailLine}
                      </TextShimmer>
                    </>
                  ) : (
                    <span
                      className={cn(
                        "min-w-0 tabular-nums",
                        cloudPopoverStatus.isError
                          ? "line-clamp-2 text-destructive"
                          : "truncate text-muted-foreground-1",
                      )}
                      title={cloudPopoverStatus.detailLine}
                    >
                      {cloudPopoverStatus.detailLine}
                    </span>
                  )}
                </div>

                {(effectiveBranch || branchPr || effectiveCwd) && (
                  <div className="mt-1 flex flex-wrap items-center gap-x-1.5 gap-y-0.5 text-[11px] text-muted-foreground-3">
                    {effectiveBranch && (
                      <span className="inline-flex items-center gap-1 font-mono text-muted-foreground-2">
                        <GitBranch className="size-3" />
                        <span>{effectiveBranch}</span>
                      </span>
                    )}
                    {branchPr && (
                      <>
                        {effectiveBranch && <span aria-hidden="true">·</span>}
                        <PullRequestBadge pr={branchPr} />
                      </>
                    )}
                    {effectiveCwd && (
                      <>
                        {(effectiveBranch || branchPr) && <span aria-hidden="true">·</span>}
                        <span
                          title={effectiveCwd}
                          className="truncate font-mono text-muted-foreground-3"
                        >
                          {compactPath(effectiveCwd)}
                        </span>
                      </>
                    )}
                  </div>
                )}
              </div>
            ) : (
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
                    {isFolder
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
            )}

            {/* Live CPU / Memory / Disk telemetry for awake cloud machines */}
            {machine && (machineAwake || metricSamples.length > 0) && (
              <CloudMetricsPanel
                samples={metricSamples}
                size={currentSize}
                loading={metricsQuery.isLoading}
              />
            )}

            {/* Action rows */}
            <div className="flex flex-col p-1.5">
              {machine && canWakeMachine && (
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
