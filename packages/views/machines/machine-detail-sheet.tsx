import * as React from "react";
import {
  AlertTriangle,
  CheckCircle2,
  ChevronRight,
  Circle,
  Clock,
  GitBranch,
  MessageSquare,
  Moon,
  Power,
  RotateCcw,
  Save,
  Sun,
  Trash2,
  type LucideIcon,
} from "lucide-react";
import {
  useMachine,
  useMachineEvents,
  useMachineMetrics,
  useMachinesConfig,
  type MachineCheckpoint,
  type MachineMetricSample,
  type MachineView,
} from "@ton618/core";
import {
  SideSheet,
  SideSheetBack,
  SideSheetBody,
  SideSheetClose,
  SideSheetHeader,
  Skeleton,
  cn,
  type SideSheetPresentation,
} from "@ton618/ui";
import { formatRelativeTimeAgo } from "../common/format";
import { AppLink } from "../navigation";
import {
  describeLifecyclePolicy,
  describeMachineEvent,
  formatBytes,
  formatSizeSpec,
  percentOf,
  providerLabel,
  resolveDisplayStatus,
} from "./machine-model";
import { LineStrut, MachineStatusLabel, ProviderBadge } from "./machine-status";
import { MachineTimer } from "./sandbox-row";
import {
  CHECKPOINT_STATUS_LABEL,
  checkpointExtras,
  checkpointHistory,
  checkpointReasonLabel,
  checkpointRepoLines,
  currentCheckpoint,
  shortSha,
  isTimelineEvent,
  timelineEntryMeta,
  timelineLabel,
  type TimelineKind,
  type TimelineTone,
} from "./sandbox-model";

const DEFAULT_POLICY = {
  idleSleepAfterSeconds: 120,
  reclaimAfterSeconds: 7 * 86_400,
  checkpointTtlSeconds: 7 * 86_400,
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
      label="Sandbox details"
      onClose={onClose}
      presentation={presentation}
      defaultWidth={460}
    >
      {machine ? (
        <MachineDetailContent machine={machine} now={now} />
      ) : machineQuery.isError ? (
        <>
          <SideSheetHeader className="items-center">
            <SideSheetBack />
            <span className="min-w-0 flex-1 truncate text-label font-medium text-foreground">
              Sandbox not found
            </span>
            <SideSheetClose />
          </SideSheetHeader>
          <SideSheetBody>
            <p className="py-10 text-center text-caption text-muted-foreground-2">
              {machineQuery.error?.message ?? "This sandbox no longer exists."}
            </p>
          </SideSheetBody>
        </>
      ) : (
        <MachineDetailSkeleton />
      )}
    </SideSheet>
  );
}

/** Read-only: a sandbox lives and dies with its thread, so the sheet has no actions. */
function MachineDetailContent({
  machine,
  now,
}: {
  machine: MachineView;
  now: number;
}): React.JSX.Element {
  const configQuery = useMachinesConfig();
  const size = configQuery.data?.sizes.find((s) => s.id === machine.size);
  const policy = configQuery.data?.policy ?? DEFAULT_POLICY;
  const status = resolveDisplayStatus(machine);
  const title = machine.threadTitle?.trim() || machine.name;
  const checkpoint = currentCheckpoint(machine);

  return (
    <>
      <SideSheetHeader className="items-center">
        <SideSheetBack />
        <div className="flex min-w-0 flex-1 flex-col">
          <div className="flex min-w-0 items-center gap-2">
            <span className="truncate text-label font-semibold text-foreground" title={title}>
              {title}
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
            <Desc className="tabular-nums">
              {size ? `${size.label} · ${formatSizeSpec(size)} · ${size.diskGb} GB disk` : machine.size}
            </Desc>
            <Term>Provider</Term>
            <Desc>{providerLabel(machine.provider)}</Desc>
            <Term>Thread</Term>
            <Desc>
              {machine.threadId ? (
                <AppLink
                  to={`/threads/${machine.threadId}`}
                  className="inline-flex max-w-full items-center gap-1 text-foreground underline-offset-2 hover:underline"
                >
                  <MessageSquare className="size-3.5 shrink-0 text-muted-foreground-2" />
                  <span className="truncate">{machine.threadTitle?.trim() || "Untitled thread"}</span>
                </AppLink>
              ) : (
                <span className="text-muted-foreground-2">Not bound to a thread</span>
              )}
            </Desc>
            <Term>Created</Term>
            <Desc>{formatDateTime(machine.createdAt)}</Desc>
            <Term>Last active</Term>
            <Desc>
              {formatRelativeTimeAgo(machine.threadLastActivityAt ?? machine.lastActiveAt) || "—"}
            </Desc>
            {(status === "sleeping" || status === "hibernated") && machine.reclaimsAt && (
              <>
                <Term>Disk deleted</Term>
                <Desc>{formatDateTime(machine.reclaimsAt)}</Desc>
              </>
            )}
            <Term>Checkpoint expires</Term>
            <Desc>
              {checkpoint && machine.checkpointExpiresAt ? (
                formatDateTime(machine.checkpointExpiresAt)
              ) : (
                <span className="text-muted-foreground-2">{checkpoint ? "—" : "No checkpoint"}</span>
              )}
            </Desc>
          </dl>
          <p className="mt-2.5 text-micro leading-relaxed text-muted-foreground-2 tabular-nums">
            {describeLifecyclePolicy(policy)}.
          </p>
        </DetailSection>

        <ResourcesSection machine={machine} />
        <TimelineSection machineId={machine.id} />
        <CheckpointsSection machine={machine} checkpoint={checkpoint} />
        <InstancesSection machine={machine} />
      </SideSheetBody>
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
        <EmptyLine>No metrics yet. They appear while the sandbox is awake.</EmptyLine>
      )}
    </DetailSection>
  );
}

