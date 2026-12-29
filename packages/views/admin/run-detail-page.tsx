import * as React from "react";
import { useParams } from "react-router-dom";
import { ArrowLeft } from "lucide-react";
import type { TelemetryEvent, TraceSpan } from "@ton618/core";
import { useAdminTrace } from "@ton618/core";
import { Skeleton, cn } from "@ton618/ui";
import { AppLink } from "../navigation";
import { formatLatency, formatTimestamp } from "./admin-format";
import {
  AdminCard,
  AdminTable,
  CellLink,
  IdText,
  SeverityDot,
  type AdminColumn,
} from "./admin-shared";
import { MachineLink, useAdminLinks } from "./run-links";
import { eventMessage } from "./overview-page";
import { layoutWaterfall, type WaterfallRow } from "./trace-layout";

const ROW_H = 28;
const NAME_COL = "w-[260px]";

function formatAttr(value: unknown): string {
  if (value === null || value === undefined) return "—";
  if (typeof value === "string") return value;
  if (typeof value === "number" || typeof value === "boolean") return String(value);
  try {
    return JSON.stringify(value);
  } catch {
    return String(value);
  }
}

/** Pick a few attrs worth showing inline in the tooltip header. */
function spanSubtitle(span: TraceSpan): string {
  const parts = [span.kind, span.machineId ? `machine ${span.machineId.slice(0, 8)}` : undefined].filter(Boolean);
  return parts.join(" · ");
}

function SpanTooltip({ row, alignRight }: { row: WaterfallRow; alignRight: boolean }): React.JSX.Element {
  const attrs = Object.entries(row.span.attrs ?? {});
  return (
    <div
      className={cn(
        "pointer-events-none absolute top-full z-20 mt-1 flex w-72 flex-col gap-1.5 rounded-md border-[0.5px] border-border-2 bg-popover px-3 py-2 text-micro shadow-card",
        alignRight ? "right-0" : "left-0",
      )}
    >
      <div className="flex items-baseline justify-between gap-3">
        <span className="truncate text-caption font-medium text-foreground">{row.span.name}</span>
        <span className="shrink-0 font-medium text-foreground tabular-nums">{formatLatency(row.durationMs)}</span>
      </div>
      <div className="flex items-center justify-between gap-3 text-muted-foreground-2 tabular-nums">
        <span>starts +{formatLatency(row.startMs)}</span>
        <span className={row.span.status === "error" ? "text-destructive" : undefined}>{row.span.status}</span>
      </div>
      {spanSubtitle(row.span) && <span className="text-muted-foreground-2">{spanSubtitle(row.span)}</span>}
      {row.span.statusMessage && <span className="text-destructive">{row.span.statusMessage}</span>}
      {attrs.length > 0 && (
        <dl className="mt-0.5 grid grid-cols-[auto_1fr] gap-x-3 gap-y-0.5 border-t-[0.5px] border-border-1 pt-1.5">
          {attrs.slice(0, 12).map(([k, v]) => (
            <React.Fragment key={k}>
              <dt className="text-muted-foreground-2">{k}</dt>
              <dd className="min-w-0 truncate text-right font-mono text-[10.5px] text-foreground">{formatAttr(v)}</dd>
            </React.Fragment>
          ))}
        </dl>
      )}
    </div>
  );
}

