import * as React from "react";
import { Pressable, Skeleton, Tooltip, TooltipContent, TooltipTrigger, cn } from "@ton618/ui";
import { buildHeatmapWeeks, formatDay } from "./usage-model";

/** The cards of the Usage page, without what they count: turns and sandboxes both use them. */

export function UsageCard({
  title,
  aside,
  className,
  children,
}: {
  title: React.ReactNode;
  aside?: React.ReactNode;
  className?: string;
  children: React.ReactNode;
}): React.JSX.Element {
  return (
    <section
      className={cn(
        "flex min-w-0 flex-col gap-3 rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card p-4 shadow-card",
        className,
      )}
    >
      <div className="flex min-h-5 items-center justify-between gap-3">
        <h3 className="text-label font-medium text-foreground">{title}</h3>
        {aside && (
          <div className="min-w-0 truncate text-caption text-muted-foreground-2 tabular-nums">
            {aside}
          </div>
        )}
      </div>
      {children}
    </section>
  );
}

export interface UsageStat {
  label: string;
  value: string;
  sub?: string;
  /** What the small text means, as its tooltip. */
  hint?: string;
  loading: boolean;
}

/** One row of number tiles. */
export function StatTiles({ stats }: { stats: readonly UsageStat[] }): React.JSX.Element {
  return (
    <div
      className={cn(
        "grid grid-cols-1 gap-px overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-border-1 shadow-card @2xs:grid-cols-2",
        stats.length === 5
          ? "@2xs:[&>:last-child]:col-span-2 @2xl:grid-cols-5 @2xl:[&>:last-child]:col-span-1"
          : stats.length === 4
            ? "@2xl:grid-cols-4"
            : "@2xl:grid-cols-3 @4xl:grid-cols-6",
      )}
    >
      {stats.map((stat) => (
        <div key={stat.label} className="flex min-w-0 flex-col gap-1 bg-card px-4 py-3">
          <span className="text-micro text-muted-foreground-2">{stat.label}</span>
          {stat.loading ? (
            <Skeleton className="h-6 w-20" />
          ) : (
            <span className="truncate text-title font-semibold tracking-[-0.02em] text-foreground tabular-nums">
              {stat.value}
            </span>
          )}
          <span className="h-4 truncate text-micro text-muted-foreground-3 tabular-nums">
            {stat.loading ? "" : stat.sub && stat.hint ? (
              <Tooltip>
                <TooltipTrigger render={<Pressable className="cursor-help rounded-sm underline decoration-dotted decoration-border-3 underline-offset-[3px]" />}>
                  {stat.sub}
                </TooltipTrigger>
                <TooltipContent>{stat.hint}</TooltipContent>
              </Tooltip>
            ) : stat.sub}
          </span>
        </div>
      ))}
    </div>
  );
}

export interface MixPart {
  key: string;
  label: string;
  /** 0..1 */
  share: number;
  text: string;
  title: string;
  shade: string;
}

/** What a total is made of: one bar and its legend. */
export function MixCard({ title, aside, parts }: { title: string; aside?: React.ReactNode; parts: readonly MixPart[] }): React.JSX.Element {
  return (
    <UsageCard title={title} aside={aside}>
      {parts.some((p) => p.share > 0) ? (
        <div className="flex h-2 w-full overflow-hidden rounded-full bg-secondary">
          {parts.map((p) =>
            p.share > 0 ? (
              <div
                key={p.key}
                title={p.title}
                className={cn("h-full transition-[width] duration-500 ease-out", p.shade)}
                style={{ width: `${p.share * 100}%` }}
              />
            ) : null,
          )}
        </div>
      ) : (
        <div className="h-2 w-full rounded-full border border-dashed border-border-2" />
      )}
      <div className="grid grid-cols-1 gap-x-6 gap-y-1.5 @2xs:grid-cols-2">
        {parts.map((p) => (
          <div key={p.key} className="flex items-center gap-2 text-caption">
            <span className={cn("size-2 shrink-0 rounded-full", p.shade)} />
            <span className="text-muted-foreground-1">{p.label}</span>
            <span className="ml-auto text-foreground tabular-nums">{p.text}</span>
          </div>
        ))}
      </div>
    </UsageCard>
  );
}

