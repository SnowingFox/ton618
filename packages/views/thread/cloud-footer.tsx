import * as React from "react";
import {
  ArrowLeftRight,
  ChevronLeft,
  ChevronRight,
  ChevronUp,
  Cloud,
  GitBranch,
  History,
  Laptop,
  MoreHorizontal,
  Pause,
  Server,
  Square,
  TimerReset,
} from "lucide-react";
import {
  isAdminPrincipal,
  useCloudConfig,
  useExtendCloudSandbox,
  useKillCloudSandbox,
  usePauseCloudSandbox,
  useProjects,
  useTargets,
  useThreadCloudUsage,
  useThreadSandbox,
  useUpdateThread,
  useWhoAmI,
  type CloudConfig,
  type CloudSandbox,
  type CloudThreadUsage,
  type ExecutionTarget,
  type PullRequestInfo,
  type Thread,
  type TurnRecord,
} from "@ton618/core";
import {
  Button,
  DotGridLoader,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  DurationRoll,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Skeleton,
  TextShimmer,
  cn,
  toast,
} from "@ton618/ui";
import {
  cloudFooterRows,
  cloudFooterState,
  cloudServiceLabel,
  cloudStateMeta,
  formatCloudSize,
  isCloudSandboxLive,
  runtimeSwitchError,
  isCloudSandboxTicking,
  shortRequestId,
} from "../cloud/cloud-model";
import { CopyableId } from "../cloud/cloud-state";
import { CloudStateMark } from "../cloud/cloud-state";
import { PullRequestBadge } from "../git/pr-badge";
import { useNavigation } from "../navigation";
import { useNow } from "../machines/use-live-ui";
import { useThreadReadOnly } from "./thread-read-only";

export interface CloudFooterSegment {
  key: "cloud" | "state" | "branch";
  label: string;
  live?: boolean;
}

/**
 * Ordered, non-empty footer segments for `CloudTargetFooter` (joined with `·`).
 * Drops empty or whitespace-only state/branch values so adjacent middots (`· ·`) never render.
 */
export function cloudFooterSegments(input: {
  state?: { label?: string | null; live?: boolean } | null;
  failedStage?: boolean;
  branch?: string | null;
}): CloudFooterSegment[] {
  const segments: CloudFooterSegment[] = [{ key: "cloud", label: "Cloud" }];
  const stateLabel = input.failedStage
    ? "Couldn't start"
    : (input.state?.label ?? "").trim();
  if (stateLabel) {
    segments.push({
      key: "state",
      label: stateLabel,
      live: !input.failedStage && Boolean(input.state?.live),
    });
  }
  const branchLabel = (input.branch ?? "").trim();
  if (branchLabel) {
    segments.push({ key: "branch", label: branchLabel });
  }
  return segments;
}

/**
 * The composer footer for a thread in the cloud (TON-204, design §8.1): "☁ Cloud · Running ˄"
 * with the sandbox's live state, and an upward popover with what it runs on, how long it ran,
 * when it pauses, and the owner's ⋯ (Extend, Pause now, End sandbox). Size has no picker here;
 * it comes from the project's setup.
 */
