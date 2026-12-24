import * as React from "react";
import {
  ChevronLeft,
  ChevronRight,
  ChevronUp,
  Cloud,
  Download,
  FileDiff,
  GitBranch,
  History,
  Laptop,
  MoreHorizontal,
  Pause,
  Play,
  Server,
  Square,
  TimerReset,
} from "lucide-react";
import {
  isAdminPrincipal,
  useApi,
  useCloudConfig,
  useExtendCloudSandbox,
  useKillCloudSandbox,
  usePauseCloudSandbox,
  useResumeCloudSandbox,
  useTargets,
  useThreadCloudChanges,
  useThreadCloudUsage,
  useThreadSandbox,
  useUpdateThread,
  useWhoAmI,
  type CloudConfig,
  type CloudSandbox,
  type ExecutionTarget,
  type Thread,
  type TurnRecord,
} from "@ton618/core";
import { Pressable,
  Button,
  DotGridLoader,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Skeleton,
  TextShimmer,
  cn,
  toast,
} from "@ton618/ui";
import { CLOUD_STATES, SANDBOX_HISTORY, cloudStateMeta, isCloudSandboxLive, runtimeSwitchError, sandboxesPath, type CloudStateMeta } from "../cloud/cloud-model";
import { CloudMetricsPanel, cloudPopoverHardware } from "../cloud/cloud-metrics-panel";
import { CloudStateMark } from "../cloud/cloud-state";
import { CloudMemoryLink } from "../cloud/cloud-memory-link";
import { EndSandboxWarning, endSeen } from "../cloud/end-sandbox-warning";
import { useNavigation } from "../navigation";
import { useProjectPlaces } from "../projects/use-project-places";
import { waitsForPlace } from "./setup-environment-model";
import { useThreadReadOnly } from "./thread-read-only";

/** The footer and its popover share one status. Details live in Cloud history. */
export function CloudTargetFooter({
  thread,
  branch,
  isStreaming = false,
  sandboxStatus,
}: {
  thread: Thread;
  branch?: string;
  isStreaming?: boolean;
  /** The live turn's sandbox stage (sandbox_status), until ready. */
  sandboxStatus?: TurnRecord["sandboxStatus"];
}): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  const [view, setView] = React.useState<"summary" | "runtime">("summary");
  // Side threads share their parent thread's sandbox (TON-217); keying the queries on the owner
  // thread keeps both API fetches and cloud_sandbox.updated WS patches live in sync.
  const sandboxOwnerId = thread.parentThreadId || thread.id;
  const sandboxQuery = useThreadSandbox(sandboxOwnerId);
  const configQuery = useCloudConfig();
  const sandbox = sandboxQuery.data ?? null;
  const state = isStreaming && waitsForPlace(thread.checkoutStatus) ? CLOUD_STATES.waiting : cloudStateMeta(sandbox, sandboxStatus?.stage);
  // Only need the last record for the history link after the live sandbox has gone away.
  const usageQuery = useThreadCloudUsage(sandboxOwnerId, { enabled: open && !sandbox });
  const { refetch: refetchSandbox } = sandboxQuery;
  // A sandbox that started or ended while the popover was closed: refresh on open.
  React.useEffect(() => {
    if (open) void refetchSandbox();
  }, [open, refetchSandbox]);

  if (sandboxQuery.isLoading && !sandboxStatus) return <CloudFooterSkeleton />;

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
            data-cloud-state={state.label}
            className="inline-flex h-6 max-w-full cursor-pointer items-center gap-1.5 rounded-md px-1.5 text-caption text-muted-foreground-2 outline-none transition-colors hover:bg-secondary/70 hover:text-foreground focus-visible:bg-secondary/70 focus-visible:text-foreground"
          />
        }
      >
        <Cloud className="size-3.5 shrink-0 text-muted-foreground-2" />
        <span className="font-medium text-foreground/85">Cloud</span>
        <span className="text-muted-foreground-3" aria-hidden="true">·</span>
        {state.tone === "waking" ? (
          <TextShimmer data-slot="footer-cloud-state" tone="secondary" className="shrink-0">
            {state.label}
          </TextShimmer>
        ) : (
          <span data-slot="footer-cloud-state" className="shrink-0 text-muted-foreground-1">{state.label}</span>
        )}
        {(state.tone === "running" || state.tone === "waking") && (
          <span aria-hidden="true" className="inline-flex size-3 shrink-0 items-center justify-center">
            <CloudStateMark meta={state} size={9} />
          </span>
        )}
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
          view === "runtime" ? "w-80" : "w-[300px]",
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
            latestSandbox={usageQuery.data?.latest}
            activeSandboxId={sandboxStatus?.sandboxId}
            state={state}
            historyId={sandboxStatus?.sandboxId ?? sandbox?.id ?? usageQuery.data?.latest?.id}
            config={configQuery.data}
            branch={branch}
            open={open}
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
      <Skeleton className="size-3 rounded-[3px]" />
    </div>
  );
}

