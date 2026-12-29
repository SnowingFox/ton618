import type * as React from "react";
import type { BillingAccount, PlanLimits } from "@ton618/core";
import { SettingsCard, SettingsRow, SettingsSection, Skeleton, cn } from "@ton618/ui";
import { formatCount, formatDate, formatMicros, formatMicrosShort } from "../admin/admin-format";

export interface PlanUseRow {
  key: string;
  title: string;
  note?: string;
  used: number;
  limit: number;
  text: string;
}

const gb = (n: number) => `${Number(n.toFixed(1))} GB`;
const GIB = 1024 ** 3;

/** What is used of the plan. A server that doesn't bill has no limits for memory and files. */
export function planUseRows(account: BillingAccount, limits: PlanLimits | undefined, official: boolean): PlanUseRow[] {
  const rows: PlanUseRow[] = [];
  const reset = `Resets ${formatDate(account.periodEnd)}`;
  if (official && account.modelMicrosIncluded > 0) {
    rows.push({
      key: "credits", title: "Credits", note: reset, used: account.modelMicrosUsed, limit: account.modelMicrosIncluded,
      text: `${formatMicros(account.modelMicrosUsed)} of ${formatMicrosShort(account.modelMicrosIncluded)}`,
    });
  }
  if (account.machineMinutesIncluded > 0) {
    rows.push({
      key: "minutes", title: "Machine minutes", note: reset, used: account.machineMinutesUsed, limit: account.machineMinutesIncluded,
      text: `${formatCount(account.machineMinutesUsed)} of ${formatCount(account.machineMinutesIncluded)}`,
    });
  }
  if (limits?.enforced) {
    const { memoryMb, driveBytes, snapshotBytes, waiting } = limits;
    if (memoryMb.limit > 0) {
      rows.push({
        key: "memory", title: "Memory at once", note: waiting > 0 ? `${formatCount(waiting)} waiting` : "Of running sandboxes", used: memoryMb.used, limit: memoryMb.limit,
        text: `${gb(memoryMb.used / 1024)} of ${gb(memoryMb.limit / 1024)}`,
      });
    }
    for (const [key, title, use] of [["drive", "Drive", driveBytes], ["snapshots", "Snapshots", snapshotBytes]] as const) {
      if (use.limit > 0) rows.push({ key, title, used: use.used, limit: use.limit, text: `${gb(use.used / GIB)} of ${gb(use.limit / GIB)}` });
    }
  }
  return rows;
}

/** A thin bar; it turns red only once nothing is left. */
function UseBar({ used, limit, label }: { used: number; limit: number; label: string }): React.JSX.Element {
  const share = limit > 0 ? Math.min(1, Math.max(0, used / limit)) : 0;
  return (
    <span role="meter" aria-label={label} aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(share * 100)} className="h-1 w-16 overflow-hidden rounded-full bg-secondary sm:w-32">
      <span
        className={cn("block h-full rounded-full transition-[width] duration-base ease-out-quint motion-reduce:transition-none", share >= 1 ? "bg-destructive" : "bg-foreground/70")}
        style={{ width: `${share * 100}%` }}
      />
    </span>
  );
}

export function PlanUse({ account, limits, loading }: {
  account?: BillingAccount;
  limits?: PlanLimits;
  loading: boolean;
}): React.JSX.Element | null {
  const rows = account ? planUseRows(account, limits, account.officialRoutes !== false) : [];
  if (!loading && rows.length === 0) return null;
  return (
    <SettingsSection title="Used">
      <SettingsCard>
        {loading
          ? [0, 1, 2].map((i) => <SettingsRow key={i} aria-hidden="true" title={<Skeleton className="h-3.5 w-28" />} description={<Skeleton className="mt-1 h-3 w-24" />} control={<Skeleton className="h-3.5 w-36" />} />)
          : rows.map((row) => (
            <SettingsRow
              key={row.key}
              title={row.title}
              description={row.note}
              control={
                <span className="flex items-center gap-3">
                  <UseBar used={row.used} limit={row.limit} label={row.title} />
                  <span className="min-w-28 text-right text-label text-muted-foreground-1 tabular-nums">{row.text}</span>
                </span>
              }
            />
          ))}
      </SettingsCard>
    </SettingsSection>
  );
}