export function CloudTargetFooter({
  thread,
  branch,
  branchPr,
  isStreaming = false,
  sandboxStatus,
}: {
  thread: Thread;
  branch?: string;
  branchPr?: PullRequestInfo;
  isStreaming?: boolean;
  /** The live turn's sandbox stage (sandbox_status), until ready. */
  sandboxStatus?: TurnRecord["sandboxStatus"];
}): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  const [view, setView] = React.useState<"summary" | "runtime">("summary");
  const sandboxQuery = useThreadSandbox(thread.id);
  const configQuery = useCloudConfig();
  // The thread's sandboxes (count, cost) and its newest one, live or ended: refetched while the
  // popover is open so it follows a sandbox that ended or a new one that started (TON-209).
  const usageQuery = useThreadCloudUsage(thread.id, { enabled: open, refetchInterval: open ? 15_000 : false });
  const sandbox = sandboxQuery.data ?? null;
  const state = cloudFooterState(sandbox, sandboxStatus?.stage);
  const failedStage = sandboxStatus?.stage === "failed";
  const ticking = Boolean(sandbox && isCloudSandboxTicking(sandbox));
  // Ticks while open: "Running for" counts up and "Ends in" counts down between server updates.
  const now = useNow(1000, open && (ticking || Boolean(sandbox?.expiresAt)));
  const { refetch: refetchSandbox } = sandboxQuery;
  // A sandbox that started or ended while the popover was closed: refresh on open.
  React.useEffect(() => {
    if (open) void refetchSandbox();
  }, [open, refetchSandbox]);

  if (sandboxQuery.isLoading && !sandboxStatus) return <CloudFooterSkeleton />;

  const effectiveBranch = branch || thread.branch;
  const segments = cloudFooterSegments({
    state,
    failedStage,
    branch: effectiveBranch,
  });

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
            data-cloud-state={state?.label ?? "none"}
            className="inline-flex h-6 max-w-full cursor-pointer items-center gap-1.5 rounded-md px-1.5 text-caption text-muted-foreground-2 outline-none transition-colors hover:bg-secondary/70 hover:text-foreground focus-visible:bg-secondary/70 focus-visible:text-foreground"
          />
        }
      >
        <Cloud className="size-3.5 shrink-0 text-muted-foreground-2" />
        {segments.map((seg, idx) => (
          <React.Fragment key={seg.key}>
            {idx > 0 && (
              <span className="text-muted-foreground-3" aria-hidden="true">
                ·
              </span>
            )}
            {seg.key === "cloud" ? (
              <span className="font-medium text-foreground/85">{seg.label}</span>
            ) : seg.key === "state" ? (
              seg.live ? (
                <TextShimmer data-slot="footer-cloud-state" tone="secondary" className="shrink-0">
                  {seg.label}
                </TextShimmer>
              ) : (
                <span data-slot="footer-cloud-state" className="shrink-0 text-muted-foreground-1">
                  {seg.label}
                </span>
              )
            ) : (
              <span className="inline-flex max-w-[160px] items-center gap-0.5 truncate font-mono text-micro text-muted-foreground-1">
                <GitBranch className="size-3 shrink-0 text-muted-foreground-3" />
                <span className="truncate">{seg.label}</span>
              </span>
            )}
          </React.Fragment>
        ))}
        <span className="inline-flex size-3 shrink-0 items-center justify-center">
          {state?.live ? (
            <DotGridLoader size={9} label={state.label} className="text-muted-foreground-1" />
          ) : (
            <span
              aria-label={state?.label ?? "Cloud"}
              className={cn(
                "size-1.5 rounded-full",
                failedStage ? "bg-destructive/60" : (state?.dotClass ?? "bg-muted-foreground-3"),
              )}
            />
          )}
        </span>
        <ChevronUp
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
          "gap-0 overflow-hidden p-0 transition-[width] duration-150 ease-out motion-reduce:transition-none",
          view === "runtime" ? "w-80" : "w-72",
        )}
      >
        {view === "runtime" ? (
          <MoveToDeviceView
            thread={thread}
            isStreaming={isStreaming}
            onBack={() => setView("summary")}
            onDone={() => {
              setOpen(false);
              setView("summary");
            }}
          />
        ) : (
          <CloudFooterSummary
            thread={thread}
            sandbox={sandbox}
            usage={usageQuery.data}
            config={configQuery.data}
            sandboxStatus={sandboxStatus}
            branch={effectiveBranch}
            branchPr={branchPr}
            now={now}
            onSwitch={() => setView("runtime")}
            onClose={() => setOpen(false)}
          />
        )}
      </PopoverContent>
    </Popover>
  );
}

/** Same footprint as the trigger: switching threads never moves the composer. */
export function CloudFooterSkeleton(): React.JSX.Element {
  return (
    <div
      data-slot="composer-target-footer-skeleton"
      aria-hidden="true"
      className="inline-flex h-6 items-center gap-1.5 px-1.5"
    >
      <Cloud className="size-3.5 text-muted-foreground-3" />
      <Skeleton className="h-3 w-24 rounded-[3px]" />
      <Skeleton className="h-3 w-20 rounded-[3px]" />
      <Skeleton className="size-1.5 rounded-full" />
    </div>
  );
}

