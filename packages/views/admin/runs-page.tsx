import * as React from "react";
import { useSearchParams } from "react-router-dom";
import type { AdminRun } from "@ton618/core";
import { useAdminRuns } from "@ton618/core";
import { HarnessLogo, ModelName } from "@ton618/ui";
import { formatDurationMs } from "../common/format";
import { useNavigation } from "../navigation";
import { formatLatency, formatMicros, formatTimestamp } from "./admin-format";
import {
  AdminPageHeader,
  AdminTable,
  CellLink,
  LoadMoreFooter,
  Pill,
  RunStatus,
  Segmented,
  useCursorRows,
  type AdminColumn,
} from "./admin-shared";
import { MachineLink, useAdminLinks } from "./run-links";

type RunFilter = "" | "running" | "completed" | "failed" | "cancelled";

const STATUS_FILTERS: readonly { id: RunFilter; label: string }[] = [
  { id: "", label: "All" },
  { id: "running", label: "Running" },
  { id: "completed", label: "Completed" },
  { id: "failed", label: "Failed" },
  { id: "cancelled", label: "Cancelled" },
];

const VALID_RUN_FILTERS = new Set<RunFilter>(STATUS_FILTERS.map((f) => f.id));

function parseRunFilter(raw: string | null): RunFilter {
  return raw && VALID_RUN_FILTERS.has(raw as RunFilter) ? (raw as RunFilter) : "";
}

const COLUMNS: AdminColumn<AdminRun>[] = [
  {
    key: "time",
    header: "Started",
    className: "w-[132px] text-muted-foreground-2 tabular-nums",
    cell: (r) => formatTimestamp(r.startedAt),
  },
  {
    key: "thread",
    header: "Thread",
    cell: (r) => (
      <CellLink to={`/threads/${r.threadId}`} title={r.threadTitle}>
        {r.threadTitle || "Untitled thread"}
      </CellLink>
    ),
  },
  {
    key: "machine",
    header: "Machine",
    className: "w-[96px]",
    skeleton: "w-16",
    cell: (r) =>
      r.machineId ? (
        <MachineLink id={r.machineId} className="font-mono text-[11px]">{r.machineId.slice(0, 8)}</MachineLink>
      ) : (
        <span className="text-muted-foreground-2">{r.targetKind}</span>
      ),
  },
  {
    key: "model",
    header: "Harness · model",
    className: "w-[176px]",
    cell: (r) => (
      <span className="inline-flex min-w-0 items-center gap-1.5 text-muted-foreground-1">
        <HarnessLogo harness={r.harness as never} size={12} className="shrink-0" />
        {r.model ? (
          <ModelName name={r.model} size={12} title={r.model} />
        ) : (
          <span className="truncate">{r.harness}</span>
        )}
      </span>
    ),
  },
  {
    key: "status",
    header: "Status",
    className: "w-[112px]",
    cell: (r) => <RunStatus status={r.status} />,
  },
  {
    key: "duration",
    header: "Duration",
    className: "w-[88px] text-right tabular-nums",
    cell: (r) => (r.durationMs ? formatDurationMs(r.durationMs) : <span className="text-muted-foreground-3">—</span>),
  },
  {
    key: "wake",
    header: "Wake",
    className: "w-[88px] whitespace-nowrap text-right tabular-nums text-muted-foreground-1",
    cell: (r) => (r.wakeMs ? formatLatency(r.wakeMs) : <span className="text-muted-foreground-3">—</span>),
  },
  {
    key: "cost",
    header: "Cost",
    className: "w-[80px] text-right tabular-nums",
    cell: (r) => (r.costMicros ? formatMicros(r.costMicros) : <span className="text-muted-foreground-3">—</span>),
  },
  {
    key: "error",
    header: "Error",
    className: "w-[176px]",
    skeleton: "w-16",
    cell: (r) => (r.errorCode ? <Pill tone="danger">{r.errorCode}</Pill> : <span className="text-muted-foreground-3">—</span>),
  },
];

export function AdminRunsPage({ title = "Executions" }: { title?: string }): React.JSX.Element {
  const nav = useNavigation();
  const { runs } = useAdminLinks();
  const [searchParams, setSearchParams] = useSearchParams();
  const urlStatus = parseRunFilter(searchParams.get("status"));
  const [status, setStatus] = React.useState<RunFilter>(urlStatus);

  React.useEffect(() => {
    setStatus(urlStatus);
  }, [urlStatus]);

  const handleStatusChange = React.useCallback(
    (next: RunFilter) => {
      setStatus(next);
      const updated = new URLSearchParams(searchParams);
      if (next) updated.set("status", next);
      else updated.delete("status");
      setSearchParams(updated, { replace: true });
    },
    [searchParams, setSearchParams],
  );

  const query = useAdminRuns({ status: status || undefined });
  const { rows, footer } = useCursorRows(query);

  return (
    <div className="flex min-w-0 flex-col gap-6">
      <AdminPageHeader
        title={title}
        description="Agent runs across every thread and machine. Open one for its trace."
        actions={<Segmented label="Status" options={STATUS_FILTERS} value={status} onChange={handleStatusChange} />}
      />
      <AdminTable
        columns={COLUMNS}
        rows={rows}
        rowKey={(r) => r.turnId}
        loading={query.isLoading}
        error={query.error}
        skeletonRows={10}
        empty={status ? `No ${status} runs.` : "No runs yet."}
        onRowClick={(r) => nav.push(`${runs}/${r.turnId}`)}
        rowHref={(r) => `${runs}/${r.turnId}`}
        minWidth={1100}
        footer={<LoadMoreFooter noun="runs" {...footer} />}
      />
    </div>
  );
}
