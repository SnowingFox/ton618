import * as React from "react";
import {
  AlarmClock,
  CalendarClock,
  Check,
  ChevronDown,
  Clock,
  Copy,
  Ellipsis,
  FlaskConical,
  ShieldCheck,
  MessageSquare,
  Play,
  Plus,
  SquarePen,
  Trash2,
  X,
} from "lucide-react";
import {
  useAuthMe,
  useAutomation,
  useComposerStore,
  useWorkspaceStore,
  newThreadDraftKey,
  useCaptains,
  useDecideAutomation,
  useDeleteAutomation,
  useDuplicateAutomation,
  useModels,
  useProjects,
  useRunAutomation,
  useUpdateAutomation,
  useWorkspaceMembers,
  type Automation,
  type AutomationRun,
  type AutomationTriggerInput,
  type AutomationUsageDay,
} from "@ton618/core";
import {
  Button,
  CardEmpty,
  DotGridLoader,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
  CARD_CLASS,
  FIELD_CHIP,
  SEGMENT_CHIP,
  MetaLine,
  PROPERTY_CHIP,
  PROPERTY_CHIP_STATIC,
  SectionLabel,
  Skeleton,
  Switch,
  cn,
  toast,
} from "@ton618/ui";
import { CaptainAvatar } from "../captains/captain-avatar";
import { PersonAvatar } from "./person-avatar";
import { formatRelativeTimeAgo } from "../common/format";
import { findModelEntry } from "../model-picker/model-compat";
import { AppLink, captainRoutePath, useNavigation } from "../navigation";
import { TopBar } from "../shell/topbar";
import { localTimeZone } from "../settings/usage/usage-summary-model";
import {
  SCHEDULE_PRESETS,
  WEEKDAY_LABELS,
  clockLabel,
  cronProblem,
  cronToDraft,
  describeDraft,
  draftToCron,
  formatUsd,
  formatWhen,
  runStatusLabel,
  sameTriggers,
  threadModeLabel,
  triggerKindLabel,
  triggerToInput,
  type ScheduleDraft,
} from "./automation-model";

/* -------------------------------------------------------------------------- */
/* Draft state                                                                */
/* -------------------------------------------------------------------------- */

interface Draft {
  name: string;
  description: string;
  instructions: string;
  threadMode: Automation["threadMode"];
  modelKey: string;
  routeId: string;
  harness: string;
  maxRunsPerDay: number;
  preflight: string;
  notifyOnFailure: boolean;
  triggers: AutomationTriggerInput[];
}

function draftOf(a: Automation): Draft {
  return {
    name: a.name,
    description: a.description ?? "",
    instructions: a.instructions,
    threadMode: a.threadMode,
    modelKey: a.modelKey ?? "",
    routeId: a.routeId ?? "",
    harness: a.harness ?? "",
    maxRunsPerDay: a.maxRunsPerDay,
    preflight: a.preflight ?? "",
    notifyOnFailure: Boolean(a.notifyOnFailure),
    triggers: a.triggers.map(triggerToInput),
  };
}

function draftChanges(a: Automation, d: Draft) {
  const base = draftOf(a);
  const patch: Record<string, unknown> = {};
  if (d.name.trim() !== base.name) patch.name = d.name.trim();
  if (d.description.trim() !== base.description) patch.description = d.description.trim();
  if (d.instructions.trim() !== base.instructions) patch.instructions = d.instructions.trim();
  if (d.threadMode !== base.threadMode) patch.threadMode = d.threadMode;
  if (d.modelKey !== base.modelKey || d.routeId !== base.routeId) {
    patch.modelKey = d.modelKey;
    patch.routeId = d.routeId;
    patch.harness = d.harness;
  }
  if (d.maxRunsPerDay !== base.maxRunsPerDay) patch.maxRunsPerDay = d.maxRunsPerDay;
  if (d.preflight.trim() !== base.preflight) patch.preflight = d.preflight.trim();
  if (d.notifyOnFailure !== base.notifyOnFailure) patch.notifyOnFailure = d.notifyOnFailure;
  if (!sameTriggers(d.triggers, base.triggers)) patch.triggers = d.triggers;
  return patch;
}

/* -------------------------------------------------------------------------- */
/* Chips                                                                      */
/* -------------------------------------------------------------------------- */

// The issue-detail property chip (owner: reuse our issue page's look).
const CHIP = cn(PROPERTY_CHIP, "[&_svg]:size-3.5 [&_svg]:shrink-0 aria-expanded:border-border-3 aria-expanded:bg-card-hover");

function ChipChevron(): React.JSX.Element {
  return <ChevronDown className="text-muted-foreground-3" aria-hidden />;
}

/* -------------------------------------------------------------------------- */
/* Triggers card                                                              */
/* -------------------------------------------------------------------------- */