const HEAT_SHADE = {
  0: "bg-secondary",
  1: "bg-foreground/20",
  2: "bg-foreground/40",
  3: "bg-foreground/60",
  4: "bg-foreground/85",
} as const;

/** At or below this many days the bars get a fixed width and their own date labels. */
const SHORT_SERIES_DAYS = 14;

export interface DayPoint {
  /** YYYY-MM-DD */
  day: string;
  value: number;
  /** 0..4 */
  intensity: number;
}

/** Days as a heat map and as bars. Both share one hover, and the header says what that day was. */
export function DailyCard({
  days,
  heatLabel,
  empty,
  describe,
  rangeLabel,
}: {
  /** Every day of the range, oldest first. */
  days: readonly DayPoint[];
  heatLabel: string;
  empty: string;
  describe: (day: string) => string;
  rangeLabel: string;
}): React.JSX.Element {
  const [hovered, setHovered] = React.useState<string | null>(null);
  const weeks = React.useMemo(() => buildHeatmapWeeks(days), [days]);
  const heatRef = React.useRef<HTMLDivElement>(null);
  // Narrow screens scroll the heatmap; start at the most recent week.
  React.useLayoutEffect(() => {
    const el = heatRef.current;
    if (el) el.scrollLeft = el.scrollWidth;
  }, [weeks]);
  const best = React.useMemo(
    () => days.reduce<DayPoint | null>((b, p) => (!b || p.value > b.value ? p : b), null),
    [days],
  );
  const max = best?.value ?? 0;
  const activeDays = days.filter((p) => p.value > 0).length;
  const bars = days.slice(-90);
  const short = bars.length <= SHORT_SERIES_DAYS;
  const readout =
    hovered && days.some((p) => p.day === hovered)
      ? describe(hovered)
      : best && max > 0
        ? `${activeDays} active ${activeDays === 1 ? "day" : "days"} · best ${formatDay(best.day)}`
        : rangeLabel;

  return (
    <UsageCard title="Daily activity" aside={readout}>
      {activeDays === 0 ? (
        <div className="py-8 text-center text-caption text-muted-foreground-2">{empty}</div>
      ) : (
        <div className="flex min-w-0 flex-col gap-4 @2xl:flex-row @2xl:items-end">
          <div className="flex max-w-full min-w-0 shrink-0 flex-col gap-2">
            <div
              ref={heatRef}
              className="no-scrollbar flex gap-[3px] overflow-x-auto overscroll-x-contain"
              aria-label={heatLabel}
              onMouseLeave={() => setHovered(null)}
            >
              {weeks.slice(-26).map((week, wi) => (
                <div key={wi} className="flex shrink-0 flex-col gap-[3px]">
                  {week.map((cell, di) =>
                    cell ? (
                      <span
                        key={cell.day}
                        onMouseEnter={() => setHovered(cell.day)}
                        onClick={() => setHovered(cell.day)}
                        className={cn(
                          "size-[11px] rounded-[2px] transition-shadow",
                          HEAT_SHADE[cell.intensity],
                          hovered === cell.day && "ring-1 ring-foreground/60",
                        )}
                      />
                    ) : (
                      <span key={`pad-${di}`} className="size-[11px]" />
                    ),
                  )}
                </div>
              ))}
            </div>
            <div className="flex items-center gap-1 text-micro text-muted-foreground-3">
              <span>Less</span>
              {([0, 1, 2, 3, 4] as const).map((i) => (
                <span key={i} className={cn("size-[9px] rounded-[2px]", HEAT_SHADE[i])} />
              ))}
              <span>More</span>
            </div>
          </div>

          <div className="flex min-w-0 flex-1 flex-col gap-1.5">
            <div
              className={cn("flex h-24 items-end", short ? "justify-around gap-2" : "gap-px")}
              onMouseLeave={() => setHovered(null)}
            >
              {bars.map((p) => (
                <div
                  key={p.day}
                  onMouseEnter={() => setHovered(p.day)}
                  onClick={() => setHovered(p.day)}
                  className={cn("flex h-full items-end", short ? "w-full max-w-7" : "min-w-[2px] flex-1")}
                >
                  <div
                    className={cn(
                      "w-full rounded-t-[2px] transition-[height,background-color] duration-300 ease-out",
                      p.value > 0 ? (hovered === p.day ? "bg-foreground" : "bg-foreground/55") : "bg-secondary",
                    )}
                    style={{ height: p.value > 0 ? `${Math.max(4, (p.value / max) * 100)}%` : "2px" }}
                  />
                </div>
              ))}
            </div>
            {short ? (
              <div className="flex justify-around gap-2 text-micro text-muted-foreground-3 tabular-nums">
                {bars.map((p, i) => (
                  <span key={p.day} className="w-full max-w-7 text-center whitespace-nowrap">
                    {bars.length <= 7 || (bars.length - 1 - i) % 2 === 0 ? formatDay(p.day) : ""}
                  </span>
                ))}
              </div>
            ) : (
              <div className="flex justify-between text-micro text-muted-foreground-3 tabular-nums">
                <span>{formatDay(bars[0]!.day)}</span>
                <span>{formatDay(bars[bars.length - 1]!.day)}</span>
              </div>
            )}
          </div>
        </div>
      )}
    </UsageCard>
  );
}