export function CloudFooterSummary({
  thread,
  sandbox,
  latestSandbox,
  activeSandboxId,
  state,
  historyId,
  config,
  branch = thread.branch,
  open = true,
  onSwitch,
  onClose,
}: {
  thread: Thread;
  sandbox: CloudSandbox | null;
  latestSandbox?: CloudSandbox | null;
  activeSandboxId?: string;
  state: CloudStateMeta;
  historyId?: string;
  config: CloudConfig | undefined;
  branch?: string;
  open?: boolean;
  onSwitch: () => void;
  onClose: () => void;
}): React.JSX.Element {
  const nav = useNavigation();
  const readOnly = useThreadReadOnly();
  const whoami = useWhoAmI();
  const live = sandbox && isCloudSandboxLive(sandbox) ? sandbox : null;
  const hardware = cloudPopoverHardware(live ?? sandbox ?? latestSandbox ?? null, config);
  const canViewMetrics =
    Boolean(live) &&
    (isAdminPrincipal(whoami.data) ||
      Boolean(whoami.data?.userId && whoami.data.userId === live?.ownerUserId));
  const awake =
    Boolean(live) &&
    live?.state === "running" &&
    !live.unavailable &&
    (!activeSandboxId || activeSandboxId === live.id) &&
    (state.tone === "running" || state.tone === "idle");
  const showMetrics = awake && canViewMetrics && Boolean(config) && config?.provider?.metrics !== false;
  const changesQuery = useThreadCloudChanges(thread.id);
  const canDownload = Boolean(changesQuery.data?.downloadable);
  const showMenu = Boolean((live && !readOnly) || canDownload);

  return (
    <div data-slot="footer-cloud-summary" className="flex flex-col">
      <div className="flex flex-col gap-0.5 border-b-[0.5px] border-border-1 px-4 py-3">
        <div className="flex items-center justify-between gap-2">
          <span className="truncate text-label font-semibold text-foreground">
            {hardware.title}
          </span>
          <span className="inline-flex shrink-0 items-center gap-1.5 text-caption">
            <CloudStateMark meta={state} size={9} />
            <span
              className={cn(
                "font-medium",
                state.tone === "sleeping" ? "text-muted-foreground-2" : "text-foreground/85",
              )}
            >
              {state.label}
            </span>
            {showMenu && (
              <CloudOwnerMenu
                threadId={thread.id}
                from={thread.parentThreadId || thread.id}
                sandbox={live} config={config}
                canDownload={canDownload}
                readOnly={readOnly}
              />
            )}
          </span>
        </div>
        {hardware.spec ? (
          <span className="truncate text-caption text-muted-foreground-2 tabular-nums">
            {hardware.spec}
          </span>
        ) : config === undefined ? (
          <Skeleton aria-hidden="true" className="mt-0.5 h-4 w-36 rounded-[3px]" />
        ) : null}
        {branch && (
          <span className="mt-0.5 flex min-w-0 items-center gap-1 font-mono text-[11px] text-muted-foreground-3">
            <GitBranch className="size-3 shrink-0" />
            <span className="truncate" title={branch}>{branch}</span>
          </span>
        )}
      </div>
      {showMetrics && live && (
        <CloudMetricsPanel key={live.id} sandboxId={live.id} provider={live.provider} hardware={hardware} enabled={open} />
      )}
      <div className="flex flex-col p-1.5">
        {config?.enabled && live && whoami.data?.userId === live.ownerUserId && (
          <CloudMemoryLink enabled={open} onOpen={() => { onClose(); nav.push(sandboxesPath()); }} />
        )}
        {!readOnly && !thread.parentThreadId && (
          <Pressable
            type="button"
            data-slot="footer-switch-runtime"
            onClick={onSwitch}
            className="flex w-full cursor-pointer items-center gap-2.5 rounded-md px-2.5 py-2 text-left text-caption text-foreground outline-none transition-colors hover:bg-secondary focus-visible:bg-secondary"
          >
            <Laptop className="size-3.5 shrink-0 text-muted-foreground-2" />
            <span className="min-w-0 flex-1 truncate">Continue on a device…</span>
            <ChevronRight className="size-3.5 shrink-0 text-muted-foreground-3" />
          </Pressable>
        )}
        <Pressable
          type="button"
          data-slot="footer-cloud-history"
          onClick={() => {
            onClose();
            nav.push(sandboxesPath(historyId ?? SANDBOX_HISTORY));
          }}
          className="flex w-full cursor-pointer items-center gap-2.5 rounded-md px-2.5 py-2 text-left text-caption text-muted-foreground-1 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:bg-secondary focus-visible:text-foreground"
        >
          <History className="size-3.5 shrink-0 text-muted-foreground-3" />
          <span className="min-w-0 flex-1 truncate">Open in Cloud history</span>
          <ChevronRight className="size-3.5 shrink-0 text-muted-foreground-3" />
        </Pressable>
      </div>
    </div>
  );
}

