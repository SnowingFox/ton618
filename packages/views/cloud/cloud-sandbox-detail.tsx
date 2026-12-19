import * as React from "react";
import { FileText, MoreHorizontal, Pause, Play, Square, TimerReset } from "lucide-react";
import {
  useAuthMe,
  useCloudConfig,
  useCloudSandbox,
  useCloudSandboxLogs,
  useCloudSandboxMetrics,
  useExtendCloudSandbox,
  useKillCloudSandbox,
  usePauseCloudSandbox,
  useResumeCloudSandbox,
  useThreadSandbox,
  type CloudProviderInfo,
  type CloudSandbox,
  type CloudSandboxDetail,
  type CloudSandboxMetric,
  type CloudSize,
} from "@ton618/core";
import { IconButton, Button,
  DotGridLoader,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  DurationRoll,
  MetaLine,
  Popover,
  PopoverContent,
  PopoverTrigger,
  PropertyChip,
  SectionLabel,
  SideSheet,
  SideSheetBack,
  SideSheetBody,
  SideSheetClose,
  SideSheetHeader,
  Skeleton,
  TextShimmer,
  cn,
  toast,
  type SideSheetPresentation,
} from "@ton618/ui";
import { ThreadEntityChip } from "../entities/entity-chips";
import { AppLink } from "../navigation";
import {
  cloudEndReasonLabel,
  cloudRunMs,
  cloudServiceLabel,
  cloudStateMeta,
  cloudTimeline,
  cloudTurns,
  formatBytes,
  formatClock,
  formatCloudCost,
  formatCloudRunTime,
  formatCloudSize,
  formatCloudStarted,
  formatMiB,
  formatUntil,
  isCloudSandboxLive,
  isCloudSandboxTicking,
  providerLabel,
  shortRequestId,
  shortSandboxId,
  type TimelineRow,
} from "./cloud-model";
import { SetupStepRows } from "../thread/setup-environment-block";
import { normalizeServerSteps } from "../thread/setup-environment-model";
import { CloudStateMark, CopyableId } from "./cloud-state";
import { CloudLogsSheet } from "./cloud-logs-sheet";

/**
 * One sandbox (TON-204, design §8.3), laid out like the issue detail: a big title (the thread),
 * a muted meta line with the provider · service and the copyable request id, ONE row of
 * property chips, then quiet sections: Lifecycle, Resources, Turns, Logs. Owner actions sit top
 * right: Pause, Extend and ⋯ (End sandbox, confirmed).
 */
export function CloudSandboxSheet({
  sandboxId,
  presentation,
  now,
  onClose,
}: {
  sandboxId: string;
  presentation: SideSheetPresentation;
  now: number;
  onClose: () => void;
}): React.JSX.Element {
  const query = useCloudSandbox(sandboxId);
  return (
    <SideSheet
      data-slot="cloud-sandbox-sheet"
      label="Sandbox details"
      onClose={onClose}
      presentation={presentation}
      defaultWidth={520}
    >
      {query.data ? (
        <CloudSandboxDetailView detail={query.data} now={now} />
      ) : query.isError ? (
        <>
          <SideSheetHeader className="items-center">
            <SideSheetBack />
            <span className="min-w-0 flex-1 truncate text-label font-medium text-foreground">Sandbox not found</span>
            <SideSheetClose />
          </SideSheetHeader>
          <SideSheetBody>
            <p className="py-10 text-center text-caption text-muted-foreground-2">
              {query.error?.message ?? "This sandbox isn't in your Cloud history."}
            </p>
          </SideSheetBody>
        </>
      ) : (
        <CloudSandboxDetailSkeleton />
      )}
    </SideSheet>
  );
}

