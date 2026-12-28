import * as React from "react";
import { Link2 } from "lucide-react";
import {
  Button,
  DotGridLoader,
  NumberRoll,
  Skeleton,
  TextShimmer,
  ViewTabs,
  cn,
} from "@ton618/ui";
import { AppLink } from "../navigation";
import { machineStatusMeta, shortId, type MachineTone } from "./admin-format";

export { UsageCard as AdminCard } from "../settings/usage/usage-parts";
export { SettingsPageHeader as AdminPageHeader } from "../settings/settings-page-header";

/** Re-render every `ms` so live durations tick. */
export function useNow(ms = 1000, enabled = true): number {
  const [now, setNow] = React.useState(() => Date.now());
  React.useEffect(() => {
    if (!enabled) return;
    const id = window.setInterval(() => setNow(Date.now()), ms);
    return () => window.clearInterval(id);
  }, [ms, enabled]);
  return now;
}

// ---------------------------------------------------------------------------
// View switch (ranges, filters): hairline view chips (TON-171, ViewTabs from @ton618/ui)
// ---------------------------------------------------------------------------

export function Segmented<T extends string>({
  options,
  value,
  onChange,
  className,
  label,
}: {
  options: readonly { id: T; label: React.ReactNode }[];
  value: T;
  onChange: (value: T) => void;
  className?: string;
  label?: string;
}): React.JSX.Element {
  return (
    <ViewTabs
      label={label ?? "View"}
      items={options}
      value={value}
      onValueChange={onChange}
      className={cn("-my-1.5 max-w-full", className)}
    />
  );
}

// ---------------------------------------------------------------------------
// KPI tiles
// ---------------------------------------------------------------------------

export interface KpiTileSpec {
  key: string;
  label: string;
  /** Numeric value; rolls digit by digit when it changes. */
  value: number | null;
  format: (value: number) => string;
  /** Second line (`p95 4.8s · 120 samples`). */
  detail?: React.ReactNode;
  /** Optional secondary detail line so narrow viewports never clip metered totals. */
  detail2?: React.ReactNode;
  /** Optional 0..1 meter under the value (memory vs cap). */
  meter?: number | null;
  tone?: "default" | "danger";
}

/** One card split into tiles, like the usage stat grid; skeletons keep each tile's height. */
export function KpiGrid({
  tiles,
  loading,
  columns = 3,
}: {
  tiles: readonly KpiTileSpec[];
  loading: boolean;
  columns?: 3 | 4;
}): React.JSX.Element {
  return (
    <div
      className={cn(
        "grid grid-cols-1 gap-px overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-border-1 shadow-card @2xs:grid-cols-2",
        columns === 4 ? "@3xl:grid-cols-4" : "@3xl:grid-cols-3",
        // An odd tile count on two columns: the last tile spans the row instead of leaving a hole.
        tiles.length % 2 === 1 && "@2xs:[&>*:last-child]:col-span-2 @3xl:[&>*:last-child]:col-span-1",
      )}
    >
      {tiles.map((tile) => (
        <div key={tile.key} className="flex min-w-0 flex-col gap-1 bg-card px-4 py-3">
          <span className="text-micro text-muted-foreground-2">{tile.label}</span>
          <span className="flex h-7 items-center">
            {loading || tile.value === null ? (
              loading ? (
                <Skeleton className="h-6 w-20" />
              ) : (
                <span className="text-title font-semibold tracking-[-0.02em] text-muted-foreground-3">—</span>
              )
            ) : (
              <NumberRoll
                value={tile.value}
                format={tile.format}
                className={cn(
                  "font-sans text-title font-semibold tracking-[-0.02em]",
                  tile.tone === "danger" ? "text-destructive" : "text-foreground",
                )}
              />
            )}
          </span>
          <span className="flex h-4 min-w-0 items-center gap-2 text-micro text-muted-foreground-3 tabular-nums">
            {loading ? (
              <Skeleton className="h-3 w-28" />
            ) : (
              <>
                {tile.meter !== undefined && tile.meter !== null && <Meter share={tile.meter} className="w-12 shrink-0" />}
                <span
                  className="min-w-0 truncate"
                  title={typeof tile.detail === "string" ? tile.detail : undefined}
                >
                  {tile.detail}
                </span>
              </>
            )}
          </span>
          {!loading && tile.detail2 && (
            <span
              className="block h-4 min-w-0 truncate text-micro text-muted-foreground-3 tabular-nums"
              title={typeof tile.detail2 === "string" ? tile.detail2 : undefined}
            >
              {tile.detail2}
            </span>
          )}
        </div>
      ))}
    </div>
  );
}

