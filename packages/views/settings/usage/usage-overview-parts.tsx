import * as React from "react";
import { ChevronRight } from "lucide-react";
import { CARD_CLASS, Popover, PopoverContent, PopoverTrigger, Pressable, Skeleton, cn } from "@ton618/ui";
import { AppLink } from "../../navigation";
import { usageColumns, type DayValue } from "./usage-columns";

/** What both tabs of the Usage page are made of: a row of numbers, a chart and a list. */

export interface UsageNumber {
  label: string;
  value: string;
  loading: boolean;
  /** Little is left. */
  low?: boolean;
  /** What stands behind the number. */
  details: React.ReactNode;
}

export function UsageNumbers({ numbers }: { numbers: readonly UsageNumber[] }): React.JSX.Element {
  return (
    <div
      data-slot="usage-numbers"
      className={cn(CARD_CLASS, "grid grid-cols-2 gap-px overflow-hidden bg-border-1", numbers.length % 2 && "[&>:last-child]:col-span-2 @xl:[&>:last-child]:col-span-1", numbers.length === 4 ? "@xl:grid-cols-4" : "@xl:grid-cols-3")}
    >
      {numbers.map((n) => (
        <Popover key={n.label}>
          <PopoverTrigger
            disabled={n.loading}
            render={<Pressable className="group/number flex min-w-0 bg-card text-left disabled:opacity-100" />}
          >
            {/* The fill lets through what is behind it, so it lies on the card and not on the lines between the numbers. */}
            <span className="flex min-w-0 flex-1 flex-col gap-1 px-4 py-3.5 transition-colors group-hover/number:bg-row-hover group-focus-visible/number:bg-row-hover group-data-[popup-open]/number:bg-row-hover">
              <span className="text-caption text-muted-foreground-2">{n.label}</span>
              {n.loading ? (
                <span className="flex h-7 items-center"><Skeleton className="h-5 w-20" /></span>
              ) : (
                <span className={cn("truncate text-title-lg font-semibold tracking-[-0.02em] tabular-nums", n.low ? "text-warning-fg" : "text-foreground")}>{n.value}</span>
              )}
            </span>
          </PopoverTrigger>
          <PopoverContent align="start" aria-label={n.label} className="max-h-(--available-height) w-72 overflow-y-auto p-3.5">
            {n.details}
          </PopoverContent>
        </Popover>
      ))}
    </div>
  );
}

/** Label and value, one under the other. A value that isn't there takes its line with it. */
export function DetailLines({ lines }: { lines: readonly (readonly [label: React.ReactNode, value: React.ReactNode] | false | undefined)[] }): React.JSX.Element {
  return (
    <dl className="flex flex-col gap-2 text-caption">
      {lines.map((line, i) => line && (
        <div key={i} className="flex min-w-0 items-center justify-between gap-4">
          <dt className="min-w-0 truncate text-muted-foreground-1">{line[0]}</dt>
          <dd className="shrink-0 text-foreground tabular-nums">{line[1]}</dd>
        </div>
      ))}
    </dl>
  );
}

export interface DetailRow {
  key: string;
  label: React.ReactNode;
  /** What else is counted for it, as its tooltip. */
  hint?: string;
  /** One or two numbers; the last one leads. */
  values: readonly string[];
}

const MOST_ROWS = 6;

/** What a number is made of: names with one or two numbers. `rest` sums up those that have no place. */
export function DetailRows({ title, rows, rest, most = MOST_ROWS }: { title?: string; rows: readonly DetailRow[]; rest?: (from: number) => readonly string[]; most?: number }): React.JSX.Element | null {
  if (rows.length === 0) return null;
  const all = !rest || rows.length <= most + 1;
  const shown: readonly DetailRow[] = all ? rows : [...rows.slice(0, most), { key: "\0rest", label: `${rows.length - most} more`, values: rest(most) }];
  return (
    <section aria-label={title} className="flex flex-col gap-2 border-t-[0.5px] border-border-1 pt-3 text-caption">
      {title && <h3 className="text-muted-foreground-2">{title}</h3>}
      {shown.map((row) => (
        <div key={row.key} title={row.hint} className="flex min-w-0 items-center gap-3">
          <span className="min-w-0 flex-1 truncate text-muted-foreground-1">{row.label}</span>
          {row.values.map((value, i) => (
            <span key={i} className={cn("shrink-0 text-right tabular-nums", i === row.values.length - 1 ? "min-w-14 text-foreground" : "text-muted-foreground-2")}>{value}</span>
          ))}
        </div>
      ))}
    </section>
  );
}

const MOST_COLUMNS = 90;

