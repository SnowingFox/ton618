import * as React from "react";
import {
  Coffee,
  History,
  Moon,
  RotateCcw,
  Save,
  Sun,
  Trash2,
  X,
} from "lucide-react";
import {
  useMachine,
  useMachineEvents,
  useMachineMetrics,
  useMachinesConfig,
  useRestoreMachine,
  useThreads,
  type MachineCheckpoint,
  type MachineMetricSample,
  type MachineView,
} from "@ton618/core";
import { IconButton, Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  SideSheet,
  SideSheetBack,
  SideSheetBody,
  SideSheetClose,
  SideSheetHeader,
  Skeleton,
  cn,
  toast,
  type SideSheetPresentation,
} from "@ton618/ui";
import { formatRelativeTimeAgo, getThreadStatusMeta } from "../common/format";
import { AppLink } from "../navigation";
import { ThreadGlyph } from "../entities/thread-glyph";
import { KEEP_AWAKE_HOURS, MachineTimer, useMachineActions } from "./machine-card";
import {
  describeLifecyclePolicy,
  describeMachineEvent,
  formatBytes,
  formatSizeSpec,
  machineActionState,
  machineStatusMeta,
  percentOf,
  providerLabel,
  resolveDisplayStatus,
} from "./machine-model";
import { LineStrut, MachineStatusLabel, ProviderBadge } from "./machine-status";

const DEFAULT_POLICY = {
  idleSleepAfterSeconds: 120,
  hibernateAfterSeconds: 24 * 3600,
  reclaimAfterSeconds: 14 * 86_400,
};

function formatDateTime(iso?: string): string {
  if (!iso) return "";
  const ms = Date.parse(iso);
  if (Number.isNaN(ms)) return "";
  return new Date(ms).toLocaleString(undefined, {
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  });
}

export function MachineDetailSheet({
  machineId,
  presentation,
  now,
  onClose,
}: {
  machineId: string;
  presentation: SideSheetPresentation;
  now: number;
  onClose: () => void;
}): React.JSX.Element {
  const machineQuery = useMachine(machineId);
  const machine = machineQuery.data;

  return (
    <SideSheet
      data-slot="machine-detail-sheet"
      label="Machine details"
      onClose={onClose}
      presentation={presentation}
      defaultWidth={460}
    >
      {machine ? (
        <MachineDetailContent machine={machine} now={now} onDeleted={onClose} />
      ) : machineQuery.isError ? (
        <>
          <SideSheetHeader className="items-center">
            <SideSheetBack />
            <span className="min-w-0 flex-1 truncate text-label font-medium text-foreground">
              Machine not found
            </span>
            <SideSheetClose />
          </SideSheetHeader>
          <SideSheetBody>
            <p className="py-10 text-center text-caption text-muted-foreground-2">
              {machineQuery.error?.message ?? "This machine no longer exists."}
            </p>
          </SideSheetBody>
        </>
      ) : (
        <MachineDetailSkeleton />
      )}
    </SideSheet>
  );
}