/** Thin rounded meter; the fill carries severity, the track is a lighter step. */
export function Meter({
  share,
  className,
  height = "h-1",
}: {
  share: number;
  className?: string;
  height?: string;
}): React.JSX.Element {
  const pct = Math.max(0, Math.min(1, share)) * 100;
  const fill = share >= 0.9 ? "bg-destructive" : share >= 0.75 ? "bg-warning" : "bg-foreground/70";
  return (
    <span
      role="meter"
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={Math.round(pct)}
      className={cn("block overflow-hidden rounded-full bg-secondary", height, className)}
    >
      <span
        className={cn("block h-full rounded-full transition-[width] duration-500 ease-out", fill)}
        style={{ width: pct > 0 ? `max(${pct}%, 2px)` : 0 }}
      />
    </span>
  );
}

// ---------------------------------------------------------------------------
// Status
// ---------------------------------------------------------------------------

const MACHINE_TONE_DOT: Record<MachineTone, string> = {
  active: "bg-success",
  idle: "bg-success/50",
  busy: "",
  asleep: "bg-muted-foreground-3",
  error: "bg-destructive",
};

/** Machine status: dot-grid loader while transitioning, a dot otherwise, then the label. */
export function MachineStatus({
  status,
  showLabel = true,
  className,
}: {
  status: string;
  showLabel?: boolean;
  className?: string;
}): React.JSX.Element {
  const meta = machineStatusMeta(status);
  return (
    <span className={cn("inline-flex min-w-0 items-center gap-1.5", className)} title={meta.label}>
      <span className="grid size-3 shrink-0 place-items-center">
        {meta.tone === "busy" ? (
          <DotGridLoader size={10} label={meta.label} className="text-foreground/70" />
        ) : (
          <span className={cn("size-1.5 rounded-full", MACHINE_TONE_DOT[meta.tone])} />
        )}
      </span>
      {showLabel && (
        <span className={cn("truncate", meta.tone === "error" ? "text-destructive" : "text-foreground")}>
          {meta.label}
        </span>
      )}
    </span>
  );
}

export type RunTone = "running" | "ok" | "failed" | "cancelled" | "queued";

export function runTone(status: string): RunTone {
  switch (status) {
    case "running":
      return "running";
    case "completed":
      return "ok";
    case "failed":
    case "error":
      return "failed";
    case "cancelled":
      return "cancelled";
    default:
      return "queued";
  }
}

export function RunStatus({ status }: { status: string }): React.JSX.Element {
  const tone = runTone(status);
  return (
    <span className="inline-flex min-w-0 items-center gap-1.5">
      <span className="grid size-3 shrink-0 place-items-center">
        {tone === "running" ? (
          <DotGridLoader size={10} label="Running" className="text-foreground/70" />
        ) : (
          <span
            className={cn(
              "size-1.5 rounded-full",
              tone === "ok" && "bg-success",
              tone === "failed" && "bg-destructive",
              (tone === "cancelled" || tone === "queued") && "bg-muted-foreground-3",
            )}
          />
        )}
      </span>
      <span className={cn("truncate capitalize", tone === "failed" ? "text-destructive" : "text-foreground")}>
        {status}
      </span>
    </span>
  );
}

/** Severity dot for telemetry events and audit outcomes. */
export function SeverityDot({ severity }: { severity?: string }): React.JSX.Element {
  return (
    <span
      aria-label={severity ?? "info"}
      className={cn(
        "inline-block size-1.5 shrink-0 rounded-full",
        severity === "error" || severity === "denied"
          ? "bg-destructive"
          : severity === "warn"
            ? "bg-warning"
            : "bg-muted-foreground-3",
      )}
    />
  );
}

/** A quiet pill for enum values (ledger type, action, scope). */
export function Pill({
  children,
  tone = "neutral",
  className,
  title,
}: {
  children: React.ReactNode;
  tone?: "neutral" | "credit" | "debit" | "danger" | "warn";
  className?: string;
  title?: string;
}): React.JSX.Element {
  return (
    <span
      title={title ?? (typeof children === "string" ? children : undefined)}
      className={cn(
        "inline-flex h-5 max-w-full min-w-0 shrink-0 items-center rounded-full px-2 text-micro font-medium whitespace-nowrap",
        tone === "neutral" && "bg-secondary text-muted-foreground-1",
        tone === "credit" && "bg-success/15 text-success",
        tone === "debit" && "bg-secondary text-foreground",
        tone === "danger" && "bg-destructive-soft text-destructive",
        tone === "warn" && "bg-warning-subtle text-warning-fg",
        className,
      )}
    >
      <span className="min-w-0 truncate">{children}</span>
    </span>
  );
}