export function CloudSandboxDetailView({
  detail,
  now,
  onOpenLogs,
}: {
  detail: CloudSandboxDetail;
  now: number;
  /** Screenshots / tests: open the logs sheet from outside. */
  onOpenLogs?: () => void;
}): React.JSX.Element {
  const sb = detail.sandbox;
  const me = useAuthMe({ staleTime: 60_000 }).data;
  const configQuery = useCloudConfig();
  const sizes = configQuery.data?.sizes ?? [];
  const provider = detail.provider ?? configQuery.data?.provider;
  const [logsOpen, setLogsOpen] = React.useState(false);
  const timeline = React.useMemo(
    () => cloudTimeline(detail.events, sb, { me: me?.userId }),
    [detail.events, sb, me?.userId],
  );
  const turns = React.useMemo(() => cloudTurns(detail.events), [detail.events]);
  const title =
    sb.kind === "prebuild"
      ? `Project snapshot build${sb.projectName ? ` · ${sb.projectName}` : ""}`
      : sb.thread?.title || sb.thread?.code || "Thread deleted";

  return (
    <>
      <SideSheetHeader className="items-center">
        <SideSheetBack />
        <span className="min-w-0 flex-1 truncate text-caption text-muted-foreground-2">
          <span>Cloud</span>
          <span className="px-1 text-muted-foreground-3">/</span>
          <span className="font-mono tabular-nums" title={sb.id}>
            {shortSandboxId(sb.id)}
          </span>
        </span>
        {detail.canManage && <CloudSandboxActions sandbox={sb} provider={provider} />}
        <SideSheetClose />
      </SideSheetHeader>
      <SideSheetBody className="px-5 py-4">
        <div data-slot="cloud-sandbox-detail" data-state={cloudStateMeta(sb).tone} className="flex flex-col gap-7">
          {/* Title · meta line · one row of property chips (the issue-detail header) */}
          <div className="flex flex-col gap-3">
            <div className="flex flex-col gap-1">
              <h2 className="text-display-sm font-semibold tracking-[-0.02em] break-words text-foreground">{title}</h2>
              <MetaLine
                items={[
                  sb.thread ? (
                    <ThreadEntityChip
                      key="thread"
                      variant="reference"
                      thread={{ id: sb.thread.id, code: sb.thread.code, title: sb.thread.code }}
                      codeLabel={sb.thread.code}
                      className="text-caption text-muted-foreground-2"
                    />
                  ) : null,
                  sb.projectName ? <span key="project">{sb.projectName}</span> : null,
                  <span key="svc">{cloudServiceLabel(sb)}</span>,
                  sb.requestId ? (
                    <span key="req" className="inline-flex min-w-0 items-center gap-1">
                      <span className="text-muted-foreground-3">Request</span>
                      <CopyableId
                        value={sb.requestId}
                        display={shortRequestId(sb.requestId)}
                        label="Request ID"
                        iconAlways
                      />
                    </span>
                  ) : null,
                ]}
              />
            </div>
            <CloudPropertyChips
              sandbox={sb}
              sizes={sizes}
              now={now}
              idleAction={configQuery.data?.limits.idleAction}
            />
            {(sb.unavailable || sb.display === "failed" || sb.error) && <CloudProblemLine sandbox={sb} />}
          </div>

          {/* A snapshot build's steps (TON-209): the same rows as the project's Cloud snapshots. */}
          {sb.kind === "prebuild" && (sb.setupSteps?.length ?? 0) > 0 && (
            <section data-slot="cloud-build-steps" className="flex flex-col gap-2">
              <SectionLabel>Build steps</SectionLabel>
              <SetupStepRows
                steps={normalizeServerSteps(
                  sb.setupSteps ?? [],
                  isCloudSandboxLive(sb) ? "running" : sb.setupSteps?.some((x) => x.status === "error") ? "error" : "ready",
                )}
              />
            </section>
          )}

          {/* Lifecycle */}
          <section data-slot="cloud-lifecycle" className="flex flex-col gap-2">
            <SectionLabel>Lifecycle</SectionLabel>
            <CloudTimeline rows={timeline} />
            {/* Only when the thread stays in the cloud (not moved to a device or deleted). */}
            {sb.display === "ended" && sb.threadId && sb.endReason !== "moved" && sb.endReason !== "thread_deleted" && (
              <NextSandboxRow sandbox={sb} />
            )}
          </section>

          {/* Resources (only once it ran) */}
          {sb.startedAt && (
            <section data-slot="cloud-resources" className="flex flex-col gap-2">
              <SectionLabel>Resources</SectionLabel>
              <CloudResources sandbox={sb} sizes={sizes} provider={provider} />
            </section>
          )}

          {/* Turns */}
          {sb.kind !== "prebuild" && (
            <section data-slot="cloud-turns" className="flex flex-col gap-2">
              <SectionLabel action={turns.length > 0 ? <span className="tabular-nums">{turns.length}</span> : undefined}>
                Turns
              </SectionLabel>
              <CloudTurnList sandbox={sb} turns={turns} now={now} />
            </section>
          )}

          {/* Logs */}
          {provider?.logs !== false && (
            <section data-slot="cloud-logs" className="flex flex-col gap-2">
              <Button variant="ghost"
                type="button"
                onClick={() => (onOpenLogs ? onOpenLogs() : setLogsOpen(true))}
                className="flex h-10 w-full cursor-pointer items-center gap-2.5 rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card px-3.5 text-left text-caption shadow-card outline-none transition-colors duration-100 hover:bg-row-hover focus-visible:ring-2 focus-visible:ring-ring/25"
              >
                <FileText className="size-3.5 shrink-0 text-muted-foreground-2" />
                <span className="flex-1 text-foreground">Logs</span>
                <span className="text-muted-foreground-2">{providerLabel(sb.provider)} logs</span>
              </Button>
            </section>
          )}
        </div>
      </SideSheetBody>
      <CloudLogsSheet sandbox={sb} open={logsOpen} onOpenChange={setLogsOpen} />
    </>
  );
}

