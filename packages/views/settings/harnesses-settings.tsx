import * as React from "react";
import { ArrowRight, Check, Download, RefreshCw, RotateCw, X } from "lucide-react";
import {
  useInstallHarness,
  useJobs,
  useProbeTarget,
  useTargets,
  type BackgroundJob,
  type ExecutionTarget,
  type HarnessId,
} from "@ton618/core";
import { IconButton, Button,
  HarnessLogo,
  Skeleton,
  SpinningLoader,
  TextShimmer,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  buttonVariants,
  cn,
  toast,
} from "@ton618/ui";
import { HARNESS_META, HARNESS_ORDER, formatRelativeTimeAgo } from "../common/format";
import { AppLink } from "../navigation";
import { DevboxKindIcon } from "../devboxes/devbox-kind-icon";
import { DEVBOX_KIND_LABEL, getDevboxKind, getDevboxSubtitle } from "../devboxes/devbox-utils";
import { JobProgressRow } from "../devboxes/job-progress";
import {
  countInstalled,
  finishedSince,
  harnessAuthLabel,
  resolveHarnessCell,
  shortVersion,
  type HarnessCellState,
} from "./harnesses/harness-matrix";
import { SettingsPageHeader, StatusDot } from "./settings-page-header";

/** Devbox column + one fixed column per harness. */
const GRID = "grid grid-cols-[minmax(11rem,1fr)_repeat(3,8.75rem)] items-center";

export function HarnessesSettings(): React.JSX.Element {
  const targetsQuery = useTargets();
  const jobsQuery = useJobs();
  const probeTarget = useProbeTarget();
  const [probingAll, setProbingAll] = React.useState(false);

  const targets = React.useMemo(() => targetsQuery.data ?? [], [targetsQuery.data]);
  const jobs = jobsQuery.data;

  // Toast + refetch when an install finishes. Core also invalidates on job.* socket frames;
  // this covers the polling path when the events socket is down.
  const lastStatuses = React.useRef(new Map<string, BackgroundJob["status"]>());
  const refetchTargets = targetsQuery.refetch;
  React.useEffect(() => {
    const done = finishedSince(lastStatuses.current, jobs);
    lastStatuses.current = new Map((jobs ?? []).map((job) => [job.id, job.status]));
    if (done.length === 0) return;
    void refetchTargets();
    for (const job of done) {
      const where = job.subtitle ? ` on ${job.subtitle}` : "";
      if (job.status === "completed") {
        toast.success(`${job.title.replace(/^Install /, "")} installed${where}`);
      } else {
        toast.error(`${job.title} failed${where}`, { description: job.error });
      }
    }
  }, [jobs, refetchTargets]);

  const handleProbeAll = async () => {
    setProbingAll(true);
    try {
      const results = await Promise.all(
        targets.map((t) =>
          probeTarget
            .mutateAsync(t.id)
            .then(() => true)
            .catch(() => false),
        ),
      );
      const failed = results.filter((ok) => !ok).length;
      if (failed === 0) toast.success(`Checked ${targets.length} ${targets.length === 1 ? "devbox" : "devboxes"}`);
      else toast.error(`${failed} of ${targets.length} devboxes could not be checked`);
    } finally {
      setProbingAll(false);
    }
  };

  return (
    <div className="@container flex min-w-0 flex-col gap-6">
      <SettingsPageHeader
        title="Harnesses"
        description="Coding CLIs on each devbox. Install missing ones in place."
        actions={
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={probingAll || targets.length === 0}
            onClick={() => void handleProbeAll()}
          >
            <RefreshCw className={cn("size-3.5", probingAll && "animate-spin")} />
            <span>Probe all</span>
          </Button>
        }
      />

      {targetsQuery.isError && !targetsQuery.data ? (
        <MatrixMessage
          title="Couldn't load devboxes"
          body={targetsQuery.error?.message ?? "The server did not respond."}
          action={
            <Button type="button" variant="outline" size="xs" onClick={() => void targetsQuery.refetch()}>
              <RotateCw className="size-3" />
              Try again
            </Button>
          }
        />
      ) : targetsQuery.isPending ? (
        <MatrixSkeleton />
      ) : targets.length === 0 ? (
        <MatrixMessage
          title="No devices or devboxes yet"
          body="Cloud sandboxes come with the harnesses installed. This page installs them on computers and devboxes you connect."
          action={
            <AppLink to="/devices" className={buttonVariants({ variant: "outline", size: "xs" })}>
              Open Devices
              <ArrowRight className="size-3" />
            </AppLink>
          }
        />
      ) : (
        <>
          <HarnessSummary targets={targets} />
          <HarnessMatrix targets={targets} jobs={jobs} />
        </>
      )}
    </div>
  );
}