// ---------------------------------------------------------------------------
// Lifecycle timeline
// ---------------------------------------------------------------------------

const TIMELINE_ICON: Record<TimelineKind, LucideIcon> = {
  power: Power,
  wake: Sun,
  ready: CheckCircle2,
  sleep: Moon,
  checkpoint: Save,
  restore: RotateCcw,
  error: AlertTriangle,
  removed: Trash2,
  lease: Clock,
  other: Circle,
};

const TIMELINE_TONE: Record<TimelineTone, { icon: string; text: string }> = {
  default: { icon: "text-foreground/75", text: "text-foreground" },
  muted: { icon: "text-muted-foreground-3", text: "text-muted-foreground-1" },
  warn: { icon: "text-warning", text: "text-foreground" },
  error: { icon: "text-destructive", text: "text-destructive" },
};

/** Row height of one timeline entry (the skeleton reuses it). */
const TIMELINE_ROW = "relative flex min-h-7 items-start gap-2.5 pb-2.5 last:pb-0";

function TimelineSection({ machineId }: { machineId: string }): React.JSX.Element {
  const eventsQuery = useMachineEvents(machineId, 100);
  const events = (eventsQuery.data ?? []).filter(isTimelineEvent).slice(0, 40);
  return (
    <DetailSection title="Lifecycle">
      {eventsQuery.isLoading ? (
        <ol aria-hidden="true" className="relative flex flex-col pl-0.5">
          <span className="absolute top-2.5 bottom-2.5 left-[10.5px] w-px bg-border-1" />
          {Array.from({ length: 4 }, (_, i) => (
            <li key={i} className={TIMELINE_ROW}>
              <Skeleton className="relative size-5 shrink-0 rounded-full" />
              <div className="flex min-w-0 flex-1 flex-col pt-0.5">
                <span className="flex items-center">
                  <LineStrut className="text-caption" />
                  <Skeleton className="h-3 w-40 rounded-[3px]" />
                </span>
              </div>
              <Skeleton className="mt-1 h-3 w-14 rounded-[3px]" />
            </li>
          ))}
        </ol>
      ) : events.length === 0 ? (
        <EmptyLine>No lifecycle events recorded yet.</EmptyLine>
      ) : (
        <ol data-slot="machine-timeline" className="relative flex flex-col pl-0.5">
          <span
            aria-hidden="true"
            className="absolute top-2.5 bottom-2.5 left-[10.5px] w-px bg-border-1"
          />
          {events.map((event) => {
            const meta = timelineEntryMeta(event);
            const Icon = TIMELINE_ICON[meta.kind];
            const tone = TIMELINE_TONE[meta.tone];
            return (
              <li key={event.id} className={TIMELINE_ROW}>
                <span
                  aria-hidden="true"
                  className="relative flex size-5 shrink-0 items-center justify-center rounded-full border-[0.5px] border-border-2 bg-panel"
                >
                  <Icon className={cn("size-3", tone.icon)} />
                </span>
                <div className="flex min-w-0 flex-1 flex-col pt-0.5">
                  <span className={cn("truncate text-caption", tone.text)} title={event.type}>
                    {timelineLabel(event) ?? describeMachineEvent(event)}
                  </span>
                  {meta.duration && (
                    <span className="text-micro text-muted-foreground-2 tabular-nums">
                      {meta.duration}
                    </span>
                  )}
                </div>
                <span
                  className="shrink-0 pt-0.5 text-micro text-muted-foreground-3 tabular-nums"
                  title={formatDateTime(event.time)}
                >
                  {formatRelativeTimeAgo(event.time)}
                </span>
              </li>
            );
          })}
        </ol>
      )}
    </DetailSection>
  );
}

// ---------------------------------------------------------------------------
// Checkpoints
// ---------------------------------------------------------------------------