// ---------------------------------------------------------------------------
// Header pieces
// ---------------------------------------------------------------------------

function CloudPropertyChips({
  sandbox: sb,
  sizes,
  now,
  idleAction,
}: {
  sandbox: CloudSandbox;
  sizes: readonly CloudSize[];
  now: number;
  idleAction?: "pause" | "kill";
}): React.JSX.Element {
  const meta = cloudStateMeta(sb);
  const ticking = isCloudSandboxTicking(sb);
  const runMs = cloudRunMs(sb, now);
  const started = sb.startedAt ?? sb.requestedAt;
  const expiry =
    sb.expiresAt && isCloudSandboxLive(sb)
      ? sb.display === "paused"
        ? { label: "Deleted", at: sb.expiresAt }
        : sb.display === "running"
          ? { label: idleAction === "pause" ? "Pauses" : "Ends", at: sb.expiresAt }
          : null
      : null;
  return (
    <div data-slot="cloud-properties" className="flex flex-wrap items-center gap-1.5">
      <PropertyChip>
        <span className="inline-flex size-3.5 items-center justify-center">
          <CloudStateMark meta={meta} />
        </span>
        {meta.label}
      </PropertyChip>
      <PropertyChip>
        <span className="text-muted-foreground-2">Started</span>
        <span className="tabular-nums">{formatCloudStarted(started, now)}</span>
      </PropertyChip>
      {(ticking || runMs >= 1000) && (
        <PropertyChip>
          <span className="text-muted-foreground-2">Ran</span>
          <span className="tabular-nums">{ticking ? <DurationRoll ms={runMs} /> : formatCloudRunTime(runMs)}</span>
        </PropertyChip>
      )}
      {expiry && (
        <PropertyChip>
          <span className="text-muted-foreground-2">{expiry.label}</span>
          <span className="tabular-nums" title={new Date(Date.parse(expiry.at)).toLocaleString()}>
            {formatUntil(expiry.at, now)}
          </span>
        </PropertyChip>
      )}
      {sb.display === "ended" && sb.endReason && (
        <PropertyChip>
          <span className="text-muted-foreground-2">Ended</span>
          <span className="truncate">{cloudEndReasonLabel(sb.endReason).replace(/^Ended /, "")}</span>
        </PropertyChip>
      )}
      {sb.size && <PropertyChip>{formatCloudSize(sb, sizes, {})}</PropertyChip>}
      {sb.costMicros > 0 && (
        <PropertyChip>
          <span className="tabular-nums">{formatCloudCost(sb.costMicros)}</span>
        </PropertyChip>
      )}
    </div>
  );
}

/** One restrained line for a failed start or an unreachable service. */
function CloudProblemLine({ sandbox: sb }: { sandbox: CloudSandbox }): React.JSX.Element {
  const unavailable = Boolean(sb.unavailable) && sb.display !== "failed";
  const text = unavailable
    ? `${sb.serviceName ? `${sb.serviceName} is unreachable` : "Its service is unreachable"}${sb.serviceProblem ? `: ${sb.serviceProblem}` : ""}. The next message starts a fresh sandbox.`
    : sb.error || cloudEndReasonLabel(sb.endReason) || "Couldn't start";
  return (
    <div data-slot="cloud-problem" className="flex items-start gap-2 text-caption leading-[18px]">
      <span
        aria-hidden
        className={cn("mt-[6px] size-1.5 shrink-0 rounded-full", unavailable ? "bg-warning-fg/60" : "bg-destructive/60")}
      />
      <span className="min-w-0 text-muted-foreground-1">{text}</span>
    </div>
  );
}

