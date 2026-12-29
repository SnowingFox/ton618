import * as React from "react";
import { PanelRight } from "lucide-react";
import { useCloudConfig, type CloudConfig, type CloudSandboxUsage, type UsageSummary } from "@ton618/core";
import { Pressable, buildSeriesPoints, cn } from "@ton618/ui";
import { formatCloudCost, gbText } from "../../cloud/cloud-model";
import { ThreadGlyph } from "../../entities/thread-glyph";
import { AppLink } from "../../navigation";
import { countingHint, freeCloudTime, freeHoursHint } from "./free-cloud-time";
import { formatDay, formatRunningTime } from "./usage-model";
import { DailyCard, MixCard, ShareCard, StatTiles, UsageCard } from "./usage-parts";
import { formatAllowance } from "./usage-summary-model";

const sandboxes = (n: number) => `${n} ${n === 1 ? "sandbox" : "sandboxes"}`;
const minutes = (unitSeconds: number) => Math.round(unitSeconds / 60).toLocaleString("en-US");
const GB = (mb: number) => `${gbText(mb)} GB`;

/** What the person's own sandboxes used in the range. */
export function SandboxUsageCards({ usage, period, limits, rangeLabel, onOpenSandbox }: {
  usage: CloudSandboxUsage | undefined;
  /** False on a server without plans and credits: nothing can run out, and nobody paid for the time. */
  limits: boolean;
  /** The billing period: what is left of it. */
  period: UsageSummary | undefined;
  rangeLabel: string;
  onOpenSandbox: (id: string) => void;
}): React.JSX.Element {
  const loading = !usage;
  const config = useCloudConfig().data;
  if (usage && usage.seconds === 0 && usage.started === 0) {
    return (
      <UsageCard title="Running time">
        <p className="py-6 text-center text-caption text-muted-foreground-2">No sandbox ran in this range.</p>
      </UsageCard>
    );
  }
  return (
    <>
      <StatTiles
        stats={[
          { label: "Running time", value: formatRunningTime(usage?.seconds ?? 0), sub: usage && `${minutes(usage.unitSeconds)} minutes counted`, hint: countingHint(config), loading },
          { label: "Sandboxes started", value: String(usage?.started ?? 0), sub: "new or woken up", loading },
          { label: "Peak memory", value: GB(usage?.peakMemoryMb ?? 0), sub: "at once", loading },
          ...(limits ? [{ ...leftThisPeriod(period, config), loading: !period }] : []),
          { label: "Est. cost", value: formatCloudCost(usage?.micros ?? 0), sub: "at the provider's prices", loading },
        ]}
      />
      <div className={cn("grid grid-cols-1 gap-4", limits && "@2xl:grid-cols-2")}>
        {limits && <SourceCard usage={usage} />}
        <MemoryOverTimeCard points={usage?.memory ?? []} to={usage?.to} peakMb={usage?.peakMemoryMb ?? 0} />
      </div>
      <SandboxDaysCard usage={usage} rangeLabel={rangeLabel} />
      <div className="grid grid-cols-1 gap-4 @2xl:grid-cols-2">
        <ByThreadCard usage={usage} onOpenSandbox={onOpenSandbox} />
        <BySizeCard usage={usage} />
      </div>
    </>
  );
}

function leftThisPeriod(period: UsageSummary | undefined, config: CloudConfig | undefined): { label: string; value: string; sub?: string; hint?: string } {
  const label = "Left this period";
  const plan = period?.allowances.find((a) => a.key === "machine_minutes");
  if (plan && plan.remaining > 0) {
    return { label, value: formatAllowance(plan.remaining, "minutes"), sub: `of ${formatAllowance(plan.total, "minutes")} minutes` };
  }
  const free = period?.cloudPeriod?.free;
  if (free) {
    const time = freeCloudTime(free, config);
    if (time.unit === "minutes") return { label, value: time.left, sub: `of ${time.total} free minutes` };
    return { label, value: `${time.left}h`, sub: `of ${time.total}h free, ${time.sizeLabel}`, hint: freeHoursHint(config) };
  }
  return { label, value: "0", sub: plan?.total ? `of ${formatAllowance(plan.total, "minutes")} minutes` : "no Cloud time in your plan" };
}

