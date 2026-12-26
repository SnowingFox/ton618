import * as React from "react";
import { useSandboxUsage, useUsage, type CloudSandboxUsage, type UsageBreakdownRow } from "@ton618/core";
import { ModelName, Skeleton } from "@ton618/ui";
import { formatCloudCost } from "../../cloud/cloud-model";
import { formatRunningTime, formatTokenCount } from "./usage-model";
import { DetailLines, DetailRows } from "./usage-overview-parts";
import { formatCost, localTimeZone } from "./usage-summary-model";

interface Span {
  from: string;
  to: string;
}

function Loading({ failed }: { failed: boolean }): React.JSX.Element {
  if (failed) return <p className="text-caption text-muted-foreground-2">This day couldn't load.</p>;
  return (
    <div aria-hidden className="flex flex-col gap-2.5">
      {[0, 1, 2, 3, 4].map((i) => <Skeleton key={i} className="h-3.5 w-full" />)}
    </div>
  );
}

const some = (n: number, one: string) => `${n.toLocaleString("en-US")} ${one}${n === 1 ? "" : "s"}`;
/** What is counted for a name beside the numbers that stand there. */
export const otherCounts = (r: UsageBreakdownRow) => [`${formatTokenCount(r.tokens)} tokens`, some(r.turns, "turn"), some(r.sessions, "session")].join(" · ");

/** Names with what they cost, or with their tokens where nothing has a price. */
export function costRows(rows: readonly UsageBreakdownRow[], label: (row: UsageBreakdownRow) => React.ReactNode, count?: (row: UsageBreakdownRow) => number) {
  const priced = rows.some((r) => r.costUsd > 0);
  const sorted = [...rows].sort((a, b) => (priced ? b.costUsd - a.costUsd : 0) || b.tokens - a.tokens);
  const sum = (part: readonly UsageBreakdownRow[]) => [
    ...(count ? [part.reduce((n, r) => n + count(r), 0).toLocaleString("en-US")] : []),
    priced ? formatCost(part.reduce((n, r) => n + r.costUsd, 0)) : formatTokenCount(part.reduce((n, r) => n + r.tokens, 0)),
  ];
  return { rows: sorted.map((r) => ({ key: r.key, label: label(r), hint: otherCounts(r), values: sum([r]) })), rest: (from: number) => sum(sorted.slice(from)) };
}

export const memberName = (m: Pick<UsageBreakdownRow, "key" | "label">) => m.label || (m.key ? "A former member" : "Unattributed");

/** Who the turns are from. One person alone is no split. */
export function MemberRows({ members, count }: { members: readonly UsageBreakdownRow[] | undefined; count?: boolean }): React.JSX.Element | null {
  if (!members || members.length < 2) return null;
  return <DetailRows title="Members" {...costRows(members, (m) => memberName(m), count ? (m) => m.turns : undefined)} />;
}

/** One column of the Models chart: which models and whose turns it was. */
export function ModelsOfDays({ from, to, name }: Span & { name: (key: string, otherwise?: string) => string }): React.JSX.Element {
  const query = useUsage({ range: "custom", from, to, harness: "all", limit: 1 });
  if (!query.data) return <Loading failed={query.isError} />;
  const { totals, byModel, byMember } = query.data;
  return (
    <>
      <DetailLines lines={[["Cost", formatCost(totals.totalCostUsd)], ["Tokens", formatTokenCount(totals.totalTokens)], ["Turns", totals.turnCount.toLocaleString("en-US")]]} />
      <DetailRows title="Models" {...costRows(byModel, (m) => <ModelName name={name(m.key, m.label)} model={`${m.key} ${m.label}`} size={12} title={m.key} />)} />
      <MemberRows members={byMember} />
    </>
  );
}

/** Threads with the running time of their sandboxes. */
export function threadRows(threads: readonly Pick<CloudSandboxUsage["threads"][number], "threadId" | "threadCode" | "threadTitle" | "seconds">[]) {
  return {
    rows: threads.map((t) => ({ key: t.threadId ?? "others", label: t.threadId ? t.threadTitle || t.threadCode || "Untitled thread" : "Other threads", values: [formatRunningTime(t.seconds)] })),
    rest: (from: number) => [formatRunningTime(threads.slice(from).reduce((n, t) => n + t.seconds, 0))],
  };
}

/** One column of the Sandboxes chart: whose sandboxes ran, and for how long. */
export function SandboxesOfDays({ from, to }: Span): React.JSX.Element {
  const query = useSandboxUsage({ from, to, tz: localTimeZone() });
  const usage = query.data;
  if (!usage) return <Loading failed={query.isError} />;
  return (
    <>
      <DetailLines lines={[["Time", formatRunningTime(usage.seconds)], ["Started", usage.started.toLocaleString("en-US")], ["Estimated cost", formatCloudCost(usage.micros)]]} />
      <DetailRows title="Threads" {...threadRows(usage.threads)} />
    </>
  );
}
