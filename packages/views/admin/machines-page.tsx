import * as React from "react";
import type { MachineDetail } from "@ton618/core";
import { useAdminMachines, useMachinesConfig } from "@ton618/core";
import { DurationRoll } from "@ton618/ui";
import { sandboxesPath } from "../cloud/cloud-model";
import { formatRelativeTimeAgo } from "../common/format";
import { useNavigation } from "../navigation";
import {
  AWAKE_STATUSES,
  formatBytes,
  machineStatusMeta,
} from "./admin-format";
import {
  AdminPageHeader,
  AdminTable,
  CellLink,
  IdText,
  Meter,
  MachineStatus,
  Segmented,
  useNow,
  type AdminColumn,
} from "./admin-shared";

type MachineFilter = "all" | "awake" | "asleep" | "error";

const FILTERS: readonly { id: MachineFilter; label: string }[] = [
  { id: "all", label: "All" },
  { id: "awake", label: "Awake" },
  { id: "asleep", label: "Asleep" },
  { id: "error", label: "Error" },
];

function isAwake(m: MachineDetail): boolean {
  return (AWAKE_STATUSES as readonly string[]).includes(m.displayStatus);
}

function matchesFilter(m: MachineDetail, filter: MachineFilter): boolean {
  switch (filter) {
    case "all":
      return true;
    case "awake":
      return isAwake(m);
    case "error":
      return machineStatusMeta(m.displayStatus).tone === "error";
    case "asleep":
      return !isAwake(m) && machineStatusMeta(m.displayStatus).tone !== "error";
  }
}

/** Awake since (live) or slept at, in one fixed-width cell. */
function AwakeCell({ machine, now }: { machine: MachineDetail; now: number }): React.JSX.Element {
  if (isAwake(machine) && machine.awakeSince) {
    const ms = Math.max(0, now - Date.parse(machine.awakeSince));
    return (
      <span className="inline-flex items-baseline gap-1 text-foreground">
        <span className="text-muted-foreground-2">up</span>
        <DurationRoll ms={ms} />
      </span>
    );
  }
  const slept = machine.sleptAt ?? machine.hibernatedAt ?? machine.reclaimedAt;
  if (slept) {
    return <span className="text-muted-foreground-2">slept {formatRelativeTimeAgo(slept)}</span>;
  }
  return <span className="text-muted-foreground-3">—</span>;
}

function ResourceCell({ used, total, label }: { used: number; total: number; label: string }): React.JSX.Element {
  if (total <= 0) return <span className="text-muted-foreground-3">—</span>;
  return (
    <span className="flex min-w-0 items-center gap-2" title={label}>
      <Meter share={used / total} className="w-10 shrink-0" />
      <span className="truncate text-muted-foreground-1 tabular-nums">{label}</span>
    </span>
  );
}

/**
 * The empty state once cloud machines are retired (TON-207): one calm line pointing at Cloud
 * sandboxes, which replace them. Old machines (if any) still list above it while machines are on.
 */
export function MachinesRetiredLine(): React.JSX.Element {
  return (
    <span>
      Cloud machines are retired. Threads run in{" "}
      <CellLink to={sandboxesPath()}>Cloud sandboxes</CellLink> now.
    </span>
  );
}

