import * as React from "react";
import {
  canOpenAdmin,
  isOperatorPrincipal,
  useAdminUsageOverview,
  useWhoAmI,
  type AdminUsageBreakdown,
  type AdminUsageRange,
  type AdminUsageScope,
} from "@ton618/core";
import { Button, HarnessLogo, ModelLogo, Skeleton } from "@ton618/ui";
import { formatRelativeTimeAgo } from "../common/format";
import {
  fillDailySeries,
  formatTokenCount,
  formatUsd,
} from "../settings/usage/usage-model";
import { DailyCard, ShareCard } from "../settings/usage/usage-parts";
import { localTimeZone } from "../settings/usage/usage-summary-model";
import { formatCount } from "./admin-format";
import {
  AdminCard,
  AdminNotice,
  AdminPageHeader,
  CellLink,
  KpiGrid,
  Segmented,
} from "./admin-shared";
import {
  ADMIN_USAGE_RANGES,
  ADMIN_USAGE_SCOPES,
  buildOverviewKpis,
  describeAdminDay,
  describeAdminUsageRange,
  eventMessage,
  usageRangeStateFor,
} from "./overview-model";
import { OverviewPeopleCard } from "./overview-people-card";
import { useAdminLinks } from "./run-links";

export { eventMessage };

export function AdminOverviewPage(): React.JSX.Element {
  return <UsageOverview title="Overview" />;
}

/** People, turns, tokens and money. `workspaceOnly`: for the owners and admins of an organization, in Settings (TON-622). */
export function UsageOverview({ title, workspaceOnly = false }: { title: string; workspaceOnly?: boolean }): React.JSX.Element {
  const whoami = useWhoAmI().data;
  const { runs } = useAdminLinks();
  const allowed = workspaceOnly || canOpenAdmin(whoami);
  const isOperator = !workspaceOnly && isOperatorPrincipal(whoami);
  const [range, setRange] = React.useState<AdminUsageRange>("30d");
  const [operatorScope, setOperatorScope] = React.useState<AdminUsageScope>("all");
  const scope: AdminUsageScope = isOperator ? operatorScope : "workspace";
  const tz = React.useMemo(() => localTimeZone(), []);

  const query = useAdminUsageOverview({ range, scope, tz }, { enabled: allowed });
  const data = allowed ? query.data : undefined;
  const loading = allowed && query.isPending;
  const unavailable = allowed && query.isError && !data;

  // Bind every visible label and metric to the response's scope & range once loaded so switching
  // tabs never displays stale numbers under a new scope or range heading.
  const displayScope: AdminUsageScope = data?.scope ?? scope;
  const displayRange: AdminUsageRange =
    data?.range === "24h" || data?.range === "7d" || data?.range === "30d" || data?.range === "all"
      ? data.range
      : range;
  const rangeLabel = describeAdminUsageRange(displayRange);

  const kpis = React.useMemo(() => buildOverviewKpis(data, displayScope), [data, displayScope]);

  const dailyByDate = React.useMemo(() => {
    const map = new Map<string, NonNullable<typeof data>["daily"][number]>();
    for (const pt of data?.daily ?? []) map.set(pt.day, pt);
    return map;
  }, [data?.daily]);

  const dailyDays = React.useMemo(() => {
    const raw = (data?.daily ?? []).map((pt) => ({
      day: pt.day,
      totalTokens: pt.tokens > 0 ? pt.tokens : pt.turns * 1000 + Math.round(pt.cloudMinutes * 100),
      inputTokens: 0,
      outputTokens: 0,
      cacheTokens: 0,
      costUsd: pt.modelSpendUsd,
      turns: pt.turns,
      intensity: pt.intensity,
    }));
    return fillDailySeries(raw, usageRangeStateFor(displayRange)).map((pt) => ({
      day: pt.day,
      value: pt.totalTokens,
      intensity: pt.intensity,
    }));
  }, [data?.daily, displayRange]);

  if (!allowed) {
    return (
      <AdminNotice title="Admin access required">
        Only team workspace admins and server operators can open the admin area. For your own usage, open Settings → Usage & Quotas.
      </AdminNotice>
    );
  }

  return (
    <div className="flex min-w-0 flex-col gap-6">
      <AdminPageHeader
        title={title}
        description={
          displayScope === "all"
            ? "Real usage across all workspaces: people, turns, tokens, spend and cloud sandboxes."
            : "Real usage across this workspace: people, turns, tokens, spend and cloud sandboxes."
        }
        actions={
          <div className="flex flex-col items-start gap-2 @xl:flex-row @xl:items-center">
            {isOperator && (
              <Segmented
                label="Scope"
                options={ADMIN_USAGE_SCOPES}
                value={operatorScope}
                onChange={setOperatorScope}
              />
            )}
            <Segmented
              label="Range"
              options={ADMIN_USAGE_RANGES}
              value={range}
              onChange={setRange}
            />
          </div>
        }
      />

      <div className="-mt-3 flex h-4 items-center gap-1.5 text-micro text-muted-foreground-2">
        <span>{rangeLabel}</span>
        {data?.timeZone && <span>· {data.timeZone}</span>}
        {query.isError && data && <span className="text-destructive">· {query.error.message}</span>}
      </div>

      {unavailable ? (
        <AdminNotice
          title="Usage overview unavailable"
          action={
            <Button type="button" variant="outline" size="sm" onClick={() => void query.refetch()}>
              Try again
            </Button>
          }
        >
          {query.error.message}
        </AdminNotice>
      ) : (
        <div className="flex flex-col gap-4">
          <KpiGrid tiles={kpis} loading={loading} columns={4} />

          {loading ? (
            <AdminCard title="Daily activity">
              <Skeleton className="h-[118px] w-full rounded-md" />
            </AdminCard>
          ) : (
            <DailyCard
              days={dailyDays}
              heatLabel="Daily usage heatmap"
              empty="No activity in this range."
              rangeLabel={rangeLabel}
              describe={(day) => {
                const pt = dailyByDate.get(day);
                return pt
                  ? describeAdminDay(pt)
                  : describeAdminDay({
                      day,
                      turns: 0,
                      failedTurns: 0,
                      tokens: 0,
                      modelSpendUsd: 0,
                      cloudMinutes: 0,
                      intensity: 0,
                    });
              }}
            />
          )}

          <OverviewPeopleCard
            people={data?.people ?? []}
            totalPeople={data?.totalPeople ?? 0}
            showWorkspace={displayScope === "all"}
            loading={loading}
          />

          <div className="grid grid-cols-1 gap-4 @2xl:grid-cols-2">
            <UsageBreakdownCard title="By model" kind="model" rows={data?.byModel ?? []} loading={loading} />
            <UsageBreakdownCard title="By harness" kind="harness" rows={data?.byHarness ?? []} loading={loading} />
          </div>

          <AdminCard
            title="Health"
            aside={
              <div className="flex items-center gap-3 text-caption">
                <CellLink to={`${runs}?status=failed`} className="text-muted-foreground-2 hover:text-foreground">
                  Executions
                </CellLink>
                <CellLink to={runs.replace(/[^/]+$/, "stability")} className="text-muted-foreground-2 hover:text-foreground">
                  Stability
                </CellLink>
              </div>
            }
          >
            {loading ? (
              <div className="flex flex-col gap-2" aria-hidden="true">
                <Skeleton className="h-4 w-56" />
                <Skeleton className="h-4 w-44" />
              </div>
            ) : (data?.errors.length ?? 0) === 0 ? (
              <div className="py-2 text-caption text-muted-foreground-2">
                No failed turns in this range.
              </div>
            ) : (
              <div className="flex flex-col divide-y-[0.5px] divide-border-1">
                {data!.errors.map((err) => (
                  <div
                    key={err.code}
                    data-slot="admin-error-row"
                    className="flex items-center justify-between gap-3 py-2 text-caption"
                  >
                    <span className="min-w-0 truncate font-mono text-[12px] text-foreground">
                      {err.code}
                    </span>
                    <div className="flex shrink-0 items-center gap-3 tabular-nums">
                      <span className="font-medium text-foreground">
                        {formatCount(err.count)} {err.count === 1 ? "failure" : "failures"}
                      </span>
                      <span className="text-micro text-muted-foreground-2">
                        {formatRelativeTimeAgo(err.lastSeenAt)}
                      </span>
                    </div>
                  </div>
                ))}
              </div>
            )}
          </AdminCard>
        </div>
      )}
    </div>
  );
}