function SourceCard({ usage }: { usage: CloudSandboxUsage | undefined }): React.JSX.Element {
  const total = usage?.unitSeconds ?? 0;
  const part = (key: string, label: string, value: number, shade: string) => ({
    key, label, shade,
    share: total > 0 ? value / total : 0,
    text: minutes(value),
    title: `${label}: ${minutes(value)} minutes`,
  });
  return (
    <MixCard
      title="Where the time came from"
      aside={usage && `${minutes(total)} minutes`}
      parts={[
        part("plan", "Plan", usage?.planUnitSeconds ?? 0, "bg-foreground/90"),
        part("free", "Free time", usage?.freeUnitSeconds ?? 0, "bg-foreground/45"),
        part("paid", "Credits", usage?.paidUnitSeconds ?? 0, "bg-foreground/20"),
      ]}
    />
  );
}

function SandboxDaysCard({ usage, rangeLabel }: { usage: CloudSandboxUsage | undefined; rangeLabel: string }): React.JSX.Element {
  const byDay = React.useMemo(() => new Map((usage?.days ?? []).map((d) => [d.date, d])), [usage]);
  const days = React.useMemo(() => {
    const all = usage?.days ?? [];
    const max = Math.max(0, ...all.map((d) => d.seconds));
    return all.map((d) => ({ day: d.date, value: d.seconds, intensity: max && Math.ceil((d.seconds / max) * 4) }));
  }, [usage]);
  return (
    <DailyCard
      days={days}
      heatLabel="Daily sandbox heatmap"
      empty="No sandbox ran in this range."
      rangeLabel={rangeLabel}
      describe={(day) => `${formatDay(day)} · ${formatRunningTime(byDay.get(day)?.seconds ?? 0)} · ${sandboxes(byDay.get(day)?.sandboxes ?? 0)}`}
    />
  );
}

function ByThreadCard({ usage, onOpenSandbox }: { usage: CloudSandboxUsage | undefined; onOpenSandbox: (id: string) => void }): React.JSX.Element {
  return (
    <ShareCard
      title="By thread"
      empty="No sandbox ran in this range."
      first={5}
      step={5}
      rows={(usage?.threads ?? []).map((t) => ({
        key: t.threadId ?? "others",
        icon: <span className="inline-flex shrink-0 items-center"><ThreadGlyph size={13} /></span>,
        label: t.threadId ? (
          <AppLink to={`/threads/${encodeURIComponent(t.threadId)}`} title={t.threadCode} className="min-w-0 truncate text-foreground underline-offset-[3px] hover:underline">
            {t.threadTitle || t.threadCode}
          </AppLink>
        ) : (
          <span className="min-w-0 truncate text-muted-foreground-1">Your other threads</span>
        ),
        values: (
          <>
            <span className="ml-auto shrink-0 text-foreground tabular-nums">{formatRunningTime(t.seconds)}</span>
            <span className="inline-flex size-4 shrink-0 items-center justify-center">
              {t.lastSandboxId && (
                <Pressable
                  aria-label={`Details of the last sandbox of ${t.threadTitle || t.threadCode}`}
                  title="Sandbox details"
                  onClick={() => onOpenSandbox(t.lastSandboxId!)}
                  className="relative inline-flex size-4 items-center justify-center rounded-sm text-muted-foreground-3 transition-colors hover:text-foreground pointer-coarse:after:absolute pointer-coarse:after:-inset-3"
                >
                  <PanelRight className="size-3.5" />
                </Pressable>
              )}
            </span>
          </>
        ),
        share: usage?.seconds ? t.seconds / usage.seconds : 0,
        sub: [sandboxes(t.sandboxes), t.micros > 0 && formatCloudCost(t.micros)].filter(Boolean).join(" · "),
      }))}
    />
  );
}