export function CloudFooterSummary({
  thread,
  sandbox,
  usage,
  config,
  sandboxStatus,
  branch,
  branchPr,
  now,
  onSwitch,
  onClose,
}: {
  thread: Thread;
  sandbox: CloudSandbox | null;
  usage?: CloudThreadUsage;
  config: CloudConfig | undefined;
  sandboxStatus?: TurnRecord["sandboxStatus"];
  branch?: string;
  branchPr?: PullRequestInfo;
  now: number;
  onSwitch: () => void;
  onClose: () => void;
}): React.JSX.Element {
  const nav = useNavigation();
  const readOnly = useThreadReadOnly();
  const live = sandbox && isCloudSandboxLive(sandbox) ? sandbox : null;
  const meta = live ? cloudStateMeta(live) : null;
  const sizes = config?.sizes ?? [];
  const sizeText = live
    ? formatCloudSize(live, sizes)
    : formatCloudSize({ size: config?.defaultSize }, sizes);
  const provider = live ? cloudServiceLabel(live) : config?.provider?.label;
  const starting = sandboxStatus && sandboxStatus.stage !== "ready" && sandboxStatus.stage !== "failed";
  const latest = usage?.latest ?? null;
  const ended = !live && latest && !isCloudSandboxLive(latest) && !starting ? latest : null;

  let badge: React.ReactNode;
  if (starting) {
    badge = (
      <span className="inline-flex items-center gap-1.5">
        <DotGridLoader size={9} label="Starting" className="text-muted-foreground-1" />
        <span>{sandboxStatus?.stage === "resuming" ? "Resuming" : "Starting"}</span>
      </span>
    );
  } else if (meta) {
    badge = (
      <span className="inline-flex items-center gap-1.5">
        <CloudStateMark meta={meta} size={9} />
        <span>{meta.label}</span>
      </span>
    );
  } else if (ended) {
    badge = <span className="text-muted-foreground-2">Ended</span>;
  } else {
    badge = <span className="text-muted-foreground-2">Not started</span>;
  }

  const rows = cloudFooterRows({
    live,
    latest,
    usage,
    idleAction: config?.limits.idleAction,
    idleAfterSeconds: config?.limits.idleAfterSeconds,
    pausedRetentionSeconds: config?.limits.pausedRetentionSeconds,
    starting: Boolean(starting),
    now,
  });
  // The sandbox the rows describe (its id and request id, for debugging).
  const shown = live ?? ended;

  return (
    <div data-slot="footer-cloud-summary" className="flex flex-col">
      <div className="flex flex-col gap-1 border-b-[0.5px] border-border-1 px-3.5 py-3">
        <div className="flex items-center justify-between gap-2">
          <span className="inline-flex min-w-0 items-center gap-2 text-label font-semibold text-foreground">
            <Cloud className="size-3.5 shrink-0 text-muted-foreground-2" />
            Cloud
          </span>
          <span className="inline-flex shrink-0 items-center gap-1 text-caption font-medium text-foreground/85">
            {badge}
            {live && !readOnly && <CloudOwnerMenu sandbox={live} config={config} />}
          </span>
        </div>
        {(provider || sizeText) && (
          <span className="truncate text-caption text-muted-foreground-2 tabular-nums">
            {[provider, sizeText].filter(Boolean).join(" · ")}
          </span>
        )}
        {(branch || branchPr) && (
          <span className="mt-0.5 flex flex-wrap items-center gap-x-1.5 text-[11px] text-muted-foreground-3">
            {branch && (
              <span className="inline-flex items-center gap-1 font-mono text-muted-foreground-2">
                <GitBranch className="size-3" />
                <span>{branch}</span>
              </span>
            )}
            {branchPr && (
              <>
                {branch && <span aria-hidden="true">·</span>}
                <PullRequestBadge pr={branchPr} />
              </>
            )}
          </span>
        )}
      </div>

      {rows.length > 0 && (
        <dl
          data-slot="footer-cloud-rows"
          data-sandbox-id={shown?.id ?? ""}
          className="flex flex-col gap-1 border-b-[0.5px] border-border-1 px-3.5 py-2.5 text-caption"
        >
          {rows.map((r) => (
            <div key={r.key} data-row={r.key} className="flex items-baseline justify-between gap-3">
              <dt className="shrink-0 text-muted-foreground-2">{r.label}</dt>
              <dd className="min-w-0 truncate text-right text-foreground/85 tabular-nums">
                {r.kind === "duration" ? <DurationRoll ms={r.ms ?? 0} /> : r.text}
              </dd>
            </div>
          ))}
          {shown?.requestId && (
            <div data-row="request" className="flex items-baseline justify-between gap-3">
              <dt className="shrink-0 text-muted-foreground-2">Request</dt>
              <dd className="min-w-0 text-right text-muted-foreground-1">
                <CopyableId value={shown.requestId} display={shortRequestId(shown.requestId)} label="Request ID" className="text-[12px]" />
              </dd>
            </div>
          )}
        </dl>
      )}

      <div className="flex flex-col p-1.5">
        <button
          type="button"
          data-slot="footer-cloud-history"
          onClick={() => {
            onClose();
            nav.push(shown ? `/devices/cloud/${encodeURIComponent(shown.id)}` : `/devices/cloud`);
          }}
          className="flex w-full cursor-pointer items-center gap-2.5 rounded-md px-2.5 py-2 text-left text-caption text-foreground outline-none transition-colors hover:bg-secondary focus-visible:bg-secondary"
        >
          <History className="size-3.5 shrink-0 text-muted-foreground-2" />
          <span className="min-w-0 flex-1 truncate">Open in Cloud history</span>
          <ChevronRight className="size-3.5 shrink-0 text-muted-foreground-3" />
        </button>
        {!readOnly && (
          <button
            type="button"
            data-slot="footer-switch-runtime"
            onClick={onSwitch}
            className="flex w-full cursor-pointer items-center gap-2.5 rounded-md px-2.5 py-2 text-left text-caption text-foreground outline-none transition-colors hover:bg-secondary focus-visible:bg-secondary"
          >
            <ArrowLeftRight className="size-3.5 shrink-0 text-muted-foreground-2" />
            <span className="min-w-0 flex-1 truncate">Continue on a device…</span>
            <ChevronRight className="size-3.5 shrink-0 text-muted-foreground-3" />
          </button>
        )}
      </div>
      {thread.runOn === "cloud" && !live && sandboxStatus?.requestId && (
        <span className="sr-only">Request {sandboxStatus.requestId}</span>
      )}
    </div>
  );
}

