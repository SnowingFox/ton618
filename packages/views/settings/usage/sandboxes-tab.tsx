import * as React from "react";
import { Ton618ApiError, useCloudConfig, useCloudMemory, useProjects, useSandboxUsage, type CloudMemory } from "@ton618/core";
import { Notice, NoticeAction, SettingsCard, cn } from "@ton618/ui";
import { formatCloudCost, gbText } from "../../cloud/cloud-model";
import { SandboxDrawer } from "../../cloud/sandbox-drawer";
import { AppLink, useNavigation } from "../../navigation";
import { StatusDot } from "../settings-page-header";
import { cloudTimeLeft, countingHint } from "./cloud-time-left";
import { SandboxActions, useElsewhere } from "./sandbox-actions";
import { SandboxDefaults } from "./sandbox-defaults";
import { sandboxRows, type SandboxUsageRow } from "./sandbox-rows";
import { useRangeSummary } from "./use-usage-page";
import { usageAddress } from "./usage-address";
import { localDays } from "./usage-columns";
import { SandboxesOfDays, threadRows } from "./usage-day";
import { formatRunningTime, rangeBounds, type UsageRangeState } from "./usage-model";
import { DetailLines, DetailRows, USAGE_ROW, UsageChart, UsageMoreRow, UsageNumbers, UsageRestRow, UsageRowsLoading, type UsageNumber } from "./usage-overview-parts";
import { localTimeZone } from "./usage-summary-model";

const minutes = (unitSeconds: number) => `${Math.round(unitSeconds / 60).toLocaleString("en-US")} min`;

/** The provider's account, which only the operator gets. */
const serviceLines = (service: CloudMemory["service"]): (readonly [string, string])[] =>
  service ? [[service.name, `${gbText(service.usedMb)}${service.allowedMb > 0 ? ` of ${gbText(service.allowedMb)}` : ""} GB`], [`${service.name} balance`, `$${(service.balanceMicros / 1e6).toFixed(2)}`]] : [];