function MachineDetailContent({
  machine,
  now,
  onDeleted,
}: {
  machine: MachineView;
  now: number;
  onDeleted: () => void;
}): React.JSX.Element {
  const configQuery = useMachinesConfig();
  const actions = useMachineActions(machine, onDeleted);
  const state = machineActionState(machine, now);
  const size = configQuery.data?.sizes.find((s) => s.id === machine.size);
  const policy = configQuery.data?.policy ?? DEFAULT_POLICY;
  const status = resolveDisplayStatus(machine);

  return (
    <>
      <SideSheetHeader className="items-center">
        <SideSheetBack />
        <div className="flex min-w-0 flex-1 flex-col">
          <div className="flex min-w-0 items-center gap-2">
            <span className="truncate text-label font-semibold text-foreground">
              {machine.name}
            </span>
            <ProviderBadge provider={machine.provider} />
          </div>
          <div className="flex min-w-0 items-center gap-2">
            <MachineStatusLabel machine={machine} />
            <MachineTimer machine={machine} now={now} className="w-auto justify-start" />
          </div>
        </div>
        <SideSheetClose />
      </SideSheetHeader>

      <SideSheetBody className="flex flex-col gap-5 py-4">
        {/* Actions: fixed set so the row never reflows between states */}
        <div className="flex items-center gap-1.5">
          {state.canWake ? (
            <Button size="xs" variant="outline" disabled={actions.pending} onClick={actions.wake}>
              <Sun className="size-3.5" />
              <span>Wake machine</span>
            </Button>
          ) : (
            <Button
              size="xs"
              variant="outline"
              disabled={!state.canSleep || actions.pending}
              onClick={actions.sleep}
            >
              <Moon className="size-3.5" />
              <span>Sleep now</span>
            </Button>
          )}
          {state.canCancelKeepAwake ? (
            <Button size="xs" variant="outline" disabled={actions.pending} onClick={actions.cancelKeepAwake}>
              <X className="size-3.5" />
              <span>Cancel keep awake</span>
            </Button>
          ) : (
            <Button
              size="xs"
              variant="outline"
              disabled={!state.canKeepAwake || actions.pending}
              title={state.keepAwakeHint}
              onClick={actions.keepAwake}
            >
              <Coffee className="size-3.5" />
              <span>Keep awake {KEEP_AWAKE_HOURS}h</span>
            </Button>
          )}
          <Button
            size="xs"
            variant="outline"
            disabled={!state.canCheckpoint || actions.pending}
            onClick={actions.checkpoint}
          >
            <Save className="size-3.5" />
            <span>Checkpoint now</span>
          </Button>
          <IconButton
            size="icon-xs"
            variant="destructiveGhost"
            className="ml-auto"
            label="Delete machine"
            title="Delete machine"
            disabled={!state.canDelete}
            onClick={actions.requestDelete}
          >
            <Trash2 className="size-3.5" />
          </IconButton>
        </div>

        {(machine.error || machine.stateReason) && (
          <p
            className={cn(
              "rounded-lg border-[0.5px] px-3 py-2 text-caption",
              machine.error
                ? "border-destructive/30 bg-destructive-soft/35 text-destructive"
                : "border-border-1 bg-section/60 text-muted-foreground-1",
            )}
          >
            {machine.error || machine.stateReason}
          </p>
        )}

        <DetailSection title="Overview">
          <dl className="grid grid-cols-[110px_minmax(0,1fr)] gap-x-3 gap-y-1.5 text-caption">
            <Term>Size</Term>
            <Desc>{size ? `${size.label} · ${formatSizeSpec(size)} · ${size.diskGb} GB disk` : machine.size}</Desc>
            <Term>Provider</Term>
            <Desc>{providerLabel(machine.provider)}</Desc>
            <Term>Generation</Term>
            <Desc className="tabular-nums">{machine.generation}</Desc>
            <Term>Instance</Term>
            <Desc className="font-mono text-micro">
              {machine.instance?.providerRef ?? "None (asleep)"}
            </Desc>
            <Term>Last active</Term>
            <Desc>{formatRelativeTimeAgo(machine.lastActiveAt) || "—"}</Desc>
            {status === "sleeping" && machine.hibernatesAt && (
              <>
                <Term>Hibernates</Term>
                <Desc>{formatDateTime(machine.hibernatesAt)}</Desc>
              </>
            )}
            {(status === "sleeping" || status === "hibernated") && machine.reclaimsAt && (
              <>
                <Term>Deleted after</Term>
                <Desc>{formatDateTime(machine.reclaimsAt)}</Desc>
              </>
            )}
            <Term>Created</Term>
            <Desc>{formatDateTime(machine.createdAt)}</Desc>
          </dl>
          <p className="mt-2.5 text-micro leading-relaxed text-muted-foreground-2">
            {describeLifecyclePolicy(policy)}.
          </p>
        </DetailSection>

        <ResourcesSection machine={machine} />
        <ThreadsSection machine={machine} />
        <CheckpointsSection machine={machine} />
        <TimelineSection machineId={machine.id} />
        <InstancesSection machine={machine} />
        <LeasesSection machine={machine} now={now} />
      </SideSheetBody>
      {actions.deleteDialog}
    </>
  );
}