function CloudSandboxActions({
  sandbox: sb,
  provider,
}: {
  sandbox: CloudSandbox;
  provider?: CloudProviderInfo;
}): React.JSX.Element | null {
  const pause = usePauseCloudSandbox();
  const resume = useResumeCloudSandbox();
  const extend = useExtendCloudSandbox();
  const kill = useKillCloudSandbox();
  const [confirmOpen, setConfirmOpen] = React.useState(false);
  if (!isCloudSandboxLive(sb) || sb.state === "killing") return null;
  const running = sb.state === "running";
  const paused = sb.state === "paused";
  const canPause = running && provider?.pause !== false && !sb.busy;
  const onErr = (e: Error) => toast.error(e.message);

  return (
    <div data-slot="cloud-sandbox-actions" className="flex items-center gap-0.5">
      {running && (
        <Button
          variant="ghost"
          size="sm"
          disabled={!canPause || pause.isPending}
          title={sb.busy ? "Wait for the turn to finish" : "Pause now"}
          onClick={() => pause.mutate({ id: sb.id }, { onSuccess: () => toast.success("Pausing sandbox"), onError: onErr })}
        >
          {pause.isPending ? <DotGridLoader size={9} label="Pausing" /> : <Pause />}
          <span className="max-sm:sr-only">Pause</span>
        </Button>
      )}
      {paused && (
        <Button
          variant="ghost"
          size="sm"
          disabled={resume.isPending || sb.unavailable}
          onClick={() => resume.mutate({ id: sb.id }, { onSuccess: () => toast.success("Resuming sandbox"), onError: onErr })}
        >
          {resume.isPending ? <DotGridLoader size={9} label="Resuming" /> : <Play />}
          <span className="max-sm:sr-only">Resume</span>
        </Button>
      )}
      {running && (
        <Button
          variant="ghost"
          size="sm"
          disabled={extend.isPending}
          title="Keep it running one more hour before the idle pause"
          onClick={() =>
            extend.mutate({ id: sb.id, minutes: 60 }, { onSuccess: () => toast.success("Extended by 1 hour"), onError: onErr })
          }
        >
          {extend.isPending ? <DotGridLoader size={9} label="Extending" /> : <TimerReset />}
          <span className="max-sm:sr-only">+1h</span>
        </Button>
      )}
      <Popover open={confirmOpen} onOpenChange={setConfirmOpen}>
        <DropdownMenu>
          <DropdownMenuTrigger
            render={<IconButton variant="ghost" size="icon-sm" label="More sandbox actions" />}
          >
            <MoreHorizontal />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-44 flat-overlay">
            <DropdownMenuItem
              onClick={() => setConfirmOpen(true)}
              className="text-destructive data-[highlighted]:text-destructive"
            >
              <Square className="size-3.5" />
              <span>End sandbox</span>
            </DropdownMenuItem>
            {running && provider?.pause !== false && (
              <>
                <DropdownMenuSeparator />
                <DropdownMenuItem
                  disabled={!canPause}
                  onClick={() => pause.mutate({ id: sb.id }, { onError: onErr })}
                >
                  <Pause className="size-3.5" />
                  <span>Pause now</span>
                </DropdownMenuItem>
              </>
            )}
          </DropdownMenuContent>
        </DropdownMenu>
        <PopoverTrigger render={<span aria-hidden className="pointer-events-none absolute right-12 top-10 size-0" />} />
        <PopoverContent align="end" className="w-72">
          <div className="flex flex-col gap-1">
            <span className="text-label font-medium text-foreground">End this sandbox?</span>
            <span className="text-caption text-muted-foreground-2">
              Its disk is deleted. Pushed work is safe; the next message starts a fresh sandbox
              {sb.busy ? " and the running turn stops" : ""}.
            </span>
          </div>
          <div className="flex justify-end gap-1.5">
            <Button variant="ghost" size="sm" onClick={() => setConfirmOpen(false)}>
              Cancel
            </Button>
            <Button
              variant="outline"
              intent="danger"
              size="sm"
              disabled={kill.isPending}
              onClick={() =>
                kill.mutate(
                  { id: sb.id },
                  {
                    onSuccess: () => {
                      setConfirmOpen(false);
                      toast.success("Ending sandbox");
                    },
                    onError: onErr,
                  },
                )
              }
            >
              End sandbox
            </Button>
          </div>
        </PopoverContent>
      </Popover>
    </div>
  );
}