export interface ShareRow {
  key: string;
  icon?: React.ReactNode;
  label: React.ReactNode;
  /** What stands at the right end. */
  values: React.ReactNode;
  /** 0..1 */
  share: number;
  sub: string;
}

/** Rows with their share as a bar. */
export function ShareCard({
  title,
  rows,
  empty,
  first,
  step,
}: {
  title: string;
  rows: readonly ShareRow[];
  empty: string;
  /** Rows shown at first. */
  first: number;
  /** How many more a click shows. Missing: all. */
  step?: number;
}): React.JSX.Element {
  const [limit, setLimit] = React.useState(first);
  const visible = rows.slice(0, limit);
  const hidden = rows.length - visible.length;
  return (
    <UsageCard title={title} aside={rows.length > 0 ? `${rows.length}` : undefined}>
      {rows.length === 0 ? (
        <div className="py-6 text-center text-caption text-muted-foreground-2">{empty}</div>
      ) : (
        <div className="flex flex-col gap-3">
          {visible.map((row) => (
            <div key={row.key} className="flex flex-col gap-1.5">
              <div className="flex min-w-0 items-center gap-2 text-caption">
                {row.icon}
                {row.label}
                {row.values}
              </div>
              <div className="h-1 w-full overflow-hidden rounded-full bg-secondary">
                <div
                  className="h-full rounded-full bg-foreground/70 transition-[width] duration-500 ease-out"
                  style={{ width: `${Math.max(1, row.share * 100)}%` }}
                />
              </div>
              <span className="text-micro text-muted-foreground-3 tabular-nums">
                {Math.round(row.share * 100)}% · {row.sub}
              </span>
            </div>
          ))}
          {rows.length > first && (
            <Pressable
              type="button"
              onClick={() => setLimit(hidden > 0 ? limit + (step ?? hidden) : first)}
              className="w-fit cursor-pointer text-caption text-muted-foreground-2 hover:text-foreground"
            >
              {hidden > 0 ? `Show ${Math.min(step ?? hidden, hidden)} more` : "Show less"}
            </Pressable>
          )}
        </div>
      )}
    </UsageCard>
  );
}