/** ⋯ in the popover header for the sandbox owner (or an admin): Extend, Pause now, End. */
function CloudOwnerMenu({
  sandbox,
  config,
}: {
  sandbox: CloudSandbox;
  config: CloudConfig | undefined;
}): React.JSX.Element | null {
  const whoami = useWhoAmI();
  const pause = usePauseCloudSandbox();
  const extend = useExtendCloudSandbox();
  const kill = useKillCloudSandbox();
  const [confirmEnd, setConfirmEnd] = React.useState(false);
  const canManage =
    isAdminPrincipal(whoami.data) || (whoami.data?.userId && whoami.data.userId === sandbox.ownerUserId);
  if (!canManage || sandbox.state === "killing") return null;
  const running = sandbox.state === "running";
  const canPause = running && !sandbox.busy && config?.provider?.pause !== false;
  const onErr = (e: Error) => toast.error(e.message);
  return (
    <DropdownMenu
      onOpenChange={(o) => {
        if (!o) setConfirmEnd(false);
      }}
    >
      <DropdownMenuTrigger
        render={
          <button
            type="button"
            aria-label="Sandbox actions"
            data-slot="footer-cloud-menu"
            className="inline-flex size-6 cursor-pointer items-center justify-center rounded-[4px] text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/25"
          />
        }
      >
        <MoreHorizontal className="size-3.5" />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" side="top" className="w-52 flat-overlay">
        {running && (
          <DropdownMenuItem
            disabled={extend.isPending}
            onClick={() =>
              extend.mutate({ id: sandbox.id, minutes: 60 }, { onSuccess: () => toast.success("Extended by 1 hour"), onError: onErr })
            }
          >
            <TimerReset className="size-3.5" />
            <span className="flex-1">Extend 1 hour</span>
          </DropdownMenuItem>
        )}
        {running && (
          <DropdownMenuItem
            disabled={!canPause || pause.isPending}
            onClick={() => pause.mutate({ id: sandbox.id }, { onSuccess: () => toast.success("Pausing sandbox"), onError: onErr })}
          >
            <Pause className="size-3.5" />
            <span className="flex-1">Pause now</span>
            {sandbox.busy && <span className="text-micro text-muted-foreground-3">after the turn</span>}
          </DropdownMenuItem>
        )}
        {running && <DropdownMenuSeparator />}
        {confirmEnd ? (
          <DropdownMenuItem
            closeOnClick
            disabled={kill.isPending}
            onClick={() => kill.mutate({ id: sandbox.id }, { onSuccess: () => toast.success("Ending sandbox"), onError: onErr })}
            className="text-destructive data-[highlighted]:text-destructive"
          >
            <Square className="size-3.5" />
            <span className="flex-1">Confirm: end sandbox</span>
          </DropdownMenuItem>
        ) : (
          <DropdownMenuItem
            closeOnClick={false}
            onClick={() => setConfirmEnd(true)}
            className="text-destructive data-[highlighted]:text-destructive"
          >
            <Square className="size-3.5" />
            <span className="flex-1">End sandbox</span>
          </DropdownMenuItem>
        )}
        {confirmEnd && (
          <p className="px-2 pt-0.5 pb-1.5 text-micro text-muted-foreground-2">
            Its disk is deleted; pushed work is safe. The next message starts a fresh sandbox.
          </p>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

/** "Continue on a device": the thread leaves the cloud for one of your devices. */
function MoveToDeviceView({
  thread,
  isStreaming,
  onBack,
  onDone,
}: {
  thread: Thread;
  isStreaming: boolean;
  onBack: () => void;
  onDone: () => void;
}): React.JSX.Element {
  const targetsQuery = useTargets();
  const updateThread = useUpdateThread();
  const [note, setNote] = React.useState<string | null>(null);
  const devices = (targetsQuery.data ?? []).filter(
    (t) => !t.machineId && (t.kind === "local" || t.kind === "ssh"),
  );
  const move = (t: ExecutionTarget) => {
    if (isStreaming || updateThread.isPending) return;
    updateThread.mutate(
      { id: thread.id, patch: { targetId: t.id } },
      {
        onSuccess: () => {
          toast.success(`Continuing on ${t.name}`);
          onDone();
        },
        onError: (err) => {
          const r = runtimeSwitchError(err);
          if (r.quiet) setNote(r.message);
          else toast.error(r.message);
        },
      },
    );
  };
  return (
    <div className="flex flex-col">
      <RuntimeHeader title="Continue on a device" onBack={onBack} />
      {isStreaming && <StreamingNote />}
      {note && !isStreaming && (
        <p role="status" className="border-b-[0.5px] border-border-1 bg-secondary/40 px-3 py-2 text-[11.5px] text-muted-foreground-1">
          {note}
        </p>
      )}
      <p className="px-3.5 pt-2.5 pb-1 text-caption text-muted-foreground-2">
        The next message runs on the device. Uncommitted work is saved as a WIP commit on the thread's branch, then the sandbox ends.
      </p>
      <div className="flex max-h-72 flex-col gap-0.5 overflow-y-auto p-1.5">
        {targetsQuery.isLoading ? (
          <Skeleton className="mx-1 my-1 h-8 rounded-md" />
        ) : devices.length === 0 ? (
          <span className="px-2.5 py-2 text-caption text-muted-foreground-2">No devices yet. Add one on Devices.</span>
        ) : (
          devices.map((t) => <DeviceRow key={t.id} target={t} disabled={isStreaming || updateThread.isPending} onClick={() => move(t)} />)
        )}
      </div>
    </div>
  );
}

export function RuntimeHeader({ title, onBack }: { title: string; onBack: () => void }): React.JSX.Element {
  return (
    <div className="flex items-center gap-1.5 border-b-[0.5px] border-border-1 px-2 py-2">
      <button
        type="button"
        onClick={onBack}
        className="inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
        aria-label="Back"
      >
        <ChevronLeft className="size-3.5" />
      </button>
      <span className="text-[12.5px] font-semibold text-foreground">{title}</span>
    </div>
  );
}

export function StreamingNote(): React.JSX.Element {
  return (
    <div className="border-b-[0.5px] border-border-1 bg-secondary/40 px-3 py-2 text-[11.5px] text-muted-foreground-1">
      Wait for the current turn to finish before moving the thread.
    </div>
  );
}

export function DeviceRow({
  target,
  current,
  disabled,
  onClick,
}: {
  target: ExecutionTarget;
  current?: boolean;
  disabled?: boolean;
  onClick: () => void;
}): React.JSX.Element {
  const Icon = target.kind === "ssh" ? Server : Laptop;
  return (
    <button
      type="button"
      disabled={disabled}
      onClick={onClick}
      aria-current={current ? "true" : undefined}
      className="flex w-full cursor-pointer items-center gap-2.5 rounded-md px-2.5 py-2 text-left text-caption text-foreground outline-none transition-colors hover:bg-secondary focus-visible:bg-secondary disabled:cursor-not-allowed disabled:opacity-50"
    >
      <Icon className="size-3.5 shrink-0 text-muted-foreground-2" />
      <span className="flex min-w-0 flex-1 flex-col">
        <span className="truncate font-medium">{target.name}</span>
        <span className="truncate text-[11px] text-muted-foreground-2">
          {target.kind === "ssh" ? target.ssh?.host || target.ssh?.hostAlias || "SSH host" : "This computer"}
        </span>
      </span>
      <span
        className={cn("size-1.5 shrink-0 rounded-full", target.status === "online" ? "bg-success/70" : "bg-muted-foreground-3")}
      />
      {current && <span className="text-micro text-muted-foreground-3">current</span>}
    </button>
  );
}

/**
 * "Continue in cloud" (owner's wording) for a device thread: one line of explanation and one
 * outline action. The second sentence appears only when the device's checkout has changes.
 */
export function ContinueInCloudPanel({
  thread,
  targetName,
  branch,
  dirty,
  isStreaming,
  onDone,
}: {
  thread: Thread;
  targetName?: string;
  branch?: string;
  dirty?: boolean;
  isStreaming: boolean;
  onDone: () => void;
}): React.JSX.Element {
  const configQuery = useCloudConfig();
  const updateThread = useUpdateThread();
  const projectsQuery = useProjects();
  const [note, setNote] = React.useState<string | null>(null);
  const enabled = configQuery.data?.enabled;
  // A folder project (no git remote) has no code to fetch there (TON-209): say so before moving.
  const project = thread.projectId ? projectsQuery.data?.find((p) => p.id === thread.projectId) : undefined;
  const noRemote = Boolean(project && !project.repoUrl?.trim());
  if (configQuery.isLoading) {
    return (
      <div className="flex flex-col gap-2 px-3.5 py-3">
        <Skeleton className="h-3 w-full rounded-[3px]" />
        <Skeleton className="h-3 w-2/3 rounded-[3px]" />
        <Skeleton className="ml-auto h-7 w-32 rounded-[4px]" />
      </div>
    );
  }
  if (!enabled) {
    return (
      <p data-slot="continue-in-cloud-off" className="px-3.5 py-3 text-caption text-muted-foreground-2">
        Cloud isn't set up on this server.
      </p>
    );
  }
  const go = () => {
    if (isStreaming || updateThread.isPending) return;
    setNote(null);
    updateThread.mutate(
      { id: thread.id, patch: { runOn: "cloud" } },
      {
        onSuccess: () => {
          toast.success("The next message runs in the cloud");
          onDone();
        },
        onError: (err) => {
          const r = runtimeSwitchError(err);
          if (r.quiet) setNote(r.message);
          else toast.error(r.message);
        },
      },
    );
  };
  return (
    <div data-slot="continue-in-cloud" className="flex flex-col gap-3 px-3.5 py-3">
      <p className="text-caption leading-[18px] text-muted-foreground-1">
        The next message runs in a fresh cloud sandbox
        {branch ? (
          <>
            {" "}on <span className="font-mono text-[11.5px] text-foreground/85">{branch}</span>
          </>
        ) : null}
        .{dirty ? ` Uncommitted changes stay on ${targetName || "this device"}.` : ""}
      </p>
      {noRemote && (
        <p data-slot="continue-in-cloud-no-remote" className="text-caption leading-[18px] text-muted-foreground-2">
          No git remote: the cloud starts empty.
        </p>
      )}
      {note && (
        <p data-slot="continue-in-cloud-note" role="status" className="text-caption leading-[18px] text-muted-foreground-2">
          {note}
        </p>
      )}
      <div className="flex justify-end">
        <Button
          variant="outline"
          size="sm"
          data-slot="continue-in-cloud-action"
          disabled={isStreaming || updateThread.isPending}
          onClick={go}
        >
          {updateThread.isPending ? <DotGridLoader size={9} label="Moving" /> : <Cloud />}
          Continue in cloud
        </Button>
      </div>
    </div>
  );
}