function HarnessSummary({ targets }: { targets: readonly ExecutionTarget[] }): React.JSX.Element {
  return (
    <div className="grid grid-cols-1 divide-y-[0.5px] divide-border-1 overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card @lg:grid-cols-3 @lg:divide-x-[0.5px] @lg:divide-y-0">
      {HARNESS_ORDER.map((harness) => {
        const installed = countInstalled(targets, harness);
        return (
          <div
            key={harness}
            className="flex min-w-0 items-center justify-between gap-3 px-4 py-2.5 @lg:flex-col @lg:items-start @lg:justify-start @lg:gap-1 @lg:py-3"
          >
            <div className="flex items-center gap-2">
              <HarnessLogo harness={harness} size={14} />
              <span className="truncate text-label font-medium text-foreground">
                {HARNESS_META[harness].label}
              </span>
            </div>
            <span className="shrink-0 text-caption text-muted-foreground-2 tabular-nums">
              {installed === 0
                ? "Not installed anywhere"
                : targets.length === 1
                  ? "Installed"
                  : installed === targets.length
                    ? `On all ${targets.length} devboxes`
                    : `On ${installed} of ${targets.length} devboxes`}
            </span>
          </div>
        );
      })}
    </div>
  );
}

function HarnessMatrix({
  targets,
  jobs,
}: {
  targets: readonly ExecutionTarget[];
  jobs: readonly BackgroundJob[] | undefined;
}): React.JSX.Element {
  return (
    <section className="overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card">
      <div className="@xl:hidden">
        {targets.map((target, index) => (
          <MatrixRow
            key={target.id}
            target={target}
            jobs={jobs}
            last={index === targets.length - 1}
            stacked
          />
        ))}
      </div>
      <div className="hidden overflow-x-auto @xl:block">
        <div className="min-w-[560px]">
          <div className={cn(GRID, "h-9 border-b-[0.5px] border-border-1 text-micro font-medium text-muted-foreground-2")}>
            <span className="px-4">Devbox</span>
            {HARNESS_ORDER.map((harness) => (
              <span key={harness} className="flex items-center gap-1.5 px-3">
                <HarnessLogo harness={harness} size={12} />
                <span className="truncate">{HARNESS_META[harness].label}</span>
              </span>
            ))}
          </div>
          {targets.map((target, index) => (
            <MatrixRow
              key={target.id}
              target={target}
              jobs={jobs}
              last={index === targets.length - 1}
            />
          ))}
        </div>
      </div>
    </section>
  );
}