function triggerBlobDownload(blob: Blob, filename: string): void {
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

/** ⋯ in the popover header: sandbox controls for owners/admins + Download changes (works offline). */
function CloudOwnerMenu({
  threadId, from,
  sandbox,
  config,
  canDownload = false,
  readOnly = false,
}: {
  threadId?: string; from?: string;
  sandbox: CloudSandbox | null;
  config: CloudConfig | undefined;
  canDownload?: boolean;
  readOnly?: boolean;
}): React.JSX.Element | null {
  const api = useApi();
  const whoami = useWhoAmI();
  const pause = usePauseCloudSandbox();
  const resume = useResumeCloudSandbox();
  const extend = useExtendCloudSandbox();
  const kill = useKillCloudSandbox();
  // What the person saw when they were asked. Their answer is about that, not about what the sandbox is by then.
  const [asked, setAsked] = React.useState<CloudSandbox | null>(null);
  const [downloading, setDownloading] = React.useState<"zip" | "patch" | null>(null);
  const canManage =
    !readOnly &&
    Boolean(sandbox) &&
    sandbox!.state !== "killing" &&
    (isAdminPrincipal(whoami.data) || Boolean(whoami.data?.userId && whoami.data.userId === sandbox!.ownerUserId));
  const showDownload = Boolean(canDownload && threadId);
  if (!canManage && !showDownload) return null;
  const running = canManage && sandbox!.state === "running";
  const paused = canManage && sandbox!.state === "paused";
  const unavailable = Boolean(sandbox?.unavailable);
  const canPause = running && !sandbox!.busy && !unavailable && config?.provider?.pause !== false;
  const onErr = (e: Error) => toast.error(e.message);
  const download = async (format: "zip" | "patch") => {
    if (!threadId || downloading) return;
    setDownloading(format);
    try {
      const { blob, filename } = await api.downloadThreadCloudChanges(threadId, format);
      triggerBlobDownload(blob, filename);
    } catch (e) {
      toast.error(e instanceof Error ? e.message : "Couldn't download changes");
    } finally {
      setDownloading(null);
    }
  };
  return (
    <DropdownMenu
      onOpenChange={(o) => {
        if (!o) setAsked(null);
      }}
    >
      <DropdownMenuTrigger
        render={
          <Pressable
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
        {showDownload && (
          <>
            <DropdownMenuItem
              data-slot="footer-download-changes"
              disabled={downloading !== null}
              onClick={() => void download("zip")}
            >
              <Download className="size-3.5" />
              <span className="flex-1">Download changes</span>
              <span className="text-micro text-muted-foreground-3">.zip</span>
            </DropdownMenuItem>
            <DropdownMenuItem
              data-slot="footer-download-patch"
              disabled={downloading !== null}
              onClick={() => void download("patch")}
            >
              <FileDiff className="size-3.5" />
              <span className="flex-1">Download patch</span>
              <span className="text-micro text-muted-foreground-3">.patch</span>
            </DropdownMenuItem>
            {canManage && <DropdownMenuSeparator />}
          </>
        )}
        {paused && sandbox && (
          <DropdownMenuItem
            disabled={resume.isPending || unavailable}
            onClick={() => resume.mutate({ id: sandbox.id }, { onError: onErr })}
          >
            <Play className="size-3.5" />
            Wake
          </DropdownMenuItem>
        )}
        {running && sandbox && (
          <DropdownMenuItem
            disabled={extend.isPending || unavailable}
            onClick={() =>
              extend.mutate({ id: sandbox.id, minutes: 60 }, { onSuccess: () => toast.success("Extended by 1 hour"), onError: onErr })
            }
          >
            <TimerReset className="size-3.5" />
            <span className="flex-1">Keep awake for 1 hour</span>
          </DropdownMenuItem>
        )}
        {running && sandbox && (
          <DropdownMenuItem
            disabled={!canPause || pause.isPending}
            onClick={() => pause.mutate({ id: sandbox.id }, { onSuccess: () => toast.success("Pausing sandbox"), onError: onErr })}
          >
            <Pause className="size-3.5" />
            <span className="flex-1">Pause now</span>
            {sandbox.busy && <span className="text-micro text-muted-foreground-3">after the turn</span>}
          </DropdownMenuItem>
        )}
        {(running || paused) && <DropdownMenuSeparator />}
        {canManage && sandbox && (asked ? (
          <DropdownMenuItem
            closeOnClick
            disabled={kill.isPending}
            onClick={() => kill.mutate({ id: asked.id, seen: endSeen(asked) }, { onSuccess: () => toast.success("Ending sandbox"), onError: onErr })}
            className="text-destructive data-[highlighted]:text-destructive"
          >
            <Square className="size-3.5" />
            <span className="flex-1">Confirm: end sandbox</span>
          </DropdownMenuItem>
        ) : (
          <DropdownMenuItem
            closeOnClick={false}
            onClick={() => setAsked(sandbox)}
            className="text-destructive data-[highlighted]:text-destructive"
          >
            <Square className="size-3.5" />
            <span className="flex-1">End sandbox</span>
          </DropdownMenuItem>
        ))}
        {canManage && asked && <EndSandboxWarning sandbox={asked} from={from} className="block px-2 pt-0.5 pb-1.5 text-micro" />}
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
  const { project, problemAt } = useProjectPlaces(thread.projectId);
  const updateThread = useUpdateThread();
  const [note, setNote] = React.useState<string | null>(null);
  // A thread on a copied folder stays on it when its project gets a Git address later (TON-368).
  const isFolderProject = useThreadCloudChanges(thread.id).data?.mode === "folder" || Boolean(project && !project.repoUrl?.trim());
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
        {isFolderProject
          ? "The next message runs on the device. Cloud changes apply back to your folder (conflicts are saved as .cloud files), then the sandbox ends."
          : "The next message runs on the device. Uncommitted work is saved before the sandbox ends."}
      </p>
      <div className="flex max-h-72 flex-col gap-0.5 overflow-y-auto p-1.5">
        {targetsQuery.isLoading ? (
          <Skeleton className="mx-1 my-1 h-8 rounded-md" />
        ) : devices.length === 0 ? (
          <span className="px-2.5 py-2 text-caption text-muted-foreground-2">No devices yet. Add one on Devices.</span>
        ) : (
          devices.map((t) => <DeviceRow key={t.id} target={t} disabled={isStreaming || updateThread.isPending || Boolean(problemAt(t))} onClick={() => move(t)} />)
        )}
      </div>
    </div>
  );
}

export function RuntimeHeader({ title, onBack }: { title: string; onBack: () => void }): React.JSX.Element {
  return (
    <div className="flex items-center gap-1.5 border-b-[0.5px] border-border-1 px-2 py-2">
      <Pressable
        type="button"
        onClick={onBack}
        className="inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
        aria-label="Back"
      >
        <ChevronLeft className="size-3.5" />
      </Pressable>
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
    <Pressable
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
    </Pressable>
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
  const { project } = useProjectPlaces(thread.projectId);
  const [note, setNote] = React.useState<string | null>(null);
  const enabled = configQuery.data?.enabled;
  // A folder project (no git remote) has no code to fetch there (TON-209): say so before moving.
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
      { id: thread.id, patch: { runOn: "cloud", carryLocal: true } },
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
        .{!noRemote && dirty ? ` Unpushed commits and local changes on ${targetName || "this device"} carry over.` : ""}
      </p>
      {noRemote && (
        <p data-slot="continue-in-cloud-no-remote" className="text-caption leading-[18px] text-muted-foreground-2">
          Copies the folder from {targetName || "this device"} (up to 20,000 files / 250 MB; ignored files and secrets stay behind).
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