function DetailSection({
  title,
  action,
  children,
}: {
  title: string;
  action?: React.ReactNode;
  children: React.ReactNode;
}): React.JSX.Element {
  return (
    <section className="flex flex-col gap-2">
      <div className="flex h-5 items-center justify-between gap-2">
        <h3 className="text-caption font-medium text-foreground">{title}</h3>
        {action}
      </div>
      {children}
    </section>
  );
}

function Term({ children }: { children: React.ReactNode }): React.JSX.Element {
  return <dt className="text-muted-foreground-2">{children}</dt>;
}

function Desc({
  className,
  children,
}: {
  className?: string;
  children: React.ReactNode;
}): React.JSX.Element {
  return <dd className={cn("min-w-0 truncate text-foreground", className)}>{children}</dd>;
}

function ListCard({ children }: { children: React.ReactNode }): React.JSX.Element {
  return (
    <div className="divide-y-[0.5px] divide-border-1 overflow-hidden rounded-lg border-[0.5px] border-card-hairline bg-card">
      {children}
    </div>
  );
}

function EmptyLine({ children }: { children: React.ReactNode }): React.JSX.Element {
  return (
    <p className="rounded-lg border-[0.5px] border-dashed border-border-2 px-3 py-3 text-center text-micro text-muted-foreground-2">
      {children}
    </p>
  );
}

// ---------------------------------------------------------------------------

function UsageBar({
  label,
  value,
  detail,
}: {
  label: string;
  value: number;
  detail: string;
}): React.JSX.Element {
  const pct = Math.round(value);
  return (
    <div className="flex flex-col gap-1">
      <div className="flex items-center justify-between gap-2 text-micro">
        <span className="text-muted-foreground-1">{label}</span>
        <span className="text-muted-foreground-2 tabular-nums">{detail}</span>
      </div>
      <div
        role="meter"
        aria-label={label}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={pct}
        className="h-1.5 overflow-hidden rounded-full bg-secondary"
      >
        <div
          className={cn(
            "h-full rounded-full transition-[width] duration-500 ease-out",
            pct >= 90 ? "bg-destructive/80" : pct >= 75 ? "bg-warning" : "bg-foreground/70",
          )}
          style={{ width: `${pct}%` }}
        />
      </div>
    </div>
  );
}

function ResourcesSection({ machine }: { machine: MachineView }): React.JSX.Element {
  const awake = resolveDisplayStatus(machine);
  const metricsQuery = useMachineMetrics(machine.id, "1h", {
    enabled: awake === "active" || awake === "idle",
  });
  const samples = metricsQuery.data?.samples ?? [];
  const sample: MachineMetricSample | undefined =
    machine.latestMetrics ?? samples[samples.length - 1];

  return (
    <DetailSection
      title="Resources"
      action={
        sample ? (
          <span className="text-micro text-muted-foreground-3">
            {formatRelativeTimeAgo(sample.time)}
          </span>
        ) : undefined
      }
    >
      {sample ? (
        <div className="flex flex-col gap-2.5 rounded-lg border-[0.5px] border-card-hairline bg-card px-3 py-3">
          <UsageBar
            label="CPU"
            value={Math.max(0, Math.min(100, sample.cpuPercent))}
            detail={`${Math.round(sample.cpuPercent)}%`}
          />
          <UsageBar
            label="Memory"
            value={percentOf(sample.memUsedBytes, sample.memLimitBytes)}
            detail={`${formatBytes(sample.memUsedBytes)} / ${formatBytes(sample.memLimitBytes)}`}
          />
          <UsageBar
            label="Disk"
            value={percentOf(sample.diskUsedBytes, sample.diskTotalBytes)}
            detail={`${formatBytes(sample.diskUsedBytes)} / ${formatBytes(sample.diskTotalBytes)}`}
          />
          <div className="flex items-center gap-3 text-micro text-muted-foreground-2 tabular-nums">
            <span>{sample.processes} processes</span>
            {sample.oomKills > 0 && (
              <span className="text-destructive">{sample.oomKills} OOM kills</span>
            )}
          </div>
        </div>
      ) : metricsQuery.isLoading ? (
        <Skeleton className="h-[146px] w-full rounded-lg" />
      ) : (
        <EmptyLine>No metrics yet. They appear while the machine is awake.</EmptyLine>
      )}
    </DetailSection>
  );
}