/** Spans as bars on one time axis, nested under their parents, colored by status. */
export function TraceWaterfall({
  spans,
  loading,
}: {
  spans: readonly TraceSpan[];
  loading: boolean;
}): React.JSX.Element {
  const layout = React.useMemo(() => layoutWaterfall(spans), [spans]);
  const [hovered, setHovered] = React.useState<string | null>(null);

  if (loading) {
    return (
      <div className="flex flex-col" aria-hidden="true">
        <div className="flex h-6 items-center border-b-[0.5px] border-border-1">
          <div className={cn("shrink-0", NAME_COL)} />
          <Skeleton className="h-3 flex-1" />
        </div>
        {Array.from({ length: 6 }, (_, i) => (
          <div key={i} className="flex items-center" style={{ height: ROW_H }}>
            <div className={cn("shrink-0 pr-3", NAME_COL)} style={{ paddingLeft: (i % 3) * 14 }}>
              <Skeleton className="h-3 w-28" />
            </div>
            <div className="relative h-full flex-1">
              <Skeleton
                className="absolute top-1/2 h-2.5 -translate-y-1/2 rounded-[3px]"
                style={{ left: `${i * 10}%`, width: `${60 - i * 8}%` }}
              />
            </div>
          </div>
        ))}
      </div>
    );
  }

  if (layout.rows.length === 0) {
    return <div className="py-10 text-center text-caption text-muted-foreground-2">No spans recorded for this run.</div>;
  }

  return (
    <div className="overflow-x-auto">
      <div className="flex min-w-[720px] flex-col">
        {/* Time axis */}
        <div className="flex h-6 items-end border-b-[0.5px] border-border-1">
          <div className={cn("shrink-0 pb-1 text-micro text-muted-foreground-2", NAME_COL)}>Span</div>
          <div className="relative mr-14 h-full flex-1 text-micro text-muted-foreground-3 tabular-nums">
            {layout.ticks.map((tick, i) => (
              <span
                key={tick.pct}
                className={cn(
                  "absolute bottom-1 whitespace-nowrap",
                  i === 0 ? "" : i === layout.ticks.length - 1 ? "-translate-x-full" : "-translate-x-1/2",
                )}
                style={{ left: `${tick.pct}%` }}
              >
                {tick.label}
              </span>
            ))}
          </div>
        </div>
        <div className="relative">
          {/* Gridlines behind the bars */}
          <div className="pointer-events-none absolute inset-y-0 right-14 left-[260px]">
            {layout.ticks.map((tick) => (
              <div key={tick.pct} className="absolute inset-y-0 w-px bg-border-1" style={{ left: `${tick.pct}%` }} />
            ))}
          </div>
          {layout.rows.map((row) => {
            const error = row.span.status === "error";
            const isHover = hovered === row.span.spanId;
            return (
              <div
                key={row.span.spanId}
                className={cn("relative flex items-center transition-colors", isHover && "bg-row-hover")}
                style={{ height: ROW_H }}
                onPointerEnter={() => setHovered(row.span.spanId)}
                onPointerLeave={() => setHovered((h) => (h === row.span.spanId ? null : h))}
                onFocus={() => setHovered(row.span.spanId)}
                onBlur={() => setHovered(null)}
                tabIndex={0}
              >
                <div
                  className={cn("flex shrink-0 items-center gap-1.5 truncate pr-3 text-caption", NAME_COL)}
                  style={{ paddingLeft: row.depth * 14 }}
                >
                  {row.depth > 0 && <span className="h-px w-2 shrink-0 bg-border-3" />}
                  <span className={cn("truncate", error ? "text-destructive" : "text-foreground")} title={row.span.name}>
                    {row.span.name}
                  </span>
                </div>
                {/* The right gutter (mr-14) keeps a duration label room after a bar that ends the trace. */}
                <div className="relative mr-14 h-full flex-1">
                  <div
                    className={cn(
                      "absolute top-1/2 h-2.5 -translate-y-1/2 rounded-[3px] transition-opacity",
                      error ? "bg-destructive" : row.depth === 0 ? "bg-foreground/80" : "bg-foreground/45",
                      hovered && !isHover && "opacity-60",
                    )}
                    style={{ left: `${row.offsetPct}%`, width: `max(${row.widthPct}%, 2px)` }}
                  />
                  <span
                    className="absolute top-1/2 -translate-y-1/2 pl-1.5 text-micro whitespace-nowrap text-muted-foreground-2 tabular-nums"
                    style={{ left: `${row.offsetPct + row.widthPct}%` }}
                  >
                    {formatLatency(row.durationMs)}
                  </span>
                  {isHover && <SpanTooltip row={row} alignRight={row.offsetPct > 55} />}
                </div>
              </div>
            );
          })}
        </div>
      </div>
    </div>
  );
}