// ---------------------------------------------------------------------------
// Lifecycle timeline
// ---------------------------------------------------------------------------

export function CloudTimeline({ rows }: { rows: readonly TimelineRow[] }): React.JSX.Element {
  if (rows.length === 0) {
    return (
      <div className="rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card px-4 py-5 text-center text-caption text-muted-foreground-2 shadow-card">
        No events yet.
      </div>
    );
  }
  return (
    <ol
      data-slot="cloud-timeline"
      className="flex flex-col divide-y-[0.5px] divide-border-1 overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card"
    >
      {rows.map((row) => (
        <li key={row.id} data-tone={row.tone} className="flex flex-col">
          {row.dayHeading && (
            <span className="bg-section/50 px-3.5 pt-2 pb-1 text-micro text-muted-foreground-3">{row.dayHeading}</span>
          )}
          <div
            className="group/tl grid min-h-9 grid-cols-[64px_minmax(0,auto)_minmax(0,1fr)_auto] items-center gap-x-3 px-3.5 py-1.5 text-caption"
            title={[row.requestId && `Request ${row.requestId}`, row.providerRequestId && `Provider ${row.providerRequestId}`]
              .filter(Boolean)
              .join(" · ") || undefined}
          >
            <span className="font-mono text-micro text-muted-foreground-3 tabular-nums">{formatClock(row.at)}</span>
            <span className="inline-flex min-w-0 items-center gap-1.5">
              {row.tone === "error" && <span aria-hidden className="size-1.5 shrink-0 rounded-full bg-destructive/60" />}
              {row.tone === "live" ? (
                <TextShimmer tone="primary" className="truncate">
                  {row.label}
                </TextShimmer>
              ) : (
                <span className={cn("truncate", row.tone === "muted" ? "text-muted-foreground-1" : "text-foreground")}>
                  {row.label}
                </span>
              )}
            </span>
            <span className="min-w-0 truncate text-muted-foreground-2">{row.detail}</span>
            <span className="flex items-center justify-end">
              {row.tone === "live" ? (
                <DotGridLoader size={9} label="Now" className="text-muted-foreground-1" />
              ) : row.requestId ? (
                <CopyableId
                  value={row.requestId}
                  label="Request ID"
                  display="req"
                  className="text-micro opacity-0 transition-opacity duration-100 group-hover/tl:opacity-100 focus-visible:opacity-100"
                />
              ) : null}
            </span>
          </div>
        </li>
      ))}
    </ol>
  );
}

// ---------------------------------------------------------------------------
// Resources
// ---------------------------------------------------------------------------