const MatrixRow = React.memo(function MatrixRow({
  target,
  jobs,
  last,
  stacked = false,
}: {
  target: ExecutionTarget;
  jobs: readonly BackgroundJob[] | undefined;
  last: boolean;
  stacked?: boolean;
}): React.JSX.Element {
  const probeTarget = useProbeTarget();
  const kind = getDevboxKind(target);
  const probing = probeTarget.isPending || target.status === "probing";

  const cells = React.useMemo(() => {
    const now = Date.now();
    return HARNESS_ORDER.map((harness) => ({
      harness,
      state: resolveHarnessCell(target, harness, jobs, now),
    }));
  }, [target, jobs]);

  // Running and recently failed installs get a full-width detail row with stage + logs.
  const detailJobs = cells.flatMap(({ state }) =>
    state.kind === "installing" || state.kind === "failed" ? [state.job] : [],
  );

  const tone =
    target.status === "online"
      ? "ok"
      : target.status === "error"
        ? "error"
        : target.status === "probing"
          ? "busy"
          : "off";

  const probe = () =>
    probeTarget.mutate(target.id, {
      onError: (err) => toast.error(err.message),
    });

  if (stacked) {
    return (
      <div className={cn("flex min-w-0 flex-col", !last && "border-b-[0.5px] border-border-1")}>
        <div className="flex min-w-0 items-center gap-2.5 px-4 pt-3 pb-1.5">
          <span className="flex size-7 shrink-0 items-center justify-center rounded-md bg-secondary text-muted-foreground-1">
            <DevboxKindIcon kind={kind} className="size-3.5" />
          </span>
          <div className="min-w-0 flex-1">
            <div className="flex min-w-0 items-center gap-1.5">
              <span className="truncate text-label font-medium text-foreground">{target.name}</span>
              <StatusDot tone={tone} />
            </div>
            <div className="truncate text-micro text-muted-foreground-2">
              {DEVBOX_KIND_LABEL[kind]}
              {target.lastProbedAt ? ` · checked ${formatRelativeTimeAgo(target.lastProbedAt)}` : " · not checked"}
            </div>
          </div>
          <IconButton
            type="button"
            variant="ghost"
            size="icon-sm"
            label={`Re-check ${target.name}`}
            disabled={probing}
            onClick={probe}
          >
            <RefreshCw className={cn("size-3.5", probing && "animate-spin")} />
          </IconButton>
        </div>
        <div className="flex min-w-0 flex-col px-4 pb-1.5">
          {cells.map(({ harness, state }) => (
            <div
              key={harness}
              className="flex min-h-11 min-w-0 items-center gap-2 border-t-[0.5px] border-border-1 first:border-t-0"
            >
              <HarnessLogo harness={harness} size={13} className="shrink-0" />
              <span className="min-w-0 shrink truncate text-caption text-foreground">{HARNESS_META[harness].label}</span>
              <div className="ml-auto flex min-w-0 justify-end">
                <HarnessCell target={target} harness={harness} state={state} align="end" />
              </div>
            </div>
          ))}
        </div>
        {detailJobs.length > 0 && (
          <div className="flex flex-col gap-2.5 px-4 pb-3">
            {detailJobs.map((job) => (
              <JobProgressRow key={job.id} job={job} />
            ))}
          </div>
        )}
      </div>
    );
  }

  return (
    <div className={cn("group/row", !last && "border-b-[0.5px] border-border-1")}>
      <div className={cn(GRID, "min-h-14 py-2")}>
        <div className="flex min-w-0 items-center gap-2.5 px-4">
          <span className="flex size-7 shrink-0 items-center justify-center rounded-md bg-secondary text-muted-foreground-1">
            <DevboxKindIcon kind={kind} className="size-3.5" />
          </span>
          <div className="min-w-0 flex-1">
            <div className="flex min-w-0 items-center gap-1.5">
              <span className="truncate text-label font-medium text-foreground">{target.name}</span>
              <StatusDot tone={tone} />
            </div>
            <div className="truncate text-micro text-muted-foreground-2" title={getDevboxSubtitle(target)}>
              {DEVBOX_KIND_LABEL[kind]}
              {target.lastProbedAt ? ` · checked ${formatRelativeTimeAgo(target.lastProbedAt)}` : " · not checked"}
            </div>
          </div>
          <IconButton
            type="button"
            variant="ghost"
            size="icon-xs"
            label={`Re-check ${target.name}`}
            disabled={probing}
            className={cn(
              "opacity-0 transition-opacity group-hover/row:opacity-100 focus-visible:opacity-100",
              probing && "opacity-100",
            )}
            onClick={probe}
          >
            <RefreshCw className={cn("size-3.5", probing && "animate-spin")} />
          </IconButton>
        </div>
        {cells.map(({ harness, state }) => (
          <HarnessCell key={harness} target={target} harness={harness} state={state} />
        ))}
      </div>
      {detailJobs.length > 0 && (
        <div className="flex flex-col gap-2.5 px-4 pb-3 pl-[3.25rem]">
          {detailJobs.map((job) => (
            <JobProgressRow key={job.id} job={job} />
          ))}
        </div>
      )}
    </div>
  );
});