function ThreadsSection({ machine }: { machine: MachineView }): React.JSX.Element {
  const threadsQuery = useThreads(
    machine.targetId ? { targetId: machine.targetId, archived: false, limit: 20 } : undefined,
    { enabled: Boolean(machine.targetId) },
  );
  const fromTarget = threadsQuery.data ?? [];
  const known = new Set(fromTarget.map((t) => t.id));
  const extraIds = (machine.threadIds ?? []).filter((id) => !known.has(id));

  return (
    <DetailSection title="Threads on this machine">
      {threadsQuery.isLoading && machine.targetId ? (
        <Skeleton className="h-9 w-full rounded-lg" />
      ) : fromTarget.length === 0 && extraIds.length === 0 ? (
        <EmptyLine>No threads have run here yet.</EmptyLine>
      ) : (
        <ListCard>
          {fromTarget.map((thread) => {
            const meta = getThreadStatusMeta(thread.status);
            return (
              <AppLink
                key={thread.id}
                to={`/threads/${thread.id}`}
                className="flex items-center gap-2 px-3 py-2 text-caption transition-colors hover:bg-row-hover"
              >
                <ThreadGlyph threadId={thread.id} status={thread.status} />
                <span className="min-w-0 flex-1 truncate text-foreground">
                  {thread.title || "Untitled thread"}
                </span>
                <span className="shrink-0 text-micro text-muted-foreground-2">{meta.label}</span>
              </AppLink>
            );
          })}
          {extraIds.map((id) => (
            <AppLink
              key={id}
              to={`/threads/${id}`}
              className="flex items-center gap-2 px-3 py-2 text-caption transition-colors hover:bg-row-hover"
            >
              <ThreadGlyph threadId={id} />
              <span className="min-w-0 flex-1 truncate font-mono text-micro text-muted-foreground-1">
                {id}
              </span>
            </AppLink>
          ))}
        </ListCard>
      )}
    </DetailSection>
  );
}