/** The range as columns. The one under the pointer says its day and number above the chart, a click opens what it is made of. */
export function UsageChart({ days, label, describe, details, loading, empty }: {
  days: readonly DayValue[];
  /** What it shows, for a screen reader. */
  label: string;
  /** The numbers of some of the days. */
  describe: (from: number, to: number) => string;
  /** What those days are made of. */
  details: (from: number, to: number) => React.ReactNode;
  loading: boolean;
  empty: string;
}): React.JSX.Element {
  const [at, setAt] = React.useState<number | null>(null);
  const columns = React.useMemo(() => usageColumns(days, MOST_COLUMNS), [days]);
  const max = Math.max(0, ...columns.map((c) => c.value));
  const pointed = at === null ? undefined : columns[at];
  // One stop for the keyboard; the arrows go from column to column.
  const [stop, setStop] = React.useState<number | null>(null);
  const stopAt = stop !== null && stop < columns.length ? stop : columns.length - 1;
  const move = (e: React.KeyboardEvent<HTMLElement>, i: number) => {
    const to = { ArrowLeft: i - 1, ArrowRight: i + 1, Home: 0, End: columns.length - 1 }[e.key];
    if (to === undefined || !columns[to]) return;
    e.preventDefault();
    e.currentTarget.closest('[data-slot="usage-chart"]')?.querySelectorAll<HTMLElement>('[data-slot="usage-column"]')[to]?.focus();
  };
  return (
    <section data-slot="usage-chart" aria-label={label} className={cn(CARD_CLASS, "flex flex-col gap-2 px-4 pt-3 pb-3.5")}>
      <p aria-hidden className="h-4 truncate text-right text-caption text-muted-foreground-1 tabular-nums">
        {pointed && `${pointed.label} · ${describe(pointed.from, pointed.to)}`}
      </p>
      <div className="flex h-36 items-end" onPointerLeave={() => setAt(null)}>
        {loading ? (
          <Skeleton className="size-full rounded-md" />
        ) : max === 0 ? (
          <p className="m-auto text-caption text-muted-foreground-2">{empty}</p>
        ) : (
          columns.map((c, i) => (
            <Popover key={c.key}>
              <PopoverTrigger
                render={
                  <Pressable
                    data-slot="usage-column"
                    aria-label={`${c.label}: ${describe(c.from, c.to)}`}
                    tabIndex={i === stopAt ? 0 : -1}
                    onPointerEnter={() => setAt(i)}
                    onFocus={() => { setStop(i); setAt(i); }}
                    onBlur={() => setAt(null)}
                    onKeyDown={(e) => move(e, i)}
                    className="group/column flex h-full min-w-0 flex-1 items-end justify-center px-px @xl:px-[1.5px]"
                  />
                }
              >
                <span
                  className={cn("w-full max-w-6 rounded-t-[min(3px,30%)] transition-colors group-data-[popup-open]/column:bg-foreground", at === i ? "bg-foreground" : "bg-foreground/60")}
                  style={{ height: c.value > 0 ? `${Math.max(2, (c.value / max) * 100)}%` : 0 }}
                />
              </PopoverTrigger>
              <PopoverContent aria-label={c.label} className="max-h-(--available-height) w-72 overflow-y-auto p-3.5">
                <h3 className="text-label font-medium text-foreground">{c.label}</h3>
                {details(c.from, c.to)}
              </PopoverContent>
            </Popover>
          ))
        )}
      </div>
      <div className="flex h-4 justify-between text-caption text-muted-foreground-2 tabular-nums">
        {!loading && max > 0 && (
          <>
            <span>{columns[0]!.label.split(" – ")[0]}</span>
            {columns.length > 1 && <span>{columns.at(-1)!.label.split(" – ").at(-1)}</span>}
          </>
        )}
      </div>
    </section>
  );
}

/** What a list has no room for. A click shows it. */
export function UsageMoreRow({ label, values, onClick }: { label: string; values: React.ReactNode; onClick: () => void }): React.JSX.Element {
  return (
    <Pressable onClick={onClick} className={cn(USAGE_ROW, "w-full text-left text-muted-foreground-1 transition-colors hover:bg-row-hover hover:text-foreground focus-visible:bg-row-hover")}>
      <span className="min-w-0 flex-1 truncate">{label}</span>
      {values}
    </Pressable>
  );
}

export const USAGE_ROW = "flex min-h-11 min-w-0 items-center gap-3 px-4 py-2 text-label";

/** The last row of a list: it opens the rest. */
export function UsageRestRow({ to, children }: { to: string; children: React.ReactNode }): React.JSX.Element {
  return (
    <AppLink to={to} className={cn(USAGE_ROW, "justify-between text-muted-foreground-1 transition-colors hover:bg-row-hover hover:text-foreground focus-visible:bg-row-hover focus-visible:outline-none")}>
      {children}
      <ChevronRight aria-hidden className="size-3.5 shrink-0 text-muted-foreground-3" />
    </AppLink>
  );
}

export function UsageRowsLoading(): React.JSX.Element {
  return (
    <>
      {[0, 1, 2, 3].map((i) => (
        <div key={i} aria-hidden className={USAGE_ROW}>
          <Skeleton className="h-3.5 w-36" />
          <Skeleton className="ml-auto h-3.5 w-24" />
        </div>
      ))}
    </>
  );
}