function HarnessCell({
  target,
  harness,
  state,
  align = "start",
}: {
  target: ExecutionTarget;
  harness: HarnessId;
  state: HarnessCellState;
  /** `end`: single-line, right-aligned variant for the stacked (narrow) layout. */
  align?: "start" | "end";
}): React.JSX.Element {
  const install = useInstallHarness();
  const label = HARNESS_META[harness].label;
  const end = align === "end";
  const pad = end ? "px-0" : "px-3";

  const start = () =>
    install.mutate(
      { targetId: target.id, harness },
      { onError: (err) => toast.error(`Couldn't start ${label} install`, { description: err.message }) },
    );

  if (state.kind === "installing" || (install.isPending && state.kind !== "installed")) {
    // The row below carries the bar, stage and logs; the cell only marks where it's happening.
    return (
      <span className={cn("flex items-center gap-1.5 text-caption text-muted-foreground-1", pad)} aria-live="polite">
        <SpinningLoader size={11} />
        <TextShimmer tone="tertiary">Installing</TextShimmer>
      </span>
    );
  }

  if (state.kind === "installed") {
    const version = shortVersion(state.info.version);
    const auth = harnessAuthLabel(state.info.authState);
    if (end) {
      return (
        <span className="flex min-w-0 items-center gap-2 text-micro">
          {auth && (
            <span
              className={cn(
                "truncate",
                state.info.authState === "signed_out" ? "text-muted-foreground-3" : "text-muted-foreground-2",
              )}
            >
              {auth}
            </span>
          )}
          <span className="shrink-0 font-mono text-foreground tabular-nums">{version ? `v${version}` : "Installed"}</span>
          <Check className="size-3.5 shrink-0 text-foreground" strokeWidth={2.25} />
        </span>
      );
    }
    return (
      <Tooltip>
        <TooltipTrigger
          render={<div className="flex min-w-0 cursor-default flex-col gap-0.5 px-3" />}
        >
          <span className="flex min-w-0 items-center gap-1.5 text-caption text-foreground">
            <Check className="size-3.5 shrink-0" strokeWidth={2.25} />
            <span className="truncate font-mono text-micro tabular-nums">
              {version ? `v${version}` : "Installed"}
            </span>
          </span>
          {auth && (
            <span
              className={cn(
                "truncate pl-5 text-micro",
                state.info.authState === "signed_out" ? "text-muted-foreground-3" : "text-muted-foreground-2",
              )}
            >
              {auth}
            </span>
          )}
        </TooltipTrigger>
        <TooltipContent className="max-w-72">
          <div className="flex flex-col gap-0.5">
            <span>
              {label}
              {state.info.version ? ` · ${state.info.version}` : ""}
            </span>
            {state.info.path && <span className="font-mono text-micro opacity-80">{state.info.path}</span>}
            {state.info.accountLabel && <span className="opacity-80">{state.info.accountLabel}</span>}
          </div>
        </TooltipContent>
      </Tooltip>
    );
  }

  if (state.kind === "failed") {
    return (
      <div className={cn("flex min-w-0 items-center gap-1.5", pad)}>
        <Tooltip>
          <TooltipTrigger
            render={<span className="flex min-w-0 cursor-default items-center gap-1 text-caption text-destructive" />}
          >
            <X className="size-3.5 shrink-0" strokeWidth={2.25} />
            <span className="truncate">Failed</span>
          </TooltipTrigger>
          <TooltipContent className="max-w-72">
            {state.job.error || state.job.stage || "Install failed"}
          </TooltipContent>
        </Tooltip>
        <Button
          type="button"
          variant={end ? "outline" : "ghost"}
          size="xs"
          className={cn("ml-auto px-1.5", end ? "h-8 px-2.5" : "h-6")}
          onClick={start}
        >
          Retry
        </Button>
      </div>
    );
  }

  if (state.kind === "unavailable") {
    return (
      <span className={cn("text-caption text-muted-foreground-3", pad)} title={state.reason}>
        Offline
      </span>
    );
  }

  return (
    <div className={cn("flex min-w-0 flex-col gap-1", end ? "items-end" : "items-start", pad)}>
      <Button
        type="button"
        variant="outline"
        size="xs"
        className={cn("gap-1 px-2 text-micro", end ? "h-8 px-2.5" : "h-6")}
        aria-label={`Install ${label} on ${target.name}`}
        onClick={start}
      >
        <Download className="size-3" />
        Install now
      </Button>
    </div>
  );
}

function MatrixSkeleton(): React.JSX.Element {
  return (
    <div className="flex flex-col divide-y-[0.5px] divide-border-1 overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card">
      {[0, 1, 2].map((i) => (
        <div key={i} className={cn(GRID, "h-14")}>
          <div className="flex items-center gap-2.5 px-4">
            <Skeleton className="size-7" />
            <div className="flex flex-col gap-1.5">
              <Skeleton className="h-3 w-28" />
              <Skeleton className="h-2.5 w-20" />
            </div>
          </div>
          {HARNESS_ORDER.map((h) => (
            <div key={h} className="px-3">
              <Skeleton className="h-3 w-16" />
            </div>
          ))}
        </div>
      ))}
    </div>
  );
}

function MatrixMessage({
  title,
  body,
  action,
}: {
  title: string;
  body: string;
  action?: React.ReactNode;
}): React.JSX.Element {
  return (
    <div className="flex flex-col items-start gap-2 rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card px-4 py-5 shadow-card">
      <span className="text-label font-medium text-foreground">{title}</span>
      <span className="max-w-md text-caption text-muted-foreground-2">{body}</span>
      {action && <div className="pt-1">{action}</div>}
    </div>
  );
}