// ---------------------------------------------------------------------------
// Tables
// ---------------------------------------------------------------------------

export interface AdminColumn<T> {
  key: string;
  header: React.ReactNode;
  /** Width and alignment classes shared by the header and the cells (`w-[96px] text-right`). */
  className?: string;
  cell: (row: T) => React.ReactNode;
  /** Skeleton bar width inside this column while loading. */
  skeleton?: string;
}

/**
 * A card with a header bar and a fixed-layout table. Rows are one line high so the loading
 * skeleton (same row count, same row height) holds the table's footprint.
 */
export function AdminTable<T>({
  title,
  aside,
  actions,
  columns,
  rows,
  rowKey,
  loading,
  error,
  skeletonRows = 6,
  empty = "Nothing here yet.",
  onRowClick,
  rowHref,
  footer,
  minWidth = 720,
  rowClassName,
}: {
  title?: React.ReactNode;
  aside?: React.ReactNode;
  actions?: React.ReactNode;
  columns: readonly AdminColumn<T>[];
  rows: readonly T[];
  rowKey: (row: T, index: number) => string;
  loading: boolean;
  error?: Error | null;
  skeletonRows?: number;
  empty?: React.ReactNode;
  onRowClick?: (row: T) => void;
  /** Row link target (middle click / new tab works on the first cell). */
  rowHref?: (row: T) => string;
  footer?: React.ReactNode;
  minWidth?: number;
  rowClassName?: (row: T) => string | undefined;
}): React.JSX.Element {
  const showHeader = title !== undefined || aside !== undefined || actions !== undefined;
  return (
    <section className="flex min-w-0 flex-col overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card">
      {showHeader && (
        <div className="flex min-h-11 flex-wrap items-center justify-between gap-x-3 gap-y-2 px-4 py-2">
          <div className="flex min-w-0 items-center gap-2">
            {title && <h3 className="text-label font-medium text-foreground">{title}</h3>}
            {aside && <span className="truncate text-caption text-muted-foreground-2 tabular-nums">{aside}</span>}
          </div>
          {actions && <div className="flex min-w-0 flex-wrap items-center gap-2">{actions}</div>}
        </div>
      )}
      {error && !loading && rows.length === 0 ? (
        <div className={cn("px-4 py-10 text-center text-caption text-destructive", showHeader && "border-t-[0.5px] border-border-1")}>
          {error.message}
        </div>
      ) : !loading && rows.length === 0 ? (
        <div className={cn("px-4 py-10 text-center text-caption text-muted-foreground-2", showHeader && "border-t-[0.5px] border-border-1")}>
          {empty}
        </div>
      ) : (
        <div className={cn("overflow-x-auto", showHeader && "border-t-[0.5px] border-border-1")}>
          <table className="w-full table-fixed border-collapse text-caption" style={{ minWidth }}>
            <thead className="border-b-[0.5px] border-border-1">
              <tr>
                {columns.map((col) => (
                  <th
                    key={col.key}
                    scope="col"
                    className={cn(
                      "h-8 px-3 text-left text-micro font-medium whitespace-nowrap text-muted-foreground-2",
                      col.className,
                    )}
                  >
                    {col.header}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody className="divide-y-[0.5px] divide-border-1">
              {loading
                ? Array.from({ length: skeletonRows }, (_, i) => (
                    <tr key={`sk-${i}`} aria-hidden="true">
                      {columns.map((col) => (
                        <td key={col.key} className={cn("h-9 px-3", col.className)}>
                          <Skeleton
                            className={cn(
                              "h-3.5",
                              col.skeleton ?? "w-3/4",
                              col.className?.includes("text-right") && "ml-auto",
                            )}
                          />
                        </td>
                      ))}
                    </tr>
                  ))
                : rows.map((row, index) => (
                    <tr
                      key={rowKey(row, index)}
                      onClick={onRowClick ? () => onRowClick(row) : undefined}
                      className={cn(
                        "transition-colors hover:bg-row-hover",
                        onRowClick && "cursor-pointer",
                        rowClassName?.(row),
                      )}
                    >
                      {columns.map((col, ci) => (
                        <td
                          key={col.key}
                          className={cn("h-9 max-w-0 truncate px-3 whitespace-nowrap", col.className)}
                        >
                          {ci === 0 && rowHref ? (
                            <AppLink
                              to={rowHref(row)}
                              onClick={(e) => {
                                // Plain clicks go through the row handler; modified clicks open a tab.
                                if (onRowClick && !(e.metaKey || e.ctrlKey || e.shiftKey)) e.preventDefault();
                              }}
                              className="block truncate"
                            >
                              {col.cell(row)}
                            </AppLink>
                          ) : (
                            col.cell(row)
                          )}
                        </td>
                      ))}
                    </tr>
                  ))}
            </tbody>
          </table>
        </div>
      )}
      {footer}
    </section>
  );
}

/** Footer for cursor lists: row count and "Load more" while the server has older rows. */
export function LoadMoreFooter({
  count,
  noun,
  hasMore,
  loadingMore,
  onLoadMore,
}: {
  count: number;
  noun: string;
  hasMore: boolean;
  loadingMore: boolean;
  onLoadMore: () => void;
}): React.JSX.Element | null {
  if (count === 0) return null;
  return (
    <div className="flex h-10 items-center justify-between gap-3 border-t-[0.5px] border-border-1 px-4">
      <span className="text-micro text-muted-foreground-2 tabular-nums">
        {count.toLocaleString()}
        {hasMore ? "+" : ""} {noun}
      </span>
      {hasMore &&
        (loadingMore ? (
          <span className="inline-flex items-center gap-1.5 text-caption">
            <DotGridLoader size={10} className="text-muted-foreground-2" />
            <TextShimmer tone="tertiary">Loading</TextShimmer>
          </span>
        ) : (
          <Button type="button" variant="ghost" size="xs" onClick={onLoadMore}>
            Load more
          </Button>
        ))}
    </div>
  );
}

/** Pages of an infinite cursor query plus its footer props. */
export function useCursorRows<T>(query: {
  data: { pages: T[][] } | undefined;
  hasNextPage: boolean;
  isFetchingNextPage: boolean;
  fetchNextPage: () => unknown;
}) {
  const rows = React.useMemo(() => (query.data ? query.data.pages.flat() : []), [query.data]);
  return {
    rows,
    footer: {
      count: rows.length,
      hasMore: query.hasNextPage,
      loadingMore: query.isFetchingNextPage,
      onLoadMore: () => void query.fetchNextPage(),
    },
  };
}

/** Inline link that doesn't trigger the row click underneath it. */
export function CellLink({
  to,
  children,
  className,
  title,
}: {
  to: string;
  children: React.ReactNode;
  className?: string;
  title?: string;
}): React.JSX.Element {
  return (
    <AppLink
      to={to}
      title={title}
      onClick={(e) => e.stopPropagation()}
      className={cn("truncate text-foreground underline-offset-2 hover:underline", className)}
    >
      {children}
    </AppLink>
  );
}

/** Mono id; long generated ids show their first 8 characters, the full id on hover. */
export function IdText({ id, className }: { id?: string | null; className?: string }): React.JSX.Element {
  if (!id) return <span className="text-muted-foreground-3">—</span>;
  return (
    <span title={id} className={cn("font-mono text-[11px] text-muted-foreground-1", className)}>
      {shortId(id)}
    </span>
  );
}

/** Calm full-card message for "no access" / backend missing. */
export function AdminNotice({
  title,
  children,
  action,
}: {
  title: string;
  children?: React.ReactNode;
  action?: React.ReactNode;
}): React.JSX.Element {
  return (
    <div className="flex flex-col items-center gap-2 rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card px-6 py-12 text-center shadow-card">
      <Link2 className="size-4 text-muted-foreground-3" />
      <span className="text-label font-medium text-foreground">{title}</span>
      {children && <span className="max-w-md text-caption text-muted-foreground-2">{children}</span>}
      {action && <div className="mt-2">{action}</div>}
    </div>
  );
}

/** Key/value grid for raw state; skeleton keeps the same rows. */
export function KeyValueGrid({
  items,
  loading,
}: {
  items: readonly { label: string; value: React.ReactNode; mono?: boolean }[];
  loading?: boolean;
}): React.JSX.Element {
  return (
    <dl className="grid grid-cols-1 gap-x-6 gap-y-2 @xl:grid-cols-2 @3xl:grid-cols-3">
      {items.map((item) => (
        <div key={item.label} className="flex min-w-0 items-baseline justify-between gap-3 text-caption">
          <dt className="shrink-0 text-muted-foreground-2">{item.label}</dt>
          <dd
            className={cn(
              "flex h-4 min-w-0 items-center justify-end truncate text-right text-foreground tabular-nums",
              item.mono && "font-mono text-[11px]",
            )}
          >
            {loading ? <Skeleton className="h-3 w-20" /> : item.value}
          </dd>
        </div>
      ))}
    </dl>
  );
}