/** The person's own sandboxes: what runs now, and what they used in this workspace in the range. The rest stands behind "History". */
export function SandboxesTab({ range }: { range: UsageRangeState }): React.JSX.Element {
  const nav = useNavigation();
  const config = useCloudConfig().data;
  const memory = useCloudMemory();
  const bounds = React.useMemo(() => rangeBounds(range), [range]);
  const query = useSandboxUsage({ ...bounds, tz: localTimeZone() });
  const usage = query.data;
  const period = useRangeSummary(range), summary = period.data;
  const projects = useProjects().data;
  const opened = nav.searchParams.get("sandbox");
  const open = (id: string) => nav.push(usageAddress({ range, tab: "sandboxes", sandbox: id }));

  // An older server doesn't count it.
  const notCounted = !usage && query.error instanceof Ton618ApiError && query.error.status === 404;
  const failed = !notCounted && !usage && query.isError ? query : !memory.data && memory.isError ? memory : undefined;
  const now = memory.data;
  const sandboxes = now?.sandboxes ?? [];
  const runs = now?.running ?? sandboxes.filter((sb) => sb.state !== "paused").length;
  const days = React.useMemo(() => (usage?.days ?? []).map((d) => ({ day: d.date, value: d.seconds })), [usage]);
  const left = summary && cloudTimeLeft(summary, config);
  const [all, setAll] = React.useState(false);
  const { rows, first } = sandboxRows(sandboxes, usage?.threads ?? []);
  const shown = all ? rows : rows.slice(0, first), rest = rows.slice(shown.length);

  const numbers: UsageNumber[] = [
    {
      label: "Running", value: !now ? "—" : now.allowedRunning ? `${runs} of ${now.allowedRunning}` : String(runs), loading: !now && !memory.isError,
      details: (
        <>
          {now && <DetailLines lines={[["Memory", `${gbText(now.usedMb)}${now.allowedMb > 0 ? ` of ${gbText(now.allowedMb)}` : ""} GB`], ["Paused", String(sandboxes.filter((sb) => sb.state === "paused").length)], ...serviceLines(now.service)]} />}
          <SandboxDefaults config={config} className="border-t-[0.5px] border-border-1 pt-2" />
        </>
      ),
    },
    ...(notCounted ? [] : [{
      label: "Time used", value: usage ? formatRunningTime(usage.seconds) : "—", loading: !usage && !query.isError,
      details: usage && (
        <>
          <DetailLines
            lines={[
              ["Started", usage.started.toLocaleString("en-US")],
              ["Most memory at once", `${gbText(usage.peakMemoryMb)} GB`],
              ["Estimated cost", formatCloudCost(usage.micros)],
              summary?.cloud && ["Whole workspace", formatRunningTime(summary.cloud.seconds)],
            ]}
          />
          <DetailRows title="Sizes" rows={usage.sizes.map((s) => ({ key: `${s.vcpu}-${s.memoryMb}`, label: `${s.vcpu} vCPU · ${gbText(s.memoryMb)} GB`, values: [formatRunningTime(s.seconds)] }))} />
          <DetailRows title={`Counted, ${minutes(usage.unitSeconds)}`} rows={([["Plan", usage.planUnitSeconds], ["Free time", usage.freeUnitSeconds], ["Credits", usage.paidUnitSeconds]] as const).filter(([, n]) => n > 0).map(([label, n]) => ({ key: label, label, values: [minutes(n)] }))} />
        </>
      ),
    }]),
    {
      label: "Time left", value: left?.value ?? "—", low: left?.low, loading: !left && !period.isError,
      details: left && (
        <>
          <DetailLines lines={[...left.lines, summary.cloudPeriod && ["Whole workspace, this period", formatRunningTime(summary.cloudPeriod.seconds)]]} />
          <DetailRows {...threadRows(summary.cloudPeriod?.threads ?? [])} />
          <p className="text-caption text-pretty text-muted-foreground-2">{countingHint(config)}</p>
        </>
      ),
    },
  ];

  return (
    <section id="sandboxes" aria-label="Sandboxes" className={cn("flex flex-col gap-3 transition-opacity duration-200", query.isPlaceholderData && "opacity-70")}>
      <UsageNumbers numbers={numbers} />
      {!notCounted && (
        <UsageChart
          days={days}
          label="Running time per day"
          loading={!usage && !query.isError}
          empty="No sandbox ran in this range"
          details={(from, to) => <SandboxesOfDays {...localDays(days[from]!.day, days[to - 1]!.day, usage ?? {})} />}
          describe={(from, to) => {
            const part = usage!.days.slice(from, to), most = part.reduce((n, d) => n + d.sandboxes, 0);
            return `${formatRunningTime(part.reduce((n, d) => n + d.seconds, 0))}${part.length === 1 ? ` · ${most} ${most === 1 ? "sandbox" : "sandboxes"}` : ""}`;
          }}
        />
      )}
      {failed && (
        <Notice details={[{ label: "Message", value: failed.error!.message }]} action={<NoticeAction onClick={() => void failed.refetch()}>Try again</NoticeAction>}>
          Your sandboxes couldn't load.
        </Notice>
      )}
      <SettingsCard data-slot="usage-sandboxes">
        {!now && !failed ? <UsageRowsLoading /> : shown.map((row) => (
          <SandboxRow key={row.key} row={row} project={projects?.find((p) => p.id === row.projectId)?.name} onOpenSandbox={open} />
        ))}
        {rest.length > 0 && (
          <UsageMoreRow label={`${rest.length} more`} onClick={() => setAll(true)} values={<><span className="text-foreground tabular-nums">{formatRunningTime(rest.reduce((n, r) => n + (r.seconds ?? 0), 0))}</span><span className="w-6" /></>} />
        )}
        <UsageRestRow to={usageAddress({ range, page: "history" })}>History</UsageRestRow>
      </SettingsCard>
      {opened && <SandboxDrawer sandboxId={opened} onClose={() => nav.replace(usageAddress({ range, tab: "sandboxes" }))} />}
    </section>
  );
}

function SandboxRow({ row, project, onOpenSandbox }: { row: SandboxUsageRow; project?: string; onOpenSandbox: (id: string) => void }): React.JSX.Element {
  const elsewhere = useElsewhere(row.sandbox);
  return (
    <div data-slot="usage-sandbox-row" className={USAGE_ROW}>
      <span className="flex min-w-0 flex-1 items-center gap-2">
        {row.threadId && !elsewhere ? (
          <AppLink to={`/threads/${encodeURIComponent(row.threadId)}`} className="min-w-0 truncate text-foreground underline-offset-[3px] hover:underline">{row.title}</AppLink>
        ) : (
          <span className={cn("min-w-0 truncate", row.threadId ? "text-foreground" : "text-muted-foreground-1")}>{row.title}</span>
        )}
        {row.running && (
          <span role="img" aria-label="Running" title="Running" className="inline-flex shrink-0"><StatusDot tone="ok" /></span>
        )}
      </span>
      {/* A phone has room for the title. Where another workspace is meant, that has to be said. */}
      <span className={cn("max-w-[30%] min-w-0 shrink-0 truncate text-muted-foreground-2", !elsewhere && "max-sm:hidden")}>{elsewhere?.name ?? project}</span>
      <span className="w-16 shrink-0 text-right text-foreground tabular-nums">{row.seconds === undefined ? "" : formatRunningTime(row.seconds)}</span>
      <span className="flex w-6 shrink-0 justify-end">{row.sandbox && <SandboxActions sandbox={row.sandbox} onOpenSandbox={onOpenSandbox} />}</span>
    </div>
  );
}