export function AdminMachinesPage(): React.JSX.Element {
  const nav = useNavigation();
  const query = useAdminMachines();
  const config = useMachinesConfig();
  const machinesOff = config.data ? !config.data.enabled : false;
  const [filter, setFilter] = React.useState<MachineFilter>("all");
  const machines = query.data ?? [];
  // Stable order: creation time, never by activity.
  const rows = React.useMemo(
    () =>
      machines
        .filter((m) => matchesFilter(m, filter))
        .slice()
        .sort((a, b) => Date.parse(a.createdAt) - Date.parse(b.createdAt) || a.id.localeCompare(b.id)),
    [machines, filter],
  );
  const anyAwake = machines.some(isAwake);
  const now = useNow(1000, anyAwake);

  const columns: AdminColumn<MachineDetail>[] = [
    {
      key: "name",
      header: "Machine",
      className: "w-[200px]",
      cell: (m) => (
        <span className="flex min-w-0 flex-col leading-tight">
          <span className="truncate font-medium text-foreground">{m.name || m.id}</span>
          <IdText id={m.id} />
        </span>
      ),
    },
    {
      key: "status",
      header: "Status",
      className: "w-[120px]",
      skeleton: "w-16",
      cell: (m) => <MachineStatus status={m.displayStatus} />,
    },
    {
      key: "provider",
      header: "Provider · size",
      className: "w-[140px]",
      cell: (m) => (
        <span className="text-muted-foreground-1">
          <span className="capitalize">{m.provider}</span> · {m.size}
        </span>
      ),
    },
    {
      key: "generation",
      header: "Gen",
      className: "w-[56px] text-right tabular-nums",
      skeleton: "w-6",
      cell: (m) => <span className="text-muted-foreground-1">{m.generation}</span>,
    },
    {
      key: "awake",
      header: "Awake",
      className: "w-[132px] tabular-nums",
      cell: (m) => <AwakeCell machine={m} now={now} />,
    },
    {
      key: "leases",
      header: "Leases",
      className: "w-[120px]",
      skeleton: "w-12",
      cell: (m) =>
        (m.activeLeases ?? []).length === 0 ? (
          <span className="text-muted-foreground-3">none</span>
        ) : (
          <span className="text-muted-foreground-1" title={(m.activeLeases ?? []).map((l) => l.kind).join(", ")}>
            {(m.activeLeases ?? []).map((l) => l.kind.replace("_", " ")).join(", ")}
          </span>
        ),
    },
    {
      key: "cpu",
      header: "CPU",
      className: "w-[104px]",
      cell: (m) =>
        m.latestMetrics && isAwake(m) ? (
          <ResourceCell used={m.latestMetrics.cpuPercent} total={100} label={`${Math.round(m.latestMetrics.cpuPercent)}%`} />
        ) : (
          <span className="text-muted-foreground-3">—</span>
        ),
    },
    {
      key: "mem",
      header: "Memory",
      className: "w-[124px]",
      cell: (m) =>
        m.latestMetrics && isAwake(m) ? (
          <ResourceCell
            used={m.latestMetrics.memUsedBytes}
            total={m.latestMetrics.memLimitBytes}
            label={formatBytes(m.latestMetrics.memUsedBytes)}
          />
        ) : (
          <span className="text-muted-foreground-3">—</span>
        ),
    },
    {
      key: "threads",
      header: "Threads",
      className: "w-[72px] text-right tabular-nums",
      skeleton: "w-6",
      cell: (m) => <span className="text-muted-foreground-1">{m.threadIds?.length ?? 0}</span>,
    },
  ];

  const awakeCount = machines.filter(isAwake).length;

  return (
    <div className="flex min-w-0 flex-col gap-6">
      <AdminPageHeader
        title="Machines"
        description={
          machinesOff
            ? "Cloud machines are off on this server. Machines made before still show here."
            : "Every cloud machine in the workspace. Refreshes every 10s."
        }
        actions={<Segmented label="Filter" options={FILTERS} value={filter} onChange={setFilter} />}
      />
      <AdminTable
        title="All machines"
        aside={query.data ? `${machines.length} total · ${awakeCount} awake` : undefined}
        columns={columns}
        rows={rows}
        rowKey={(m) => m.id}
        loading={query.isLoading}
        error={query.error}
        skeletonRows={6}
        empty={machines.length === 0 ? <MachinesRetiredLine /> : "No machines match this filter."}
        onRowClick={(m) => nav.push(`/admin/machines/${m.id}`)}
        rowHref={(m) => `/admin/machines/${m.id}`}
        minWidth={1080}
      />
    </div>
  );
}