function BySizeCard({ usage }: { usage: CloudSandboxUsage | undefined }): React.JSX.Element {
  return (
    <ShareCard
      title="By size"
      empty="No sandbox ran in this range."
      first={5}
      step={5}
      rows={(usage?.sizes ?? []).map((s) => ({
        key: `${s.vcpu}-${s.memoryMb}`,
        label: <span className="min-w-0 truncate text-foreground tabular-nums">{s.vcpu} vCPU · {GB(s.memoryMb)}</span>,
        values: <span className="ml-auto shrink-0 text-foreground tabular-nums">{formatRunningTime(s.seconds)}</span>,
        share: usage?.seconds ? s.seconds / usage.seconds : 0,
        sub: sandboxes(s.sandboxes),
      }))}
    />
  );
}

const LINE = { width: 400, height: 44 };

/** The most memory at once, as a line of steps. Its top is the peak: against the cap of 200 GB it would lie on the floor. */
function MemoryOverTimeCard({ points, to, peakMb }: { points: CloudSandboxUsage["memory"]; to?: string; peakMb: number }): React.JSX.Element {
  const [at, setAt] = React.useState<number | null>(null);
  const values = (points ?? []).map((p) => p.usedMb);
  // A point holds until the next one, and the last until the range ends.
  const xs = values.map((_, i) => i / values.length);
  const dots = buildSeriesPoints(values, { ...LINE, yMax: peakMb, xs });
  const path = `${dots.map((p, i) => (p ? `${i ? `H${p.x}V${p.y}` : `M${p.x},${p.y}`}` : "")).join("")}H${LINE.width}`;
  const hovered = at === null ? undefined : points?.[at];
  // The range ends at a full hour, which can be the next day's midnight.
  const last = to ? new Date(Date.parse(to) - 1).toISOString() : points?.at(-1)?.at ?? "";
  const day = (iso: string) => new Date(iso).toLocaleString("en-US", { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
  return (
    <UsageCard title="Memory over time" aside={hovered ? `${day(hovered.at)} · ${GB(hovered.usedMb)}` : `peak ${GB(peakMb)}`}>
      {values.length > 1 && peakMb > 0 ? (
        <div className="flex flex-1 flex-col justify-end gap-1.5">
          <div
            className="relative h-11"
            onMouseLeave={() => setAt(null)}
            onMouseMove={(e) => {
              const box = e.currentTarget.getBoundingClientRect();
              setAt(Math.max(0, Math.min(values.length - 1, Math.floor(((e.clientX - box.left) / box.width) * values.length))));
            }}
          >
            <svg viewBox={`0 -1 ${LINE.width} ${LINE.height + 2}`} preserveAspectRatio="none" aria-label={`Memory over time, peak ${GB(peakMb)}`} className="block size-full text-foreground/60">
              <path d={`M0,${LINE.height}H${LINE.width}`} className="stroke-border-2" strokeWidth={1} vectorEffect="non-scaling-stroke" />
              <path d={path} fill="none" stroke="currentColor" strokeWidth={1.25} strokeLinejoin="round" vectorEffect="non-scaling-stroke" />
            </svg>
            {at !== null && <span aria-hidden className="pointer-events-none absolute inset-y-0 w-px bg-border-3" style={{ left: `${(xs[at] ?? 0) * 100}%` }} />}
          </div>
          <div className="flex justify-between text-micro text-muted-foreground-3 tabular-nums">
            <span>{day(points![0]!.at).split(",")[0]}</span>
            <span>{day(last).split(",")[0]}</span>
          </div>
        </div>
      ) : (
        <div className="py-4 text-center text-caption text-muted-foreground-2">Nothing to show for this range.</div>
      )}
    </UsageCard>
  );
}