function CloudResources({
  sandbox: sb,
  sizes,
  provider,
}: {
  sandbox: CloudSandbox;
  sizes: readonly CloudSize[];
  provider?: CloudProviderInfo;
}): React.JSX.Element {
  const live = sb.state === "running";
  const metrics = useCloudSandboxMetrics(sb.id, "1h", {
    enabled: provider?.metrics !== false && (live || sb.display === "paused"),
    refetchInterval: live ? 10_000 : false,
  });
  const samples = metrics.data ?? [];
  const latest = samples[samples.length - 1];
  const rung = sizes.find((s) => s.id === sb.size);
  const vcpu = sb.vcpu || rung?.vcpu;
  const memMb = sb.memoryMb || rung?.memoryMb;
  const diskMb = sb.diskMb || rung?.diskMb;
  const atPause = !live && Boolean(latest);

  return (
    <div className="@container/res overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card">
    <div className="grid grid-cols-1 divide-y-[0.5px] divide-border-1 @xl/res:grid-cols-2 @xl/res:divide-x-[0.5px] @xl/res:divide-y-0">
      <div className="flex flex-col divide-y-[0.5px] divide-border-1">
        <ResourceRow label="CPU" value={vcpu ? `${vcpu} vCPU` : "—"}>
          {latest && <CpuSpark samples={samples} />}
          {latest && (
            <span className="w-9 text-right tabular-nums">{Math.round(latest.cpuUsedPct)}%</span>
          )}
        </ResourceRow>
        <ResourceRow label="Memory" value={memMb ? formatMiB(memMb) : "—"}>
          {latest && latest.memUsed > 0 && <span className="tabular-nums">{formatBytes(latest.memUsed)} used</span>}
        </ResourceRow>
      </div>
      <div className="flex flex-col divide-y-[0.5px] divide-border-1">
        <ResourceRow label="Disk" value={diskMb ? formatMiB(diskMb) : "—"}>
          {latest && latest.diskUsed > 0 && <span className="tabular-nums">{formatBytes(latest.diskUsed)} used</span>}
        </ResourceRow>
        <ResourceRow
          label={sb.template ? "Template" : "Region"}
          value={sb.template || sb.region || "—"}
          mono={Boolean(sb.template)}
        >
          {sb.template && sb.region && <span>{sb.region}</span>}
        </ResourceRow>
      </div>
    </div>
      {(atPause || (metrics.isLoading && live)) && (
        <div className="border-t-[0.5px] border-border-1 px-3.5 py-1.5 text-micro text-muted-foreground-3">
          {metrics.isLoading ? "Collecting metrics…" : "Last sample before it paused"}
        </div>
      )}
    </div>
  );
}

function ResourceRow({
  label,
  value,
  mono,
  children,
}: {
  label: string;
  value: string;
  mono?: boolean;
  children?: React.ReactNode;
}): React.JSX.Element {
  return (
    <div className="flex h-9 min-w-0 items-center gap-3 px-3.5 text-caption">
      <span className="w-16 shrink-0 text-muted-foreground-2">{label}</span>
      <span className={cn("min-w-[52px] truncate text-foreground tabular-nums", mono ? "shrink font-mono text-micro" : "shrink-0")}>
        {value}
      </span>
      <span className="ml-auto flex shrink-0 items-center gap-2 text-micro text-muted-foreground-2">{children}</span>
    </div>
  );
}

/** A tiny CPU sparkline (graphite ink, no fill colour). */
function CpuSpark({ samples }: { samples: readonly CloudSandboxMetric[] }): React.JSX.Element {
  const w = 56;
  const h = 14;
  const values = samples.slice(-24).map((s) => Math.max(0, Math.min(100, s.cpuUsedPct)));
  const step = values.length > 1 ? w / (values.length - 1) : w;
  const d = values.map((v, i) => `${i === 0 ? "M" : "L"}${(i * step).toFixed(1)},${(h - (v / 100) * h).toFixed(1)}`).join(" ");
  return (
    <svg viewBox={`0 0 ${w} ${h}`} width={w} height={h} aria-hidden className="overflow-visible">
      <path d={d} fill="none" stroke="var(--chart-1)" strokeWidth={1.25} strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  );
}

/**
 * After an idle timeout the thread's next message starts a fresh sandbox from the snapshot:
 * link to it when it exists, else say what will happen.
 */
function NextSandboxRow({ sandbox: sb }: { sandbox: CloudSandbox }): React.JSX.Element {
  const next = useThreadSandbox(sb.threadId);
  const live = next.data && next.data.id !== sb.id ? next.data : null;
  return (
    <div data-slot="cloud-next-sandbox" className="flex min-h-8 items-center gap-2 px-0.5 text-caption text-muted-foreground-2">
      <span aria-hidden className="text-muted-foreground-3">↳</span>
      {live ? (
        <>
          <span>Next sandbox</span>
          <AppLink
            to={`/devices/cloud/${encodeURIComponent(live.id)}`}
            className="inline-flex min-w-0 items-center gap-1.5 rounded-sm text-foreground/85 outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/25"
          >
            <span className="font-mono text-micro tabular-nums">{shortSandboxId(live.id)}</span>
            <span className="text-muted-foreground-2">
              {live.startedFrom === "snapshot" ? "from snapshot" : live.startedFrom === "template" ? "from scratch" : ""}
            </span>
          </AppLink>
        </>
      ) : (
        <span>The next message starts a fresh sandbox from the snapshot.</span>
      )}
    </div>
  );
}