function SegmentSelect<T extends string | number>({
  value,
  options,
  onChange,
  disabled,
  label,
  render,
}: {
  value: T;
  options: readonly { id: T; label: string }[];
  onChange: (v: T) => void;
  disabled?: boolean;
  label: string;
  render?: (label: string) => React.ReactNode;
}): React.JSX.Element {
  const current = options.find((o) => o.id === value)?.label ?? String(value);
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        disabled={disabled}
        render={
          <button
            type="button"
            aria-label={label}
            className={cn(SEGMENT_CHIP, "cursor-pointer disabled:cursor-default")}
          />
        }
      >
        {render ? render(current) : current}
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" className="w-48">
        <DropdownMenuRadioGroup value={String(value)} onValueChange={(v) => onChange(options.find((o) => String(o.id) === v)!.id)}>
          {options.map((o) => (
            <DropdownMenuRadioItem key={String(o.id)} value={String(o.id)}>
              {o.label}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

const COMMON_ZONES = [
  "UTC",
  "Asia/Shanghai",
  "Asia/Tokyo",
  "Asia/Singapore",
  "Europe/London",
  "Europe/Berlin",
  "America/New_York",
  "America/Chicago",
  "America/Los_Angeles",
];

function zoneOptions(current: string): { id: string; label: string }[] {
  const local = localTimeZone();
  const set = new Set<string>([current, ...(local ? [local] : []), ...COMMON_ZONES].filter(Boolean));
  return [...set].map((z) => ({ id: z, label: z }));
}

function ScheduleTriggerRow({
  trigger,
  onChange,
  onRemove,
  readOnly,
}: {
  trigger: AutomationTriggerInput;
  onChange: (t: AutomationTriggerInput) => void;
  onRemove: () => void;
  readOnly: boolean;
}): React.JSX.Element {
  const draft = cronToDraft(trigger.cron ?? "0 9 * * *", trigger.timezone || "UTC");
  const set = (next: Partial<ScheduleDraft>) => {
    const d = { ...draft, ...next };
    onChange({ kind: "schedule", cron: draftToCron(d), timezone: d.timezone });
  };
  const problem = draft.preset === "custom" ? cronProblem(draft.cron) : null;
  return (
    <div data-slot="trigger-row" data-kind="schedule" className="flex min-h-12 flex-wrap items-center gap-x-1.5 gap-y-2 px-4 py-3">
      <span className="mr-1 inline-flex items-center gap-1.5 text-label font-medium text-foreground">
        <CalendarClock className="size-(--icon-sm) text-muted-foreground-1" aria-hidden />
        On a schedule
      </span>
      <SegmentSelect
        label="Repeat"
        value={draft.preset}
        options={SCHEDULE_PRESETS}
        disabled={readOnly}
        onChange={(preset) => set({ preset, cron: preset === "custom" ? draftToCron(draft) : draft.cron })}
      />
      {draft.preset === "weekly" && (
        <>
          <span className="text-caption text-muted-foreground-2">on</span>
          <SegmentSelect
            label="Weekday"
            value={draft.weekday}
            options={WEEKDAY_LABELS.map((l, i) => ({ id: i, label: l }))}
            disabled={readOnly}
            onChange={(weekday) => set({ weekday })}
          />
        </>
      )}
      {(draft.preset === "daily" || draft.preset === "weekdays" || draft.preset === "weekly") && (
        <>
          <span className="text-caption text-muted-foreground-2">at</span>
          <label className={FIELD_CHIP}>
            <input
              type="time"
              aria-label="Time"
              value={draft.time}
              disabled={readOnly}
              onChange={(e) => e.target.value && set({ time: e.target.value })}
              className="w-[5.5rem] bg-transparent outline-none [&::-webkit-calendar-picker-indicator]:hidden"
            />
            <Clock className="size-(--icon-sm) text-muted-foreground-2" aria-hidden />
          </label>
        </>
      )}
      {draft.preset === "hourly" && (
        <>
          <span className="text-caption text-muted-foreground-2">at minute</span>
          <input
            type="number"
            min={0}
            max={59}
            aria-label="Minute"
            value={draft.minute}
            disabled={readOnly}
            onChange={(e) => set({ minute: Math.min(59, Math.max(0, Number(e.target.value) || 0)) })}
            className="h-7 w-14 rounded-[4px] border-[0.5px] border-border-2 bg-card px-2 text-caption font-medium tabular-nums outline-none focus-visible:ring-2 focus-visible:ring-ring/25"
          />
        </>
      )}
      {draft.preset === "custom" && (
        <input
          aria-label="Cron expression"
          value={draft.cron}
          disabled={readOnly}
          spellCheck={false}
          placeholder="0 9 * * 1-5"
          onChange={(e) => onChange({ kind: "schedule", cron: e.target.value, timezone: draft.timezone })}
          className={cn(
            "h-7 w-40 rounded-[4px] border-[0.5px] bg-card px-2 font-mono text-caption outline-none focus-visible:ring-2 focus-visible:ring-ring/25",
            problem ? "border-destructive/50" : "border-border-2",
          )}
        />
      )}
      {draft.preset !== "hourly" && (
        <SegmentSelect
          label="Timezone"
          value={draft.timezone}
          options={zoneOptions(draft.timezone)}
          disabled={readOnly}
          onChange={(timezone) => set({ timezone })}
          render={(l) => (
            <>
              <span className="text-muted-foreground-2">in</span>
              {l}
            </>
          )}
        />
      )}
      {!readOnly && (
        <button
          type="button"
          aria-label="Remove trigger"
          onClick={onRemove}
          className="ml-auto inline-flex size-7 items-center justify-center rounded-[4px] text-muted-foreground-2 transition-colors duration-100 hover:bg-secondary hover:text-foreground"
        >
          <X className="size-(--icon-sm)" aria-hidden />
        </button>
      )}
      {problem && <p className="basis-full pl-6 text-caption text-destructive">{problem}</p>}
    </div>
  );
}

function OnceTriggerRow({
  trigger,
  onChange,
  onRemove,
  readOnly,
}: {
  trigger: AutomationTriggerInput;
  onChange: (t: AutomationTriggerInput) => void;
  onRemove: () => void;
  readOnly: boolean;
}): React.JSX.Element {
  const local = trigger.runAt ? toLocalInput(trigger.runAt) : "";
  return (
    <div data-slot="trigger-row" data-kind="once" className="flex flex-wrap items-center gap-2 px-4 py-3">
      <span className="inline-flex items-center gap-1.5 text-label font-medium text-foreground">
        <AlarmClock className="size-(--icon-sm) text-muted-foreground-1" aria-hidden />
        Once
      </span>
      <span className="text-caption text-muted-foreground-2">at</span>
      <input
        type="datetime-local"
        aria-label="Run at"
        value={local}
        disabled={readOnly}
        onChange={(e) => {
          const d = new Date(e.target.value);
          if (!Number.isNaN(d.getTime())) onChange({ kind: "once", runAt: d.toISOString().replace(/\.\d+Z$/, "Z"), timezone: trigger.timezone || localTimeZone() || "UTC" });
        }}
        className="h-7 rounded-[4px] border-[0.5px] border-border-2 bg-card px-2 text-caption font-medium tabular-nums outline-none focus-visible:ring-2 focus-visible:ring-ring/25"
      />
      {!readOnly && (
        <button
          type="button"
          aria-label="Remove trigger"
          onClick={onRemove}
          className="ml-auto inline-flex size-7 items-center justify-center rounded-[4px] text-muted-foreground-2 transition-colors duration-100 hover:bg-secondary hover:text-foreground"
        >
          <X className="size-(--icon-sm)" aria-hidden />
        </button>
      )}
    </div>
  );
}

function toLocalInput(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  const p = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`;
}

function TriggersCard({
  triggers,
  onChange,
  readOnly,
}: {
  triggers: AutomationTriggerInput[];
  onChange: (t: AutomationTriggerInput[]) => void;
  readOnly: boolean;
}): React.JSX.Element {
  const hasSchedule = triggers.some((t) => t.kind === "schedule");
  const hasOnce = triggers.some((t) => t.kind === "once");
  const zone = localTimeZone() || "UTC";
  const add = (t: AutomationTriggerInput) => onChange([...triggers, t]);
  const shown = triggers.filter((t) => t.kind !== "manual");
  return (
    <section className="flex flex-col gap-2" data-slot="automation-triggers">
      <SectionLabel
        action={
          !readOnly && (!hasSchedule || !hasOnce) ? (
            <DropdownMenu>
              <DropdownMenuTrigger render={<button type="button" className="inline-flex items-center gap-1" data-slot="add-trigger" />}>
                <Plus className="size-(--icon-sm)" aria-hidden />
                Add trigger
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" className="w-52">
                {!hasSchedule && (
                  <DropdownMenuItem onClick={() => add({ kind: "schedule", cron: "0 9 * * 1-5", timezone: zone })}>
                    <CalendarClock aria-hidden />
                    On a schedule
                  </DropdownMenuItem>
                )}
                {!hasOnce && (
                  <DropdownMenuItem
                    onClick={() =>
                      add({ kind: "once", timezone: zone, runAt: new Date(Date.now() + 3600_000).toISOString().replace(/\.\d+Z$/, "Z") })
                    }
                  >
                    <AlarmClock aria-hidden />
                    Once at a time
                  </DropdownMenuItem>
                )}
              </DropdownMenuContent>
            </DropdownMenu>
          ) : undefined
        }
      >
        Triggers
      </SectionLabel>
      <div className={cn(CARD_CLASS, "divide-y-[0.5px] divide-border-1 overflow-hidden")}>
        {shown.length === 0 ? (
          <CardEmpty>Runs only when you press Run now</CardEmpty>
        ) : (
          triggers.map((t, i) =>
            t.kind === "schedule" ? (
              <ScheduleTriggerRow
                key={i}
                trigger={t}
                readOnly={readOnly}
                onChange={(next) => onChange(triggers.map((x, j) => (j === i ? next : x)))}
                onRemove={() => onChange(triggers.filter((_, j) => j !== i))}
              />
            ) : t.kind === "once" ? (
              <OnceTriggerRow
                key={i}
                trigger={t}
                readOnly={readOnly}
                onChange={(next) => onChange(triggers.map((x, j) => (j === i ? next : x)))}
                onRemove={() => onChange(triggers.filter((_, j) => j !== i))}
              />
            ) : null,
          )
        )}
      </div>
    </section>
  );
}

/* -------------------------------------------------------------------------- */
/* Events (run history)                                                       */
/* -------------------------------------------------------------------------- */

function RunStatusIcon({ run }: { run: AutomationRun }): React.JSX.Element {
  if (run.status === "running" || run.status === "queued") {
    return <DotGridLoader size={12} label="Running" />;
  }
  const tone =
    run.status === "done"
      ? "border-muted-foreground-2 bg-muted-foreground-2"
      : run.status === "failed"
        ? "border-destructive bg-transparent"
        : "border-muted-foreground-3 bg-transparent border-dashed";
  return <span aria-hidden className={cn("inline-block size-2 rounded-full border", tone)} />;
}

export function RunRow({ run }: { run: AutomationRun }): React.JSX.Element {
  const when = run.scheduledFor || run.createdAt;
  const detail: string[] = [triggerKindLabel(run.triggerKind)];
  if ((run.folded ?? 1) > 1) detail.push(`${run.folded} missed runs folded into one`);
  if (run.reason) detail.push(run.reason);
  return (
    <div data-slot="automation-run" data-status={run.status} className="flex items-center gap-3 px-4 py-2.5">
      <span className="inline-flex size-4 shrink-0 items-center justify-center">
        <RunStatusIcon run={run} />
      </span>
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="flex min-w-0 items-center gap-2 text-label">
          <span className={cn("shrink-0 font-medium", run.status === "failed" ? "text-destructive" : "text-foreground")}>
            {runStatusLabel(run)}
          </span>
          {run.threadId && (
            <AppLink
              to={`/threads/${run.threadId}`}
              className="inline-flex min-w-0 items-center gap-1 rounded-[3px] text-muted-foreground-1 transition-colors duration-100 hover:text-foreground"
            >
              <MessageSquare className="size-3 shrink-0" aria-hidden />
              <span className="shrink-0 font-mono text-caption">{run.threadCode || "thread"}</span>
              {run.threadTitle && <span className="truncate text-caption text-muted-foreground-2">{run.threadTitle}</span>}
            </AppLink>
          )}
        </span>
        <span className="truncate text-caption text-muted-foreground-2">{detail.join(" · ")}</span>
      </span>
      <span className="shrink-0 text-right text-caption text-muted-foreground-2 tabular-nums">
        {run.costUsd > 0 && <span className="mr-2 text-muted-foreground-3">{formatUsd(run.costUsd)}</span>}
        <span title={formatWhen(when)}>{formatRelativeTimeAgo(when)}</span>
      </span>
    </div>
  );
}

function EventsCard({ runs, automation, captainPath }: { runs: AutomationRun[]; automation: Automation; captainPath?: string }): React.JSX.Element {
  const [showAll, setShowAll] = React.useState(false);
  const visible = showAll ? runs : runs.slice(0, 8);
  // New-thread runs carry the automation; a standing thread (or the captain) is linked directly.
  const viewThreads =
    automation.threadMode === "single" && (automation.standingThreadId || automation.captainId)
      ? automation.standingThreadId
        ? `/threads/${automation.standingThreadId}`
        : captainPath ?? captainRoutePath(automation.captainId ?? "")
      : `/threads?view=all&automation=${automation.id}`;
  return (
    <section className="flex flex-col gap-2" data-slot="automation-events">
      <SectionLabel action={<AppLink to={viewThreads}>View threads</AppLink>}>Events</SectionLabel>
      <div className={cn(CARD_CLASS, "overflow-hidden")}>
        {runs.length === 0 ? (
          <CardEmpty>No events yet</CardEmpty>
        ) : (
          <div className="divide-y-[0.5px] divide-border-1">
            {visible.map((r) => (
              <RunRow key={r.id} run={r} />
            ))}
            {runs.length > visible.length && (
              <button
                type="button"
                onClick={() => setShowAll(true)}
                className="w-full px-4 py-2 text-center text-caption text-muted-foreground-2 transition-colors duration-100 hover:text-foreground"
              >
                Show {runs.length - visible.length} more
              </button>
            )}
          </div>
        )}
      </div>
    </section>
  );
}

/* -------------------------------------------------------------------------- */
/* Usage                                                                      */
/* -------------------------------------------------------------------------- */

function last30Days(usage: AutomationUsageDay[], now = new Date()): AutomationUsageDay[] {
  const byDate = new Map(usage.map((u) => [u.date, u]));
  const out: AutomationUsageDay[] = [];
  for (let i = 29; i >= 0; i--) {
    const d = new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate() - i));
    const key = d.toISOString().slice(0, 10);
    out.push(byDate.get(key) ?? { date: key, runs: 0, skipped: 0, costUsd: 0 });
  }
  return out;
}

function UsageCard({ usage, automation }: { usage: AutomationUsageDay[]; automation: Automation }): React.JSX.Element {
  const days = last30Days(usage);
  const max = Math.max(1, ...days.map((d) => d.runs + d.skipped));
  const total = days.reduce((n, d) => n + d.runs, 0);
  const cost = days.reduce((n, d) => n + d.costUsd, 0);
  const skipped = days.reduce((n, d) => n + d.skipped, 0);
  const lastActive = days.reduce((last, d, i) => (d.runs > 0 ? i : last), -1);
  return (
    <section className="flex flex-col gap-2" data-slot="automation-usage">
      <SectionLabel>Usage</SectionLabel>
      <div className={cn(CARD_CLASS, "px-4 py-4")}>
        <div className="flex items-baseline gap-2">
          <span className="text-title font-medium text-foreground tabular-nums">{formatUsd(cost || automation.costUsd30d)}</span>
          <span className="text-label text-muted-foreground-2 tabular-nums">
            {total} run{total === 1 ? "" : "s"} in the last 30 days{skipped > 0 ? ` · ${skipped} skipped` : ""}
          </span>
        </div>
        {total + skipped === 0 ? (
          <div className="flex h-28 items-center justify-center text-label text-muted-foreground-2">No runs in the last 30 days</div>
        ) : (
          <div className="mt-4" aria-label="Runs per day, last 30 days" role="img">
            <svg viewBox="0 0 300 96" preserveAspectRatio="none" className="h-24 w-full overflow-visible text-foreground">
              <line x1={0} y1={96} x2={300} y2={96} stroke="var(--border-1)" strokeWidth={1} vectorEffect="non-scaling-stroke" />
              {days.map((d, i) => {
                const slot = 300 / days.length;
                const w = Math.min(7, slot * 0.58);
                const x = i * slot + (slot - w) / 2;
                const runH = (d.runs / max) * 92;
                const skipH = (d.skipped / max) * 92;
                const latest = i === lastActive;
                return (
                  <g key={d.date}>
                    <title>{`${shortDay(d.date)}: ${d.runs} ran${d.skipped ? `, ${d.skipped} skipped` : ""}${d.costUsd ? ` · ${formatUsd(d.costUsd)}` : ""}`}</title>
                    {skipH > 0 && <rect x={x} y={96 - runH - skipH} width={w} height={skipH} rx={1.5} fill="currentColor" fillOpacity={0.12} />}
                    {runH > 0 && <rect x={x} y={96 - runH} width={w} height={runH} rx={1.5} fill="currentColor" fillOpacity={latest ? 0.72 : 0.24} />}
                  </g>
                );
              })}
            </svg>
            <div className="mt-2 flex justify-between text-micro text-muted-foreground-3 tabular-nums">
              <span>{shortDay(days[0]!.date)}</span>
              <span>{shortDay(days[days.length - 1]!.date)}</span>
            </div>
          </div>
        )}
      </div>
    </section>
  );
}

function shortDay(date: string): string {
  const d = new Date(`${date}T00:00:00Z`);
  return d.toLocaleDateString(undefined, { month: "short", day: "numeric", timeZone: "UTC" });
}

/* -------------------------------------------------------------------------- */
/* Page                                                                       */
/* -------------------------------------------------------------------------- */

function DetailSkeleton(): React.JSX.Element {
  return (
    <div className="mx-auto flex w-full max-w-3xl flex-col gap-6" aria-hidden>
      <div className="flex flex-col gap-2">
        <Skeleton className="h-7 w-56" />
        <Skeleton className="h-4 w-40" />
      </div>
      <div className="flex gap-2">
        {[88, 160, 96, 120, 150].map((w, i) => (
          <Skeleton key={i} className="h-7" style={{ width: w }} />
        ))}
      </div>
      <Skeleton className="h-10 w-64" />
      {[64, 72, 120, 180].map((h, i) => (
        <div key={i} className="flex flex-col gap-2">
          <Skeleton className="h-4 w-20" />
          <Skeleton className="w-full rounded-[var(--radius-card)]" style={{ height: h }} />
        </div>
      ))}
    </div>
  );
}

export function AutomationDetailPage({ automationId }: { automationId: string }): React.JSX.Element {
  const nav = useNavigation();
  const query = useAutomation(automationId);
  const update = useUpdateAutomation();
  const run = useRunAutomation();
  const del = useDeleteAutomation();
  const dup = useDuplicateAutomation();
  const decide = useDecideAutomation();
  const captains = useCaptains().data ?? [];
  const projects = useProjects().data ?? [];
  const models = useModels().data ?? [];
  const me = useAuthMe().data;
  const members = useWorkspaceMembers(me?.workspaceId || me?.activeWorkspaceId).data ?? [];

  const automation = query.data?.automation;
  const [draft, setDraft] = React.useState<Draft | null>(null);
  const baseKey = automation ? `${automation.id}:${automation.updatedAt}` : "";
  const lastBase = React.useRef("");
  React.useEffect(() => {
    if (automation && baseKey !== lastBase.current) {
      lastBase.current = baseKey;
      setDraft(draftOf(automation));
    }
  }, [automation, baseKey]);

  const readOnly = !automation?.canEdit;
  const patch = automation && draft ? draftChanges(automation, draft) : {};
  const dirty = Object.keys(patch).length > 0;
  const captain = automation?.captainId ? captains.find((c) => c.id === automation.captainId) : undefined;
  const runAs = members.find((m) => m.userId === automation?.runAs.userId);
  const creator = members.find((m) => m.userId === (automation?.createdByUserId || automation?.runAs.userId));
  const model = draft?.modelKey ? findModelEntry(models, draft.modelKey, draft.routeId) : undefined;
  const set = (p: Partial<Draft>) => setDraft((d) => (d ? { ...d, ...p } : d));

  const save = () => {
    if (!automation || !dirty) return;
    update.mutate(
      { id: automation.id, patch },
      {
        onSuccess: () => toast.success("Saved"),
        onError: (e) => toast.error(e.message),
      },
    );
  };
  const runNow = (test: boolean) => {
    if (!automation) return;
    run.mutate(
      { id: automation.id, test },
      {
        onSuccess: (r) => {
          if (r.status === "skipped") toast(`Skipped: ${r.reason ?? ""}`);
          else if (r.status === "failed") toast.error(r.reason || "The run failed");
          else toast.success(test ? "Test run started" : "Run started");
        },
        onError: (e) => toast.error(e.message),
      },
    );
  };
  const toggle = (on: boolean) => {
    if (!automation) return;
    update.mutate({ id: automation.id, patch: { enabled: on } }, { onError: (e) => toast.error(e.message) });
  };
  // Edit in chat: open the captain (or a new thread) with a drafted message in the composer.
  const editInChat = () => {
    if (!automation) return;
    const text = `Let's adjust the automation "${automation.name}" (\`${automation.id.slice(0, 8)}\`, ${automation.whenSummary ?? "on demand"}). `;
    const key = automation.captainId || newThreadDraftKey(useWorkspaceStore.getState().activeWorkspaceId || automation.workspaceId);
    const store = useComposerStore.getState();
    const current = store.draftsByThread[key] ?? "";
    store.setDraft(key, current.trim() ? `${current.trimEnd()}\n\n${text}` : text);
    nav.push(automation.captainId ? captainRoutePath(captain ?? automation.captainId) : "/new");
  };

  const crumbs = (
    <nav aria-label="Breadcrumb" className="flex min-w-0 items-center gap-1 text-label font-medium">
      <AppLink to="/automations" className="shrink-0 text-muted-foreground-2 transition-colors duration-100 hover:text-foreground max-sm:hidden">
        Automations
      </AppLink>
      <span aria-hidden className="text-muted-foreground-3 max-sm:hidden">›</span>
      {automation ? (
        <span aria-current="page" className="min-w-0 truncate text-foreground">{automation.name}</span>
      ) : (
        <Skeleton className="h-4 w-28" />
      )}
    </nav>
  );

  const actions = automation ? (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger render={<Button variant="ghost" size="icon-sm" aria-label="More" data-slot="automation-more" />}>
          <Ellipsis aria-hidden />
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="w-56">
          <DropdownMenuSub>
            <DropdownMenuSubTrigger>
              <Copy aria-hidden />
              Duplicate to
            </DropdownMenuSubTrigger>
            <DropdownMenuSubContent className="w-56">
              <DropdownMenuLabel>Captains</DropdownMenuLabel>
              {captains.filter((c) => !c.archived).slice(0, 12).map((c) => (
                <DropdownMenuItem
                  key={c.id}
                  onClick={() =>
                    dup.mutate(
                      { id: automation.id, captainId: c.id },
                      { onSuccess: (a) => nav.push(`/automations/${a.id}`), onError: (e) => toast.error(e.message) },
                    )
                  }
                >
                  <CaptainAvatar avatar={c.captainAvatar} name={c.title} seed={c.id} size={14} />
                  <span className="truncate">{c.title}</span>
                </DropdownMenuItem>
              ))}
              {projects.length > 0 && <DropdownMenuSeparator />}
              {projects.length > 0 && <DropdownMenuLabel>Projects</DropdownMenuLabel>}
              {projects.filter((p) => !p.archived).slice(0, 8).map((p) => (
                <DropdownMenuItem
                  key={p.id}
                  onClick={() =>
                    dup.mutate(
                      { id: automation.id, projectId: p.id },
                      { onSuccess: (a) => nav.push(`/automations/${a.id}`), onError: (e) => toast.error(e.message) },
                    )
                  }
                >
                  <span className="truncate">{p.name}</span>
                </DropdownMenuItem>
              ))}
            </DropdownMenuSubContent>
          </DropdownMenuSub>
          {automation.canEdit && (
            <>
              <DropdownMenuSeparator />
              <DropdownMenuItem
                variant="destructive"
                onClick={() =>
                  del.mutate(automation.id, {
                    onSuccess: () => {
                      toast.success("Deleted");
                      nav.push("/automations");
                    },
                    onError: (e) => toast.error(e.message),
                  })
                }
              >
                <Trash2 aria-hidden />
                Delete
              </DropdownMenuItem>
            </>
          )}
        </DropdownMenuContent>
      </DropdownMenu>
      <Button variant="ghost" size="sm" onClick={editInChat} data-slot="automation-edit-in-chat">
        <SquarePen aria-hidden />
        <span className="max-sm:hidden">Edit in chat</span>
      </Button>
      {automation.canEdit && (
        <Button variant="ghost" size="sm" onClick={() => runNow(true)} disabled={run.isPending || automation.approval === "pending"} data-slot="automation-test">
          <FlaskConical aria-hidden />
          <span className="max-sm:hidden">Test</span>
        </Button>
      )}
      <Button variant="outline" size="sm" onClick={() => runNow(false)} disabled={run.isPending || automation.approval === "pending"} data-slot="automation-run-now">
        <Play aria-hidden />
        <span className="max-sm:hidden">Run now</span>
      </Button>
      {automation.canEdit && (
        <Button variant="plate" size="sm" onClick={save} disabled={!dirty || update.isPending} data-slot="automation-save">
          Save
        </Button>
      )}
    </>
  ) : null;

  return (
    <div data-slot="automation-detail-page" className="flex h-full min-h-0 flex-col bg-panel">
      <TopBar title={crumbs} actions={actions} />
      <div className="min-h-0 flex-1 overflow-y-auto px-4 py-6 sm:px-6 sm:py-8">
        {query.isError ? (
          <div className="mx-auto w-full max-w-3xl">
            <CardEmpty className={CARD_CLASS}>Automation not found</CardEmpty>
          </div>
        ) : !automation || !draft ? (
          <DetailSkeleton />
        ) : (
          <div className="mx-auto flex w-full max-w-3xl flex-col gap-8">
            {/* Title + meta (the issue detail's look) */}
            <div className="flex flex-col gap-1">
              <input
                aria-label="Name"
                value={draft.name}
                readOnly={readOnly}
                onChange={(e) => set({ name: e.target.value })}
                className="w-full rounded-md bg-transparent text-display-sm font-semibold tracking-[-0.02em] text-foreground outline-none placeholder:text-muted-foreground-3"
                placeholder="Name"
              />
              <MetaLine
                items={[
                  <span key="by" className="inline-flex items-center gap-1.5 text-muted-foreground-1">
                    <PersonAvatar url={creator?.avatarUrl} size={16} />
                    {automation.createdByName || automation.runAs.name || "Someone"}
                  </span>,
                  <span key="at" className="tabular-nums">Created {formatRelativeTimeAgo(automation.createdAt)}</span>,
                  automation.createdByThreadId ? <span key="draft">Drafted by {automation.captainTitle || "its captain"}</span> : null,
                ]}
              />
            </div>

            {/* Approval: one quiet inline row, no box */}
            {automation.approval === "pending" && (
              <div data-slot="automation-approval" className="-my-3 flex min-h-8 flex-wrap items-center gap-2 text-caption text-muted-foreground-1">
                <ShieldCheck className="size-(--icon-sm) shrink-0 text-muted-foreground-2" aria-hidden />
                <span className="min-w-0 flex-1">
                  {automation.createdByThreadId ? `${automation.captainTitle || "The captain"} drafted this` : "Made or changed outside of the app"} ·{" "}
                  {automation.canEdit
                    ? "it stays off and runs as you once approved"
                    : "it stays off until its owner approves it"}
                </span>
                {automation.canEdit && (
                  <>
                    <Button variant="ghost" size="sm" disabled={decide.isPending} onClick={() => decide.mutate({ id: automation.id, approve: false }, { onError: (e) => toast.error(e.message) })}>
                      Decline
                    </Button>
                    <Button variant="primary" size="sm" disabled={decide.isPending} onClick={() => decide.mutate({ id: automation.id, approve: true }, { onError: (e) => toast.error(e.message) })} data-slot="automation-approve">
                      <Check aria-hidden />
                      Approve
                    </Button>
                  </>
                )}
              </div>
            )}

            {/* Chips */}
            <div className="flex flex-wrap items-center gap-2" data-slot="automation-chips">
              <label className={cn(CHIP, "gap-2")} data-slot="automation-active">
                <Switch
                  size="sm"
                  checked={automation.enabled}
                  disabled={readOnly || automation.approval === "pending" || update.isPending}
                  onCheckedChange={toggle}
                  aria-label="Active"
                />
                {automation.enabled ? "Active" : "Off"}
              </label>
              <DropdownMenu>
                <DropdownMenuTrigger disabled={readOnly} render={<button type="button" className={CHIP} data-slot="automation-mode" />}>
                  <MessageSquare aria-hidden className="text-muted-foreground-1" />
                  {threadModeLabel(draft.threadMode)}
                  {!readOnly && <ChipChevron />}
                </DropdownMenuTrigger>
                <DropdownMenuContent align="start" className="w-64">
                  <DropdownMenuRadioGroup value={draft.threadMode} onValueChange={(v) => set({ threadMode: v as Automation["threadMode"] })}>
                    <DropdownMenuRadioItem value="single">One standing thread</DropdownMenuRadioItem>
                    <DropdownMenuRadioItem value="new">New thread each run</DropdownMenuRadioItem>
                  </DropdownMenuRadioGroup>
                </DropdownMenuContent>
              </DropdownMenu>
              {captain || automation.captainTitle ? (
                <AppLink to={captainRoutePath(captain ?? automation.captainId ?? "")} className={CHIP} data-slot="automation-captain">
                  <CaptainAvatar avatar={captain?.captainAvatar} name={automation.captainTitle || captain?.title || ""} seed={automation.captainId} size={14} />
                  {automation.captainTitle || captain?.title}
                </AppLink>
              ) : automation.projectName ? (
                <span className={PROPERTY_CHIP_STATIC}>{automation.projectName}</span>
              ) : null}
              <span className={cn(PROPERTY_CHIP_STATIC, "[&_svg]:size-3.5")} title="Runs with this person's access and models" data-slot="automation-run-as">
                <PersonAvatar url={runAs?.avatarUrl} size={14} />
                {runAs?.name || automation.runAs.name || "Run as"}
              </span>
              <DropdownMenu>
                <DropdownMenuTrigger disabled={readOnly} render={<button type="button" className={CHIP} data-slot="automation-model" />}>
                  <MessageSquare aria-hidden className="text-muted-foreground-1" />
                  {model?.name || (draft.modelKey ? draft.modelKey : "Thread's current model")}
                  {!readOnly && <ChipChevron />}
                </DropdownMenuTrigger>
                <DropdownMenuContent align="start" className="max-h-80 w-64">
                  <DropdownMenuRadioGroup
                    value={draft.modelKey ? `${draft.routeId}::${draft.modelKey}` : ""}
                    onValueChange={(v) => {
                      if (!v) return set({ modelKey: "", routeId: "", harness: "" });
                      const [routeId, key] = v.split("::");
                      const m = models.find((x) => x.routeId === routeId && x.key === key);
                      set({ modelKey: key ?? "", routeId: routeId ?? "", harness: m?.harnesses[0] ?? "" });
                    }}
                  >
                    <DropdownMenuRadioItem value="">Thread's current model</DropdownMenuRadioItem>
                    <DropdownMenuSeparator />
                    {models.filter((m) => m.featured).slice(0, 14).map((m) => (
                      <DropdownMenuRadioItem key={`${m.routeId}::${m.key}`} value={`${m.routeId}::${m.key}`}>
                        <span className="truncate">{m.name}</span>
                      </DropdownMenuRadioItem>
                    ))}
                  </DropdownMenuRadioGroup>
                </DropdownMenuContent>
              </DropdownMenu>
              <DropdownMenu>
                <DropdownMenuTrigger disabled={readOnly} render={<button type="button" className={cn(CHIP, "px-2")} aria-label="More settings" data-slot="automation-more-settings" />}>
                  {draft.maxRunsPerDay > 0 ? (
                    <span className="tabular-nums">Up to {draft.maxRunsPerDay}/day</span>
                  ) : (
                    <Plus aria-hidden className="text-muted-foreground-1" />
                  )}
                </DropdownMenuTrigger>
                <DropdownMenuContent align="start" className="w-60">
                  <DropdownMenuLabel>Runs per day</DropdownMenuLabel>
                  <DropdownMenuRadioGroup value={String(draft.maxRunsPerDay)} onValueChange={(v) => set({ maxRunsPerDay: Number(v) })}>
                    {[0, 1, 2, 4, 8, 24].map((n) => (
                      <DropdownMenuRadioItem key={n} value={String(n)}>
                        {n === 0 ? "No cap" : `Up to ${n}`}
                      </DropdownMenuRadioItem>
                    ))}
                  </DropdownMenuRadioGroup>
                  <DropdownMenuSeparator />
                  <DropdownMenuItem onClick={() => set({ notifyOnFailure: !draft.notifyOnFailure })}>
                    {draft.notifyOnFailure ? <Check aria-hidden /> : <span className="size-(--icon-sm)" />}
                    Tell the captain when a run fails
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
            </div>

            {/* When to run + description */}
            <div className="flex flex-col gap-4">
              <div className="flex flex-col gap-0.5" data-slot="automation-when">
                <span className="text-label text-muted-foreground-2">When to run</span>
                <span className="text-body text-foreground">
                  {summaryOf(draft.triggers)}
                  {automation.enabled && automation.nextRunAt && (
                    <span className="ml-2 text-label text-muted-foreground-2">Next {formatWhen(automation.nextRunAt)}</span>
                  )}
                </span>
                {automation.disabledReason && (
                  <span className="text-label text-muted-foreground-1">Turned off: {automation.disabledReason}</span>
                )}
              </div>
              <textarea
                aria-label="Description"
                value={draft.description}
                readOnly={readOnly}
                rows={1}
                onChange={(e) => set({ description: e.target.value })}
                placeholder={readOnly ? "" : "Add a description"}
                className="field-sizing-content min-h-6 w-full resize-none bg-transparent text-body text-foreground outline-none placeholder:text-muted-foreground-3"
              />
            </div>

            <TriggersCard triggers={draft.triggers} readOnly={readOnly} onChange={(triggers) => set({ triggers })} />

            {/* Instructions */}
            <section className="flex flex-col gap-2" data-slot="automation-instructions">
              <SectionLabel>Instructions</SectionLabel>
              <div className={CARD_CLASS}>
                <textarea
                  aria-label="Instructions"
                  value={draft.instructions}
                  readOnly={readOnly}
                  onChange={(e) => set({ instructions: e.target.value })}
                  className="field-sizing-content block min-h-20 w-full resize-none bg-transparent px-4 py-3 text-body leading-6 text-foreground outline-none"
                />
                <div className="flex items-center gap-2 border-t-[0.5px] border-border-1 px-4 py-2">
                  <span className="shrink-0 text-caption text-muted-foreground-2">Run only when</span>
                  <input
                    aria-label="Run only when"
                    value={draft.preflight}
                    readOnly={readOnly}
                    onChange={(e) => set({ preflight: e.target.value })}
                    placeholder={readOnly ? "Always" : "Always (optional condition, e.g. there are open PRs)"}
                    className="min-w-0 flex-1 bg-transparent text-caption text-foreground outline-none placeholder:text-muted-foreground-3"
                  />
                </div>
              </div>
            </section>

            <EventsCard runs={query.data?.runs ?? []} automation={automation} captainPath={automation.captainId ? captainRoutePath(captain ?? automation.captainId) : undefined} />
            <UsageCard usage={query.data?.usage ?? []} automation={automation} />
          </div>
        )}
      </div>
    </div>
  );
}

function summaryOf(triggers: AutomationTriggerInput[]): string {
  const parts: string[] = [];
  for (const t of triggers) {
    if (t.kind === "schedule" && t.cron) parts.push(describeDraft(cronToDraft(t.cron, t.timezone || "UTC")));
    if (t.kind === "once" && t.runAt) parts.push(`Once on ${formatWhen(t.runAt)}`);
  }
  return parts.length ? parts.join(" · ") : "On demand";
}

export { clockLabel };