const EVENT_COLUMNS: AdminColumn<TelemetryEvent>[] = [
  {
    key: "time",
    header: "Time",
    className: "w-[132px] text-muted-foreground-2 tabular-nums",
    cell: (ev) => formatTimestamp(ev.time),
  },
  {
    key: "type",
    header: "Event",
    className: "w-[220px]",
    cell: (ev) => (
      <span className="inline-flex min-w-0 items-center gap-2">
        <SeverityDot severity={ev.severity} />
        <span className="truncate font-mono text-[11px] text-foreground">{ev.type}</span>
      </span>
    ),
  },
  { key: "source", header: "Source", className: "w-[120px] text-muted-foreground-1", cell: (ev) => ev.source },
  { key: "message", header: "Detail", cell: (ev) => <span className="text-muted-foreground-1">{eventMessage(ev)}</span> },
];

export function AdminRunDetailPage(): React.JSX.Element {
  const { turnId = "" } = useParams<{ turnId: string }>();
  const { runs } = useAdminLinks();
  const query = useAdminTrace(turnId);
  const trace = query.data;
  const layout = React.useMemo(() => layoutWaterfall(trace?.spans ?? []), [trace?.spans]);
  const root = layout.rows[0]?.span;
  const threadId = root?.threadId ?? (trace?.events ?? []).find((e) => e.threadId)?.threadId;
  const machineId = (trace?.spans ?? []).find((s) => s.machineId)?.machineId;

  return (
    <div className="flex min-w-0 flex-col gap-6">
      <div className="flex flex-col gap-2">
        <AppLink
          to={runs}
          className="inline-flex w-fit items-center gap-1 text-caption text-muted-foreground-2 transition-colors hover:text-foreground"
        >
          <ArrowLeft className="size-3.5" />
          Executions
        </AppLink>
        <div className="flex min-w-0 flex-col gap-1">
          <h1 className="flex h-7 items-center text-title font-semibold tracking-[-0.02em] text-foreground">
            Run <span className="ml-2 font-mono text-label font-normal text-muted-foreground-1">{turnId.slice(0, 12)}</span>
          </h1>
          <div className="flex h-4 min-w-0 flex-wrap items-center gap-x-2 text-caption text-muted-foreground-2 tabular-nums">
            {query.isLoading ? (
              <Skeleton className="h-3 w-72" />
            ) : query.isError ? (
              <span className="text-destructive">{query.error.message}</span>
            ) : (
              <>
                <span>{formatLatency(layout.totalMs)} total</span>
                <span>·</span>
                <span>{layout.rows.length} spans</span>
                {layout.errorCount > 0 && (
                  <>
                    <span>·</span>
                    <span className="text-destructive">{layout.errorCount} failed</span>
                  </>
                )}
                {threadId && (
                  <>
                    <span>·</span>
                    <CellLink to={`/threads/${threadId}`}>Open thread</CellLink>
                  </>
                )}
                {machineId && (
                  <>
                    <span>·</span>
                    <MachineLink id={machineId}>
                      Machine <IdText id={machineId} />
                    </MachineLink>
                  </>
                )}
                {trace?.traceId && (
                  <>
                    <span>·</span>
                    <span>
                      trace <IdText id={trace.traceId} />
                    </span>
                  </>
                )}
              </>
            )}
          </div>
        </div>
      </div>

      <AdminCard title="Trace" aside={root ? formatTimestamp(root.start) : undefined}>
        <TraceWaterfall spans={trace?.spans ?? []} loading={query.isLoading} />
      </AdminCard>

      <AdminTable
        title="Events"
        aside={trace ? `${(trace.events ?? []).length}` : undefined}
        columns={EVENT_COLUMNS}
        rows={(trace?.events ?? []).slice().sort((a, b) => Date.parse(a.time) - Date.parse(b.time))}
        rowKey={(ev) => ev.id}
        loading={query.isLoading}
        skeletonRows={5}
        empty="No events recorded for this run."
        minWidth={640}
      />
    </div>
  );
}