// ---------------------------------------------------------------------------
// Turns
// ---------------------------------------------------------------------------

function CloudTurnList({
  sandbox: sb,
  turns,
  now,
}: {
  sandbox: CloudSandbox;
  turns: ReturnType<typeof cloudTurns>;
  now: number;
}): React.JSX.Element {
  if (turns.length === 0) {
    return (
      <div className="rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card px-4 py-4 text-center text-caption text-muted-foreground-2 shadow-card">
        {sb.startedAt ? "Turn details aren't available for this run." : "It never started, so no turns ran."}
      </div>
    );
  }
  return (
    <div className="flex flex-col divide-y-[0.5px] divide-border-1 overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card">
      {turns.map((t) => {
        const ms = t.running ? Math.max(0, now - Date.parse(t.startedAt)) : (t.durationMs ?? 0);
        const href = sb.threadId ? `/threads/${sb.threadId}` : undefined;
        const body = (
          <>
            <span className="w-14 shrink-0 text-foreground tabular-nums">Turn {t.index}</span>
            {t.running ? (
              <span className="inline-flex min-w-0 items-center gap-1.5 text-muted-foreground-1">
                <DotGridLoader size={9} label="Running" className="text-muted-foreground-1" />
                <span>Running</span>
                <span className="text-muted-foreground-3">·</span>
                <DurationRoll ms={ms} />
              </span>
            ) : (
              <span className="min-w-0 truncate text-muted-foreground-1 tabular-nums">{formatCloudRunTime(ms)}</span>
            )}
            <span className="ml-auto shrink-0 text-micro text-muted-foreground-3 tabular-nums">
              {formatClock(t.startedAt)}
            </span>
          </>
        );
        return href ? (
          <AppLink
            key={t.turnId}
            to={href}
            className="flex h-9 items-center gap-3 px-3.5 text-caption outline-none transition-colors duration-100 hover:bg-row-hover focus-visible:bg-row-active"
          >
            {body}
          </AppLink>
        ) : (
          <div key={t.turnId} className="flex h-9 items-center gap-3 px-3.5 text-caption">
            {body}
          </div>
        );
      })}
    </div>
  );
}

// ---------------------------------------------------------------------------
// Skeleton (same footprint: header, chips, three timeline rows)
// ---------------------------------------------------------------------------

export function CloudSandboxDetailSkeleton(): React.JSX.Element {
  return (
    <>
      <SideSheetHeader className="items-center">
        <SideSheetBack />
        <Skeleton className="h-3.5 w-32 rounded-[3px]" />
        <span className="flex-1" />
        <SideSheetClose />
      </SideSheetHeader>
      <SideSheetBody className="px-5 py-4">
        <div aria-hidden className="flex flex-col gap-7">
          <div className="flex flex-col gap-3">
            <div className="flex flex-col gap-2">
              <Skeleton className="h-7 w-3/4 rounded-[4px]" />
              <Skeleton className="h-3.5 w-2/3 rounded-[3px]" />
            </div>
            <div className="flex flex-wrap gap-1.5">
              {[72, 96, 84, 68, 52].map((w, i) => (
                <Skeleton key={i} className="h-7 rounded-[4px]" style={{ width: w }} />
              ))}
            </div>
          </div>
          <div className="flex flex-col gap-2">
            <Skeleton className="h-3 w-16 rounded-[3px]" />
            <div className="flex flex-col divide-y-[0.5px] divide-border-1 rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card">
              {[0, 1, 2].map((i) => (
                <div key={i} className="flex h-9 items-center gap-3 px-3.5">
                  <Skeleton className="h-3 w-12 rounded-[3px]" />
                  <Skeleton className="h-3 w-24 rounded-[3px]" />
                  <Skeleton className="h-3 w-32 rounded-[3px]" />
                </div>
              ))}
            </div>
          </div>
        </div>
      </SideSheetBody>
    </>
  );
}

/** Live logs for the sandbox, with a level filter (exported for the sheet below). */
export function useSandboxLogs(id: string, level: string, enabled: boolean, live: boolean) {
  return useCloudSandboxLogs(id, level || undefined, {
    enabled,
    refetchInterval: enabled && live ? 5_000 : false,
  });
}