function CheckpointCard({
  checkpoint,
  expiresAt,
}: {
  checkpoint: MachineCheckpoint;
  expiresAt?: string;
}): React.JSX.Element {
  const repos = checkpointRepoLines(checkpoint);
  const extras = checkpointExtras(checkpoint);
  return (
    <div
      data-slot="checkpoint-card"
      className="flex flex-col gap-2 rounded-lg border-[0.5px] border-card-hairline bg-card px-3 py-2.5"
    >
      <div className="flex items-center gap-2 text-caption">
        <Save className="size-3.5 shrink-0 text-muted-foreground-2" />
        <span className="min-w-0 flex-1 truncate font-medium text-foreground">
          {formatDateTime(checkpoint.createdAt)}
        </span>
        <span className="shrink-0 text-micro text-muted-foreground-1 tabular-nums">
          {formatBytes(checkpoint.sizeBytes)}
        </span>
      </div>
      <div className="flex flex-wrap items-center gap-x-1.5 gap-y-0.5 text-micro text-muted-foreground-2 tabular-nums">
        <span>{checkpointReasonLabel(checkpoint.reason)}</span>
        {checkpoint.baseCommit && (
          <>
            <span aria-hidden="true">·</span>
            <span className="font-mono" title={checkpoint.baseCommit}>
              base {shortSha(checkpoint.baseCommit)}
            </span>
          </>
        )}
        {expiresAt && (
          <>
            <span aria-hidden="true">·</span>
            <span>Expires {formatDateTime(expiresAt)}</span>
          </>
        )}
      </div>
      {repos.length > 0 && (
        <ul className="flex flex-col gap-1 border-t-[0.5px] border-border-1 pt-2">
          {repos.map((repo) => (
            <li key={repo.path} className="flex min-w-0 flex-col text-micro">
              <span className="flex min-w-0 items-center gap-1 text-foreground">
                <GitBranch className="size-3 shrink-0 text-muted-foreground-3" />
                <span className="truncate font-mono">{repo.branch || repo.path}</span>
                {repo.branch && (
                  <span className="truncate text-muted-foreground-3">{repo.path}</span>
                )}
              </span>
              <span className="pl-4 text-muted-foreground-2 tabular-nums">{repo.detail}</span>
            </li>
          ))}
        </ul>
      )}
      {extras.length > 0 && (
        <div className="flex flex-wrap gap-x-1.5 text-micro text-muted-foreground-2 tabular-nums">
          {extras.map((fact, i) => (
            <React.Fragment key={fact}>
              {i > 0 && <span aria-hidden="true">·</span>}
              <span>{fact}</span>
            </React.Fragment>
          ))}
        </div>
      )}
    </div>
  );
}

function StatusPill({ status }: { status: MachineCheckpoint["status"] }): React.JSX.Element {
  return (
    <span
      className={cn(
        "inline-flex h-[18px] shrink-0 items-center rounded-full border-[0.5px] px-1.5 text-[10.5px] font-medium",
        status === "failed"
          ? "border-destructive/30 text-destructive"
          : "border-border-2 text-muted-foreground-1",
      )}
    >
      {CHECKPOINT_STATUS_LABEL[status] ?? status}
    </span>
  );
}

function CheckpointsSection({
  machine,
  checkpoint,
}: {
  machine: MachineView;
  checkpoint?: MachineCheckpoint;
}): React.JSX.Element {
  const history = checkpointHistory(machine.checkpoints ?? [], checkpoint?.id);
  return (
    <DetailSection title="Checkpoint">
      {checkpoint ? (
        <CheckpointCard checkpoint={checkpoint} expiresAt={machine.checkpointExpiresAt} />
      ) : (
        <EmptyLine>
          No checkpoint yet. One is saved before the sandbox sleeps and kept after it is deleted.
        </EmptyLine>
      )}
      {history.length > 0 && (
        <ListCard>
          {history.map((cp) => (
            <div key={cp.id} className="flex items-center gap-2.5 px-3 py-1.5 text-micro">
              <span className="min-w-0 flex-1 truncate text-muted-foreground-1 tabular-nums">
                {formatDateTime(cp.createdAt)}
                {cp.status === "failed"
                  ? ` · ${cp.error || "Couldn't save"}`
                  : ` · ${formatBytes(cp.sizeBytes)}`}
              </span>
              <StatusPill status={cp.status} />
            </div>
          ))}
        </ListCard>
      )}
    </DetailSection>
  );
}

function InstancesSection({ machine }: { machine: MachineView }): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  const instances = machine.instances ?? (machine.instance ? [machine.instance] : []);
  return (
    <section className="flex flex-col gap-2">
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
        className="flex h-5 cursor-pointer items-center gap-1 text-left text-caption font-medium text-foreground outline-none"
      >
        <ChevronRight
          className={cn(
            "size-3.5 text-muted-foreground-2 transition-transform duration-150",
            open && "rotate-90",
          )}
        />
        <span>Instances</span>
        <span className="text-micro font-normal text-muted-foreground-3 tabular-nums">
          {instances.length}
        </span>
      </button>
      {open &&
        (instances.length === 0 ? (
          <EmptyLine>No instance yet.</EmptyLine>
        ) : (
          <ListCard>
            {instances.map((inst) => (
              <div key={inst.id} className="flex items-center gap-2.5 px-3 py-2 text-caption">
                <span className="w-12 shrink-0 text-muted-foreground-2 tabular-nums">
                  Gen {inst.generation}
                </span>
                <span
                  className="min-w-0 flex-1 truncate font-mono text-micro text-foreground"
                  title={inst.providerRef}
                >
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
        ))}
    </section>
  );
}

/** Same footprint as the loaded sheet header, overview and resources. */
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