function UsageBreakdownCard({
  title,
  kind,
  rows,
  loading,
}: {
  title: string;
  kind: "model" | "harness";
  rows: readonly AdminUsageBreakdown[];
  loading: boolean;
}): React.JSX.Element {
  if (loading) {
    return (
      <AdminCard title={title}>
        <div className="flex flex-col gap-3" aria-hidden="true">
          {[0, 1, 2].map((i) => (
            <div key={i} className="flex flex-col gap-1.5">
              <div className="flex items-center justify-between">
                <Skeleton className="h-3.5 w-32" />
                <Skeleton className="h-3.5 w-16" />
              </div>
              <Skeleton className="h-1 w-full rounded-full" />
            </div>
          ))}
        </div>
      </AdminCard>
    );
  }
  const totalTokens = rows.reduce((sum, r) => sum + r.tokens, 0);
  const totalTurns = rows.reduce((sum, r) => sum + r.turns, 0);
  return (
    <ShareCard
      title={title}
      empty="No usage in this range."
      first={6}
      rows={rows.map((row) => ({
        key: row.key,
        icon:
          kind === "harness" ? (
            <HarnessLogo harness={row.key as never} size={13} className="shrink-0" />
          ) : (
            <ModelLogo model={`${row.key} ${row.label}`} size={13} mono className="shrink-0" />
          ),
        label: (
          <span className="min-w-0 truncate text-foreground" title={row.key}>
            {row.label}
          </span>
        ),
        values: (
          <>
            <span className="ml-auto shrink-0 text-muted-foreground-2 tabular-nums">
              {formatTokenCount(row.tokens)}
            </span>
            <span className="w-14 shrink-0 text-right text-foreground tabular-nums">
              {formatUsd(row.spendUsd)}
            </span>
          </>
        ),
        share: totalTokens > 0 ? row.tokens / totalTokens : totalTurns > 0 ? row.turns / totalTurns : 0,
        sub: `${formatCount(row.turns)} ${row.turns === 1 ? "turn" : "turns"} · ${formatCount(row.sessions)} ${row.sessions === 1 ? "session" : "sessions"}`,
      }))}
    />
  );
}