function CheckpointsSection({ machine }: { machine: MachineView }): React.JSX.Element {
  const restore = useRestoreMachine();
  const [pending, setPending] = React.useState<MachineCheckpoint | null>(null);
  const checkpoints = machine.checkpoints ?? [];

  return (
    <DetailSection title="Checkpoints">
      {checkpoints.length === 0 ? (
        <EmptyLine>
          No checkpoints yet. One is taken before every sleep, or use Checkpoint now.
        </EmptyLine>
      ) : (
        <ListCard>
          {checkpoints.map((cp) => (
            <div key={cp.id} className="flex items-center gap-2.5 px-3 py-2">
              <History className="size-3.5 shrink-0 text-muted-foreground-2" />
              <div className="flex min-w-0 flex-1 flex-col">
                <span className="flex min-w-0 items-center gap-1.5 text-caption">
                  <span className="truncate text-foreground">{formatDateTime(cp.createdAt)}</span>
                  {cp.id === machine.lastCheckpointId && (
                    <span className="shrink-0 rounded-sm bg-secondary px-1 text-[10px] text-muted-foreground-1">
                      latest
                    </span>
                  )}
                </span>
                <span
                  className={cn(
                    "truncate text-micro tabular-nums",
                    cp.status === "failed" ? "text-destructive" : "text-muted-foreground-2",
                  )}
                >
                  {cp.status === "failed"
                    ? cp.error || "Failed"
                    : cp.status === "pending"
                      ? "Capturing…"
                      : `${cp.kind === "native" ? "Snapshot" : "Portable"} · ${cp.fileCount} files · ${formatBytes(cp.sizeBytes)} · ${cp.reason}`}
                </span>
              </div>
              <Button
                size="xs"
                variant="ghost"
                disabled={cp.status !== "committed" || restore.isPending}
                onClick={() => setPending(cp)}
              >
                <RotateCcw className="size-3" />
                <span>Restore</span>
              </Button>
            </div>
          ))}
        </ListCard>
      )}

      <Dialog open={pending !== null} onOpenChange={(open) => !open && setPending(null)}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>Restore this checkpoint?</DialogTitle>
            <DialogDescription>
              {machine.name} restarts from the checkpoint taken{" "}
              {pending ? formatDateTime(pending.createdAt) : ""}. Changes made since
              then that aren't in a later checkpoint are lost.
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" size="sm" onClick={() => setPending(null)}>
              Cancel
            </Button>
            <Button variant="plate"
              size="sm"
              disabled={restore.isPending}
              onClick={() => {
                if (!pending) return;
                restore.mutate(
                  { id: machine.id, checkpointId: pending.id },
                  {
                    onSuccess: () => {
                      toast.success(`Restoring ${machine.name}`);
                      setPending(null);
                    },
                    onError: (err) => toast.error(err.message),
                  },
                );
              }}
            >
              {restore.isPending ? "Restoring…" : "Restore"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </DetailSection>
  );
}

function TimelineSection({ machineId }: { machineId: string }): React.JSX.Element {
  const eventsQuery = useMachineEvents(machineId, 30);
  const events = eventsQuery.data ?? [];
  return (
    <DetailSection title="Status timeline">
      {eventsQuery.isLoading ? (
        <div className="flex flex-col gap-2 px-1" aria-hidden="true">
          {Array.from({ length: 4 }, (_, i) => (
            <div key={i} className="flex items-center gap-2.5">
              <Skeleton className="size-1.5 rounded-full" />
              <Skeleton className="h-3 w-40 rounded-[3px]" />
              <Skeleton className="ml-auto h-3 w-14 rounded-[3px]" />
            </div>
          ))}
        </div>
      ) : events.length === 0 ? (
        <EmptyLine>No events recorded yet.</EmptyLine>
      ) : (
        <ol className="relative flex flex-col gap-2 pl-1">
          <span aria-hidden="true" className="absolute top-1.5 bottom-1.5 left-[3.5px] w-px bg-border-1" />
          {events.map((event) => (
            <li key={event.id} className="relative flex items-center gap-2.5 text-caption">
              <span
                aria-hidden="true"
                className={cn(
                  "relative size-1.5 shrink-0 rounded-full ring-2 ring-panel",
                  event.severity === "error"
                    ? "bg-destructive"
                    : event.severity === "warn"
                      ? "bg-warning"
                      : "bg-muted-foreground-3",
                )}
              />
              <span
                className={cn(
                  "min-w-0 flex-1 truncate",
                  event.severity === "error" ? "text-destructive" : "text-foreground",
                )}
                title={event.type}
              >
                {describeMachineEvent(event)}
              </span>
              <span className="shrink-0 text-micro text-muted-foreground-3 tabular-nums">
                {formatRelativeTimeAgo(event.time)}
              </span>
            </li>
          ))}
        </ol>
      )}
    </DetailSection>
  );
}

function InstancesSection({ machine }: { machine: MachineView }): React.JSX.Element {
  const instances = machine.instances ?? (machine.instance ? [machine.instance] : []);
  return (
    <DetailSection title="Instances">
      {instances.length === 0 ? (
        <EmptyLine>No instance yet.</EmptyLine>
      ) : (
        <ListCard>
          {instances.map((inst) => (
            <div key={inst.id} className="flex items-center gap-2.5 px-3 py-2 text-caption">
              <span className="w-12 shrink-0 text-muted-foreground-2 tabular-nums">
                Gen {inst.generation}
              </span>
              <span className="min-w-0 flex-1 truncate font-mono text-micro text-foreground" title={inst.providerRef}>
                {inst.providerRef}
              </span>
              <span
                className={cn(
                  "shrink-0 text-micro capitalize",
                  inst.state === "failed" || inst.state === "missing"
                    ? "text-destructive"
                    : "text-muted-foreground-2",
                )}
                title={inst.error}
              >
                {inst.state}
              </span>
              <span className="w-16 shrink-0 text-right text-micro text-muted-foreground-3">
                {formatRelativeTimeAgo(inst.startedAt ?? inst.createdAt)}
              </span>
            </div>
          ))}
        </ListCard>
      )}
    </DetailSection>
  );
}

const LEASE_LABEL: Record<string, string> = {
  agent_run: "Agent run",
  manual: "Keep awake",
  checkpoint: "Checkpoint",
  prebuild: "Prebuild",
  boot: "Boot",
  terminal: "Terminal",
  preview: "Preview",
};

function LeasesSection({
  machine,
  now,
}: {
  machine: MachineView;
  now: number;
}): React.JSX.Element {
  const leases = machine.activeLeases ?? [];
  return (
    <DetailSection title="Keeping it awake">
      {leases.length === 0 ? (
        <EmptyLine>
          {machineStatusMeta(machine).tone === "idle"
            ? "Nothing holds this machine awake; it sleeps when the idle timer runs out."
            : "No active leases."}
        </EmptyLine>
      ) : (
        <ListCard>
          {leases.map((lease) => {
            const expires = Date.parse(lease.expiresAt);
            return (
              <div key={lease.id} className="flex items-center gap-2.5 px-3 py-2 text-caption">
                <span className="min-w-0 flex-1 truncate text-foreground">
                  {LEASE_LABEL[lease.kind] ?? lease.kind}
                  {lease.holder && (
                    <span className="ml-1.5 font-mono text-micro text-muted-foreground-2">
                      {lease.holder}
                    </span>
                  )}
                </span>
                <span className="shrink-0 text-micro text-muted-foreground-2 tabular-nums">
                  {Number.isNaN(expires)
                    ? ""
                    : expires > now
                      ? `until ${formatDateTime(lease.expiresAt)}`
                      : "expired"}
                </span>
              </div>
            );
          })}
        </ListCard>
      )}
    </DetailSection>
  );
}

/** Same footprint as the loaded sheet header and first sections. */
function MachineDetailSkeleton(): React.JSX.Element {
  return (
    <>
      <SideSheetHeader className="items-center" aria-hidden="true">
        <SideSheetBack />
        <div className="flex min-w-0 flex-1 flex-col">
          <div className="flex min-w-0 items-center gap-2">
            <LineStrut className="text-label" />
            <Skeleton className="h-3.5 w-36 rounded-[3px]" />
            <Skeleton className="h-[18px] w-14 rounded-full" />
          </div>
          <div className="flex min-w-0 items-center gap-2">
            <LineStrut className="text-caption" />
            <Skeleton className="h-3 w-40 rounded-[3px]" />
          </div>
        </div>
        <SideSheetClose />
      </SideSheetHeader>
      <SideSheetBody className="flex flex-col gap-5 py-4" aria-hidden="true">
        <div className="flex items-center gap-1.5">
          <Skeleton className="h-[var(--button-height-xs)] w-24 rounded-md" />
          <Skeleton className="h-[var(--button-height-xs)] w-28 rounded-md" />
          <Skeleton className="h-[var(--button-height-xs)] w-28 rounded-md" />
          <Skeleton className="ml-auto size-[var(--button-height-xs)] rounded-md" />
        </div>
        <section className="flex flex-col gap-2">
          <div className="flex h-5 items-center">
            <Skeleton className="h-3 w-20 rounded-[3px]" />
          </div>
          <div className="grid grid-cols-[110px_minmax(0,1fr)] gap-x-3 gap-y-1.5 text-caption">
            {Array.from({ length: 6 }, (_, i) => (
              <React.Fragment key={i}>
                <div className="flex items-center">
                  <LineStrut />
                  <Skeleton className="h-3 w-16 rounded-[3px]" />
                </div>
                <div className="flex items-center">
                  <LineStrut />
                  <Skeleton className="h-3 w-40 rounded-[3px]" />
                </div>
              </React.Fragment>
            ))}
          </div>
          <div className="mt-2.5 flex flex-col text-micro leading-relaxed">
            <div className="flex items-center">
              <LineStrut />
              <Skeleton className="h-2.5 w-full rounded-[3px]" />
            </div>
            <div className="flex items-center">
              <LineStrut />
              <Skeleton className="h-2.5 w-24 rounded-[3px]" />
            </div>
          </div>
        </section>
        <section className="flex flex-col gap-2">
          <div className="flex h-5 items-center">
            <Skeleton className="h-3 w-20 rounded-[3px]" />
          </div>
          <Skeleton className="h-[146px] w-full rounded-lg" />
        </section>
      </SideSheetBody>
    </>
  );
}
